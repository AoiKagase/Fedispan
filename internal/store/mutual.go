package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"example.com/fedispan/internal/federation"
	"fmt"
)

type PeerSetting struct{ Actor, Mode, Target string }
type MutualState struct {
	Mode, ReverseID, Phase, FollowState, UndoState, Reason string
	Deadline                                               int64
	UndoGeneration                                         int
}

var ErrReverseBusy = errors.New("outbound follow still in progress")

func (s *Store) ValidateMutual(ctx context.Context, peers map[string]PeerSetting) error {
	rows, e := s.db.QueryContext(ctx, `SELECT m.host,m.actor,m.mode,m.target FROM members m LEFT JOIN reverse_follows x USING(follow_id) WHERE m.state IN ('approved','pending') OR x.phase='closing'`)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var h string
		var p PeerSetting
		if e = rows.Scan(&h, &p.Actor, &p.Mode, &p.Target); e != nil {
			return e
		}
		want, ok := peers[h]
		if ok && p != want || !ok && p.Mode != "one_way" {
			return errors.New("active membership differs from mutual peer settings")
		}
	}
	return rows.Err()
}
func (s *Store) MutualStates(ctx context.Context) (map[string]MutualState, error) {
	rows, e := s.db.QueryContext(ctx, `SELECT m.actor,m.mode,coalesce(x.id,''),coalesce(x.phase,m.state),coalesce(f.state,''),coalesce(u.state,''),coalesce(x.closed_reason,''),coalesce(x.deadline,0),coalesce(u.generation,-1)
 FROM members m LEFT JOIN reverse_follows x USING(follow_id) LEFT JOIN deliveries f ON f.id=x.follow_delivery_id LEFT JOIN deliveries u ON u.id=x.undo_delivery_id WHERE m.mode<>'one_way'`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := map[string]MutualState{}
	for rows.Next() {
		var a string
		var v MutualState
		if e = rows.Scan(&a, &v.Mode, &v.ReverseID, &v.Phase, &v.FollowState, &v.UndoState, &v.Reason, &v.Deadline, &v.UndoGeneration); e != nil {
			return nil, e
		}
		out[a] = v
	}
	return out, rows.Err()
}
func (s *Store) ApprovedSource(ctx context.Context, host, signer, actor string) (bool, error) {
	var ok bool
	e := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM members WHERE host=? AND state='approved' AND (mode<>'mutual_account' OR (actor=? AND actor=?)))", host, signer, actor).Scan(&ok)
	return ok, e
}
func (s *Store) SubscribeMutual(ctx context.Context, m Member, mode string) error {
	if mode != "mutual_server" && mode != "mutual_account" || m.Target != s.base+"/actor" && (mode != "mutual_server" || m.Target != federation.Public) || m.Actor == s.base+"/actor" || m.Host == "" || m.Host != federation.Host(m.Actor) || m.Host != federation.Host(m.Inbox) || m.FollowID == "" {
		return ErrForbidden
	}
	return s.subscribe(ctx, m, false, mode)
}
func checkPeer(ctx context.Context, t *sql.Tx, m Member, mode string) error {
	var bad bool
	e := t.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM peer_contracts c WHERE c.host=? AND (c.mode<>? OR c.actor<>? OR (c.follow_id=? AND (c.inbox<>? OR c.target<>?))))
 OR EXISTS(SELECT 1 FROM members m JOIN reverse_follows x USING(follow_id) WHERE m.host=? AND x.phase='closing')
 OR EXISTS(SELECT 1 FROM follow_history h WHERE h.id=? AND (?='one_way')<>NOT EXISTS(SELECT 1 FROM peer_contracts c WHERE c.follow_id=h.id))`, m.Host, mode, m.Actor, m.FollowID, m.Inbox, m.Target, m.Host, m.FollowID, mode).Scan(&bad)
	if e != nil {
		return e
	}
	if bad {
		return ErrConflict
	}
	return nil
}
func legacyAction(ctx context.Context, t *sql.Tx, actor string) error {
	var bad bool
	if e := t.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM members WHERE actor=? AND mode<>'one_way')", actor).Scan(&bad); e != nil {
		return e
	}
	if bad {
		return ErrConflict
	}
	return nil
}
func (s *Store) RetryMutual(ctx context.Context, id string, g int, f, r string) error {
	if f == "" || g < 0 {
		return ErrConflict
	}
	return s.retry(ctx, id, g, f, r)
}
func (s *Store) MutualAction(ctx context.Context, action string, m Member, mode, reverse string, generation ...int) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		var state, r, phase, u string
		var g int
		e := t.QueryRowContext(ctx, `SELECT m.state,coalesce(x.id,''),coalesce(x.phase,''),coalesce(d.state,''),coalesce(d.generation,-1) FROM members m JOIN peer_contracts c USING(follow_id) LEFT JOIN reverse_follows x USING(follow_id) LEFT JOIN deliveries d ON d.id=x.undo_delivery_id WHERE m.actor=? AND m.inbox=? AND m.target=? AND m.mode=? AND m.follow_id=? AND c.actor=m.actor AND c.inbox=m.inbox AND c.mode=m.mode AND c.target=m.target`, m.Actor, m.Inbox, m.Target, mode, m.FollowID).Scan(&state, &r, &phase, &u, &g)
		if errors.Is(e, sql.ErrNoRows) {
			return ErrConflict
		}
		if e != nil {
			return e
		}
		if action == "approve" && state == "approved" && reverse == "" {
			return nil
		}
		if r != reverse {
			return ErrConflict
		}
		switch action {
		case "approve":
			if state != "pending" {
				return ErrConflict
			}
			if e = s.approveTx(ctx, t, m.Actor, 3); e != nil {
				return e
			}
			return s.createReverse(ctx, t, m)
		case "reject":
			return s.rejectTx(ctx, t, m.Actor)
		case "end":
			if state == "approved" {
				return s.terminateTx(ctx, t, m.Actor, "left", "mutual_end")
			}
		case "abandon":
			if phase == "closing" && u == "dead" && len(generation) == 1 && generation[0] == g {
				return closeReverse(ctx, t, m.FollowID, fmt.Sprintf("admin_abandon_generation_%d", g), false)
			}
		}
		return ErrConflict
	})
}
func reverseIDs(base, actor, follow string) (string, string) {
	seed := fmt.Sprintf("%d:%s%d:%s", len(actor), actor, len(follow), follow)
	return base + "/activities/" + Hash("reverse-follow", seed), base + "/activities/" + Hash("reverse-undo", seed)
}
func (s *Store) createReverse(ctx context.Context, t *sql.Tx, m Member) error {
	local := s.base + "/actor"
	r, u := reverseIDs(s.base, m.Actor, m.FollowID)
	follow := map[string]any{"id": r, "type": "Follow", "actor": local, "object": m.Actor}
	add := func(id, kind string, object any) error {
		b, e := json.Marshal(map[string]any{"@context": "https://www.w3.org/ns/activitystreams", "id": id, "type": kind, "actor": local, "object": object, "to": []string{m.Actor}})
		if e != nil {
			return e
		}
		if _, e = t.ExecContext(ctx, "INSERT INTO messages(id,kind,body,created) VALUES(?,?,?,?)", id, "Reverse"+kind, b, now()); e != nil {
			return e
		}
		return insertDelivery(ctx, t, id, m)
	}
	if e := add(r, "Follow", m.Actor); e != nil {
		return e
	}
	if e := add(u, "Undo", follow); e != nil {
		return e
	}
	_, e := t.ExecContext(ctx, `INSERT INTO reverse_follows(id,follow_id,phase,follow_delivery_id,undo_delivery_id,updated) VALUES(?,?,'waiting_accept',?,?,?)`, r, m.FollowID, Hash(r, m.Actor, m.FollowID), Hash(u, m.Actor, m.FollowID), now())
	return e
}
func (s *Store) MutualAcceptKnown(ctx context.Context, id string) (bool, error) {
	var ok bool
	e := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM reverse_responses WHERE id=? AND kind='Accept')", id).Scan(&ok)
	return ok, e
}

func (s *Store) RespondMutual(ctx context.Context, id, actor, inbox, kind, ref string, expected ...string) error {
	host := federation.ActivityHost(id)
	if host == "" || ref == "" || host != federation.Host(actor) || kind != "Accept" && kind != "Reject" && kind != "UndoAccept" {
		return ErrForbidden
	}
	return s.tx(ctx, func(t *sql.Tx) error {
		var collision bool
		if err := t.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM reverse_responses WHERE id=? AND (actor<>? OR kind<>? OR reference<>?))", id, actor, kind, ref).Scan(&collision); err != nil {
			return err
		}
		if collision {
			return ErrConflict
		}
		r := ref
		if kind == "UndoAccept" {
			e := t.QueryRowContext(ctx, "SELECT reverse_id FROM reverse_responses WHERE id=? AND actor=? AND kind='Accept'", ref, actor).Scan(&r)
			if errors.Is(e, sql.ErrNoRows) {
				return ErrForbidden
			}
			if e != nil {
				return e
			}
			if len(expected) > 0 && expected[0] != "" && expected[0] != r {
				return ErrConflict
			}
		}
		var phase, d string
		var deadline int64
		var current bool
		e := t.QueryRowContext(ctx, `SELECT x.phase,x.follow_delivery_id,x.deadline,m.follow_id=x.follow_id AND m.state='approved' AND m.inbox=c.inbox AND m.mode=c.mode FROM reverse_follows x JOIN peer_contracts c USING(follow_id) JOIN members m ON m.actor=c.actor WHERE x.id=? AND c.actor=? AND c.inbox=? AND NOT EXISTS(SELECT 1 FROM communication_blocks WHERE actor=c.actor) AND NOT EXISTS(SELECT 1 FROM actor_deletions WHERE actor=c.actor)`, r, actor, inbox).Scan(&phase, &d, &deadline, &current)
		if errors.Is(e, sql.ErrNoRows) {
			return ErrForbidden
		}
		if e != nil {
			return e
		}
		var same bool
		e = t.QueryRowContext(ctx, "SELECT id=? AND reverse_id=? AND kind=? AND reference=? AND actor=? FROM reverse_responses WHERE id=? OR (reverse_id=? AND kind=?)", id, r, kind, ref, actor, id, r, kind).Scan(&same)
		if e == nil {
			if same {
				return nil
			}
			return ErrConflict
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if !current || phase == "closed" || phase == "closing" {
			return nil
		}
		if phase != "awaiting" && phase != "accepted" {
			return ErrConflict
		}
		if phase == "awaiting" && deadline <= now() {
			return s.terminateTx(ctx, t, actor, "left", "reverse_timeout")
		}
		fresh, e := receipt(ctx, t, id, actor, kind)
		if e != nil {
			return e
		}
		if !fresh {
			return ErrConflict
		}
		if _, e = t.ExecContext(ctx, "INSERT INTO reverse_responses VALUES(?,?,?,?,?)", id, r, actor, kind, ref); e != nil {
			return e
		}
		if kind != "Accept" {
			return s.terminateTx(ctx, t, actor, "left", "reverse_rejected")
		}
		if _, e = t.ExecContext(ctx, "UPDATE reverse_follows SET phase='accepted',updated=? WHERE id=?", now(), r); e != nil {
			return e
		}
		_, e = t.ExecContext(ctx, "UPDATE deliveries SET state='cancelled',updated=?,last_error='response received' WHERE id=? AND state IN ('pending','queued')", now(), d)
		return e
	})
}
func closeReverse(ctx context.Context, t *sql.Tx, follow, reason string, notify bool) error {
	var id, phase string
	var first int64
	e := t.QueryRowContext(ctx, "SELECT undo_delivery_id,phase,first_attempt_at FROM reverse_follows WHERE follow_id=?", follow).Scan(&id, &phase, &first)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	if phase == "closed" || phase == "closing" && notify {
		return nil
	}
	next := "closed"
	if notify && first > 0 {
		next = "closing"
		_, e = t.ExecContext(ctx, "UPDATE deliveries SET created=?,updated=? WHERE id=? AND state='pending'", now(), now(), id)
	} else {
		_, e = t.ExecContext(ctx, "UPDATE deliveries SET state='cancelled',updated=?,last_error='membership stopped' WHERE id=? AND state IN ('pending','queued')", now(), id)
	}
	if e != nil {
		return e
	}
	_, e = t.ExecContext(ctx, "UPDATE reverse_follows SET phase=?,closed_reason=?,updated=? WHERE follow_id=?", next, reason, now(), follow)
	return e
}
func (s *Store) reverseBusy(id string) bool {
	s.attemptMu.Lock()
	defer s.attemptMu.Unlock()
	for j := range s.activeAttempts {
		if j.DeliveryID == id {
			return true
		}
	}
	return false
}
func (s *Store) reverseAttempt(ctx context.Context, t *sql.Tx, id string) error {
	var f string
	e := t.QueryRowContext(ctx, "SELECT follow_delivery_id FROM reverse_follows WHERE undo_delivery_id=?", id).Scan(&f)
	if e == nil {
		if s.reverseBusy(f) {
			return ErrReverseBusy
		}
		return nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	at := now()
	_, e = t.ExecContext(ctx, "UPDATE reverse_follows SET phase='awaiting',updated=?,first_attempt_at=?,deadline=? WHERE follow_delivery_id=? AND phase='ready'", at, at, at+86400, id)
	return e
}
func (s *Store) expireMutual(ctx context.Context, at int64) error {
	return s.tx(ctx, func(t *sql.Tx) error {
		rows, e := t.QueryContext(ctx, `SELECT m.actor FROM reverse_follows x JOIN members m USING(follow_id) JOIN messages d ON d.id=x.id WHERE m.state='approved' AND ((x.phase='awaiting' AND x.deadline<=?) OR (x.phase IN ('waiting_accept','ready') AND d.created<=?)) ORDER BY x.deadline,x.id LIMIT 100`, at, at-7*86400)
		if e != nil {
			return e
		}
		var actors []string
		for rows.Next() {
			var a string
			if e = rows.Scan(&a); e != nil {
				rows.Close()
				return e
			}
			actors = append(actors, a)
		}
		if e = rows.Close(); e != nil {
			return e
		}
		if e = rows.Err(); e != nil {
			return e
		}
		for _, a := range actors {
			if e = s.terminateTx(ctx, t, a, "left", "reverse_timeout"); e != nil {
				return e
			}
		}
		return nil
	})
}
