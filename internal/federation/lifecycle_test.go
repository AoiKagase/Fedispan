package federation

import "testing"

func TestUpdateVisibilityAndOwnership(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		public     bool
		valid      bool
	}{
		{"public", `{"id":"https://remote.example/update","type":"Update","actor":"https://remote.example/author","to":"https://www.w3.org/ns/activitystreams#Public","object":{"id":"https://remote.example/n","type":"Note","attributedTo":"https://remote.example/author","to":"https://www.w3.org/ns/activitystreams#Public"}}`, true, true},
		{"private", `{"id":"https://remote.example/update","type":"Update","actor":"https://remote.example/author","object":{"id":"https://remote.example/n","type":"Note","attributedTo":"https://remote.example/author"}}`, false, true},
		{"impostor", `{"id":"https://remote.example/update","type":"Update","actor":"https://remote.example/author","object":{"id":"https://remote.example/n","type":"Note","attributedTo":"https://remote.example/other"}}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, err := Parse([]byte(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			_, public, err := a.ChangedNote()
			if (err == nil) != tc.valid || public != tc.public {
				t.Fatalf("public=%v err=%v", public, err)
			}
		})
	}
}
