package store

import (
	"context"
	"database/sql"
	"errors"
	"example.com/fedispan/internal/federation"
	"fmt"
	"testing"
	"time"
)

func TestInvitationExclusionRequiresFreshFollowAndApproval(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("invitation-create", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	ref := s.base + "/activities/" + Hash("reference", c.ID)
	if _, err := s.Announcement(ctx, ref); err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{"destination.example": true}
	if err := s.CheckInvitations(ctx, allowed); err == nil {
		t.Fatal("uninvited approved membership passed startup")
	}
	if _, err := s.Announcement(ctx, ref, allowed); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("uninvited reference published", err)
	}
	if err := s.ExcludeUninvited(ctx, allowed, reviewTargets(t, s, allowed), []string{"source.example"}); err != nil {
		t.Fatal(err)
	}
	if err := s.ResumeInvitationExclusions(ctx); err != nil {
		t.Fatal("not idempotent", err)
	}
	if err := s.CheckInvitations(ctx, allowed); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.CommunicationAllowed(ctx, "source.example"); err != nil || !ok {
		t.Fatal("exclusion installed communication block", err)
	}
	old := Member{Actor: "https://source.example/actor", Host: "source.example", Inbox: "https://source.example/inbox", FollowID: "https://source.example/follow", Target: s.base + "/actor"}
	if err := s.Subscribe(ctx, old, true); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.ApprovedHost(ctx, old.Host); err != nil || ok {
		t.Fatal("old Follow resurrected", err)
	}
	old.FollowID += "-new"
	if err := s.Subscribe(ctx, old, true); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ApprovedHost(ctx, old.Host); ok {
		t.Fatal("auto approval bypassed exclusion")
	}
	if err := s.Ingest(ctx, incoming("before-approval", "Create")); !errors.Is(err, ErrForbidden) {
		t.Fatal("unapproved rejoin accepted publication", err)
	}
	if err := s.Approve(ctx, old.Actor); err != nil {
		t.Fatal(err)
	}
	if err := s.Ingest(ctx, incoming("after-approval", "Create")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Announcement(ctx, ref, map[string]bool{"source.example": true}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("old generation publicly revived", err)
	}
	events, err := s.MembershipEvents(ctx)
	if err != nil || len(events) != 1 || events[0].Reason != "allowed_hosts_removed" {
		t.Fatal("exclusion audit", events, err)
	}
}

func TestMissingIconRefreshInterval(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	ms, err := s.Members(ctx)
	if err != nil || len(ms) < 2 {
		t.Fatal("missing fixture", err)
	}
	for i, m := range ms {
		data := federation.ServerMetadata{}
		if i != 0 {
			data.Icon = []byte("fixture")
		}
		if err := s.SaveMetadata(ctx, m, data); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		after time.Duration
		count int
	}{{30 * time.Minute, 0}, {time.Hour, 1}, {24 * time.Hour, len(ms)}} {
		got, err := s.MetadataCandidates(ctx, time.Now().Add(tc.after), len(ms))
		if err != nil || len(got) != tc.count || len(got) == 1 && got[0].Actor != ms[0].Actor {
			t.Fatal(tc.after, len(got), err)
		}
	}
}

func TestInvitationPublicListingAndSharedIcon(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	members, err := s.Members(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range members {
		if err := s.SetPublicListing(ctx, m.Actor, true); err != nil {
			t.Fatal(err)
		}
		if err := s.SaveMetadata(ctx, m, federation.ServerMetadata{Icon: []byte("synthetic-icon")}); err != nil {
			t.Fatal(err)
		}
	}
	allowed := map[string]bool{"destination.example": true}
	listed, err := s.PublicMembers(ctx, allowed)
	if err != nil || len(listed) != 1 || listed[0].Host != "destination.example" {
		t.Fatal(listed, err)
	}
	icon := listed[0].Icon
	if _, err := s.PublicIcon(ctx, icon, allowed); err != nil {
		t.Fatal("shared icon for allowed owner hidden", err)
	}
	if _, err := s.PublicIcon(ctx, icon, map[string]bool{}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("empty invitation exposed icon", err)
	}
	history, err := s.SourceHistory(ctx, time.Now(), allowed)
	if err != nil || len(history) != 1 {
		t.Fatal(history, err)
	}
}

func TestInvitationReferencePreservesThirdPartyAuthor(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("third-party-boost", "Announce")
	c.Author = "https://origin.example/author"
	c.Object = "https://origin.example/note"
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	id := s.base + "/activities/" + Hash("reference", c.ID)
	if _, err := s.Announcement(ctx, id, map[string]bool{"source.example": true}); err != nil {
		t.Fatal("invited source lost third-party reference", err)
	}
	if _, err := s.Announcement(ctx, id, map[string]bool{"origin.example": true}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("uninvited source reference exposed", err)
	}
}

func TestInvitationStagedCancellationPreservesNewEnrollment(t *testing.T) {
	s, d, _ := goneFixture(t)
	ctx := context.Background()
	for i := 0; i < 70; i++ {
		if _, err := s.db.Exec("INSERT INTO deliveries(id,message_id,recipient,recipient_follow,inbox,created,updated) SELECT ?,message_id,recipient,recipient_follow,inbox,created,updated FROM deliveries WHERE id=?", fmt.Sprintf("excluded-staged-%d", i), d.Job.DeliveryID); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CheckInvitations(ctx, map[string]bool{"source.example": true}); err == nil {
		t.Fatal("startup accepted exclusion")
	}
	stageLegacyExclusion(t, s, map[string]bool{"source.example": true})
	if ok, err := s.Eligible(ctx, d); err != nil || ok {
		t.Fatal("old worker still eligible", ok, err)
	}
	events, err := s.MembershipEvents(ctx)
	if err != nil || len(events) != 1 || events[0].Completed {
		t.Fatal("staged audit not pending", events, err)
	}
	m := Member{Actor: d.Recipient, Host: "destination.example", Inbox: d.Inbox, FollowID: d.RecipientFollow + "-new", Target: s.base + "/actor"}
	if err := s.Subscribe(ctx, m, true); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ApprovedHost(ctx, m.Host); ok {
		t.Fatal("staged exclusion bypassed approval")
	}
	if err := s.Approve(ctx, m.Actor); err != nil {
		t.Fatal(err)
	}
	if err := s.ResumeInvitationExclusions(ctx); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.ApprovedHost(ctx, m.Host); !ok {
		t.Fatal("old cancellation ended new enrollment")
	}
	events, err = s.MembershipEvents(ctx)
	if err != nil || !events[0].Completed || events[0].Cancelled < 70 {
		t.Fatal("staged cancellation accounting", events, err)
	}
}
