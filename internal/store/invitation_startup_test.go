package store

import (
	"context"
	"path/filepath"
	"testing"
)

// Model a v21 database left by the previous startup behavior.
func stageLegacyExclusion(t *testing.T, s *Store, allowed map[string]bool) {
	t.Helper()
	ctx := context.Background()
	members, err := s.ExcludedMembers(ctx, allowed)
	if err != nil || len(members) != 1 {
		t.Fatal("missing legacy enrollment", err)
	}
	if err := s.stageInvitationExclusions(ctx, members); err != nil {
		t.Fatal(err)
	}
}

func TestInvitationStartupGateSurvivesInterruptedCleanupAndRestore(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	allowed := map[string]bool{"destination.example": true}
	if err := s.CheckInvitations(ctx, allowed); err == nil {
		t.Fatal("missing startup exclusion")
	}
	stageLegacyExclusion(t, s, allowed)
	var event int64
	if err := s.db.QueryRow("SELECT event_id FROM membership_cancellations WHERE completed=0").Scan(&event); err != nil {
		t.Fatal(err)
	}
	if err := s.advanceMembershipCancellation(ctx, event); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "restored.db")
	if err := s.Snapshot(ctx, path); err != nil {
		t.Fatal(err)
	}
	r, err := Open(ctx, path, s.base)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	restored := map[string]bool{"source.example": true, "destination.example": true}
	if err := r.CheckInvitations(ctx, restored); err == nil {
		t.Fatal("partial cleanup released startup")
	}
	if _, err := r.db.Exec("UPDATE membership_cancellations SET retry_after=unixepoch()+5 WHERE event_id=?", event); err != nil {
		t.Fatal(err)
	}
	if err := r.ExcludeUninvited(ctx, restored); err == nil {
		t.Fatal("backoff concealed as success")
	}
	if _, err := r.db.Exec("UPDATE membership_cancellations SET retry_after=0 WHERE event_id=?", event); err != nil {
		t.Fatal(err)
	}
	if err := r.ExcludeUninvited(ctx, restored); err != nil {
		t.Fatal(err)
	}
	if err := r.CheckInvitations(ctx, restored); err != nil {
		t.Fatal(err)
	}
}

func TestInvitationOfflineCleanupDoesNotAdvanceOtherReasons(t *testing.T) {
	s, d, _ := goneFixture(t)
	ctx := context.Background()
	// Force the existing administrator cancellation down its staged path.
	for i := 0; i < 70; i++ {
		if _, err := s.db.Exec("INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) SELECT 'unrelated-'||?,message_id,recipient,recipient_follow,inbox,created,updated FROM deliveries WHERE id=?", i, d.Job.DeliveryID); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Suspend(ctx, d.Recipient); err != nil {
		t.Fatal(err)
	}
	if err := s.CheckInvitations(ctx, map[string]bool{"destination.example": true}); err == nil {
		t.Fatal("source exclusion missing")
	}
	if err := s.ExcludeUninvited(ctx, map[string]bool{"destination.example": true}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM membership_cancellations c JOIN membership_events e ON e.id=c.event_id WHERE e.reason='admin_suspend' AND c.completed=0 AND c.touched=0").Scan(&n); err != nil || n != 1 {
		t.Fatal("offline CLI advanced unrelated cancellation", n, err)
	}
}
