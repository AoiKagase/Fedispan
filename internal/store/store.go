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

type Store struct {
	manualApproval        bool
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
	LocalTarget                                                                          string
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
	if version != 0 && version != SchemaVersion {
		db.Close()
		return nil, fmt.Errorf("unsupported database schema version: initialize a new database in an empty directory")
	}
	if version == 0 {
		var n int
		if e = db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&n); e != nil || n != 0 {
			db.Close()
			return nil, fmt.Errorf("refusing to initialize a non-empty unversioned database")
		}
	} else if e = checkCurrentSchema(ctx, db, base); e != nil {
		db.Close()
		return nil, e
	}
	if _, e = db.ExecContext(ctx, "PRAGMA journal_mode=WAL"); e != nil {
		db.Close()
		return nil, e
	}
	if version == 0 {
		if e = initialize(ctx, db, base); e != nil {
			db.Close()
			return nil, e
		}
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
	return s.subscribe(ctx, m, auto, "one_way")
}
func (s *Store) subscribe(ctx context.Context, m Member, auto bool, mode string) error {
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
		if err := checkPeer(ctx, t, m, mode); err != nil {
			return err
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
		// A later Undo may address an earlier Announce. Keep the same local
		// signing identity across re-subscriptions.
		if e == nil && (old.Actor != m.Actor || old.State == "approved" || old.State == "pending" ||
			(old.Target == s.base+"/friendica/actor") != (m.Target == s.base+"/friendica/actor")) {
			return ErrConflict
		}
		if s.manualApproval {
			var pending, active int
			if e = t.QueryRowContext(ctx, "SELECT count(*) FILTER (WHERE state='pending'),count(*) FROM members WHERE state IN ('pending','approved')").Scan(&pending, &active); e != nil {
				return e
			}
			if pending >= 25 || active >= 100 {
				return ErrApplicationLimit
			}
			auto = false
		}
		if _, e = t.ExecContext(ctx, "INSERT INTO members(actor,host,inbox,follow_id,target,state,mode) VALUES(?,?,?,?,?,'pending',?) ON CONFLICT(actor) DO UPDATE SET mode=excluded.mode,inbox=excluded.inbox,follow_id=excluded.follow_id,target=excluded.target,accept_delivery_id='',state='pending'", m.Actor, m.Host, m.Inbox, m.FollowID, m.Target, mode); e != nil {
			return e
		}
		if mode != "one_way" {
			_, e = t.ExecContext(ctx, "INSERT INTO peer_contracts VALUES(?,?,?,?,?,?)", m.FollowID, m.Host, m.Actor, m.Inbox, mode, m.Target)
			return e
		}
		var gone int
		if e = t.QueryRowContext(ctx, "SELECT count(*) FROM membership_events WHERE actor=? AND reason IN ('inbox_gone','allowed_hosts_removed')", m.Actor).Scan(&gone); e != nil {
			return e
		}
		if auto && gone == 0 {
			return s.approveTx(ctx, t, m.Actor, 1)
		}
		return nil
	})
}
func (s *Store) approveTx(ctx context.Context, t *sql.Tx, actor string, slots int) error {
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
	if e = s.capacity(ctx, t, slots); e != nil {
		return e
	}
	id := s.base + "/activities/" + Hash("accept", m.FollowID)
	body, e := json.Marshal(map[string]any{"@context": "https://www.w3.org/ns/activitystreams", "id": id, "type": "Accept", "actor": s.base + "/actor", "to": []string{actor}, "object": map[string]any{"id": m.FollowID, "type": "Follow", "actor": actor, "object": m.Target}})
	if e != nil {
		return e
	}
	if _, e = t.ExecContext(ctx, "INSERT INTO messages(id,kind,body,created) VALUES(?,'Accept',?,?)", id, body, now()); e != nil {
		return e
	}
	if e = insertDelivery(ctx, t, id, m); e != nil {
		return e
	}
	_, e = t.ExecContext(ctx, "UPDATE members SET state='approved',accept_delivery_id=? WHERE actor=? AND follow_id=? AND state='pending'", Hash(id, m.Actor, m.FollowID), actor, m.FollowID)
	return e
}
func (s *Store) Approve(ctx context.Context, actor string) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		if err := legacyAction(ctx, t, actor); err != nil {
			return err
		}
		return s.approveTx(ctx, t, actor, 1)
	})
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
		source, e := scanMember(t.QueryRowContext(ctx, "SELECT "+memberColumns+" FROM members WHERE host=? AND state='approved' AND (mode<>'mutual_account' OR actor=?)", host, actor))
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
		rows, e := t.QueryContext(ctx, "SELECT "+memberColumns+" FROM members r WHERE "+readyRecipientSQL+" AND host<>? ORDER BY actor", host)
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
		args = []any{before, before, s.attemptIDs(), limit, before, before, limit, quota, limit}
	} else if state == "queued" {
		query = `SELECT d.id,d.generation FROM deliveries d JOIN messages m ON m.id=d.message_id
 WHERE d.state=? AND d.updated<=? AND ` + reverseCandidateSQL + ` ORDER BY d.updated,d.id LIMIT ?`
		args = []any{state, before, s.attemptIDs(), limit}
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
	return s.retry(ctx, id, -1, "", "")
}
func (s *Store) RetryGeneration(ctx context.Context, id string, generation int) error {
	if generation < 0 {
		return ErrConflict
	}
	return s.retry(ctx, id, generation, "", "")
}
func (s *Store) retry(ctx context.Context, id string, generation int, follow, reverse string) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		var f, rid string
		if err := t.QueryRowContext(ctx, "SELECT coalesce(c.follow_id,''),coalesce(x.id,'') FROM deliveries d LEFT JOIN peer_contracts c ON c.follow_id=d.recipient_follow LEFT JOIN reverse_follows x ON x.follow_id=c.follow_id WHERE d.id=?", id).Scan(&f, &rid); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrConflict
			}
			return err
		}
		if f != follow || rid != reverse {
			return ErrConflict
		}
		if f != "" {
			var expired bool
			if err := t.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM reverse_follows x JOIN messages m ON m.id=x.id WHERE x.follow_id=? AND x.phase IN ('waiting_accept','ready') AND m.created<=unixepoch()-604800)`, f).Scan(&expired); err != nil {
				return err
			}
			if expired {
				return ErrConflict
			}
		}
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
			// Only the current closing contract can pass deliveryPolicySQL below.
			if kind == "ReverseUndo" {
				if f == "" || rid == "" || generation < 0 {
					return ErrConflict
				}
			} else if e := s.capacity(ctx, t, 1); e != nil {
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
		if e == nil && kind == "ReverseUndo" {
			s.noteControlCapacity(1)
		}
		return e
	})
}
func (s *Store) Delivery(ctx context.Context, j jobqueue.Job) (Delivery, error) {
	d := Delivery{Job: j}
	e := s.db.QueryRowContext(ctx, `SELECT d.state,d.inbox,d.recipient,d.recipient_follow,m.source_actor,m.source_follow,m.body,d.created,m.kind,m.object_ref,m.mode,m.original_expires,coalesce(h.target,'')
 FROM deliveries d JOIN messages m ON m.id=d.message_id LEFT JOIN follow_history h ON h.id=d.recipient_follow AND h.actor=d.recipient
 WHERE d.id=? AND d.generation=?`, j.DeliveryID, j.Generation).Scan(&d.State, &d.Inbox, &d.Recipient, &d.RecipientFollow, &d.SourceActor, &d.SourceFollow, &d.Body, &d.Created, &d.Kind, &d.ObjectRef, &d.Mode, &d.OriginalExpires, &d.LocalTarget)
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
AND EXISTS(SELECT 1 FROM members r WHERE r.actor=deliveries.recipient AND r.follow_id=deliveries.recipient_follow AND r.inbox=deliveries.inbox AND r.state=CASE WHEN m.kind IN ('Reject','ReverseUndo') THEN 'left' ELSE 'approved' END
 AND (m.kind IN ('Reject','Delete','Undo') OR (m.kind='Accept' AND r.accept_delivery_id=deliveries.id AND (r.mode='one_way' OR m.created>unixepoch()-604800))
 OR (m.kind='ReverseFollow' AND EXISTS(SELECT 1 FROM reverse_follows x JOIN peer_contracts c USING(follow_id) WHERE x.follow_id=r.follow_id AND c.actor=r.actor AND c.mode=r.mode AND c.inbox=r.inbox AND x.follow_delivery_id=deliveries.id AND x.id=m.id AND ((x.phase='ready' AND m.created>unixepoch()-604800) OR (x.phase='awaiting' AND x.deadline>unixepoch())) AND ` + acceptStateSQL + `='sent'))
 OR (m.kind='ReverseUndo' AND EXISTS(SELECT 1 FROM reverse_follows x JOIN peer_contracts c USING(follow_id) WHERE x.follow_id=r.follow_id AND c.actor=r.actor AND c.mode=r.mode AND c.inbox=r.inbox AND c.target=r.target AND x.undo_delivery_id=deliveries.id AND x.phase='closing'))
 OR (m.kind IN ('Announce','Update','Create') AND ` + readyRecipientSQL + `)))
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
		ok, err := s.HostPermitted(ctx, allowed[0], federation.Host(source))
		if err != nil {
			return nil, err
		}
		if !ok {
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
func (s *Store) PendingMemberCount(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM members WHERE state='pending'").Scan(&count)
	return count, err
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
	FollowID                    string `json:",omitempty"`
	ReverseID                   string `json:",omitempty"`
	ID, Inbox, State, LastError string
	Generation                  int
	Updated                     int64
}

func (s *Store) Deliveries(ctx context.Context, state string, limit int) ([]DeliverySummary, error) {
	rows, e := s.db.QueryContext(ctx, `SELECT d.id,d.inbox,d.state,d.last_error,d.generation,d.updated,
		coalesce(c.follow_id,''),coalesce(r.id,'')
		FROM deliveries d LEFT JOIN peer_contracts c ON c.follow_id=d.recipient_follow
		LEFT JOIN reverse_follows r ON r.follow_id=c.follow_id
		WHERE d.state=? ORDER BY d.updated DESC,d.id LIMIT ?`, state, limit)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var result []DeliverySummary
	for rows.Next() {
		var d DeliverySummary
		if e = rows.Scan(&d.ID, &d.Inbox, &d.State, &d.LastError, &d.Generation, &d.Updated, &d.FollowID, &d.ReverseID); e != nil {
			return nil, e
		}
		result = append(result, d)
	}
	return result, rows.Err()
}
