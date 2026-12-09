package federation

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"io"
	"net/http"
	"strings"
	"testing"
)

type resolveTransport func(*http.Request) (*http.Response, error)

func (f resolveTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestResolvePublicNoteAuthenticatesOriginAndVisibility(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, body string
		ok         bool
	}{
		{"public", `{"id":"https://origin.example/n","type":"Note","attributedTo":"https://origin.example/u","to":["https://www.w3.org/ns/activitystreams#Public"]}`, true},
		{"private", `{"id":"https://origin.example/n","type":"Note","attributedTo":"https://origin.example/u","to":["https://origin.example/followers"]}`, false},
		{"different-id", `{"id":"https://origin.example/other","type":"Note","attributedTo":"https://origin.example/u","to":["https://www.w3.org/ns/activitystreams#Public"]}`, false},
		{"different-author-origin", `{"id":"https://origin.example/n","type":"Note","attributedTo":"https://other.example/u","to":["https://www.w3.org/ns/activitystreams#Public"]}`, false},
		{"duplicate-key", `{"id":"https://origin.example/n","id":"https://origin.example/n","type":"Note","attributedTo":"https://origin.example/u","to":["https://www.w3.org/ns/activitystreams#Public"]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: resolveTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != "https://origin.example/n" || r.Header.Get("Signature") == "" {
					t.Fatal("unsigned or unexpected lookup")
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{MediaType}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			_, err := FetchPublicNote(context.Background(), client, "https://origin.example/n", "https://relay.example/actor#key", key, "legacy")
			if (err == nil) != tc.ok {
				t.Fatalf("accepted=%v want=%v", err == nil, tc.ok)
			}
		})
	}
}
