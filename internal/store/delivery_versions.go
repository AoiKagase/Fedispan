package store

import (
	"context"
	"database/sql"
	"errors"
	"example.com/fedispan/internal/jobqueue"
	"time"
)

func recordVersion(ctx context.Context, t *sql.Tx, j jobqueue.Job, success bool) error {
	_, err := t.ExecContext(ctx, `INSERT INTO delivery_versions(delivery_id,generation,object_ref,author,recipient,recipient_follow,version,attempted,http_success)
 SELECT d.id,d.generation,m.object_ref,m.activity_author,d.recipient,d.recipient_follow,m.activity_version,unixepoch(),? FROM deliveries d JOIN messages m ON m.id=d.message_id
 WHERE d.id=? AND d.generation=? AND d.state IN ('pending','queued') AND m.activity_version>0
 AND (m.kind IN ('Create','Update') OR EXISTS(SELECT 1 FROM activity_sources a WHERE a.id=m.source_activity AND a.kind IN ('Create','Update')))
 ON CONFLICT(delivery_id,generation) DO UPDATE SET http_success=max(http_success,excluded.http_success)`, success, j.DeliveryID, j.Generation)
	if err != nil {
		return err
	}
	// A reference may cause the recipient to fetch its observed version. This
	// conservative barrier is separate from author-original attempts/HTTP success.
	_, err = t.ExecContext(ctx, `INSERT INTO reference_versions SELECT d.id,d.generation,m.object_ref,m.activity_author,d.recipient,m.activity_version FROM deliveries d JOIN messages m ON m.id=d.message_id JOIN activity_sources a ON a.id=m.source_activity WHERE d.id=? AND d.generation=? AND d.state IN ('pending','queued') AND a.kind='Announce' AND m.activity_version>0 ON CONFLICT(delivery_id,generation) DO NOTHING`, j.DeliveryID, j.Generation)
	if err != nil {
		return err
	}
	return recordQuestionAttempt(ctx, t, j, success)
}

// BeginAttempt commits evidence before HTTP, including ambiguous network results.
// A crash after this commit conservatively prevents older versions being retried.
func (s *Store) BeginAttempt(ctx context.Context, j jobqueue.Job) (bool, error) {
	allowed := false
	registered := false
	err := s.tx(ctx, func(t *sql.Tx) error {
		var actor, author string
		var created int64
		err := t.QueryRowContext(ctx, `SELECT `+partyColumnsSQL+`,deliveries.created FROM deliveries JOIN messages m ON m.id=deliveries.message_id LEFT JOIN activity_sources a ON a.id=m.source_activity LEFT JOIN objects o ON o.id=m.object_ref WHERE deliveries.id=? AND deliveries.generation=? AND deliveries.state IN ('pending','queued') AND `+deliveryPolicySQL, j.DeliveryID, j.Generation).Scan(&actor, &author, &created)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if created <= now()-int64(DeliveryLifetime/time.Second) {
			return ErrDeliveryExpired
		}
		allowed, err = partiesAllowed(ctx, t, actor, author)
		if err != nil || !allowed {
			return err
		}
		if err := s.reverseAttempt(ctx, t, j.DeliveryID); err != nil {
			return err
		}
		if err := recordVersion(ctx, t, j, false); err != nil {
			return err
		}
		if err := releaseEnqueueTx(ctx, t, j, "attempt"); err != nil {
			return err
		}
		// Register before commit releases the SQLite connection, so expiry
		// cannot slip between the commit and process-local registration.
		s.holdAttempt(j)
		registered = true
		return nil
	})
	if err != nil && registered {
		s.EndAttempt(j)
	}
	return allowed, err
}
