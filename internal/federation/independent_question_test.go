package federation

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func independentQuestionFixture(t *testing.T, name string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", "independent-question-jcs", name))
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestIndependentQuestionJCSFixtures(t *testing.T) {
	var actor map[string]any
	if err := json.Unmarshal(independentQuestionFixture(t, "actor.json"), &actor); err != nil {
		t.Fatal(err)
	}
	v := originalTestVerifier(t, actor)
	now := time.Date(2026, 1, 1, 12, 2, 0, 0, time.UTC)
	checkCountsAndVersion := func(t *testing.T, note Note, first, second int64) {
		t.Helper()
		if len(note.Poll.Votes) != 2 || note.Poll.Votes[0] != first || note.Poll.Votes[1] != second {
			t.Fatal("independent poll counts changed", note.Poll.Votes)
		}
		version, err := note.Version()
		if err != nil || !version.Equal(time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)) {
			t.Fatal("poll aggregate update changed the source published version", version, err)
		}
	}
	for _, name := range []string{"create.json", "update.json"} {
		t.Run(name, func(t *testing.T) {
			body := independentQuestionFixture(t, name)
			got, err := v.Verify(context.Background(), body, "https://author.example/actor", now)
			if err != nil || got.Status != "verified" || got.Kind != "eddsa-jcs-2022" {
				t.Fatalf("independent Python signature: %+v %v", got, err)
			}
			if err := QuestionEnvelope(body); err != nil {
				t.Fatal(err)
			}
			activity, err := Parse(body)
			if err != nil {
				t.Fatal(err)
			}
			if activity.Type == "Create" {
				note, err := activity.PublicNote()
				if err != nil || note.Type != "Question" || note.Poll == nil {
					t.Fatal("signed Question create rejected", note, err)
				}
				checkCountsAndVersion(t, note, 0, 0)
			} else {
				note, public, err := activity.ChangedNote()
				if err != nil || !public || note.Type != "Question" || note.Poll == nil || !note.Poll.Closed {
					t.Fatal("signed Question close rejected", note, public, err)
				}
				checkCountsAndVersion(t, note, 2, 1)
			}
			var changed map[string]any
			if err := json.Unmarshal(body, &changed); err != nil {
				t.Fatal(err)
			}
			changed["object"].(map[string]any)["content"] = "Changed after signing"
			if _, err := v.Verify(context.Background(), originalTestJSON(t, changed), "https://author.example/actor", now); err == nil {
				t.Fatal("tampered independent Question signature accepted")
			}
		})
	}
}

func TestIndependentlySignedQuestionCannotExposeVoters(t *testing.T) {
	var actor map[string]any
	if err := json.Unmarshal(independentQuestionFixture(t, "actor.json"), &actor); err != nil {
		t.Fatal(err)
	}
	v := originalTestVerifier(t, actor)
	now := time.Date(2026, 1, 1, 12, 2, 0, 0, time.UTC)
	for _, name := range []string{"reject-envelope-voters.json", "reject-nested-ballot.json"} {
		t.Run(name, func(t *testing.T) {
			body := independentQuestionFixture(t, name)
			got, err := v.Verify(context.Background(), body, "https://author.example/actor", now)
			if err != nil || got.Status != "verified" {
				t.Fatalf("fixture must have an independently valid signature: %+v %v", got, err)
			}
			if name == "reject-envelope-voters.json" {
				if err := QuestionEnvelope(body); err == nil {
					t.Fatal("valid proof allowed envelope voter metadata")
				}
			} else {
				activity, err := Parse(body)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := activity.PublicNote(); err == nil {
					t.Fatal("valid proof allowed nested individual ballots")
				}
			}
		})
	}
}
