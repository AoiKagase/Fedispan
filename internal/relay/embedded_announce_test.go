package relay

import (
	"bytes"
	"example.com/fedispan/internal/federation"
	"io"
	"net/http"
	"testing"
)

func TestReviewEmbeddedAnnounceRejectsForgedAuthorContent(t *testing.T) {
	a, key := lifecycleApp(t)
	// Canonical origin fixture has no content, so this is booster-authored data.
	body := `{"id":"https://source.example/boost/forged","type":"Announce","actor":"https://source.example/booster","to":["https://www.w3.org/ns/activitystreams#Public"],"object":{"id":"https://origin.example/n","type":"Note","attributedTo":"https://origin.example/user","to":["https://www.w3.org/ns/activitystreams#Public"],"content":"forged by booster"}}`
	if code := signedInbox(t, a, key, body, "https://source.example/booster"); code == 202 {
		t.Fatal("embedded forgery accepted")
	}
}

func TestReviewCanonicalNoteCannotRedefinePublicAudience(t *testing.T) {
	a, key := lifecycleApp(t)
	original := a.HTTP.Transport
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == "https://origin.example/n" {
			body := []byte(`{"@context":["https://www.w3.org/ns/activitystreams",{"to":"https://evil.example/private"}],"id":"https://origin.example/n","type":"Note","attributedTo":"https://origin.example/user","to":["https://www.w3.org/ns/activitystreams#Public"]}`)
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{federation.MediaType}}, Body: io.NopCloser(bytes.NewReader(body))}, nil
		}
		return original.RoundTrip(r)
	})
	body := `{"id":"https://source.example/boost/bad-context","type":"Announce","actor":"https://source.example/booster","to":["https://www.w3.org/ns/activitystreams#Public"],"object":"https://origin.example/n"}`
	if code := signedInbox(t, a, key, body, "https://source.example/booster"); code == 202 {
		t.Fatal("canonical Note redefined public audience")
	}
}

func TestReviewEmbeddedAnnounceAllowsEquivalentAudienceForms(t *testing.T) {
	a, key := lifecycleApp(t)
	body := `{"id":"https://source.example/boost/equivalent","type":"Announce","actor":"https://source.example/booster","to":["https://www.w3.org/ns/activitystreams#Public"],"object":{"to":"https://www.w3.org/ns/activitystreams#Public","attributedTo":["https://origin.example/user"],"type":"Note","id":"https://origin.example/n"}}`
	if code := signedInbox(t, a, key, body, "https://source.example/booster"); code != 202 {
		t.Fatalf("equivalent canonical object rejected: %d", code)
	}
}
