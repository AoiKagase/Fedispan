package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestReview4FollowCannotResurrectAfterReceiptCleanup(t *testing.T) {
	for _, gone := range []bool{false, true} {
		t.Run(map[bool]string{false: "unfollow", true: "gone"}[gone], func(t *testing.T) {
			s := lifecycleStore(t)
			ctx := context.Background()
			m, err := scanMember(s.db.QueryRow("SELECT " + memberColumns + " FROM members WHERE host='destination.example'"))
			if err != nil {
				t.Fatal(err)
			}
			if gone {
				if err = s.Ingest(ctx, incoming("create", "Create")); err != nil {
					t.Fatal(err)
				}
				jobs, err := s.Batch(ctx, "pending", now(), 10)
				if err != nil || len(jobs) != 1 {
					t.Fatal(jobs, err)
				}
				d, err := s.Delivery(ctx, jobs[0])
				if err != nil {
					t.Fatal(err)
				}
				changed, err := s.HandleInboxGone(ctx, d)
				if err != nil || !changed {
					t.Fatal(changed, err)
				}
			} else if err = s.Undo(ctx, "https://destination.example/undo", m.Actor, m.FollowID, m.Target); err != nil {
				t.Fatal(err)
			}
			if _, err = s.db.Exec("DELETE FROM receipts"); err != nil {
				t.Fatal(err)
			}
			// Replaying a historical Follow is idempotent, never a fresh application.
			if err = s.Subscribe(ctx, m, true); err != nil {
				t.Fatal(err)
			}
			current, err := scanMember(s.db.QueryRow("SELECT "+memberColumns+" FROM members WHERE actor=?", m.Actor))
			if err != nil {
				t.Fatal(err)
			}
			if current.State != "left" {
				t.Fatalf("old Follow resurrected as %s", current.State)
			}
			m.FollowID = "https://destination.example/follow/new"
			if err = s.Subscribe(ctx, m, false); err != nil {
				t.Fatal(err)
			}
			if err = s.Approve(ctx, m.Actor); err != nil {
				t.Fatal(err)
			}
			m.FollowID = "https://destination.example/follow"
			if err = s.Subscribe(ctx, m, false); err != nil {
				t.Fatal(err)
			}
			current, err = scanMember(s.db.QueryRow("SELECT "+memberColumns+" FROM members WHERE actor=?", m.Actor))
			if err != nil || current.FollowID == m.FollowID {
				t.Fatal("old generation replaced current", err)
			}
		})
	}
}

func TestReview4TentativeUpdateCannotClaimAnotherAuthor(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	u := incoming("impostor-update", "Update")
	u.Actor = "https://source.example/impostor"
	u.Author = u.Actor
	if err := s.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	c := incoming("legitimate-create", "Create")
	c.Version = u.Version.Add(-time.Second)
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal("unverified Update reserved ownership", err)
	}
	var author string
	if err := s.db.QueryRow("SELECT author FROM objects WHERE id=?", c.Object).Scan(&author); err != nil || author != c.Author {
		t.Fatal(author, err)
	}
	d := u
	d.ID = "https://source.example/impostor-delete"
	d.Kind = "Delete"
	if err := s.Ingest(ctx, d); !errors.Is(err, ErrForbidden) {
		t.Fatal("impostor acquired Delete authority", err)
	}
}

func TestReview4UpdateCompletesAlias(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	u := c
	u.ID = "https://source.example/update"
	u.Kind = "Update"
	u.Version = c.Version.Add(time.Second)
	u.AtomURI = "tag:source.example,2026-12-10:note"
	if err := s.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	var alias string
	if err := s.db.QueryRow("SELECT atom_uri FROM objects WHERE id=?", c.Object).Scan(&alias); err != nil || alias != u.AtomURI {
		t.Fatalf("Update alias missing: %q %v", alias, err)
	}
}

func TestReview4UnverifiedAliasNeverReserves(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("unverified", "Create")
	c.CanonicalVerified = false
	c.AtomURI = "tag:source.example,2026-12-10:one"
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	other := incoming("verified", "Create")
	other.Object = "https://source.example/other"
	other.AtomURI = c.AtomURI
	if err := s.Ingest(ctx, other); err != nil {
		t.Fatal("unverified alias reserved", err)
	}
}

func TestReview4ReferenceAttemptBlocksOlderCreate(t *testing.T) {
	for _, mode := range []string{"reference", "original"} {
		t.Run(mode, func(t *testing.T) { review4AnnounceBarrier(t, mode) })
	}
}
func review4AnnounceBarrier(t *testing.T, mode string) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create-v1", "Create")
	c.Mode = "original"
	c.Signature = "rsa2017"
	c.Body = []byte(`{"type":"Create"}`)
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	old := jobs[0]
	boost := c
	boost.Kind = "Announce"
	boost.ID = "https://source.example/boost-v2"
	boost.Actor = "https://source.example/booster"
	boost.Mode = mode
	boost.Version = c.Version.Add(time.Second)
	if err = s.Ingest(ctx, boost); err != nil {
		t.Fatal(err)
	}
	jobs, err = s.Batch(ctx, "pending", now(), 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if j != old {
			if ok, err := s.BeginAttempt(ctx, j); err != nil || !ok {
				t.Fatal(ok, err)
			}
		}
	}
	d, err := s.Delivery(ctx, old)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := s.Eligible(ctx, d); err != nil || ok {
		t.Fatal("old Create eligible after newer reference attempt", ok, err)
	}
}

func TestReview4UnattemptedDeadUpdateCanRecover(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("create", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	jobs, _ := s.Batch(ctx, "pending", now(), 10)
	for _, j := range jobs {
		if err := s.Finish(ctx, j, "sent", ""); err != nil {
			t.Fatal(err)
		}
	}
	u := c
	u.Kind = "Update"
	u.ID = "https://source.example/update-one"
	u.Fingerprint = "fixture-content"
	u.Version = c.Version.Add(time.Second)
	if err := s.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	jobs, _ = s.Batch(ctx, "pending", now(), 10)
	for _, j := range jobs {
		if err := s.Finish(ctx, j, "dead", "not attempted"); err != nil {
			t.Fatal(err)
		}
	}
	u.ID = "https://source.example/update-two"
	if err := s.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal("unattempted dead Update permanently suppresses recovery", jobs, err)
	}
}
