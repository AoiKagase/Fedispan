// Package store owns the SQLite transactional outbox. Redis is a dispatch
// mechanism; this database is authoritative for admission and delivery state.
package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/jobqueue"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrConflict  = errors.New("membership conflict")
	ErrForbidden = errors.New("not approved")
	ErrCapacity  = errors.New("outbox capacity reached")
)

type RetryRefusal string

func (e RetryRefusal) Error() string { return string(e) }
func (e RetryRefusal) Unwrap() error { return ErrConflict }

const MaxOutstanding = 100000
const SchemaVersion = 21
const schema = `
CREATE TABLE IF NOT EXISTS metadata(key TEXT PRIMARY KEY,value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS members(actor TEXT PRIMARY KEY, host TEXT NOT NULL UNIQUE, inbox TEXT NOT NULL, follow_id TEXT NOT NULL, target TEXT NOT NULL, state TEXT NOT NULL CHECK(state IN ('pending','approved','suspended','left')));
CREATE TABLE IF NOT EXISTS receipts(id TEXT PRIMARY KEY, actor TEXT NOT NULL, kind TEXT NOT NULL, created INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS messages(id TEXT PRIMARY KEY, kind TEXT NOT NULL, body BLOB NOT NULL, source_actor TEXT NOT NULL DEFAULT '', source_follow TEXT NOT NULL DEFAULT '', object_id TEXT UNIQUE, created INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS deliveries(id TEXT PRIMARY KEY, message_id TEXT NOT NULL REFERENCES messages(id), recipient TEXT NOT NULL REFERENCES members(actor), recipient_follow TEXT NOT NULL, inbox TEXT NOT NULL, generation INTEGER NOT NULL DEFAULT 0, state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','queued','sent','dead','cancelled')), created INTEGER NOT NULL, updated INTEGER NOT NULL, last_error TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS deliveries_state_updated ON deliveries(state,updated,id);
`

type Store struct {
	txOnce                sync.Once
	txGate                chan struct{}
	capacitySampled       bool // accessed only while the transaction gate is held
	enqueueMu             sync.Mutex
	enqueueAfter          string
	enqueueControlChecked time.Time
	enqueueControlAfter   string
	attemptMu             sync.Mutex
	activeAttempts        map[jobqueue.Job]int
	capacityMu            sync.Mutex
	ordinaryCapacity      int
	capacityActual        int
	capacityChecked       time.Time
	capacityRecounted     time.Time
	windows               atomic.Bool
	outboxWake            chan struct{}
	batchSequence         atomic.Uint64
	storageLimits         StorageLimits
	diskFree              func(string) (uint64, error)
	db                    *sql.DB
	base                  string
	path                  string
}
type Member struct{ Actor, Host, Inbox, FollowID, Target, State string }
type Delivery struct {
	Job                                                                                  jobqueue.Job
	State, Inbox, Recipient, RecipientFollow, SourceActor, SourceFollow, Kind, ObjectRef string
	Body                                                                                 []byte
	Created                                                                              int64
	Mode                                                                                 string
	OriginalExpires                                                                      int64
}

func Hash(s ...string) string {
	h := sha256.New()
	for _, v := range s {
		fmt.Fprintf(h, "%d:%s", len(v), v)
	}
	return hex.EncodeToString(h.Sum(nil))
}
func now() int64 { return time.Now().Unix() }
func Open(ctx context.Context, path, base string) (*Store, error) {
	// Driver DSN pragmas run for every connection, including replacement
	// connections after an error. Never rely on the first pooled connection.
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	uriPath := filepath.ToSlash(absolute)
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	u := &url.URL{Scheme: "file", Path: uriPath}
	q := u.Query()
	for _, pragma := range []string{"foreign_keys(1)", "synchronous(FULL)", "busy_timeout(5000)", "secure_delete(1)", "wal_autocheckpoint(1000)"} {
		q.Add("_pragma", pragma)
	}
	u.RawQuery = q.Encode()
	db, e := sql.Open("sqlite", u.String())
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	var version int
	if e = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); e != nil {
		db.Close()
		return nil, e
	}
	if version > SchemaVersion {
		db.Close()
		return nil, fmt.Errorf("unsupported database schema version")
	}
	var initialized int
	if e = db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name='metadata'").Scan(&initialized); e != nil {
		db.Close()
		return nil, e
	}
	if initialized != 0 {
		var saved string
		if e = db.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='base_url'").Scan(&saved); e != nil {
			db.Close()
			return nil, fmt.Errorf("database identity metadata unavailable")
		}
		if saved != base {
			db.Close()
			return nil, fmt.Errorf("base_url differs from initialized identity")
		}
	}
	for _, q := range []string{"PRAGMA journal_mode=WAL"} {
		if _, e = db.ExecContext(ctx, q); e != nil {
			db.Close()
			return nil, e
		}
	}
	if version == 0 {
		t, err := db.BeginTx(ctx, nil)
		if err != nil {
			db.Close()
			return nil, err
		}
		if _, err = t.ExecContext(ctx, schema); err == nil {
			_, err = t.ExecContext(ctx, "INSERT INTO metadata(key,value) VALUES('base_url',?) ON CONFLICT(key) DO NOTHING", base)
		}
		if err == nil {
			_, err = t.ExecContext(ctx, "PRAGMA user_version=1")
		}
		if err == nil {
			err = t.Commit()
		} else {
			_ = t.Rollback()
		}
		if err != nil {
			db.Close()
			return nil, err
		}
		version = 1
	}
	if version == 1 {
		t, err := db.BeginTx(ctx, nil)
		if err != nil {
			db.Close()
			return nil, err
		}
		_, err = t.ExecContext(ctx, `ALTER TABLE messages ADD COLUMN object_ref TEXT NOT NULL DEFAULT '';
UPDATE messages SET object_ref=object_id WHERE object_id IS NOT NULL;
CREATE INDEX messages_object_ref ON messages(object_ref);
CREATE TABLE objects(id TEXT PRIMARY KEY, author TEXT NOT NULL, source_actor TEXT NOT NULL, source_follow TEXT NOT NULL, state TEXT NOT NULL CHECK(state IN ('public','withdrawn')), updated INTEGER NOT NULL);
INSERT INTO objects SELECT object_id,'',source_actor,source_follow,'public',created FROM messages WHERE object_id IS NOT NULL;
PRAGMA user_version=2;`)
		if err == nil {
			err = t.Commit()
		} else {
			_ = t.Rollback()
		}
		if err != nil {
			db.Close()
			return nil, err
		}
		version = 2
	}
	if version == 2 {
		t, err := db.BeginTx(ctx, nil)
		if err != nil {
			db.Close()
			return nil, err
		}
		_, err = t.ExecContext(ctx, `CREATE TABLE public_listing(actor TEXT PRIMARY KEY REFERENCES members(actor),follow_id TEXT NOT NULL,consented INTEGER NOT NULL DEFAULT 0 CHECK(consented IN (0,1))); PRAGMA user_version=3;`)
		if err == nil {
			err = t.Commit()
		} else {
			_ = t.Rollback()
		}
		if err != nil {
			db.Close()
			return nil, err
		}
		version = 3
	}
	if version == 3 {
		t, err := db.BeginTx(ctx, nil)
		if err != nil {
			db.Close()
			return nil, err
		}
		_, err = t.ExecContext(ctx, `CREATE TABLE optouts(actor TEXT PRIMARY KEY,activity_id TEXT NOT NULL); PRAGMA user_version=4;`)
		if err == nil {
			err = t.Commit()
		} else {
			_ = t.Rollback()
		}
		if err != nil {
			db.Close()
			return nil, err
		}
		version = 4
	}
	if version == 4 {
		t, err := db.BeginTx(ctx, nil)
		if err != nil {
			db.Close()
			return nil, err
		}
		_, err = t.ExecContext(ctx, `CREATE TABLE delivery_events(delivery_id TEXT NOT NULL,generation INTEGER NOT NULL,state TEXT NOT NULL CHECK(state IN ('sent','dead')),source_actor TEXT NOT NULL,source_follow TEXT NOT NULL,kind TEXT NOT NULL,finished INTEGER NOT NULL,seconds INTEGER NOT NULL,PRIMARY KEY(delivery_id,generation));
CREATE INDEX delivery_events_finished ON delivery_events(finished);
CREATE INDEX deliveries_message ON deliveries(message_id);
INSERT INTO delivery_events SELECT d.id,d.generation,d.state,m.source_actor,m.source_follow,m.kind,d.updated,max(d.updated-d.created,0) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE d.state IN ('sent','dead');
CREATE TRIGGER delivery_terminal_event AFTER UPDATE OF state ON deliveries WHEN NEW.state IN ('sent','dead') AND OLD.state IN ('pending','queued') BEGIN
INSERT INTO delivery_events SELECT NEW.id,NEW.generation,NEW.state,m.source_actor,m.source_follow,m.kind,NEW.updated,max(NEW.updated-NEW.created,0) FROM messages m WHERE m.id=NEW.message_id ON CONFLICT(delivery_id,generation) DO NOTHING;
END;
CREATE TABLE icons(hash TEXT PRIMARY KEY,body BLOB NOT NULL);
CREATE TABLE server_metadata(actor TEXT PRIMARY KEY REFERENCES members(actor),follow_id TEXT NOT NULL,name TEXT NOT NULL,software TEXT NOT NULL,version TEXT NOT NULL,registration TEXT NOT NULL,icon_hash TEXT NOT NULL DEFAULT '',updated INTEGER NOT NULL);
PRAGMA user_version=5;`)
		if err == nil {
			err = t.Commit()
		} else {
			_ = t.Rollback()
		}
		if err != nil {
			db.Close()
			return nil, err
		}
		version = 5
	}
	if version == 5 {
		t, err := db.BeginTx(ctx, nil)
		if err != nil {
			db.Close()
			return nil, err
		}
		_, err = t.ExecContext(ctx, `CREATE TABLE queue_samples(observed INTEGER PRIMARY KEY,pending INTEGER NOT NULL,queued INTEGER NOT NULL); PRAGMA user_version=6;`)
		if err == nil {
			err = t.Commit()
		} else {
			_ = t.Rollback()
		}
		if err != nil {
			db.Close()
			return nil, err
		}
		version = 6
	}
	if version == 6 {
		t, err := db.BeginTx(ctx, nil)
		if err != nil {
			db.Close()
			return nil, err
		}
		_, err = t.ExecContext(ctx, `ALTER TABLE delivery_events ADD COLUMN recipient TEXT NOT NULL DEFAULT '';
ALTER TABLE delivery_events ADD COLUMN recipient_follow TEXT NOT NULL DEFAULT '';
UPDATE delivery_events SET recipient=coalesce((SELECT recipient FROM deliveries d WHERE d.id=delivery_events.delivery_id),''),recipient_follow=coalesce((SELECT recipient_follow FROM deliveries d WHERE d.id=delivery_events.delivery_id),'');
CREATE INDEX delivery_events_recipient_finished ON delivery_events(recipient,finished);
CREATE INDEX IF NOT EXISTS receipts_created ON receipts(created);
DROP TRIGGER delivery_terminal_event;
CREATE TRIGGER delivery_terminal_event AFTER UPDATE OF state ON deliveries WHEN NEW.state IN ('sent','dead') AND OLD.state IN ('pending','queued') BEGIN
INSERT INTO delivery_events(delivery_id,generation,state,source_actor,source_follow,kind,finished,seconds,recipient,recipient_follow) SELECT NEW.id,NEW.generation,NEW.state,m.source_actor,m.source_follow,m.kind,NEW.updated,max(NEW.updated-NEW.created,0),NEW.recipient,NEW.recipient_follow FROM messages m WHERE m.id=NEW.message_id ON CONFLICT(delivery_id,generation) DO NOTHING;
END;
PRAGMA user_version=7;`)
		if err == nil {
			err = t.Commit()
		} else {
			_ = t.Rollback()
		}
		if err != nil {
			db.Close()
			return nil, err
		}
	}
	if version <= 7 {
		if e = migrateLifecycle(ctx, db); e != nil {
			db.Close()
			return nil, e
		}
	}
	if version <= 8 {
		if e = migrateLifecycleOwnership(ctx, db); e != nil {
			db.Close()
			return nil, e
		}
	}
	if version <= 9 {
		if e = migrateDeliveryVersions(ctx, db); e != nil {
			db.Close()
			return nil, e
		}
	}
	if version <= 10 {
		if e = migrateMembershipEvents(ctx, db); e != nil {
			db.Close()
			return nil, e
		}
	}
	if version <= 11 {
		if e = migrateReview4(ctx, db); e != nil {
			db.Close()
			return nil, e
		}
	}
	if version <= 12 {
		if e = migrateReview5(ctx, db); e != nil {
			db.Close()
			return nil, e
		}
	}
	if version <= 13 {
		if e = migrateQuestions(ctx, db); e != nil {
			db.Close()
			return nil, e
		}
	}
	if version <= 14 {
		if e = migrateActorCancellations(ctx, db); e != nil {
			db.Close()
			return nil, e
		}
	}
	if version <= 15 {
		if e = migrateActorNotificationCounts(ctx, db); e != nil {
			db.Close()
			return nil, e
		}
	}
	if version <= 16 {
		if e = migrateActorNotificationResults(ctx, db); e != nil {
			db.Close()
			return nil, e
		}
	}
	if version <= 17 {
		if e = migrateMembershipStaging(ctx, db); e != nil {
			db.Close()
			return nil, e
		}
	}
	if version <= 18 {
		if e = migrateReview9(ctx, db); e != nil {
			db.Close()
			return nil, e
		}
	}
	if version <= 19 {
		if e = migrateReview9Fix(ctx, db); e != nil {
			db.Close()
			return nil, e
		}
	}
	if version <= 20 {
		if e = migrateInvitationExclusion(ctx, db); e != nil {
			db.Close()
			return nil, e
		}
	}
	if _, e = db.ExecContext(ctx, "INSERT INTO metadata VALUES('base_url',?) ON CONFLICT(key) DO NOTHING", base); e != nil {
		db.Close()
		return nil, e
	}
	var saved string
	if e = db.QueryRowContext(ctx, "SELECT value FROM metadata WHERE key='base_url'").Scan(&saved); e != nil {
		db.Close()
		return nil, e
	}
	if saved != base {
		db.Close()
		return nil, fmt.Errorf("base_url differs from initialized identity")
	}
	s := &Store{db: db, base: base, path: absolute, storageLimits: defaultStorageLimits(), diskFree: diskFreeBytes, outboxWake: make(chan struct{}, 1)}
	if e = s.RecountCapacity(ctx); e != nil {
		db.Close()
		return nil, e
	}
	return s, nil
}
func (s *Store) Close() error { return s.db.Close() }
func (s *Store) tx(ctx context.Context, f func(*sql.Tx) error) error {
	// Keep cache publication/rollback serialized even when Commit or context
	// cancellation releases SQLite's only connection before returning to us.
	s.txOnce.Do(func() { s.txGate = make(chan struct{}, 1) })
	select {
	case s.txGate <- struct{}{}:
		defer func() { <-s.txGate }()
	case <-ctx.Done():
		return ctx.Err()
	}
	s.capacitySampled = false
	s.capacityMu.Lock()
	priorEstimate, priorActual := s.ordinaryCapacity, s.capacityActual
	s.capacityMu.Unlock()
	t, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	committed := false
	defer func() {
		if !committed && s.capacitySampled {
			s.capacityMu.Lock()
			if s.ordinaryCapacity < priorEstimate || s.capacityActual < priorActual {
				// Never publish a count containing rolled-back cancellations.
				// Force the next admission to count again under its own Tx.
				s.ordinaryCapacity = max(MaxOutstanding, priorEstimate, s.ordinaryCapacity)
				s.capacityActual = s.ordinaryCapacity
				s.capacityChecked = time.Time{}
				s.capacityRecounted = time.Time{}
			}
			s.capacityMu.Unlock()
		}
		_ = t.Rollback()
	}()
	watch := s.windows.Load() && ctx.Value(quietOutboxKey{}) != true
	observe := watch && ctx.Value(observeOutboxKey{}) == true
	var before, after int64
	if observe {
		if e = t.QueryRowContext(ctx, "SELECT total_changes()").Scan(&before); e != nil {
			return e
		}
	}
	if e = f(t); e != nil {
		return e
	}
	if observe {
		if e = t.QueryRowContext(ctx, "SELECT total_changes()").Scan(&after); e != nil {
			return e
		}
	}
	e = t.Commit()
	committed = e == nil
	if committed && watch && (!observe || after > before) {
		s.wakeOutbox()
	}
	return e
}
func receipt(ctx context.Context, t *sql.Tx, id, actor, kind string) (bool, error) {
	r, e := t.ExecContext(ctx, "INSERT INTO receipts VALUES(?,?,?,?) ON CONFLICT(id) DO NOTHING", id, actor, kind, now())
	if e != nil {
		return false, e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return false, e
	}
	if n == 0 {
		var a, k string
		e = t.QueryRowContext(ctx, "SELECT actor,kind FROM receipts WHERE id=?", id).Scan(&a, &k)
		if e != nil {
			return false, e
		}
		if a != actor || k != kind {
			return false, ErrConflict
		}
	}
	return n == 1, nil
}
func capacity(ctx context.Context, t *sql.Tx, n int) error {
	count, e := countCapacity(ctx, t)
	if e != nil {
		return e
	}
	if count+n > MaxOutstanding {
		return ErrCapacity
	}
	return nil
}

func countCapacity(ctx context.Context, t *sql.Tx) (int, error) {
	var count int
	if e := t.QueryRowContext(ctx, "SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE d.state IN ('pending','queued') AND m.kind<>'Undo'").Scan(&count); e != nil {
		return 0, e
	}
	return count, nil
}
func scanMember(r interface{ Scan(...any) error }) (Member, error) {
	var m Member
	e := r.Scan(&m.Actor, &m.Host, &m.Inbox, &m.FollowID, &m.Target, &m.State)
	return m, e
}

const memberColumns = "actor,host,inbox,follow_id,target,state"

func (s *Store) Subscribe(ctx context.Context, m Member, auto bool) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		var deleted int
		if err := t.QueryRowContext(ctx, "SELECT count(*) FROM actor_deletions WHERE actor=?", m.Actor).Scan(&deleted); err != nil {
			return err
		}
		if deleted != 0 {
			return ErrForbidden
		}
		var blocked int
		if err := t.QueryRowContext(ctx, "SELECT count(*) FROM communication_blocks WHERE actor=? OR actor IN (SELECT actor FROM members WHERE host=?)", m.Actor, m.Host).Scan(&blocked); err != nil {
			return err
		}
		if blocked != 0 {
			return ErrForbidden
		}
		var opted int
		if err := t.QueryRowContext(ctx, "SELECT count(*) FROM optouts WHERE actor=?", m.Actor).Scan(&opted); err != nil {
			return err
		}
		if opted != 0 {
			return ErrForbidden
		}
		var savedActor, savedTarget string
		e := t.QueryRowContext(ctx, "SELECT actor,target FROM follow_history WHERE id=?", m.FollowID).Scan(&savedActor, &savedTarget)
		if e == nil {
			if savedActor != m.Actor || savedTarget != "" && savedTarget != m.Target {
				return ErrConflict
			}
			return nil
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if _, e = t.ExecContext(ctx, "INSERT INTO follow_history VALUES(?,?,?)", m.FollowID, m.Actor, m.Target); e != nil {
			return e
		}
		fresh, e := receipt(ctx, t, m.FollowID, m.Actor, "Follow")
		if e != nil || !fresh {
			return e
		}
		old, e := scanMember(t.QueryRowContext(ctx, "SELECT "+memberColumns+" FROM members WHERE host=?", m.Host))
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if e == nil && (old.Actor != m.Actor || old.State == "approved" || old.State == "pending") {
			return ErrConflict
		}
		if _, e = t.ExecContext(ctx, "INSERT INTO members VALUES(?,?,?,?,?,'pending') ON CONFLICT(actor) DO UPDATE SET inbox=excluded.inbox,follow_id=excluded.follow_id,target=excluded.target,state='pending'", m.Actor, m.Host, m.Inbox, m.FollowID, m.Target); e != nil {
			return e
		}
		var gone int
		if e = t.QueryRowContext(ctx, "SELECT count(*) FROM membership_events WHERE actor=? AND reason IN ('inbox_gone','allowed_hosts_removed')", m.Actor).Scan(&gone); e != nil {
			return e
		}
		if auto && gone == 0 {
			return s.approveTx(ctx, t, m.Actor)
		}
		return nil
	})
}
func (s *Store) approveTx(ctx context.Context, t *sql.Tx, actor string) error {
	m, e := scanMember(t.QueryRowContext(ctx, "SELECT "+memberColumns+" FROM members WHERE actor=?", actor))
	if e != nil {
		return e
	}
	if m.State == "approved" {
		return nil
	}
	if m.State != "pending" {
		return ErrConflict
	}
	if e = s.capacity(ctx, t, 1); e != nil {
		return e
	}
	id := s.base + "/activities/" + Hash("accept", m.FollowID)
	body, e := json.Marshal(map[string]any{"@context": "https://www.w3.org/ns/activitystreams", "id": id, "type": "Accept", "actor": s.base + "/actor", "to": []string{actor}, "object": map[string]any{"id": m.FollowID, "type": "Follow", "actor": actor, "object": m.Target}})
	if e != nil {
		return e
	}
	if _, e = t.ExecContext(ctx, "UPDATE members SET state='approved' WHERE actor=?", actor); e != nil {
		return e
	}
	if _, e = t.ExecContext(ctx, "INSERT INTO messages(id,kind,body,created) VALUES(?,'Accept',?,?)", id, body, now()); e != nil {
		return e
	}
	return insertDelivery(ctx, t, id, m)
}
func (s *Store) Approve(ctx context.Context, actor string) error {
	return s.tx(ctx, func(t *sql.Tx) error { return s.approveTx(ctx, t, actor) })
}
func (s *Store) Undo(ctx context.Context, id, actor, follow, target string) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		m, e := scanMember(t.QueryRowContext(ctx, "SELECT "+memberColumns+" FROM members WHERE actor=?", actor))
		if errors.Is(e, sql.ErrNoRows) {
			return ErrForbidden
		}
		if e != nil {
			return e
		}
		if m.FollowID != follow || m.Target != target {
			return ErrForbidden
		}
		fresh, e := receipt(ctx, t, id, actor, "Undo")
		if e != nil || !fresh {
			return e
		}
		return s.terminateTx(ctx, t, actor, "left", "remote_unfollow")
	})
}
func (s *Store) Suspend(ctx context.Context, actor string) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		if err := s.terminateTx(ctx, t, actor, "suspended", "admin_suspend"); err != nil {
			return err
		}
		_, err := t.ExecContext(ctx, "INSERT OR IGNORE INTO communication_blocks VALUES(?)", actor)
		return err
	})
}

// Unblock never changes participation, opt-outs, cancelled work or generations.
func (s *Store) Unblock(ctx context.Context, actor string) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		r, err := t.ExecContext(ctx, "DELETE FROM communication_blocks WHERE actor=?", actor)
		if err != nil {
			return err
		}
		n, err := r.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return ErrConflict
		}
		return nil
	})
}
func insertDelivery(ctx context.Context, t *sql.Tx, message string, m Member) error {
	_, e := t.ExecContext(ctx, "INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) VALUES(?,?,?,?,?,?,?)", Hash(message, m.Actor, m.FollowID), message, m.Actor, m.FollowID, m.Inbox, now(), now())
	return e
}
func (s *Store) ApprovedHost(ctx context.Context, host string) (bool, error) {
	var x int
	e := s.db.QueryRowContext(ctx, "SELECT count(*) FROM members WHERE host=? AND state='approved'", host).Scan(&x)
	return x > 0, e
}

// CommunicationAllowed applies explicit administrator blocks before any
// outgoing discovery/key/object requests, not just before delivery POSTs.
func (s *Store) CommunicationAllowed(ctx context.Context, host string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM communication_blocks b JOIN members m ON m.actor=b.actor WHERE m.host=?", host).Scan(&n)
	return n == 0, err
}
func (s *Store) Publish(ctx context.Context, activity, actor, host, object string) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		var blocked int
		if err := t.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM actor_deletions WHERE actor=?) + (SELECT count(*) FROM object_quarantine WHERE object_ref=?) + (SELECT count(*) FROM lifecycle_tombstones WHERE target=? AND actor=? AND kind='Delete')`, actor, object, object, actor).Scan(&blocked); err != nil {
			return err
		}
		if blocked != 0 {
			return ErrForbidden
		}
		var optedOut int
		if err := t.QueryRowContext(ctx, "SELECT count(*) FROM optouts WHERE actor=?", actor).Scan(&optedOut); err != nil {
			return err
		}
		if optedOut != 0 {
			return ErrForbidden
		}
		source, e := scanMember(t.QueryRowContext(ctx, "SELECT "+memberColumns+" FROM members WHERE host=? AND state='approved'", host))
		if errors.Is(e, sql.ErrNoRows) {
			return ErrForbidden
		}
		if e != nil {
			return e
		}
		fresh, e := receipt(ctx, t, activity, actor, "Create")
		if e != nil || !fresh {
			return e
		}
		var objectState, author string
		e = t.QueryRowContext(ctx, "SELECT state,author FROM objects WHERE id=?", object).Scan(&objectState, &author)
		if e == nil {
			if author != "" && author != actor {
				return ErrForbidden
			}
			return nil
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		// Never duplicate relay announcements for a previously accepted object ID.
		var old string
		e = t.QueryRowContext(ctx, "SELECT id FROM messages WHERE object_id=?", object).Scan(&old)
		if e == nil {
			return nil
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		rows, e := t.QueryContext(ctx, "SELECT "+memberColumns+" FROM members WHERE state='approved' AND host<>? ORDER BY actor", host)
		if e != nil {
			return e
		}
		var members []Member
		for rows.Next() {
			m, e := scanMember(rows)
			if e != nil {
				rows.Close()
				return e
			}
			members = append(members, m)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
		if e = s.capacity(ctx, t, len(members)); e != nil {
			return e
		}
		id := s.base + "/activities/" + Hash("announce", object)
		body, e := json.Marshal(map[string]any{"@context": "https://www.w3.org/ns/activitystreams", "id": id, "type": "Announce", "actor": s.base + "/actor", "object": object, "to": []string{"https://www.w3.org/ns/activitystreams#Public"}, "cc": []string{s.base + "/followers"}})
		if e != nil {
			return e
		}
		if _, e = t.ExecContext(ctx, "INSERT INTO objects(id,author,source_actor,source_follow,state,updated) VALUES(?,?,?,?,'public',?)", object, actor, source.Actor, source.FollowID, now()); e != nil {
			return e
		}
		if _, e = t.ExecContext(ctx, "INSERT INTO messages(id,kind,body,source_actor,source_follow,object_id,object_ref,created) VALUES(?,'Announce',?,?,?,?,?,?)", id, body, source.Actor, source.FollowID, object, object, now()); e != nil {
			return e
		}
		for _, m := range members {
			if e = insertDelivery(ctx, t, id, m); e != nil {
				return e
			}
		}
		return nil
	})
}
func (s *Store) Members(ctx context.Context) ([]Member, error) {
	rows, e := s.db.QueryContext(ctx, "SELECT "+memberColumns+" FROM members ORDER BY host")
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
func (s *Store) Batch(ctx context.Context, state string, before int64, limit int) ([]jobqueue.Job, error) {
	query := "SELECT id,generation FROM deliveries WHERE state=? AND updated<=? ORDER BY updated,id LIMIT ?"
	args := []any{state, before, limit}
	if state == "pending" {
		query = pendingBatchSQL
		quota := max(limit-max(1, limit/4), 0)
		if limit == 1 && s.batchSequence.Add(1)%4 != 0 {
			quota = 1
		}
		args = []any{before, before, limit, before, before, limit, quota, limit}
	}
	rows, e := s.db.QueryContext(ctx, query, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var jobs []jobqueue.Job
	for rows.Next() {
		var j jobqueue.Job
		if e = rows.Scan(&j.DeliveryID, &j.Generation); e != nil {
			return nil, e
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

// CAS prevents a fast worker from being overwritten by a late producer ack.
func (s *Store) Transition(ctx context.Context, j jobqueue.Job, from, to, reason string) error {
	if to == "sent" || to == "dead" || to == "cancelled" {
		ctx = context.WithValue(ctx, quietOutboxKey{}, false)
	}
	return s.tx(ctx, func(t *sql.Tx) error {
		return transitionTx(ctx, t, j, from, to, reason)
	})
}

func transitionTx(ctx context.Context, t *sql.Tx, j jobqueue.Job, from, to, reason string) error {
	barred, err := actorCancellationBarred(ctx, t, j)
	if err != nil {
		return err
	}
	if barred {
		to, reason = "cancelled", "actor deleted"
	}
	r, e := t.ExecContext(ctx, "UPDATE deliveries SET state=?,last_error=?,updated=? WHERE id=? AND generation=? AND state=?", to, reason, now(), j.DeliveryID, j.Generation, from)
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return e
	}
	if n > 0 && from == "pending" && to == "queued" {
		_, e = t.ExecContext(ctx, "DELETE FROM enqueue_retries WHERE delivery_id=? AND generation=?", j.DeliveryID, j.Generation)
	}
	return e
}
func (s *Store) Finish(ctx context.Context, j jobqueue.Job, state, reason string) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		barred, err := actorCancellationBarred(ctx, t, j)
		if err != nil {
			return err
		}
		if barred {
			state, reason = "cancelled", "actor deleted"
		}
		if state == "sent" {
			if err := recordVersion(ctx, t, j, true); err != nil {
				return err
			}
		}
		if _, e := t.ExecContext(ctx, "UPDATE deliveries SET state=?,last_error=?,updated=? WHERE id=? AND generation=? AND state IN ('pending','queued')", state, reason, now(), j.DeliveryID, j.Generation); e != nil {
			return e
		}
		var messageID string
		if err := t.QueryRowContext(ctx, "SELECT message_id FROM deliveries WHERE id=? AND generation=?", j.DeliveryID, j.Generation).Scan(&messageID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			return err
		}
		return cleanupMessageOriginalTx(ctx, t, messageID, now())
	})
}
func (s *Store) Retry(ctx context.Context, id string) error {
	return s.retry(ctx, id, -1)
}
func (s *Store) RetryGeneration(ctx context.Context, id string, generation int) error {
	if generation < 0 {
		return ErrConflict
	}
	return s.retry(ctx, id, generation)
}
func (s *Store) retry(ctx context.Context, id string, generation int) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		var kind, actor, author string
		if e := t.QueryRowContext(ctx, "SELECT m.kind,"+partyColumnsSQL+" FROM messages m JOIN deliveries d ON d.message_id=m.id LEFT JOIN activity_sources a ON a.id=m.source_activity LEFT JOIN objects o ON o.id=m.object_ref WHERE d.id=?", id).Scan(&kind, &actor, &author); e != nil {
			if errors.Is(e, sql.ErrNoRows) {
				return ErrConflict
			}
			return e
		}
		if allowed, err := partiesAllowed(ctx, t, actor, author); err != nil {
			return err
		} else if !allowed {
			return ErrConflict
		}
		if kind != "Delete" && kind != "Undo" {
			var stale int
			if err := t.QueryRowContext(ctx, `SELECT count(*) FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE d.id=? AND EXISTS(SELECT 1 FROM delivery_versions v WHERE v.object_ref=m.object_ref AND v.author=m.activity_author AND v.recipient=d.recipient AND v.version>m.activity_version)`, id).Scan(&stale); err != nil {
				return err
			}
			if stale > 0 {
				return RetryRefusal("newer version already attempted, accepted over HTTP, or has an unknown legacy outcome")
			}
			if e := s.capacity(ctx, t, 1); e != nil {
				return e
			}
		} else if kind == "Delete" {
			s.noteControlCapacity(1)
		}
		r, e := t.ExecContext(ctx, "UPDATE deliveries SET generation=generation+1,state='pending',created=?,updated=?,last_error='' WHERE id=? AND state='dead' AND (?<0 OR generation=?) AND EXISTS(SELECT 1 FROM messages m WHERE m.id=deliveries.message_id AND "+deliveryPolicySQL+")", now(), now(), id, generation, generation)
		if e != nil {
			return e
		}
		n, e := r.RowsAffected()
		if e == nil && n == 0 {
			return RetryRefusal("delivery is not dead at this generation, or lifecycle, membership, block, or expiry policy prevents retry")
		}
		return e
	})
}
func (s *Store) Delivery(ctx context.Context, j jobqueue.Job) (Delivery, error) {
	d := Delivery{Job: j}
	e := s.db.QueryRowContext(ctx, `SELECT d.state,d.inbox,d.recipient,d.recipient_follow,m.source_actor,m.source_follow,m.body,d.created,m.kind,m.object_ref,m.mode,m.original_expires FROM deliveries d JOIN messages m ON m.id=d.message_id WHERE d.id=? AND d.generation=?`, j.DeliveryID, j.Generation).Scan(&d.State, &d.Inbox, &d.Recipient, &d.RecipientFollow, &d.SourceActor, &d.SourceFollow, &d.Body, &d.Created, &d.Kind, &d.ObjectRef, &d.Mode, &d.OriginalExpires)
	return d, e
}
func (s *Store) Eligible(ctx context.Context, d Delivery) (bool, error) {
	var actor, author string
	err := s.db.QueryRowContext(ctx, `SELECT `+partyColumnsSQL+` FROM deliveries JOIN messages m ON m.id=deliveries.message_id LEFT JOIN activity_sources a ON a.id=m.source_activity LEFT JOIN objects o ON o.id=m.object_ref WHERE deliveries.id=? AND deliveries.generation=? AND deliveries.state IN ('pending','queued') AND `+deliveryPolicySQL, d.Job.DeliveryID, d.Job.Generation).Scan(&actor, &author)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return partiesAllowed(ctx, s.db, actor, author)
}

// Relay-generated withdrawal retracts our own reference, even if its author
// is now blocked. Destination/source transport blocks still apply separately.
const partyColumnsSQL = `CASE WHEN m.kind='Undo' AND m.source_activity='' AND m.source_actor='' THEN '' ELSE coalesce(a.actor,o.author,'') END,CASE WHEN m.kind='Undo' AND m.source_activity='' AND m.source_actor='' THEN '' ELSE coalesce(a.author,o.author,'') END`

func partiesAllowed(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, actor, author string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, "SELECT count(*) FROM communication_blocks b JOIN members m ON m.actor=b.actor WHERE m.host IN (?,?)", federation.Host(actor), federation.Host(author)).Scan(&n)
	return n == 0, err
}

// Shared by worker eligibility and manual retry, evaluated from durable rows.
// Owner-issued Delete/Undo survive participation changes, never a hard block.
const messagePolicySQL = `(m.mode<>'original' OR (m.original_expires>unixepoch() AND length(m.body)>0))
 AND (m.kind='Undo' AND m.source_activity='' AND m.source_actor='' OR NOT EXISTS(SELECT 1 FROM object_quarantine q WHERE q.object_ref=m.object_ref))
 AND (m.kind NOT IN ('Announce','Create','Update') OR NOT EXISTS(SELECT 1 FROM actor_deletions x WHERE x.actor=m.activity_author OR x.actor IN (SELECT a.actor FROM activity_sources a WHERE a.id=m.source_activity) OR x.actor IN (SELECT o.author FROM objects o WHERE o.id=m.object_ref)))
 AND NOT EXISTS(SELECT 1 FROM activity_sources a WHERE a.id=m.source_activity AND (a.state<>'active' OR (m.kind NOT IN ('Delete','Undo') AND EXISTS(SELECT 1 FROM optouts b WHERE b.actor IN (a.actor,a.author)))))
 AND (m.kind NOT IN ('Announce','Create','Update') OR EXISTS(SELECT 1 FROM objects o WHERE o.id=m.object_ref AND o.state='public' AND NOT EXISTS(SELECT 1 FROM optouts b WHERE b.actor=o.author)))
 AND (m.source_actor='' OR EXISTS(SELECT 1 FROM members s WHERE s.actor=m.source_actor AND (m.kind IN ('Delete','Undo') OR (s.follow_id=m.source_follow AND s.state='approved'))))
AND NOT EXISTS(SELECT 1 FROM communication_blocks b WHERE b.actor=m.source_actor)`

const deliveryPolicySQL = messagePolicySQL + `
AND NOT EXISTS(SELECT 1 FROM actor_deletions x WHERE x.actor=deliveries.recipient)
AND (m.kind IN ('Delete','Undo') OR (NOT EXISTS(SELECT 1 FROM delivery_versions v WHERE v.object_ref=m.object_ref AND v.author=m.activity_author AND v.recipient=deliveries.recipient AND v.version>m.activity_version)
AND NOT EXISTS(SELECT 1 FROM reference_versions v WHERE v.object_ref=m.object_ref AND v.author=m.activity_author AND v.recipient=deliveries.recipient AND v.version>m.activity_version)))
AND (m.kind IN ('Delete','Undo') OR NOT EXISTS(SELECT 1 FROM question_attempts q WHERE q.object_ref=m.object_ref AND q.author=m.activity_author AND q.recipient=deliveries.recipient AND q.revision>m.question_revision))
AND EXISTS(SELECT 1 FROM members r WHERE r.actor=deliveries.recipient AND r.follow_id=deliveries.recipient_follow AND r.inbox=deliveries.inbox AND r.state=CASE WHEN m.kind='Reject' THEN 'left' ELSE 'approved' END)
AND NOT EXISTS(SELECT 1 FROM communication_blocks b WHERE b.actor=deliveries.recipient)`

func (s *Store) Announcement(ctx context.Context, id string, allowed ...map[string]bool) ([]byte, error) {
	var b []byte
	var actor, author, source string
	err := s.db.QueryRowContext(ctx, "SELECT m.body,"+partyColumnsSQL+",m.source_actor FROM messages m LEFT JOIN objects o ON o.id=m.object_ref LEFT JOIN activity_sources a ON a.id=m.source_activity WHERE m.id=? AND m.kind='Announce' AND m.mode='reference' AND "+messagePolicySQL, id).Scan(&b, &actor, &author, &source)
	if err != nil {
		return nil, err
	}
	if len(allowed) > 0 {
		// Invitation is a policy on the participating source. A third-party
		// object author is not required to join the relay; its block/opt-out
		// policy is still checked independently below and in messagePolicySQL.
		if !allowed[0][federation.Host(source)] {
			return nil, sql.ErrNoRows
		}
	}
	if ok, err := partiesAllowed(ctx, s.db, actor, author); err != nil {
		return nil, err
	} else if !ok {
		return nil, sql.ErrNoRows
	}
	return b, nil
}
func (s *Store) Stats(ctx context.Context) (map[string]int, error) {
	rows, e := s.db.QueryContext(ctx, "SELECT state,count(*) FROM deliveries GROUP BY state")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	m := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if e = rows.Scan(&k, &n); e != nil {
			return nil, e
		}
		m[k] = n
	}
	return m, rows.Err()
}

// DeliverySummary deliberately omits message bodies and private key material.
type DeliverySummary struct {
	ID, Inbox, State, LastError string
	Generation                  int
	Updated                     int64
}

func (s *Store) Deliveries(ctx context.Context, state string, limit int) ([]DeliverySummary, error) {
	rows, e := s.db.QueryContext(ctx, "SELECT id,inbox,state,last_error,generation,updated FROM deliveries WHERE state=? ORDER BY updated DESC,id LIMIT ?", state, limit)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var result []DeliverySummary
	for rows.Next() {
		var d DeliverySummary
		if e = rows.Scan(&d.ID, &d.Inbox, &d.State, &d.LastError, &d.Generation, &d.Updated); e != nil {
			return nil, e
		}
		result = append(result, d)
	}
	return result, rows.Err()
}
