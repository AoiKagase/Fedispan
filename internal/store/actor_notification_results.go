package store

import (
	"context"
	"database/sql"
)

func recordActorNotificationResult(ctx context.Context, t *sql.Tx, notification, actor string, m Member, result string) error {
	_, err := t.ExecContext(ctx, `INSERT INTO actor_notification_results(notification,actor,recipient,follow_id,inbox,result,observed,finalized) VALUES(?,?,?,?,?,?,unixepoch(),unixepoch())
 ON CONFLICT(notification,recipient,follow_id,inbox) DO UPDATE SET result=excluded.result,audience=1,observed=excluded.observed,finalized=excluded.finalized WHERE actor_notification_results.delivery_id=''`, notification, actor, m.Actor, m.FollowID, m.Inbox, result)
	return err
}
