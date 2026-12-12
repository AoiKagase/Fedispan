package store

import (
	"context"
	"database/sql"
)

// A deleted URI is never automatically reactivated. No remote 404/410 is
// evidence of ownership; the caller must authenticate the exact activity actor.
func (s *Store) deleteActorTx(ctx context.Context, t *sql.Tx, c IncomingActivity, source Member) error {
	if c.Author != c.Actor {
		return ErrForbidden
	}
	var known, deleted int
	if err := t.QueryRowContext(ctx, "SELECT count(*) FROM actor_deletions WHERE actor=?", c.Actor).Scan(&deleted); err != nil {
		return err
	}
	if deleted != 0 {
		return s.upgradeActorDeleteTx(ctx, t, c, source)
	}
	if err := t.QueryRowContext(ctx, `SELECT
 EXISTS(SELECT 1 FROM verified_objects WHERE author=?) +
 EXISTS(SELECT 1 FROM activity_sources WHERE actor=? AND kind IN ('Create','Update','Announce')) +
 EXISTS(SELECT 1 FROM members WHERE actor=?)`, c.Actor, c.Actor, c.Actor).Scan(&known); err != nil {
		return err
	}
	// Unknown accounts cannot allocate one durable tombstone per arbitrary URI.
	if known == 0 {
		return nil
	}
	var membership string
	if err := t.QueryRowContext(ctx, "SELECT coalesce((SELECT follow_id FROM members WHERE actor=?),'')", c.Actor).Scan(&membership); err != nil {
		return err
	}
	if membership != "" {
		if err := closeReverse(ctx, t, membership, "actor_deleted", false); err != nil {
			return err
		}
	}
	staged, err := actorDeleteNeedsStaging(ctx, t)
	if err != nil {
		return err
	}
	if staged {
		return s.stageActorDeleteTx(ctx, t, c, source)
	}
	fresh, err := receipt(ctx, t, c.ID, c.Actor, "Delete")
	if err != nil {
		return err
	}
	if !fresh {
		return ErrConflict
	}
	if err = saveActivityDigest(ctx, t, c); err != nil {
		return err
	}
	if _, err = t.ExecContext(ctx, "INSERT INTO actor_deletions VALUES(?,?,?)", c.Actor, c.ID, now()); err != nil {
		return err
	}
	// Snapshot only the historical audience, before cancelling any source rows.
	if _, err = t.ExecContext(ctx, `INSERT OR IGNORE INTO actor_deletion_recipients
 SELECT ?,r.recipient FROM lifecycle_recipients r JOIN verified_objects v ON v.object_ref=r.object_ref
 WHERE v.author=? AND NOT EXISTS(SELECT 1 FROM object_quarantine q WHERE q.object_ref=v.object_ref)
 UNION SELECT ?,r.recipient FROM activity_recipients r JOIN activity_sources a ON a.id=r.activity_id
 WHERE a.actor=? AND a.kind IN ('Create','Update','Announce') AND NOT EXISTS(SELECT 1 FROM object_quarantine q WHERE q.object_ref=a.object_ref)`, c.Actor, c.Actor, c.Actor, c.Actor); err != nil {
		return err
	}
	var enrolled int
	if err = t.QueryRowContext(ctx, "SELECT count(*) FROM members WHERE actor=?", c.Actor).Scan(&enrolled); err != nil {
		return err
	}
	if enrolled != 0 {
		var follow, state string
		if err = t.QueryRowContext(ctx, "SELECT follow_id,state FROM members WHERE actor=?", c.Actor).Scan(&follow, &state); err != nil {
			return err
		}
		if follow == "" {
			return ErrForbidden
		}
		before, e := cancelledCount(ctx, t)
		if e != nil {
			return e
		}
		// The target enrollment, not the HTTP forwarder's generation. An empty
		// follow would activate the legacy object-wide withdrawal path.
		if err = s.terminateEnrollmentTx(ctx, t, c.Actor, "left", follow); err != nil {
			return err
		}
		if state != "left" {
			if err = recordMembershipEvent(ctx, t, c.Actor, follow, "actor_deleted", before); err != nil {
				return err
			}
		}
	}
	// Revoke verified owned Objects and actor-owned boosts in set operations.
	// In particular, a boost never grants ownership of its third-party Object.
	owned := `SELECT o.id FROM objects o JOIN verified_objects v ON v.object_ref=o.id AND v.author=o.author WHERE v.author=? AND NOT EXISTS(SELECT 1 FROM object_quarantine q WHERE q.object_ref=o.id)`
	condition := `(object_ref IN (` + owned + `) OR source_activity IN (SELECT id FROM activity_sources WHERE actor=? AND kind IN ('Create','Update','Announce')))`
	if err = s.referenceUndosTx(ctx, t, condition, c.Actor, c.Actor); err != nil {
		return err
	}
	for _, q := range []string{
		`UPDATE deliveries SET state='cancelled',updated=unixepoch(),last_error='actor deleted' WHERE state IN ('pending','queued') AND message_id IN (SELECT id FROM messages WHERE kind IN ('Create','Update','Announce') AND ` + condition + `)`,
		`UPDATE messages SET body=x'' WHERE mode='original' AND kind IN ('Create','Update','Announce') AND ` + condition,
		`UPDATE activity_sources SET state='cancelled' WHERE kind IN ('Create','Update','Announce') AND (object_ref IN (` + owned + `) OR actor=?)`,
	} {
		if _, err = t.ExecContext(ctx, q, c.Actor, c.Actor); err != nil {
			return err
		}
	}
	if _, err = t.ExecContext(ctx, `UPDATE objects SET state='withdrawn',updated=unixepoch() WHERE id IN (`+owned+`)`, c.Actor); err != nil {
		return err
	}
	if _, err = t.ExecContext(ctx, "DELETE FROM tentative_objects WHERE author=?", c.Actor); err != nil {
		return err
	}
	if _, err = t.ExecContext(ctx, `INSERT INTO activity_sources(id,actor,kind,object_ref,author,target,mode,signature,state,version,created,source_actor,source_follow) VALUES(?,?,'Delete',?,?,'',?,?,'active',0,?,?,?)`, c.ID, c.Actor, c.Actor, c.Actor, c.Mode, c.Signature, now(), source.Actor, source.FollowID); err != nil {
		return err
	}
	if c.Public && c.Mode == "original" {
		return s.forwardTx(ctx, t, c, source, true)
	}
	return nil
}

// A local-only retraction may be followed by its first valid public original.
// The durable source ledger bounds this upgrade even after body retention.
func (s *Store) upgradeActorDeleteTx(ctx context.Context, t *sql.Tx, c IncomingActivity, source Member) error {
	if c.Mode != "original" || !c.Public {
		return nil
	}
	var forwarded int
	if err := t.QueryRowContext(ctx, "SELECT count(*) FROM activity_sources WHERE actor=? AND object_ref=? AND kind='Delete' AND mode='original' AND state='active'", c.Actor, c.Actor).Scan(&forwarded); err != nil {
		return err
	}
	if forwarded != 0 {
		return nil
	}
	fresh, err := receipt(ctx, t, c.ID, c.Actor, "Delete")
	if err != nil {
		return err
	}
	if err = saveActivityDigest(ctx, t, c); err != nil {
		return err
	}
	if fresh {
		_, err = t.ExecContext(ctx, `INSERT INTO activity_sources(id,actor,kind,object_ref,author,target,mode,signature,state,version,created,source_actor,source_follow) VALUES(?,?,'Delete',?,?,'','original',?,'active',0,?,?,?)`, c.ID, c.Actor, c.Actor, c.Actor, c.Signature, now(), source.Actor, source.FollowID)
	} else {
		var actor, object, kind, mode string
		if err = t.QueryRowContext(ctx, "SELECT actor,object_ref,kind,mode FROM activity_sources WHERE id=?", c.ID).Scan(&actor, &object, &kind, &mode); err != nil {
			return err
		}
		if actor != c.Actor || object != c.Actor || kind != "Delete" || mode != "reference" {
			return ErrConflict
		}
		_, err = t.ExecContext(ctx, "UPDATE activity_sources SET mode='original',signature=?,source_actor=?,source_follow=? WHERE id=?", c.Signature, source.Actor, source.FollowID, c.ID)
	}
	if err != nil {
		return err
	}
	var staged bool
	if err = t.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM actor_cancellations WHERE id=?)", Hash("actor-cancel", c.Actor)).Scan(&staged); err != nil {
		return err
	}
	if staged {
		return s.stageActorNotificationTx(ctx, t, c, source)
	}
	return s.forwardTx(ctx, t, c, source, true)
}

func actorDeletionMembers(ctx context.Context, t *sql.Tx, actor string) ([]Member, error) {
	rows, err := t.QueryContext(ctx, "SELECT "+memberColumns+" FROM members WHERE state='approved' AND actor IN (SELECT recipient FROM actor_deletion_recipients WHERE actor=?) ORDER BY actor", actor)
	if err != nil {
		return nil, err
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
