package federation

import (
	"fmt"
	"testing"
)

func TestReverseReference(t *testing.T) {
	const local = "https://relay.example/actor"
	const peer = "https://peer.example/user"
	const reverse = local + "/follow/1"
	follow := fmt.Sprintf(`{"type":"Follow","id":%q,"actor":%q,"object":%q}`, reverse, local, peer)
	for _, tc := range []struct {
		obj, audience string
		ok            bool
	}{
		{fmt.Sprintf("%q", reverse), "", true},
		{follow, `,"to":["https://relay.example/actor"]`, true},
		{follow, `,"to":null`, false},
		{follow, `,"to":"https://other.example/user"`, false},
		{`"https://other.example/actor/follow/1"`, "", false},
		{`null`, "", false},
		{`{"type":"Follow","id":"https://relay.example/actor/follow/1","actor":"https://relay.example/actor"}`, "", false},
		{"[" + follow + "]", "", false},
	} {
		for _, kind := range []string{"Accept", "Reject"} {
			body := fmt.Sprintf(`{"type":%q,"id":"https://peer.example/response","actor":%q,"object":%s%s}`, kind, peer, tc.obj, tc.audience)
			a, err := Parse([]byte(body))
			if err != nil {
				t.Fatal(err)
			}
			got, err := a.ReverseReference(local)
			if (err == nil) != tc.ok || tc.ok && got != reverse {
				t.Errorf("invalid result for %s with %s%s", kind, tc.obj, tc.audience)
			}
		}
	}
}
