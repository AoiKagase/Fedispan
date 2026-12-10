package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"example.com/fedispan/internal/federation"
)

var ErrQuestionStale = errors.New("canonical Question snapshot is older than durable observation")

func validPoll(p federation.PollEvidence) bool {
	digest, err := hex.DecodeString(p.Shape)
	if err != nil || len(digest) != 32 || len(p.Votes) < 1 || len(p.Votes) > 32 || p.Voters < -1 || p.Voters > federation.MaxPollCount {
		return false
	}
	for _, n := range p.Votes {
		if n < 0 || n > federation.MaxPollCount {
			return false
		}
	}
	if p.Deadline != "" {
		if _, err := time.Parse(time.RFC3339Nano, p.Deadline); err != nil {
			return false
		}
	}
	return true
}

// pollProgress is a partial order, not a receipt-time or Activity-ID clock.
func pollProgress(old, next federation.PollEvidence) (federation.PollEvidence, bool, error) {
	if !validPoll(old) || !validPoll(next) || old.Shape != next.Shape || len(old.Votes) != len(next.Votes) || old.Closed && !next.Closed {
		return next, false, ErrConflict
	}
	if old.Deadline != "" && next.Deadline != "" && old.Deadline != next.Deadline || old.Deadline == "" && next.Deadline != "" && !next.Closed || old.Deadline != "" && next.Deadline == "" && !next.Closed {
		return next, false, ErrConflict
	}
	advanced := next.Closed && !old.Closed || next.Voters > old.Voters || old.Deadline == "" && next.Deadline != ""
	if next.Voters < old.Voters {
		return next, false, ErrConflict
	}
	for i, n := range next.Votes {
		if n < old.Votes[i] {
			return next, false, ErrConflict
		}
		advanced = advanced || n > old.Votes[i]
	}
	if next.Deadline == "" {
		next.Deadline = old.Deadline
	}
	return next, advanced, nil
}

func questionObservation(ctx context.Context, t *sql.Tx, object, author string, version int64, p federation.PollEvidence) (int64, error) {
	if !validPoll(p) {
		return 0, ErrForbidden
	}
	var owner string
	var source, revision int64
	var encoded string
	var old federation.PollEvidence
	err := t.QueryRowContext(ctx, "SELECT author,source_version,shape,tallies,voters,closed,deadline,revision FROM question_states WHERE object_ref=?", object).Scan(&owner, &source, &old.Shape, &encoded, &old.Voters, &old.Closed, &old.Deadline, &revision)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if err == nil {
		if owner != author {
			return 0, ErrForbidden
		}
		if version < source {
			return 0, ErrQuestionStale
		}
		if version == source {
			if err = json.Unmarshal([]byte(encoded), &old.Votes); err != nil {
				return 0, err
			}
			original := p
			var advanced bool
			p, advanced, err = pollProgress(old, p)
			if err != nil {
				if pollDominates(old, original) {
					return 0, ErrQuestionStale
				}
				return 0, err
			}
			if !advanced {
				return revision, nil
			}
		}
	}
	if revision == 1<<63-1 {
		return 0, ErrCapacity
	}
	revision++
	counts, err := json.Marshal(p.Votes)
	if err != nil {
		return 0, err
	}
	_, err = t.ExecContext(ctx, `INSERT INTO question_states VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(object_ref) DO UPDATE SET source_version=excluded.source_version,shape=excluded.shape,tallies=excluded.tallies,voters=excluded.voters,closed=excluded.closed,deadline=excluded.deadline,revision=excluded.revision`, object, author, version, p.Shape, string(counts), p.Voters, p.Closed, p.Deadline, revision)
	return revision, err
}

func pollDominates(a, b federation.PollEvidence) bool {
	if a.Shape != b.Shape || len(a.Votes) != len(b.Votes) || a.Voters < b.Voters || b.Closed && !a.Closed {
		return false
	}
	if a.Deadline != "" && b.Deadline != "" && a.Deadline != b.Deadline {
		return false
	}
	if a.Deadline == "" && b.Deadline != "" && !a.Closed {
		return false
	}
	for i, n := range a.Votes {
		if n < b.Votes[i] {
			return false
		}
	}
	return true
}

func prepareQuestion(ctx context.Context, t *sql.Tx, c *IncomingActivity, known bool, version, observed int64) (bool, error) {
	if c.ObjectType != "Question" || !c.Public || (c.Kind != "Create" && c.Kind != "Update" && c.Kind != "Announce") {
		return false, nil
	}
	if c.Question == nil || !validPoll(*c.Question) || !known && !c.CanonicalVerified {
		return false, ErrForbidden
	}
	if c.CanonicalVerified && c.ObservedQuestion != nil {
		if _, err := questionObservation(ctx, t, c.Object, c.Author, observed, *c.ObservedQuestion); err != nil {
			return false, err
		}
	}
	// Only after canonical ownership has been confirmed can a matching author's
	// bounded pre-Create observation contribute an ordering barrier.
	if c.Kind == "Create" && c.CanonicalVerified {
		var at int64
		var encoded string
		err := t.QueryRowContext(ctx, "SELECT version,question_evidence FROM tentative_objects WHERE object_ref=? AND author=? AND object_type='Question' AND created>=?", c.Object, c.Author, now()-7*86400).Scan(&at, &encoded)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
		if err == nil && encoded != "" {
			var p federation.PollEvidence
			if err = json.Unmarshal([]byte(encoded), &p); err != nil {
				return false, err
			}
			if _, err = questionObservation(ctx, t, c.Object, c.Author, at, p); err != nil && !errors.Is(err, ErrQuestionStale) {
				return false, err
			}
		}
	}
	revision, err := questionObservation(ctx, t, c.Object, c.Author, version, *c.Question)
	if errors.Is(err, ErrQuestionStale) {
		if c.Kind == "Create" {
			return true, nil
		}
		if c.Kind == "Announce" {
			return false, ErrQuestionStale
		}
		return false, ErrConflict
	}
	if err != nil {
		return false, err
	}
	c.QuestionRevision = revision
	return false, nil
}

func checkActivityDigest(ctx context.Context, t *sql.Tx, c IncomingActivity) error {
	if c.ActivityDigest == "" {
		return nil
	}
	var digest string
	err := t.QueryRowContext(ctx, "SELECT digest FROM activity_digests WHERE activity_id=?", c.ID).Scan(&digest)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if digest != c.ActivityDigest {
		return ErrConflict
	}
	return nil
}
func saveActivityDigest(ctx context.Context, t *sql.Tx, c IncomingActivity) error {
	if c.ActivityDigest == "" {
		return nil
	}
	_, err := t.ExecContext(ctx, "INSERT INTO activity_digests VALUES(?,?) ON CONFLICT(activity_id) DO NOTHING", c.ID, c.ActivityDigest)
	return err
}
