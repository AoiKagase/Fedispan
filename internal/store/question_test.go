package store

import (
	"context"
	"encoding/json"
	"errors"
	"example.com/fedispan/internal/federation"
	"fmt"
	"testing"
	"time"
)

func pollIncoming(t testing.TB, id, kind string, votes []int, closed bool) IncomingActivity {
	t.Helper()
	c := incoming(id, kind)
	c.Object = "https://source.example/question"
	c.ObjectType = "Question"
	c.Version = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	choices := []any{}
	for i, v := range votes {
		choices = append(choices, map[string]any{"type": "Note", "name": fmt.Sprint("Choice ", i), "replies": map[string]any{"type": "Collection", "totalItems": v}})
	}
	obj := map[string]any{"id": c.Object, "type": "Question", "attributedTo": c.Actor, "to": []string{federation.Public}, "published": "2026-01-01T00:00:00Z", "oneOf": choices, "closed": closed}
	raw, _ := json.Marshal(obj)
	p, err := federation.QuestionEvidence(raw)
	if err != nil {
		t.Fatal(err)
	}
	c.Question = &p
	c.Fingerprint, err = federation.NoteFingerprint(raw)
	if err != nil {
		t.Fatal(err)
	}
	activity, _ := json.Marshal(map[string]any{"id": c.ID, "type": kind, "actor": c.Actor, "to": []string{federation.Public}, "object": obj})
	c.ActivityDigest, err = federation.NoteFingerprint(activity)
	if err != nil {
		t.Fatal(err)
	}
	c.Mode = "original"
	c.Signature = "fixture"
	c.Body = activity
	return c
}

func TestQuestionSameSourceVersionCountsAndClosed(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := pollIncoming(t, "poll-create", "Create", []int{0, 0}, false)
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	for _, c := range []IncomingActivity{pollIncoming(t, "vote-one", "Update", []int{1, 0}, false), pollIncoming(t, "vote-two", "Update", []int{1, 1}, false), pollIncoming(t, "closed", "Update", []int{1, 1}, true)} {
		if err := s.Ingest(ctx, c); err != nil {
			t.Fatal("same-source-version poll progression rejected", err)
		}
	}
	var revision int64
	var closed bool
	if err := s.db.QueryRow("SELECT revision,closed FROM question_states WHERE object_ref=?", c.Object).Scan(&revision, &closed); err != nil || revision != 4 || !closed {
		t.Fatal(revision, closed, err)
	}
	if err := s.Ingest(ctx, pollIncoming(t, "reopen", "Update", []int{2, 1}, false)); !errors.Is(err, ErrConflict) {
		t.Fatal("closed Question reopened", err)
	}
	if err := s.Ingest(ctx, pollIncoming(t, "revert", "Update", []int{0, 0}, true)); !errors.Is(err, ErrConflict) {
		t.Fatal("poll counts went backwards", err)
	}
}

func TestQuestionTypeCannotChange(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := incoming("note", "Create")
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	q := pollIncoming(t, "type-change", "Update", []int{0, 0}, false)
	q.Object = c.Object
	q.Version = c.Version.Add(time.Second)
	if err := s.Ingest(ctx, q); !errors.Is(err, ErrForbidden) {
		t.Fatal("Note converted into Question", err)
	}
}

func TestQuestionManySameVersionUpdatesDoNotExhaustOtherRevisions(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	if err := s.Ingest(ctx, pollIncoming(t, "create", "Create", []int{0, 0}, false)); err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= 8; n++ {
		if err := s.Ingest(ctx, pollIncoming(t, fmt.Sprint("vote-", n), "Update", []int{n, 0}, false)); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 2 {
		t.Fatal("new poll revisions were starved by old opportunities", len(jobs), err)
	}
}

func TestQuestionReferenceAttemptBlocksOldOriginalAndRetry(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := pollIncoming(t, "old-create", "Create", []int{0, 0}, false)
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	old := jobs[0]
	a := pollIncoming(t, "latest-boost", "Announce", []int{3, 0}, false)
	a.Actor = "https://source.example/booster"
	a.Author = c.Author
	a.Mode = "reference"
	a.ActivityDigest = ""
	if err := s.Ingest(ctx, a); err != nil {
		t.Fatal(err)
	}
	jobs, err = s.Batch(ctx, "pending", now(), 20)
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
		t.Fatal("older poll raw remained eligible", ok, err)
	}
	if ok, err := s.BeginAttempt(ctx, old); err != nil || ok {
		t.Fatal("older poll could begin HTTP", ok, err)
	}
	if err := s.Finish(ctx, old, "dead", "fixture"); err != nil {
		t.Fatal(err)
	}
	if err := s.Retry(ctx, old.DeliveryID); err == nil {
		t.Fatal("old poll could retry")
	}
}

func TestQuestionCanonicalCountsSuppressOlderCreate(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := pollIncoming(t, "stale-create", "Create", []int{0, 0}, false)
	latest := pollIncoming(t, "observation", "Create", []int{5, 0}, false)
	c.ObservedQuestion = latest.Question
	c.ObservedVersion = c.Version
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 0 {
		t.Fatal("stale original Question forwarded", jobs, err)
	}
	var seen int
	if err := s.db.QueryRow("SELECT create_seen FROM objects WHERE id=?", c.Object).Scan(&seen); err != nil || seen != 0 {
		t.Fatal("stale create counted delivered", seen, err)
	}
}

func TestQuestionSameIDConflictSurvivesOriginalErasure(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	c := pollIncoming(t, "create", "Create", []int{0, 0}, false)
	if err := s.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	a := pollIncoming(t, "same-update", "Update", []int{1, 0}, false)
	if err := s.Ingest(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := s.CleanupOriginals(ctx, time.Now().Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	changed := pollIncoming(t, "same-update", "Update", []int{2, 0}, false)
	if err := s.Ingest(ctx, changed); !errors.Is(err, ErrConflict) {
		t.Fatal("same Activity ID changed count after erasure", err)
	}
}

func TestQuestionTentativeSameVersionCountsSurviveRestart(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	u := pollIncoming(t, "pre-create", "Update", []int{7, 0}, false)
	if err := s.Ingest(ctx, u); err != nil {
		t.Fatal(err)
	}
	path, base := s.path, s.base
	s.Close()
	restored, err := Open(ctx, path, base)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	c := pollIncoming(t, "late-create", "Create", []int{0, 0}, false)
	c.ObservedQuestion = c.Question
	c.ObservedVersion = c.Version
	if err := restored.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	jobs, err := restored.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 0 {
		t.Fatal("lost pre-Create count barrier", jobs, err)
	}
}

func TestQuestionSameRevisionCanReachNewRecipientFollow(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	if err := s.Ingest(ctx, pollIncoming(t, "create", "Create", []int{0, 0}, false)); err != nil {
		t.Fatal(err)
	}
	completePending := func() {
		t.Helper()
		jobs, err := s.Batch(ctx, "pending", now(), 20)
		if err != nil {
			t.Fatal(err)
		}
		if len(jobs) != 1 {
			t.Fatal("expected one real pending delivery before completing it", len(jobs))
		}
		for _, job := range jobs {
			if ok, err := s.BeginAttempt(ctx, job); err != nil || !ok {
				t.Fatal("pending fixture could not begin attempt", ok, err)
			}
			if err := s.Finish(ctx, job, "sent", ""); err != nil {
				t.Fatal(err)
			}
		}
	}
	completePending()
	if err := s.Ingest(ctx, pollIncoming(t, "update", "Update", []int{1, 0}, false)); err != nil {
		t.Fatal(err)
	}
	completePending()
	if err := s.Ingest(ctx, pollIncoming(t, "old-follow-duplicate", "Update", []int{1, 0}, false)); err != nil {
		t.Fatal(err)
	}
	if jobs, err := s.Batch(ctx, "pending", now(), 20); err != nil || len(jobs) != 0 {
		t.Fatal("same Follow received a duplicate poll revision", len(jobs), err)
	}
	actor := "https://destination.example/actor"
	if err := s.Undo(ctx, "https://destination.example/undo-follow", actor,
		"https://destination.example/follow", "https://relay.example/actor"); err != nil {
		t.Fatal(err)
	}
	follow := "https://destination.example/follow-new"
	if err := s.Subscribe(ctx, Member{Actor: actor, Host: "destination.example",
		Inbox: "https://destination.example/inbox", FollowID: follow, Target: "https://relay.example/actor"}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.Approve(ctx, actor); err != nil {
		t.Fatal(err)
	}
	completePending()
	if err := s.Ingest(ctx, pollIncoming(t, "new-follow-revision", "Update", []int{1, 0}, false)); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 1 {
		t.Fatal("old Follow attempt suppressed the new Follow", len(jobs), err)
	}
	delivery, err := s.Delivery(ctx, jobs[0])
	if err != nil || delivery.RecipientFollow != follow {
		t.Fatal("delivery did not bind the new Follow", err)
	}
	if ok, err := s.BeginAttempt(ctx, jobs[0]); err != nil || !ok {
		t.Fatal("same revision cannot begin HTTP in the new Follow", ok, err)
	}
}

func TestQuestionCannotBecomeNote(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	question := pollIncoming(t, "question", "Create", []int{0, 0}, false)
	if err := s.Ingest(ctx, question); err != nil {
		t.Fatal(err)
	}
	note := incoming("change-to-note", "Update")
	note.Object, note.ObjectType = question.Object, "Note"
	note.Version = question.Version.Add(time.Second)
	if err := s.Ingest(ctx, note); !errors.Is(err, ErrForbidden) {
		t.Fatal("known Question was converted into Note", err)
	}
}

func TestQuestionV13MigrationPreservesExistingNoteDelivery(t *testing.T) {
	s := lifecycleStore(t)
	dropReview9FixtureSchema(t, s)
	ctx := context.Background()
	note := incoming("v13-note", "Create")
	if err := s.Ingest(ctx, note); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 1 {
		t.Fatal(len(jobs), err)
	}
	for _, query := range []string{
		"DROP TABLE question_attempts", "DROP TABLE question_states", "DROP TABLE activity_digests",
		"ALTER TABLE objects DROP COLUMN object_type", "ALTER TABLE messages DROP COLUMN question_revision",
		"ALTER TABLE tentative_objects DROP COLUMN object_type", "ALTER TABLE tentative_objects DROP COLUMN question_evidence",
		"PRAGMA user_version=13",
	} {
		if _, err := s.db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	path, base := s.path, s.base
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(ctx, path, base)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var objectType string
	if err := restored.db.QueryRow("SELECT object_type FROM objects WHERE id=?", note.Object).Scan(&objectType); err != nil || objectType != "Note" {
		t.Fatal("legacy Note type was not preserved", objectType, err)
	}
	delivery, err := restored.Delivery(ctx, jobs[0])
	if err != nil {
		t.Fatal("existing delivery lost during v13 migration", err)
	}
	if ok, err := restored.Eligible(ctx, delivery); err != nil || !ok {
		t.Fatal("migration suppressed verified legacy Note delivery", ok, err)
	}
	if ok, err := restored.BeginAttempt(ctx, jobs[0]); err != nil || !ok {
		t.Fatal("migrated Note could not begin HTTP", ok, err)
	}
}

func TestQuestionNewRevisionSurvivesExhaustedFailedOpportunities(t *testing.T) {
	s := lifecycleStore(t)
	ctx := context.Background()
	if err := s.Ingest(ctx, pollIncoming(t, "create", "Create", []int{0, 0}, false)); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 1 {
		t.Fatal(len(jobs), err)
	}
	if err := s.Finish(ctx, jobs[0], "sent", ""); err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= 4; n++ {
		if err := s.Ingest(ctx, pollIncoming(t, fmt.Sprint("same-revision-", n), "Update", []int{1, 0}, false)); err != nil {
			t.Fatal(err)
		}
		jobs, err := s.Batch(ctx, "pending", now(), 20)
		if err != nil {
			t.Fatal(err)
		}
		if n == 4 {
			if len(jobs) != 0 {
				t.Fatal("same revision exceeded its bounded opportunities", len(jobs))
			}
			break
		}
		if len(jobs) != 1 {
			t.Fatal("unattempted failure exhausted opportunities too early", n, len(jobs))
		}
		// No BeginAttempt: this failure happened before an HTTP attempt.
		if err := s.Finish(ctx, jobs[0], "dead", "fixture pre-HTTP failure"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Ingest(ctx, pollIncoming(t, "new-revision", "Update", []int{2, 0}, false)); err != nil {
		t.Fatal(err)
	}
	jobs, err = s.Batch(ctx, "pending", now(), 20)
	if err != nil || len(jobs) != 1 {
		t.Fatal("previous revision consumed the new revision budget", len(jobs), err)
	}
	if ok, err := s.BeginAttempt(ctx, jobs[0]); err != nil || !ok {
		t.Fatal("new revision could not begin HTTP", ok, err)
	}
}
