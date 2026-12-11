package store

import (
	"context"
	"database/sql"
	"example.com/fedispan/internal/jobqueue"
)

func recordQuestionAttempt(ctx context.Context, t *sql.Tx, j jobqueue.Job, success bool) error {
	_, err := t.ExecContext(ctx, `INSERT INTO question_attempts
 SELECT d.id,d.generation,m.object_ref,m.activity_author,d.recipient,d.recipient_follow,m.question_revision,
 CASE WHEN a.kind IN ('Create','Update') THEN 1 ELSE 0 END,unixepoch(),?
 FROM deliveries d JOIN messages m ON m.id=d.message_id JOIN activity_sources a ON a.id=m.source_activity
 WHERE d.id=? AND d.generation=? AND d.state IN ('pending','queued') AND m.question_revision>0 AND a.kind IN ('Create','Update','Announce')
 ON CONFLICT(delivery_id,generation) DO UPDATE SET http_success=max(http_success,excluded.http_success)`, success, j.DeliveryID, j.Generation)
	return err
}

// Outstanding work is an opportunity only while its source enrollment remains
// approved. Staged departure leaves physical rows behind; attempt and success
// evidence is deliberately checked separately from this live-work predicate.
const updateOpportunitySourceSQL = actorCancellationPendingSource + ` AND EXISTS(
 SELECT 1 FROM members source_member WHERE source_member.actor=p.source_actor
 AND source_member.follow_id=p.source_follow AND source_member.state='approved')`

func skipQuestionUpdate(ctx context.Context, t *sql.Tx, c IncomingActivity, m Member) (bool, error) {
	var count int
	err := t.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM question_attempts q WHERE q.object_ref=? AND q.author=? AND q.recipient=? AND q.recipient_follow=? AND q.author_activity=1 AND q.revision>=?) +
 (SELECT count(*) FROM deliveries d JOIN messages p ON p.id=d.message_id JOIN activity_sources a ON a.id=p.source_activity
 WHERE p.object_ref=? AND p.activity_author=? AND a.kind='Update' AND p.question_revision>=? AND d.recipient=? AND d.recipient_follow=?
 AND (d.state='sent' OR d.state IN ('pending','queued') AND `+updateOpportunitySourceSQL+` AND (p.mode<>'original' OR p.original_expires>unixepoch() AND length(p.body)>0)))`, c.Object, c.Author, m.Actor, m.FollowID, c.QuestionRevision, c.Object, c.Author, c.QuestionRevision, m.Actor, m.FollowID).Scan(&count)
	if err != nil || count > 0 {
		return count > 0, err
	}
	err = t.QueryRowContext(ctx, `SELECT count(*) FROM deliveries d JOIN messages p ON p.id=d.message_id JOIN activity_sources a ON a.id=p.source_activity WHERE p.object_ref=? AND p.activity_author=? AND a.kind='Update' AND p.question_revision=? AND d.recipient=? AND d.recipient_follow=? AND (d.state='sent' OR `+updateOpportunitySourceSQL+` OR EXISTS(SELECT 1 FROM question_attempts q WHERE q.delivery_id=d.id AND q.generation=d.generation))`, c.Object, c.Author, c.QuestionRevision, m.Actor, m.FollowID).Scan(&count)
	return count >= 3, err
}
