package store

import (
	"context"
	"testing"
)

func TestActorDeleteDoesNotDuplicateCandidateLedger(t *testing.T) {
	s, d := stagedOriginalDelete(t)
	var frozen, candidates int
	if err := s.db.QueryRow("SELECT count(*) FROM actor_cancellation_members f JOIN actor_cancellations c ON c.id=f.task_id WHERE c.notification_message=?", d.ID).Scan(&frozen); err != nil || frozen == 0 {
		t.Fatal("candidate snapshot missing", frozen, err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM actor_notification_results WHERE notification=? AND audience=0", d.ID).Scan(&candidates); err != nil || candidates != 0 {
		t.Fatal("candidate snapshot duplicated into permanent results", candidates, err)
	}
	drainActorDeletions(t, s)
	var audience int
	if err := s.db.QueryRow("SELECT count(*) FROM actor_notification_results WHERE notification=? AND audience=1", d.ID).Scan(&audience); err != nil || audience == 0 {
		t.Fatal("confirmed audience lost", audience, err)
	}
	if err := s.CleanupOriginals(context.Background(), d.Version); err != nil {
		t.Fatal(err)
	}
}
