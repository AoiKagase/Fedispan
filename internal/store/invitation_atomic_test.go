package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestInvitationAtomicLastFailure(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	for i := 0; i < 98; i++ {
		host := fmt.Sprintf("z%02d.example", i)
		if _, err := s.db.Exec("INSERT INTO members(actor,host,inbox,follow_id,target,state) VALUES(?,?,?,?,?,'pending')", "https://"+host+"/actor", host, "https://"+host+"/inbox", "https://"+host+"/follow", s.base+"/actor"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec("CREATE TEMP TRIGGER fail_last BEFORE INSERT ON membership_cancellations WHEN (SELECT count(*) FROM membership_events)=100 BEGIN SELECT RAISE(ABORT,'last exclusion'); END"); err != nil {
		t.Fatal(err)
	}
	review := reviewTargets(t, s, nil)
	var hosts []string
	for _, m := range review.Excluded {
		hosts = append(hosts, m.Host)
	}
	slices.Reverse(hosts)
	if err := s.ExcludeUninvited(ctx, nil, review, hosts); err == nil || !strings.Contains(err.Error(), "last exclusion") {
		t.Fatal("expected injected failure", err)
	}
	var n int
	if err := s.db.QueryRow("SELECT (SELECT count(*) FROM membership_events)+(SELECT count(*) FROM membership_cancellations)+(SELECT count(*) FROM members WHERE state='left')").Scan(&n); err != nil || n != 0 {
		t.Fatal("partial exclusion", n, err)
	}
}

func TestInvitationExactSetAndGeneration(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	review := reviewTargets(t, s, nil)
	for _, hosts := range [][]string{nil, {"source.example"}, {"source.example", "other.example"}, {"source.example", "source.example"}, {"destination.example", "source.example", "other.example"}} {
		if err := s.ExcludeUninvited(ctx, nil, review, hosts); err == nil {
			t.Fatal("invalid target set accepted")
		}
	}
	hosts := []string{"source.example", "destination.example"}
	if _, err := s.db.Exec("UPDATE members SET follow_id=follow_id||'-new' WHERE host='source.example'"); err != nil {
		t.Fatal(err)
	}
	if err := s.ExcludeUninvited(ctx, nil, review, hosts); err != ErrConflict {
		t.Fatal("stale review", err)
	}
	current := reviewTargets(t, s, nil)
	if len(current.Excluded) != 2 || current.Pending != 0 {
		t.Fatal("failed exclusion changed state")
	}
	if err := s.stageInvitationExclusions(ctx, nil, current, hosts); err != nil {
		t.Fatal(err)
	}
	after := reviewTargets(t, s, nil)
	if after.Pending != 2 || len(after.Excluded) != 0 {
		t.Fatal("incomplete commit")
	}
}

func TestInvitationResumeOnlyPriorWork(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	stageLegacyExclusion(t, s, map[string]bool{"destination.example": true})
	if err := s.BindIdentityKey(ctx, "fixture"); err != nil {
		t.Fatal(err)
	}
	review, err := AuditInvitations(ctx, s.path, s.base, "fixture", nil)
	if err != nil || review.Pending != 1 || review.Result != "resume_required" || len(review.Excluded) != 1 || review.Gate() == nil {
		t.Fatal("pending work not reported", err)
	}
	if err := s.ExcludeUninvited(ctx, nil, review, []string{"destination.example"}); err == nil {
		t.Fatal("mixed batches")
	}
	for i := 0; i < 2; i++ {
		if err := s.ResumeInvitationExclusions(ctx); err != nil {
			t.Fatal(err)
		}
	}
	current := reviewTargets(t, s, nil)
	if current.Pending != 0 || !slices.Equal(review.Excluded, current.Excluded) || current.Gate() == nil {
		t.Fatal("new exclusion confirmed on resume")
	}
	if err := s.CheckInvitations(ctx, map[string]bool{"destination.example": true}); err != nil {
		t.Fatal(err)
	}
}
