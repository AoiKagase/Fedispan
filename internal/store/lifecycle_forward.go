package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"example.com/fedispan/internal/federation"
)

type IncomingActivity struct {
	ObjectType                                                     string
	ActivityDigest                                                 string
	Question                                                       *federation.PollEvidence
	ObservedQuestion                                               *federation.PollEvidence
	QuestionRevision                                               int64
	ObservedVersion                                                time.Time
	Fingerprint                                                    string
	CanonicalVerified                                              bool // Object/author/alias verified through canonical HTTPS lookup.
	AtomURI                                                        string
	ID, Actor, Host, Kind, Object, Author, Target, Mode, Signature string
	Public                                                         bool
	Body                                                           []byte
	Version                                                        time.Time
	Expires                                                        time.Time
	Retention                                                      time.Duration
}
type AnnounceRecord struct{ ID, Actor, Object, Author string }

func migrateLifecycle(ctx context.Context, db *sql.DB) error {
	t, e := db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer t.Rollback()
	_, e = t.ExecContext(ctx, `ALTER TABLE messages ADD COLUMN mode TEXT NOT NULL DEFAULT 'reference';
 ALTER TABLE messages ADD COLUMN source_activity TEXT NOT NULL DEFAULT '';
 ALTER TABLE messages ADD COLUMN original_expires INTEGER NOT NULL DEFAULT 0;
 ALTER TABLE objects ADD COLUMN version INTEGER NOT NULL DEFAULT 0;
 CREATE TABLE activity_sources(id TEXT PRIMARY KEY,actor TEXT NOT NULL,kind TEXT NOT NULL,object_ref TEXT NOT NULL,author TEXT NOT NULL,target TEXT NOT NULL,mode TEXT NOT NULL,signature TEXT NOT NULL,state TEXT NOT NULL,version INTEGER NOT NULL,created INTEGER NOT NULL);
 CREATE INDEX activity_sources_object ON activity_sources(object_ref);
 CREATE TABLE lifecycle_tombstones(target TEXT NOT NULL,actor TEXT NOT NULL,kind TEXT NOT NULL,created INTEGER NOT NULL,PRIMARY KEY(target,actor,kind));
 CREATE TABLE lifecycle_recipients(object_ref TEXT NOT NULL,recipient TEXT NOT NULL,recipient_follow TEXT NOT NULL,PRIMARY KEY(object_ref,recipient,recipient_follow));
 CREATE TABLE activity_recipients(activity_id TEXT NOT NULL,recipient TEXT NOT NULL,PRIMARY KEY(activity_id,recipient));
 INSERT OR IGNORE INTO activity_recipients SELECT m.source_activity,d.recipient FROM messages m JOIN deliveries d ON d.message_id=m.id WHERE m.source_activity<>'';
 INSERT OR IGNORE INTO lifecycle_recipients SELECT m.object_ref,d.recipient,d.recipient_follow FROM messages m JOIN deliveries d ON d.message_id=m.id WHERE m.object_ref<>'';
 CREATE INDEX messages_source_activity ON messages(source_activity);
 CREATE TABLE lifecycle_delivery_counts(kind TEXT NOT NULL CHECK(kind IN ('Create','Announce','Update','Delete','Undo')),mode TEXT NOT NULL CHECK(mode IN ('original','reference')),state TEXT NOT NULL CHECK(state IN ('sent','dead')),value INTEGER NOT NULL,PRIMARY KEY(kind,mode,state));
 INSERT INTO lifecycle_delivery_counts SELECT kind,'reference',state,count(*) FROM delivery_events WHERE kind IN ('Create','Announce','Update','Delete','Undo') GROUP BY kind,state;
 CREATE TRIGGER lifecycle_delivery_count AFTER UPDATE OF state ON deliveries WHEN NEW.state IN ('sent','dead') AND OLD.state IN ('pending','queued') BEGIN
 INSERT INTO lifecycle_delivery_counts SELECT kind,mode,NEW.state,1 FROM messages WHERE id=NEW.message_id AND kind IN ('Create','Announce','Update','Delete','Undo') ON CONFLICT(kind,mode,state) DO UPDATE SET value=value+1;
 END;
 PRAGMA user_version=8;`)
	if e != nil {
		return e
	}
	return t.Commit()
}
func (s *Store) KnownAnnounce(ctx context.Context, id string) (AnnounceRecord, error) {
	var a AnnounceRecord
	e := s.db.QueryRowContext(ctx, "SELECT id,actor,object_ref,author FROM activity_sources WHERE id=? AND kind='Announce'", id).Scan(&a.ID, &a.Actor, &a.Object, &a.Author)
	return a, e
}

func (s *Store) Ingest(ctx context.Context, c IncomingActivity) error {
	if c.ObjectType == "" {
		c.ObjectType = "Note"
	}
	if c.Public && (c.Kind == "Create" || c.Kind == "Announce" || c.Kind == "Update") && c.ObjectType != "Note" && c.ObjectType != "Question" {
		return ErrForbidden
	}
	if c.Public && (c.Kind == "Create" || c.Kind == "Announce" || c.Kind == "Update") {
		if err := s.CheckStorageCapacity(ctx); err != nil {
			return err
		}
	}
	if c.ID == "" || c.Actor == "" || (c.Mode != "original" && c.Mode != "reference") {
		return ErrForbidden
	}
	switch c.Kind {
	case "Create", "Announce", "Update", "Delete", "Undo":
	default:
		return ErrForbidden
	}
	if c.Author == "" {
		c.Author = c.Actor
	}
	if c.Mode == "original" && c.Public && (len(c.Body) == 0 || c.Signature == "") {
		return ErrForbidden
	}
	if c.Mode == "original" && c.Public && (c.Kind == "Delete" || c.Kind == "Undo") && !c.Expires.IsZero() && !c.Expires.After(time.Now()) {
		return ErrForbidden
	}
	return s.tx(ctx, func(t *sql.Tx) error {
		control := c.Kind == "Delete" || c.Kind == "Undo" || c.Kind == "Update" && !c.Public
		source, e := scanMember(t.QueryRowContext(ctx, "SELECT "+memberColumns+" FROM members WHERE host=?", c.Host))
		if errors.Is(e, sql.ErrNoRows) {
			return ErrForbidden
		}
		if e != nil {
			return e
		}
		var hardBlocked int
		if e = t.QueryRowContext(ctx, "SELECT count(*) FROM communication_blocks b JOIN members m ON m.actor=b.actor WHERE m.host IN (?,?,?)", source.Host, federation.Host(c.Actor), federation.Host(c.Author)).Scan(&hardBlocked); e != nil {
			return e
		}
		if hardBlocked != 0 || !control && source.State != "approved" {
			return ErrForbidden
		}
		var opted int
		if e = t.QueryRowContext(ctx, "SELECT count(*) FROM optouts WHERE actor IN (?,?)", c.Actor, c.Author).Scan(&opted); e != nil {
			return e
		}
		if opted > 0 && !control {
			return ErrForbidden
		}
		if control && (source.State != "approved" || opted > 0) {
			if e = historicalControl(ctx, t, c, source); e != nil {
				return e
			}
		}
		if err := checkActivityDigest(ctx, t, c); err != nil {
			return err
		}
		if c.Kind == "Delete" && c.Object == c.Actor {
			return s.deleteActorTx(ctx, t, c, source)
		}
		var quarantined int
		if e = t.QueryRowContext(ctx, "SELECT count(*) FROM object_quarantine WHERE object_ref=?", c.Object).Scan(&quarantined); e != nil {
			return e
		}
		if quarantined != 0 {
			return ErrForbidden
		}
		if control {
			admit, err := s.admitControlTarget(ctx, t, c)
			if err != nil || !admit {
				return err
			}
		}
		// These barriers precede provisional metadata and every early return
		// which can register public state, including stale canonical Creates.
		if !control {
			var deleted, blocked int
			if e = t.QueryRowContext(ctx, "SELECT count(*) FROM actor_deletions WHERE actor IN (?,?)", c.Actor, c.Author).Scan(&deleted); e != nil {
				return e
			}
			if deleted != 0 {
				return ErrForbidden
			}
			if e = t.QueryRowContext(ctx, `SELECT count(*) FROM lifecycle_tombstones WHERE (target=? AND actor=? AND kind='Delete') OR (target=? AND actor=? AND kind='Undo')`, c.Object, c.Author, c.ID, c.Actor).Scan(&blocked); e != nil {
				return e
			}
			if blocked != 0 {
				return nil
			}
		}
		if c.Kind == "Update" && c.Public {
			var count int
			if e = t.QueryRowContext(ctx, "SELECT count(*) FROM objects WHERE id=?", c.Object).Scan(&count); e != nil {
				return e
			}
			if count == 0 {
				if c.Version.IsZero() && c.ObjectType != "Question" {
					return nil
				}
				return tentativeUpdate(ctx, t, c)
			}
		}
		fresh, e := receipt(ctx, t, c.ID, c.Actor, c.Kind)
		if e != nil {
			return e
		}
		if !fresh {
			var object, target, mode, author string
			err := t.QueryRowContext(ctx, "SELECT object_ref,target,mode,author FROM activity_sources WHERE id=?", c.ID).Scan(&object, &target, &mode, &author)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrConflict
			}
			if err != nil {
				return err
			}
			if target != c.Target || mode != c.Mode || (c.Kind != "Undo" && (object != c.Object || author != c.Author)) {
				return ErrConflict
			}
			if c.Kind == "Update" && c.Public && c.Fingerprint != "" {
				var digest string
				err := t.QueryRowContext(ctx, "SELECT digest FROM activity_fingerprints WHERE activity_id=?", c.ID).Scan(&digest)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				if err == nil && digest != c.Fingerprint {
					return ErrConflict
				}
			}
			if c.Kind != "Create" {
				return nil
			}
		}
		if err := saveActivityDigest(ctx, t, c); err != nil {
			return err
		}
		resumeCreate := false
		var existingObject, existingTarget, existingMode, existingActor, existingKind string
		e = t.QueryRowContext(ctx, "SELECT object_ref,target,mode,actor,kind FROM activity_sources WHERE id=?", c.ID).Scan(&existingObject, &existingTarget, &existingMode, &existingActor, &existingKind)
		if e == nil {
			if (c.Kind != "Undo" && existingObject != c.Object) || existingTarget != c.Target || existingMode != c.Mode || existingActor != c.Actor || existingKind != c.Kind {
				return ErrConflict
			}
			var resumable int
			if c.Kind == "Create" {
				if e = t.QueryRowContext(ctx, `SELECT count(*) FROM objects o JOIN activity_sources a ON a.object_ref=o.id WHERE a.id=? AND o.id=? AND o.author=? AND o.state='public' AND o.create_seen=0 AND a.state='active' AND NOT EXISTS(SELECT 1 FROM messages m WHERE m.source_activity=a.id)`, c.ID, c.Object, c.Actor).Scan(&resumable); e != nil {
					return e
				}
			}
			if resumable != 1 {
				return nil
			}
			resumeCreate = true
		}
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		versionValue := int64(0)
		if !c.Version.IsZero() {
			versionValue = c.Version.UnixNano()
		}
		if resumeCreate {
			_, e = t.ExecContext(ctx, "UPDATE activity_sources SET source_actor=?,source_follow=?,version=? WHERE id=?", source.Actor, source.FollowID, versionValue, c.ID)
		} else {
			_, e = t.ExecContext(ctx, "INSERT INTO activity_sources(id,actor,kind,object_ref,author,target,mode,signature,state,version,created,source_actor,source_follow) VALUES(?,?,?,?,?,?,?,?, 'active',?,?,?,?)", c.ID, c.Actor, c.Kind, c.Object, c.Author, c.Target, c.Mode, c.Signature, versionValue, now(), source.Actor, source.FollowID)
		}
		if e != nil {
			return e
		}
		if c.Kind == "Undo" {
			return s.undoActivityTx(ctx, t, c, source)
		}
		var author, state, atomURI, objectType string
		var version, updateVersion int64
		var createSeen int
		e = t.QueryRowContext(ctx, "SELECT author,state,version,create_seen,update_version,atom_uri,object_type FROM objects WHERE id=?", c.Object).Scan(&author, &state, &version, &createSeen, &updateVersion, &atomURI, &objectType)
		known := e == nil
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if known && author != "" && author != c.Author {
			return ErrForbidden
		}
		if known && c.Public && (c.Kind == "Create" || c.Kind == "Update" || c.Kind == "Announce") && objectType != c.ObjectType {
			return ErrForbidden
		}
		observed := int64(0)
		if c.CanonicalVerified && !c.ObservedVersion.IsZero() {
			observed = c.ObservedVersion.UnixNano()
		}
		if known && c.Public && observed > version {
			if _, e = t.ExecContext(ctx, "UPDATE objects SET version=? WHERE id=?", observed, c.Object); e != nil {
				return e
			}
			version = observed
		}
		questionStale := false
		if !known || state != "withdrawn" {
			var err error
			questionStale, err = prepareQuestion(ctx, t, &c, known, versionValue, observed)
			if err != nil {
				return err
			}
		}
		if !known && c.Kind == "Create" {
			var tentative int64
			if e = t.QueryRowContext(ctx, "SELECT coalesce(max(version),0) FROM tentative_objects WHERE object_ref=? AND author=? AND object_type=? AND created>=?", c.Object, c.Author, c.ObjectType, now()-7*86400).Scan(&tentative); e != nil {
				return e
			}
			tentative = max(tentative, observed)
			if tentative > versionValue || questionStale {
				if c.CanonicalVerified {
					if _, e = t.ExecContext(ctx, "INSERT INTO objects(id,author,source_actor,source_follow,state,updated,version,create_seen,object_type) VALUES(?,?,'','','public',?,?,0,?)", c.Object, c.Author, now(), max(tentative, versionValue), c.ObjectType); e != nil {
						return e
					}
					metadata := c
					metadata.AtomURI = ""
					if e = verifyObjectMetadata(ctx, t, metadata); e != nil {
						return e
					}
				}
				_, e = t.ExecContext(ctx, "UPDATE activity_sources SET state='stale' WHERE id=?", c.ID)
				return e
			}
			if _, e = t.ExecContext(ctx, "DELETE FROM tentative_objects WHERE object_ref=? AND author=?", c.Object, c.Author); e != nil {
				return e
			}
		}
		if known && c.Kind == "Create" && questionStale {
			_, e = t.ExecContext(ctx, "UPDATE activity_sources SET state='stale' WHERE id=?", c.ID)
			return e
		}
		if c.Public && c.Kind != "Delete" && c.AtomURI != "" {
			if !federation.AtomURINamespace(c.AtomURI, c.Object, c.Author) {
				return ErrForbidden
			}
			if !c.CanonicalVerified {
				c.AtomURI = ""
			}
		}
		if c.Public && c.Kind != "Delete" && c.AtomURI != "" {
			var conflict int
			if e = t.QueryRowContext(ctx, "SELECT count(*) FROM verified_aliases WHERE alias=? AND object_ref<>?", c.AtomURI, c.Object).Scan(&conflict); e != nil {
				return e
			}
			var verified string
			if e = t.QueryRowContext(ctx, "SELECT coalesce((SELECT alias FROM verified_aliases WHERE object_ref=?),'')", c.Object).Scan(&verified); e != nil {
				return e
			}
			if conflict > 0 || verified != "" && verified != c.AtomURI {
				return ErrForbidden
			}
		}
		if c.Kind == "Delete" {
			if e = t.QueryRowContext(ctx, "SELECT coalesce((SELECT alias FROM verified_aliases WHERE object_ref=?),'')", c.Object).Scan(&atomURI); e != nil {
				return e
			}
			if known && author != c.Actor {
				return ErrForbidden
			}
			if _, e = t.ExecContext(ctx, "INSERT OR IGNORE INTO lifecycle_tombstones VALUES(?,?,'Delete',?)", c.Object, c.Actor, now()); e != nil {
				return e
			}
			if !known {
				return nil
			}
			if e = s.withdrawTx(ctx, t, c.Object); e != nil {
				return e
			}
			if c.Mode == "original" && c.Public && (c.AtomURI == "" || atomURI != "" && c.AtomURI == atomURI) {
				return s.forwardTx(ctx, t, c, source, true)
			}
			if c.AtomURI != "" && c.AtomURI != atomURI {
				_, e = t.ExecContext(ctx, "UPDATE activity_sources SET state='alias_mismatch' WHERE id=?", c.ID)
				return e
			}
			return nil
		}
		var blocked int
		if e = t.QueryRowContext(ctx, "SELECT count(*) FROM lifecycle_tombstones WHERE (target=? AND actor=? AND kind='Delete') OR (target=? AND actor=? AND kind='Undo')", c.Object, c.Author, c.ID, c.Actor).Scan(&blocked); e != nil {
			return e
		}
		if blocked > 0 || (known && state == "withdrawn") {
			_, e = t.ExecContext(ctx, "UPDATE activity_sources SET state='cancelled' WHERE id=?", c.ID)
			return e
		}
		if c.Kind == "Update" {
			if known && author != c.Actor {
				return ErrForbidden
			}
			// Privacy withdrawal is irreversible even when its timestamp is stale.
			if !c.Public {
				if _, e = t.ExecContext(ctx, "INSERT OR IGNORE INTO lifecycle_tombstones VALUES(?,?,'Delete',?)", c.Object, c.Actor, now()); e != nil {
					return e
				}
				if !known {
					return nil
				}
				return s.withdrawTx(ctx, t, c.Object)
			}
			if !known && !c.Version.IsZero() {
				// Keep authenticated ordering metadata without retaining the raw
				// pre-Create Update or inventing any recipient delivery evidence.
				_, e = t.ExecContext(ctx, "INSERT INTO objects(id,author,source_actor,source_follow,state,updated,version,create_seen) VALUES(?,?,'','','public',?,?,0)", c.Object, c.Actor, now(), versionValue)
				return e
			}
			if !known || c.Version.IsZero() && c.ObjectType != "Question" || versionValue < version || versionValue < updateVersion {
				return nil
			}
			if c.Fingerprint != "" {
				var different int
				if e = t.QueryRowContext(ctx, `SELECT count(*) FROM activity_sources a JOIN activity_fingerprints f ON f.activity_id=a.id WHERE a.object_ref=? AND a.author=? AND a.kind='Update' AND a.version=? AND f.digest<>?`, c.Object, c.Author, versionValue, c.Fingerprint).Scan(&different); e != nil {
					return e
				}
				if different > 0 && c.ObjectType != "Question" {
					return ErrConflict
				}
				if _, e = t.ExecContext(ctx, "INSERT INTO activity_fingerprints VALUES(?,?)", c.ID, c.Fingerprint); e != nil {
					return e
				}
			}
			if _, e = t.ExecContext(ctx, "UPDATE activity_sources SET state='superseded' WHERE object_ref=? AND kind='Update' AND id<>? AND version<?", c.Object, c.ID, versionValue); e != nil {
				return e
			}
			if c.ObjectType == "Question" {
				if _, e = t.ExecContext(ctx, `UPDATE activity_sources SET state='superseded' WHERE object_ref=? AND author=? AND kind='Update' AND id<>? AND id IN (SELECT source_activity FROM messages WHERE object_ref=? AND question_revision<?)`, c.Object, c.Author, c.ID, c.Object, c.QuestionRevision); e != nil {
					return e
				}
			}
			if _, e = t.ExecContext(ctx, "UPDATE deliveries SET state='cancelled',updated=?,last_error='superseded update' WHERE state IN ('pending','queued') AND message_id IN (SELECT m.id FROM messages m JOIN activity_sources a ON a.id=m.source_activity WHERE a.state='superseded' AND a.object_ref=?)", now(), c.Object); e != nil {
				return e
			}
			if _, e = t.ExecContext(ctx, "UPDATE objects SET version=max(version,?),update_version=?,updated=? WHERE id=?", versionValue, versionValue, now(), c.Object); e != nil {
				return e
			}
			if e = verifyObjectMetadata(ctx, t, c); e != nil {
				return e
			}
			return s.forwardTx(ctx, t, c, source, true)
		}
		if !c.Public {
			return nil
		}
		if !known {
			objectSource, objectFollow, seen := "", "", 0
			if c.Kind == "Create" {
				objectSource, objectFollow, seen = source.Actor, source.FollowID, 1
			}
			if _, e = t.ExecContext(ctx, "INSERT INTO objects(id,author,source_actor,source_follow,state,updated,version,create_seen,object_type) VALUES(?,?,?,?,'public',?,?,?,?)", c.Object, c.Author, objectSource, objectFollow, now(), versionValue, seen, c.ObjectType); e != nil {
				return e
			}
		} else if c.Kind == "Create" {
			if version > versionValue {
				_, e = t.ExecContext(ctx, "UPDATE activity_sources SET state='stale' WHERE id=?", c.ID)
				return e
			}
			if createSeen == 1 {
				return nil
			}
			if _, e = t.ExecContext(ctx, "UPDATE objects SET create_seen=1,source_actor=?,source_follow=?,version=max(version,?),updated=? WHERE id=?", source.Actor, source.FollowID, versionValue, now(), c.Object); e != nil {
				return e
			}
		}
		if c.Kind == "Create" {
			if _, e = t.ExecContext(ctx, "UPDATE objects SET create_version=? WHERE id=?", versionValue, c.Object); e != nil {
				return e
			}
		} else if c.Kind == "Announce" {
			if _, e = t.ExecContext(ctx, "UPDATE objects SET version=max(version,?) WHERE id=?", versionValue, c.Object); e != nil {
				return e
			}
		}
		if e = verifyObjectMetadata(ctx, t, c); e != nil {
			return e
		}
		return s.forwardTx(ctx, t, c, source, false)
	})
}

// An opted-out or departed source may retract only established owner history.
// Direct author transport or a previously recorded verified forwarder is needed;
// merely sharing a host with historical objects never grants deletion rights.
func historicalControl(ctx context.Context, t *sql.Tx, c IncomingActivity, source Member) error {
	var n int
	if c.Kind == "Delete" && c.Object == c.Actor {
		if err := t.QueryRowContext(ctx, `SELECT count(*) FROM actor_deletions WHERE actor=?`, c.Actor).Scan(&n); err != nil {
			return err
		}
		if n == 1 {
			return nil
		}
		if err := t.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM activity_sources a WHERE (a.actor=? OR a.author=?) AND a.kind IN ('Create','Announce','Update') AND EXISTS(SELECT 1 FROM activity_recipients r WHERE r.activity_id=a.id) AND (?=? OR (a.source_actor=? AND ?<>'')))`, c.Actor, c.Actor, federation.Host(c.Actor), source.Host, source.Actor, c.Signature).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrForbidden
		}
		return nil
	} else if c.Kind == "Undo" {
		if err := t.QueryRowContext(ctx, `SELECT count(*) FROM activity_sources a WHERE a.id=? AND a.kind='Announce' AND a.actor=? AND EXISTS(SELECT 1 FROM activity_recipients r WHERE r.activity_id=a.id) AND (?=? OR (a.source_actor=? AND ?<>''))`, c.Target, c.Actor, federation.Host(c.Actor), source.Host, source.Actor, c.Signature).Scan(&n); err != nil {
			return err
		}
	} else {
		if err := t.QueryRowContext(ctx, `SELECT count(*) FROM objects o WHERE o.id=? AND o.author=? AND EXISTS(SELECT 1 FROM lifecycle_recipients r WHERE r.object_ref=o.id) AND (?=? OR EXISTS(SELECT 1 FROM activity_sources a WHERE a.object_ref=o.id AND a.source_actor=? AND ?<>''))`, c.Object, c.Actor, federation.Host(c.Actor), source.Host, source.Actor, c.Signature).Scan(&n); err != nil {
			return err
		}
	}
	if n != 1 {
		return ErrForbidden
	}
	return nil
}

// CleanupOriginals erases shared raw bytes only after terminal success/cancellation
// or expiry. Dead deliveries retain bytes for an explicit retry until expiry.
func (s *Store) CleanupOriginals(ctx context.Context, at time.Time) error {
	_, err := s.CleanupOriginalsBatch(ctx, at)
	return err
}

// CleanupOriginalsBatch reports whether a full bounded batch was consumed.
// It does not count or scan the whole backlog between cleanup transactions.
func (s *Store) CleanupOriginalsBatch(ctx context.Context, at time.Time) (bool, error) {
	ctx = observeOutboxContext(ctx)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var more bool
	err := s.tx(ctx, func(t *sql.Tx) error {
		var err error
		more, err = cleanupOriginalsBatchTx(ctx, t, at.Unix())
		return err
	})
	return more, err
}
func cleanupOriginalsTx(ctx context.Context, t *sql.Tx, at int64) error {
	_, err := cleanupOriginalsBatchTx(ctx, t, at)
	return err
}

func cleanupOriginalsBatchTx(ctx context.Context, t *sql.Tx, at int64) (bool, error) {
	r, e := t.ExecContext(ctx, expiredDeliveryCleanupSQL, at, at, at)
	if e != nil {
		return false, e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return false, e
	}
	// Terminal success is cleaned locally. Maintenance only scans the indexed
	// expired range, avoiding an unbounded search through live original bodies.
	r, e = t.ExecContext(ctx, expiredBodyCleanupSQL, at)
	if e != nil {
		return false, e
	}
	bodies, e := r.RowsAffected()
	return n == 1000 || bodies == 1000, e
}

const expiredBodyCleanupSQL = "UPDATE messages SET body=x'' WHERE id IN (SELECT m.id FROM messages m INDEXED BY messages_original_expiry WHERE m.mode='original' AND length(m.body)>0 AND m.original_expires<=? ORDER BY m.original_expires,m.id LIMIT 1000)"

const expiredDeliveryCleanupSQL = "UPDATE deliveries SET state='cancelled',updated=?,last_error='original expired' WHERE id IN (SELECT d.id FROM original_cleanup_due q INDEXED BY original_cleanup_expiry CROSS JOIN messages m ON m.id=q.message_id CROSS JOIN deliveries d ON d.message_id=q.message_id WHERE q.expires<=? AND m.mode='original' AND m.original_expires<=? AND d.state IN ('pending','queued') ORDER BY q.expires,q.message_id LIMIT 1000)"

// Delivery completion and ingestion only clean their own message. Whole-ledger
// expiry work belongs to bounded maintenance, never to a delivery transaction.
func cleanupMessageOriginalTx(ctx context.Context, t *sql.Tx, id string, at int64) error {
	_, err := t.ExecContext(ctx, `UPDATE messages SET body=x'' WHERE id=? AND mode='original' AND length(body)>0 AND
	 (original_expires<=? OR (NOT EXISTS(SELECT 1 FROM actor_cancellations c WHERE c.completed=0 AND c.notification_message=messages.id)
	 AND NOT EXISTS(SELECT 1 FROM deliveries d WHERE d.message_id=messages.id AND d.state IN ('pending','queued','dead'))))`, id, at)
	return err
}

// AggregateLifecycle returns only predefined aggregate names and no identifiers.
func (s *Store) AggregateLifecycle(ctx context.Context) (map[string]int64, error) {
	counts := map[string]int64{}
	queries := map[string]string{
		"membership_cancellation_oldest_created": "SELECT coalesce(min(e.created),0) FROM membership_cancellations c JOIN membership_events e ON e.id=c.event_id WHERE c.completed=0",
		"membership_cancellation_failures_max":   "SELECT coalesce(max(failures),0) FROM membership_cancellations WHERE completed=0",
		"actor_cancellation_oldest_created":      "SELECT coalesce(min(created),0) FROM actor_cancellations WHERE completed=0",
		"actor_cancellation_failures_max":        "SELECT coalesce(max(failures),0) FROM actor_cancellations WHERE completed=0",
		"enqueue_window_held_normal":             "SELECT count(*) FROM enqueue_reservations WHERE state='held' AND control=0",
		"enqueue_window_held_control":            "SELECT count(*) FROM enqueue_reservations WHERE state='held' AND control=1",
		"enqueue_window_oldest":                  "SELECT coalesce(min(reserved),0) FROM enqueue_reservations WHERE state='held'",
		"enqueue_window_stale":                   "SELECT count(*) FROM enqueue_reservations WHERE state='held' AND reserved<unixepoch()-300",
		"enqueue_observed_retry":                 "SELECT count(*) FROM enqueue_reservations r JOIN deliveries d ON d.id=r.delivery_id AND d.generation=r.generation WHERE r.wait_kind='retry' AND d.state IN ('pending','queued')",
		"enqueue_observed_delay":                 "SELECT count(*) FROM enqueue_reservations r JOIN deliveries d ON d.id=r.delivery_id AND d.generation=r.generation WHERE r.wait_kind='delay' AND d.state IN ('pending','queued')",
		"deferred_undo_pending":                  "SELECT count(*) FROM deferred_undos",
		"membership_cancellation_pending":        "SELECT count(*) FROM membership_cancellations WHERE completed=0",
		"membership_cancellation_completed":      "SELECT count(*) FROM membership_cancellations WHERE completed<>0",
		"cleanup_due_messages":                   "SELECT count(*) FROM original_cleanup_due WHERE expires<=unixepoch()",
		"cleanup_due_bodies":                     "SELECT count(*) FROM messages WHERE mode='original' AND length(body)>0 AND original_expires<=unixepoch()",
		"cleanup_oldest_delivery_expiry":         "SELECT coalesce(min(expires),0) FROM original_cleanup_due WHERE expires<=unixepoch()",
		"cleanup_oldest_body_expiry":             "SELECT coalesce(min(original_expires),0) FROM messages WHERE mode='original' AND length(body)>0 AND original_expires<=unixepoch()",
		"actor_cancellation_deliveries":          "SELECT coalesce(sum(cancelled),0) FROM actor_cancellations WHERE notification_message=''",
		"actor_cancellation_pending":             "SELECT count(*) FROM actor_cancellations WHERE notification_message='' AND completed=0",
		"actor_cancellation_completed":           "SELECT count(*) FROM actor_cancellations WHERE notification_message='' AND completed<>0",
		"actor_notification_pending":             "SELECT count(*) FROM actor_cancellations WHERE notification_message<>'' AND completed=0",
		"actor_deleted_total":                    "SELECT count(*) FROM actor_deletions",
		"quarantined_objects":                    "SELECT count(*) FROM object_quarantine",
		"tentative_objects":                      "SELECT count(*) FROM tentative_objects",
		"verified_aliases":                       "SELECT count(*) FROM verified_aliases",
		"legacy_alias_claims":                    "SELECT count(*) FROM legacy_alias_claims",
		"enqueue_backoff":                        "SELECT count(*) FROM enqueue_retries r JOIN deliveries d ON d.id=r.delivery_id AND d.generation=r.generation WHERE d.state='pending' AND r.next_at>unixepoch()",
		"enqueue_unknown":                        "SELECT count(*) FROM enqueue_retries r JOIN deliveries d ON d.id=r.delivery_id AND d.generation=r.generation WHERE d.state='pending' AND r.error_class='unknown'",
		"queue_identity_mismatch":                "SELECT count(*) FROM deliveries WHERE last_error LIKE 'stored queue identity mismatch%'",
		"reference_version_barriers":             "SELECT count(*) FROM reference_versions",
		"inbox_gone_total":                       "SELECT count(*) FROM membership_events WHERE reason='inbox_gone'",
		"ordering_wait":                          orderingWaitSQL,
		"stale_suppressed":                       "SELECT count(*) FROM activity_sources WHERE state='stale'",
		"atom_uri_mismatch":                      "SELECT count(*) FROM activity_sources WHERE state='alias_mismatch'",
		"version_attempts":                       "SELECT count(*) FROM delivery_versions WHERE attempted>0",
		"version_http_success":                   "SELECT count(*) FROM delivery_versions WHERE http_success=1",
		"original_bodies_bytes":                  "SELECT coalesce(sum(length(body)),0) FROM messages WHERE mode='original'",
		"tombstones":                             "SELECT count(*) FROM lifecycle_tombstones",
		"mode_original":                          "SELECT count(*) FROM activity_sources WHERE mode='original'",
		"mode_reference":                         "SELECT count(*) FROM activity_sources WHERE mode='reference'",
		"announce_discovered_objects":            "SELECT count(*) FROM objects WHERE create_seen=0 AND state='public'",
		"pending_delete":                         "SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.kind='Delete' AND d.state IN ('pending','queued')",
		"pending_undo":                           "SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.kind='Undo' AND d.state IN ('pending','queued')",
		"expired_original_deliveries":            "SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE m.mode='original' AND d.last_error LIKE 'original expired%' AND d.state IN ('cancelled','dead')",
	}
	for k, q := range queries {
		var n int64
		if e := s.db.QueryRowContext(ctx, q).Scan(&n); e != nil {
			return nil, e
		}
		counts[k] = n
	}
	// Read all durable notification counters in one pass over the task ledger.
	var p ActorCancellationProgress
	var completed int64
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE completed<>0),coalesce(sum(expired_recipients),0),coalesce(sum(expanded_recipients),0),coalesce(sum(notification_pending),0),coalesce(sum(notification_queued),0),coalesce(sum(notification_sent),0),coalesce(sum(notification_dead),0),coalesce(sum(notification_cancelled),0) FROM actor_cancellations WHERE notification_message<>''`).Scan(&completed, &p.ExpiredRecipients, &p.ExpandedRecipients, &p.Pending, &p.Queued, &p.Sent, &p.Dead, &p.NotificationCancelled); err != nil {
		return nil, err
	}
	counts["actor_notification_completed"] = completed
	counts["actor_notification_expired_recipients"] = p.ExpiredRecipients
	counts["actor_notification_expanded_recipients"] = p.ExpandedRecipients
	counts["actor_notification_pending_deliveries"] = p.Pending
	counts["actor_notification_queued_deliveries"] = p.Queued
	counts["actor_notification_sent_deliveries"] = p.Sent
	counts["actor_notification_dead_deliveries"] = p.Dead
	counts["actor_notification_cancelled_deliveries"] = p.NotificationCancelled
	for _, file := range []struct{ name, path string }{{"database_bytes", s.path}, {"wal_bytes", s.path + "-wal"}} {
		info, err := os.Stat(file.path)
		if err != nil {
			if file.name == "wal_bytes" && os.IsNotExist(err) {
				counts[file.name] = 0
				continue
			}
			return nil, err
		}
		counts[file.name] = info.Size()
	}
	for _, kind := range []string{"Create", "Announce", "Update", "Delete", "Undo"} {
		// Fixed aggregate names are authenticated by the administration routes.
		var received int64
		if e := s.db.QueryRowContext(ctx, "SELECT count(*) FROM activity_sources WHERE kind=?", kind).Scan(&received); e != nil {
			return nil, e
		}
		counts["received_"+strings.ToLower(kind)] = received
		for _, state := range []string{"sent", "dead"} {
			var n int64
			if e := s.db.QueryRowContext(ctx, "SELECT coalesce(sum(value),0) FROM lifecycle_delivery_counts WHERE kind=? AND state=?", kind, state).Scan(&n); e != nil {
				return nil, e
			}
			counts[state+"_"+strings.ToLower(kind)] = n
		}
	}
	for _, mode := range []string{"original", "reference"} {
		for _, state := range []string{"sent", "dead"} {
			var n int64
			if e := s.db.QueryRowContext(ctx, "SELECT coalesce(sum(value),0) FROM lifecycle_delivery_counts WHERE mode=? AND state=?", mode, state).Scan(&n); e != nil {
				return nil, e
			}
			counts[mode+"_"+state] = n
		}
	}
	storage, err := s.StorageStatus()
	if err != nil {
		return nil, err
	}
	counts["disk_free_bytes"] = int64(min(storage.FreeBytes, uint64(1<<63-1)))
	counts["storage_warning"] = 0
	counts["storage_suppressed"] = 0
	if storage.Warning {
		counts["storage_warning"] = 1
	}
	if storage.Suppressed {
		counts["storage_suppressed"] = 1
	}
	return counts, nil
}

func lifecycleMembers(ctx context.Context, t *sql.Tx, object, host string, previous bool) ([]Member, error) {
	q := "SELECT " + memberColumns + " FROM members WHERE state='approved' AND host<>? ORDER BY actor"
	args := []any{host}
	if previous {
		q = "SELECT " + memberColumns + " FROM members WHERE state='approved' AND EXISTS(SELECT 1 FROM lifecycle_recipients r WHERE r.object_ref=? AND r.recipient=members.actor) ORDER BY actor"
		args = []any{object}
	}
	rows, e := t.QueryContext(ctx, q, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var ms []Member
	for rows.Next() {
		m, e := scanMember(rows)
		if e != nil {
			return nil, e
		}
		ms = append(ms, m)
	}
	return ms, rows.Err()
}
func (s *Store) forwardTx(ctx context.Context, t *sql.Tx, c IncomingActivity, source Member, previous bool) error {
	ms, e := lifecycleMembers(ctx, t, c.Object, c.Host, previous)
	if c.Kind == "Delete" && c.Object == c.Actor {
		ms, e = actorDeletionMembers(ctx, t, c.Actor)
	}
	if c.Kind == "Undo" {
		ms, e = activityMembers(ctx, t, c.Target)
	}
	if e != nil {
		return e
	}
	if c.Kind != "Delete" && c.Kind != "Undo" {
		if e = s.capacity(ctx, t, len(ms)); e != nil {
			return e
		}
	} else if c.Kind == "Delete" {
		s.noteControlCapacity(len(ms))
	}
	id, kind, body := c.ID, c.Kind, c.Body
	expiry := int64(0)
	if c.Mode == "reference" {
		id = s.base + "/activities/" + Hash("reference", c.ID)
		kind = "Announce"
		body, e = json.Marshal(map[string]any{"@context": "https://www.w3.org/ns/activitystreams", "id": id, "type": "Announce", "actor": s.base + "/actor", "object": c.Object, "to": []string{"https://www.w3.org/ns/activitystreams#Public"}, "cc": []string{s.base + "/followers"}})
		if e != nil {
			return e
		}
	} else {
		retention := c.Retention
		if retention <= 0 {
			retention = 24 * time.Hour
		}
		if retention > 7*24*time.Hour {
			retention = 7 * 24 * time.Hour
		}
		expires := time.Now().Add(retention)
		if !c.Expires.IsZero() && c.Expires.Before(expires) {
			expires = c.Expires
		}
		expiry = expires.Unix()
		if expiry <= now() {
			// A control proof that expired during this transaction must not
			// leave receipts/sources outside the permanent transfer barrier.
			if c.Kind == "Delete" || c.Kind == "Undo" {
				return ErrForbidden
			}
			_, e = t.ExecContext(ctx, "UPDATE activity_sources SET state='expired' WHERE id=?", c.ID)
			return e
		}
	}
	version := int64(0)
	if !c.Version.IsZero() {
		version = c.Version.UnixNano()
	}
	if _, e = t.ExecContext(ctx, "INSERT INTO messages(id,kind,body,source_actor,source_follow,object_ref,created,mode,source_activity,original_expires,activity_version,activity_author,question_revision) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)", id, kind, body, source.Actor, source.FollowID, c.Object, now(), c.Mode, c.ID, expiry, version, c.Author, c.QuestionRevision); e != nil {
		return e
	}
	for _, m := range ms {
		if c.Kind == "Update" && c.ObjectType == "Question" {
			skip, err := skipQuestionUpdate(ctx, t, c, m)
			if err != nil {
				return err
			}
			if skip {
				continue
			}
		}
		if c.Kind == "Update" && c.ObjectType != "Question" {
			var existing int
			if e = t.QueryRowContext(ctx, `SELECT count(*) FROM activity_sources a JOIN messages p ON p.source_activity=a.id WHERE a.object_ref=? AND a.actor=? AND a.kind='Update' AND a.version=? AND a.id<>? AND
 (EXISTS(SELECT 1 FROM deliveries d WHERE d.message_id=p.id AND d.recipient=? AND d.recipient_follow=? AND
 (d.state='sent' OR (d.state IN ('pending','queued') AND a.state IN ('active','superseded') AND `+updateOpportunitySourceSQL+` AND (p.mode<>'original' OR p.original_expires>unixepoch() AND length(p.body)>0)) OR
 (d.state='dead' AND a.state IN ('active','superseded') AND `+updateOpportunitySourceSQL+` AND (?='' OR NOT EXISTS(SELECT 1 FROM activity_fingerprints f WHERE f.activity_id=a.id AND f.digest=?))))) OR
 EXISTS(SELECT 1 FROM delivery_versions v WHERE v.object_ref=a.object_ref AND v.author=a.author AND v.version=a.version AND v.recipient=? AND v.recipient_follow=?))`, c.Object, c.Actor, version, c.ID, m.Actor, m.FollowID, c.Fingerprint, c.Fingerprint, m.Actor, m.FollowID).Scan(&existing); e != nil {
				return e
			}
			if existing > 0 {
				continue
			}
			var opportunities int
			if e = t.QueryRowContext(ctx, `SELECT count(*) FROM deliveries d JOIN messages p ON p.id=d.message_id JOIN activity_sources a ON a.id=p.source_activity WHERE a.object_ref=? AND a.author=? AND a.kind='Update' AND a.version=? AND d.recipient=? AND d.recipient_follow=? AND (d.state='sent' OR `+updateOpportunitySourceSQL+` OR EXISTS(SELECT 1 FROM delivery_versions v WHERE v.delivery_id=d.id AND v.generation=d.generation))`, c.Object, c.Author, version, m.Actor, m.FollowID).Scan(&opportunities); e != nil {
				return e
			}
			if opportunities >= 3 {
				continue
			}
		}
		if e = insertDelivery(ctx, t, id, m); e != nil {
			return e
		}
		if _, e = t.ExecContext(ctx, "INSERT OR IGNORE INTO lifecycle_recipients VALUES(?,?,?)", c.Object, m.Actor, m.FollowID); e != nil {
			return e
		}
		if _, e = t.ExecContext(ctx, "INSERT OR IGNORE INTO activity_recipients VALUES(?,?)", c.ID, m.Actor); e != nil {
			return e
		}
	}
	return cleanupMessageOriginalTx(ctx, t, id, now())
}

func (s *Store) undoActivityTx(ctx context.Context, t *sql.Tx, c IncomingActivity, source Member) error {
	var actor, object string
	e := t.QueryRowContext(ctx, "SELECT actor,object_ref FROM activity_sources WHERE id=? AND kind='Announce'", c.Target).Scan(&actor, &object)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	if e == nil && actor != c.Actor {
		return ErrForbidden
	}
	if _, e = t.ExecContext(ctx, "INSERT OR IGNORE INTO lifecycle_tombstones VALUES(?,?,'Undo',?)", c.Target, c.Actor, now()); e != nil {
		return e
	}
	if actor == "" {
		return nil
	}
	if _, e = t.ExecContext(ctx, "UPDATE activity_sources SET state='cancelled' WHERE id=? AND actor=?", c.Target, c.Actor); e != nil {
		return e
	}
	if e = s.cancelSourceTx(ctx, t, c.Target); e != nil {
		return e
	}
	if c.Mode == "original" && c.Public {
		c.Object = object
		return s.forwardUndoTx(ctx, t, c, source)
	}
	return nil
}

// cancelSourceTx preserves the original object and unrelated users' boosts.
func (s *Store) cancelSourceTx(ctx context.Context, t *sql.Tx, target string) error {
	if _, e := t.ExecContext(ctx, "UPDATE deliveries SET state='cancelled',updated=?,last_error='activity withdrawn' WHERE state IN ('pending','queued') AND message_id IN (SELECT id FROM messages WHERE source_activity=?)", now(), target); e != nil {
		return e
	}
	if e := s.referenceUndosTx(ctx, t, "source_activity=?", target); e != nil {
		return e
	}
	_, e := t.ExecContext(ctx, "UPDATE messages SET body=x'' WHERE mode='original' AND source_activity=?", target)
	return e
}

func (s *Store) referenceUndosTx(ctx context.Context, t *sql.Tx, condition string, values ...any) error {
	rows, e := t.QueryContext(ctx, "SELECT id,body,object_ref FROM messages WHERE mode='reference' AND kind='Announce' AND "+condition, values...)
	if e != nil {
		return e
	}
	type msg struct {
		id     string
		body   []byte
		object string
	}
	var xs []msg
	for rows.Next() {
		var x msg
		if e = rows.Scan(&x.id, &x.body, &x.object); e != nil {
			rows.Close()
			return e
		}
		xs = append(xs, x)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, x := range xs {
		ms, e := messageMembers(ctx, t, x.id)
		if e != nil {
			return e
		}
		id := s.base + "/activities/" + Hash("undo", x.id)
		body, e := json.Marshal(map[string]any{"@context": "https://www.w3.org/ns/activitystreams", "id": id, "type": "Undo", "actor": s.base + "/actor", "object": json.RawMessage(x.body), "to": []string{"https://www.w3.org/ns/activitystreams#Public"}})
		if e != nil {
			return e
		}
		if _, e = t.ExecContext(ctx, "INSERT OR IGNORE INTO messages(id,kind,body,object_ref,created) VALUES(?,'Undo',?,?,?)", id, body, x.object, now()); e != nil {
			return e
		}
		for _, m := range ms {
			if _, e = t.ExecContext(ctx, "INSERT OR IGNORE INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) VALUES(?,?,?,?,?,?,?)", Hash(id, m.Actor, m.FollowID), id, m.Actor, m.FollowID, m.Inbox, now(), now()); e != nil {
				return e
			}
		}
	}
	return nil
}
func messageMembers(ctx context.Context, t *sql.Tx, id string) ([]Member, error) {
	rows, e := t.QueryContext(ctx, "SELECT "+"m.actor,m.host,m.inbox,m.follow_id,m.target,m.state"+" FROM members m WHERE state='approved' AND EXISTS(SELECT 1 FROM deliveries d WHERE d.message_id=? AND d.recipient=m.actor)", id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var ms []Member
	for rows.Next() {
		m, e := scanMember(rows)
		if e != nil {
			return nil, e
		}
		ms = append(ms, m)
	}
	return ms, rows.Err()
}
func (s *Store) forwardUndoTx(ctx context.Context, t *sql.Tx, c IncomingActivity, source Member) error {
	return s.forwardTx(ctx, t, c, source, true)
}

func activityMembers(ctx context.Context, t *sql.Tx, id string) ([]Member, error) {
	rows, e := t.QueryContext(ctx, "SELECT "+memberColumns+" FROM members WHERE state='approved' AND EXISTS(SELECT 1 FROM activity_recipients r WHERE r.activity_id=? AND r.recipient=members.actor) ORDER BY actor", id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var ms []Member
	for rows.Next() {
		m, e := scanMember(rows)
		if e != nil {
			return nil, e
		}
		ms = append(ms, m)
	}
	return ms, rows.Err()
}
