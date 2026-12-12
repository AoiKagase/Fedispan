package store

import (
	"context"

	"strings"
	"testing"
)

func TestInvitationStartupNeverCommits(t *testing.T) {
	s, d, _ := goneFixture(t)
	ctx := context.Background()
	for _, allowed := range []map[string]bool{nil, {"destination.example": true}, {"source.example": true, "typo.example": true}} {
		var before, after int
		if err := s.db.QueryRow("SELECT total_changes()").Scan(&before); err != nil {
			t.Fatal(err)
		}
		err := s.CheckInvitations(ctx, allowed)
		if err == nil || strings.Contains(err.Error(), ".example") {
			t.Error("startup must reject without host details")
		}
		if err := s.db.QueryRow("SELECT total_changes()").Scan(&after); err != nil || after != before {
			t.Fatal("startup wrote data", before, after, err)
		}
	}
	if err := s.CheckInvitations(ctx, map[string]bool{"destination.example": true, "source.example": true}); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Eligible(ctx, d); err != nil || !ok {
		t.Fatal("original enrollment lost", err)
	}
}
