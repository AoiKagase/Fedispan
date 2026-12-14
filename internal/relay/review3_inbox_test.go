package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/store"
	"io"
	"net"
	"net/http"
	"testing"
)

func TestReview3UnblockFollowInbox(t *testing.T) {
	a, key := lifecycleApp(t)
	ctx := context.Background()
	actor := "https://source.example/actor"
	a.HTTP = &http.Client{Transport: inboxTransport(func(r *http.Request) (*http.Response, error) {
		b, _ := json.Marshal(map[string]any{"id": actor, "type": "Application", "inbox": "https://source.example/inbox", "publicKey": map[string]string{"id": actor + "#key", "owner": actor, "publicKeyPem": federation.PublicPEM(key)}})
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{federation.MediaType}}, Body: io.NopCloser(bytes.NewReader(b))}, nil
	})}
	if err := a.Store.Suspend(ctx, actor); err != nil {
		t.Fatal(err)
	}
	body := `{"@context":"https://www.w3.org/ns/activitystreams","id":"https://source.example/fresh-follow","type":"Follow","actor":"https://source.example/actor","object":"https://relay.example/actor"}`
	if status := signedInbox(t, a, key, body, actor); status != 403 {
		t.Fatal(status)
	}
	if err := a.Store.Unblock(ctx, actor); err != nil {
		t.Fatal(err)
	}
	if status := signedInbox(t, a, key, body, actor); status != 202 {
		t.Fatal(status)
	}
	if ok, err := a.Store.ApprovedHost(ctx, "source.example"); err != nil || ok {
		t.Fatal("premature approval", err)
	}
	if err := a.Store.Approve(ctx, actor); err != nil {
		t.Fatal(err)
	}
}

func TestReview3EmbeddedUndoMustMatchRecordedObject(t *testing.T) {
	a, _ := lifecycleApp(t)
	ctx := context.Background()
	actor := "https://source.example/user"
	c := store.IncomingActivity{ID: "https://source.example/boost", Kind: "Announce", Actor: actor, Author: "https://origin.example/user", Host: "source.example", Object: "https://origin.example/n", Mode: "reference", Public: true}
	if err := a.Store.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	embedded, _ := json.Marshal(map[string]any{"id": c.ID, "type": "Announce", "actor": actor, "object": "https://origin.example/different-note", "to": []string{federation.Public}})
	act := federation.Activity{ID: "https://source.example/undo", Type: "Undo", Actor: actor, Object: embedded, To: federation.IRIs{federation.Public}}
	if err := a.receiveControl(ctx, act, nil, "source.example", "", federation.RemoteActor{}, federation.OriginalVerification{}); !errors.Is(err, store.ErrForbidden) {
		t.Fatal("mismatched embedded Undo accepted", err)
	}
}

func TestReview3CanonicalFetchTransientResend(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		err    error
	}{
		{"rate-limit", 429, nil}, {"unavailable", 503, nil}, {"timeout", 0, &net.DNSError{IsTimeout: true}}, {"dns", 0, &net.DNSError{IsTemporary: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, key := lifecycleApp(t)
			original := a.HTTP.Transport
			failed := true
			a.HTTP = &http.Client{Transport: inboxTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() == "https://origin.example/n" && failed {
					if tc.err != nil {
						return nil, tc.err
					}
					return &http.Response{StatusCode: tc.status, Body: io.NopCloser(bytes.NewReader(nil))}, nil
				}
				return original.RoundTrip(r)
			})}
			body := `{"@context":"https://www.w3.org/ns/activitystreams","id":"https://source.example/boost","type":"Announce","actor":"https://source.example/user","object":"https://origin.example/n","to":["https://www.w3.org/ns/activitystreams#Public"]}`
			if status := signedInbox(t, a, key, body, "https://source.example/user"); status != 503 {
				t.Fatalf("temporary fetch returned %d", status)
			}
			failed = false
			for i := 0; i < 2; i++ {
				if status := signedInbox(t, a, key, body, "https://source.example/user"); status != 202 {
					t.Fatal(status)
				}
			}
			stats, err := a.Store.Stats(context.Background())
			if err != nil || stats["pending"] != 1 {
				t.Fatal("receipt or duplicate delivery", stats, err)
			}
		})
	}
}
