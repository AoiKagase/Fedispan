package federation

import (
	"encoding/json"
	"testing"
)

func questionActivity(t *testing.T, kind string, counts []int) Activity {
	t.Helper()
	choices := []any{}
	for i, n := range counts {
		choices = append(choices, map[string]any{"type": "Note", "name": []string{"First", "Second"}[i], "replies": map[string]any{"type": "Collection", "totalItems": n}})
	}
	raw, err := json.Marshal(map[string]any{"id": "https://source.example/question", "type": "Question", "attributedTo": "https://source.example/alice", "to": []string{Public}, "published": "2026-01-01T00:00:00Z", "oneOf": choices, "endTime": "2026-12-31T00:00:00Z"})
	if err != nil {
		t.Fatal(err)
	}
	return Activity{ID: "https://source.example/activity", Actor: "https://source.example/alice", Type: kind, To: IRIs{Public}, Object: raw}
}

func TestQuestionCreateAndUpdate(t *testing.T) {
	a := questionActivity(t, "Create", []int{0, 1})
	if n, err := a.PublicNote(); err != nil || n.Type != "Question" {
		t.Fatal("public Question rejected", err)
	}
	a.Type = "Update"
	if n, public, err := a.ChangedNote(); err != nil || !public || n.Type != "Question" {
		t.Fatal("Question update rejected", public, err)
	}
}

func TestQuestionRejectsPrivateBallotData(t *testing.T) {
	a := questionActivity(t, "Create", []int{0, 1})
	var obj map[string]any
	if err := json.Unmarshal(a.Object, &obj); err != nil {
		t.Fatal(err)
	}
	choices := obj["oneOf"].([]any)
	choices[0].(map[string]any)["replies"].(map[string]any)["items"] = []string{"https://source.example/voter"}
	a.Object, _ = json.Marshal(obj)
	if _, err := a.PublicNote(); err == nil {
		t.Fatal("voter enumeration accepted")
	}
}

func TestQuestionPrivateWithdrawalIgnoresPollFields(t *testing.T) {
	a := questionActivity(t, "Update", []int{0, 1})
	a.To = nil
	var obj map[string]any
	json.Unmarshal(a.Object, &obj)
	obj["to"] = []string{"https://source.example/private"}
	obj["oneOf"] = 42
	a.Object, _ = json.Marshal(obj)
	if _, public, err := a.ChangedNote(); err != nil || public {
		t.Fatal("poll fields blocked owner withdrawal", public, err)
	}
}

func TestQuestionRejectsBallotsInOtherCollections(t *testing.T) {
	for _, field := range []string{"replies", "likes", "shares", "attachment"} {
		a := questionActivity(t, "Create", []int{0, 1})
		var obj map[string]any
		json.Unmarshal(a.Object, &obj)
		obj[field] = map[string]any{"type": "Collection", "items": []any{map[string]any{"type": "Note", "attributedTo": "https://voter.example/actor", "inReplyTo": "https://source.example/question", "name": "First"}}}
		a.Object, _ = json.Marshal(obj)
		if _, err := a.PublicNote(); err == nil {
			t.Fatal("embedded ballot accepted in", field)
		}
	}
}
