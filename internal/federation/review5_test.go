package federation

import (
	"encoding/json"
	"testing"
)

func TestReview5PrivateUpdateIgnoresAncillaryFields(t *testing.T) {
	for _, field := range []string{`"atomUri":{}`, `"updated":[]`, `"published":42`, `"content":{"private":true}`} {
		a := Activity{Type: "Update", Actor: "https://source.example/alice", Object: json.RawMessage(`{"id":"https://source.example/n","type":"Note","attributedTo":"https://source.example/alice",` + field + `}`)}
		n, public, err := a.ChangedNote()
		if err != nil || public || n.ID != "https://source.example/n" {
			t.Fatalf("withdrawal blocked by %s: %v", field, err)
		}
	}
}

func TestReview5ActorDeleteForms(t *testing.T) {
	for _, raw := range []string{`"https://source.example/alice"`, `{"id":"https://source.example/alice","type":"Person"}`, `{"id":"https://source.example/alice","type":"Tombstone","formerType":"Person"}`} {
		a := Activity{Type: "Delete", Actor: "https://source.example/alice", Object: json.RawMessage(raw)}
		if id, err := a.DeletedObject(); err != nil || id != a.Actor {
			t.Fatalf("actor delete rejected: %v", err)
		}
	}
}

func TestReview5WithdrawalRejectsMalformedIdentityAndAudience(t *testing.T) {
	for _, field := range []string{`"to":{}`, `"cc":42`, `"bto":{}`, `"bcc":42`} {
		a := Activity{Type: "Update", Actor: "https://source.example/alice", Object: json.RawMessage(`{"id":"https://source.example/n","type":"Note","attributedTo":"https://source.example/alice",` + field + `}`)}
		if _, _, err := a.ChangedNote(); err == nil {
			t.Fatalf("invalid addressing accepted: %s", field)
		}
	}
}
