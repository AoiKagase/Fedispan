package relay

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/store"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestReviewMastodonTombstoneAtomURI(t *testing.T) {
	for _, uri := range []string{"tag:source.example,2026-12-09:objectId=1:objectType=Status", "https://source.example/old/1"} {
		raw := json.RawMessage(`{"id":"https://source.example/n","type":"Tombstone","atomUri":"` + uri + `"}`)
		if !safeControlObject(raw, "Tombstone") {
			t.Fatalf("Mastodon Tombstone rejected: %s", raw)
		}
	}
}
func TestReviewTombstoneFieldValidation(t *testing.T) {
	for _, extra := range []string{`"atomUri":{}`, `"atomUri":"javascript:evil"`, `"atomUri":"` + strings.Repeat("x", 2049) + `"`, `"formerType":{}`, `"deleted":[]`, `"deleted":"yesterday"`} {
		raw := json.RawMessage(`{"id":"https://source.example/n","type":"Tombstone",` + extra + `}`)
		if safeControlObject(raw, "Tombstone") {
			t.Fatalf("unsafe control accepted: %s", extra)
		}
	}
}

func TestReviewControlEnvelopeDoesNotForwardExtraneousData(t *testing.T) {
	a, _ := lifecycleApp(t)
	act := federation.Activity{ID: "https://source.example/delete", Type: "Delete", Actor: "https://source.example/alice", To: federation.IRIs{federation.Public}, Object: json.RawMessage(`{"id":"https://source.example/note","type":"Tombstone"}`)}
	if err := a.Store.Ingest(context.Background(), store.IncomingActivity{ID: "https://source.example/create", Kind: "Create", Actor: act.Actor, Author: act.Actor, Host: "source.example", Object: "https://source.example/note", Public: true, Mode: "reference"}); err != nil {
		t.Fatal(err)
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	// The signature covers even the extra data. It is still not safe control data.
	body := signOriginalTest(t, map[string]any{"@context": federation.AS, "id": act.ID, "actor": act.Actor, "type": "Delete", "object": json.RawMessage(act.Object), "to": act.To, "content": "unnecessary private data"}, key)
	if err = a.receiveLifecycle(context.Background(), act, body, "source.example", "", federation.RemoteActor{ID: act.Actor}, federation.OriginalVerification{Status: "verified", Kind: "eddsa-jcs-2022"}); err != nil {
		t.Fatal(err)
	}
	jobs, err := a.Store.Batch(context.Background(), "pending", time.Now().Unix(), 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		d, err := a.Store.Delivery(context.Background(), j)
		if err != nil {
			t.Fatal(err)
		}
		if d.Mode == "original" {
			t.Fatal("control envelope forwarded unrelated content")
		}
	}
}

func TestReviewHardBlockPreventsInboundKeyFetch(t *testing.T) {
	a, key := lifecycleApp(t)
	if err := a.Store.Suspend(context.Background(), "https://source.example/actor"); err != nil {
		t.Fatal(err)
	}
	requests := 0
	original := a.HTTP.Transport
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) { requests++; return original.RoundTrip(r) })
	body := `{"id":"https://source.example/delete","actor":"https://source.example/alice","type":"Delete","object":"https://source.example/note"}`
	if code := signedInbox(t, a, key, body, "https://source.example/alice"); code != 403 {
		t.Fatalf("hard block status: %d", code)
	}
	if requests != 0 {
		t.Fatalf("hard block still performed %d outbound requests", requests)
	}
}
