package relay

import (
	"bytes"
	"context"
	"example.com/fedispan/internal/store"
	"io"
	"net/http"
	"testing"
	"time"
)

func TestReview4CanonicalCreateOwnership(t *testing.T) {
	a, key := lifecycleApp(t)
	base := a.HTTP.Transport
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == "https://source.example/n" {
			body := `{"id":"https://source.example/n","type":"Note","attributedTo":"https://source.example/alice","to":["https://www.w3.org/ns/activitystreams#Public"]}`
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/activity+json"}}, Body: io.NopCloser(bytes.NewBufferString(body))}, nil
		}
		return base.RoundTrip(r)
	})
	makeCreate := func(actor, id string) string {
		return `{"id":"https://source.example/` + id + `","type":"Create","actor":"https://source.example/` + actor + `","to":["https://www.w3.org/ns/activitystreams#Public"],"object":{"id":"https://source.example/n","type":"Note","attributedTo":"https://source.example/` + actor + `","to":["https://www.w3.org/ns/activitystreams#Public"]}}`
	}
	if code := signedInbox(t, a, key, makeCreate("impostor", "bad-create"), "https://source.example/impostor"); code != 403 {
		t.Fatalf("same-host impostor accepted: %d", code)
	}
	if code := signedInbox(t, a, key, makeCreate("alice", "good-create"), "https://source.example/alice"); code != 202 {
		t.Fatalf("legitimate author blocked: %d", code)
	}
}

func TestReview4CanonicalObservationSuppressesOldCreate(t *testing.T) {
	a, key := lifecycleApp(t)
	base := a.HTTP.Transport
	v1 := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	v2 := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == "https://source.example/n" {
			body := `{"id":"https://source.example/n","type":"Note","attributedTo":"https://source.example/alice","updated":"` + v2 + `","to":["https://www.w3.org/ns/activitystreams#Public"]}`
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/activity+json"}}, Body: io.NopCloser(bytes.NewBufferString(body))}, nil
		}
		return base.RoundTrip(r)
	})
	body := `{"id":"https://source.example/old-create","type":"Create","actor":"https://source.example/alice","to":["https://www.w3.org/ns/activitystreams#Public"],"object":{"id":"https://source.example/n","type":"Note","attributedTo":"https://source.example/alice","published":"` + v1 + `","to":["https://www.w3.org/ns/activitystreams#Public"]}}`
	if code := signedInbox(t, a, key, body, "https://source.example/alice"); code != 202 {
		t.Fatal(code)
	}
	stats, err := a.Store.Stats(context.Background())
	if err != nil || stats["pending"] != 0 {
		t.Fatal("older original admitted after canonical newer observation", stats, err)
	}
}

func TestReview4PrivateInvalidAliasStillWithdraws(t *testing.T) {
	a, key := lifecycleApp(t)
	c := store.IncomingActivity{ID: "https://source.example/create", Actor: "https://source.example/alice", Author: "https://source.example/alice", Host: "source.example", Kind: "Create", Object: "https://source.example/n", Mode: "reference", Public: true}
	if err := a.Store.Ingest(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	body := `{"id":"https://source.example/private","type":"Update","actor":"https://source.example/alice","object":{"id":"https://source.example/n","type":"Note","attributedTo":"https://source.example/alice","atomUri":"javascript:invalid","updated":"invalid"}}`
	if code := signedInbox(t, a, key, body, c.Actor); code != 202 {
		t.Fatalf("private withdrawal blocked by alias: %d", code)
	}
}

func TestReview4EmbeddedNoteUndoCancelsOnlyBoost(t *testing.T) {
	a, key := lifecycleApp(t)
	boost := `{"id":"https://source.example/boost","type":"Announce","actor":"https://source.example/alice","to":["https://www.w3.org/ns/activitystreams#Public"],"object":"https://origin.example/n"}`
	if code := signedInbox(t, a, key, boost, "https://source.example/alice"); code != 202 {
		t.Fatal(code)
	}
	body := `{"id":"https://source.example/undo","type":"Undo","actor":"https://source.example/alice","object":{"id":"https://source.example/boost","type":"Announce","actor":"https://source.example/alice","object":{"id":"https://origin.example/n","type":"Note","content":"unneeded"}}}`
	if code := signedInbox(t, a, key, body, "https://source.example/alice"); code != 202 {
		t.Fatalf("embedded Note Undo rejected: %d", code)
	}
}

func TestReview4URIUndoFollowAndBlock(t *testing.T) {
	for _, kind := range []string{"Follow", "Block"} {
		t.Run(kind, func(t *testing.T) {
			a, key := lifecycleApp(t)
			ctx := context.Background()
			actor := "https://source.example/actor"
			target := "https://source.example/follow"
			if kind == "Block" {
				target = "https://source.example/block"
				if err := a.Store.Block(ctx, target, actor); err != nil {
					t.Fatal(err)
				}
			}
			body := `{"id":"https://source.example/uri-undo","type":"Undo","actor":"` + actor + `","object":"` + target + `"}`
			if code := signedInbox(t, a, key, body, actor); code != 202 {
				t.Fatal(code)
			}
			if kind == "Follow" {
				ok, err := a.Store.ApprovedHost(ctx, "source.example")
				if err != nil || ok {
					t.Fatal("URI Undo Follow did not terminate membership", ok, err)
				}
			} else {
				if err := a.Store.Subscribe(ctx, store.Member{Actor: actor, Host: "source.example", Inbox: "https://source.example/inbox", FollowID: "https://source.example/new-follow", Target: "https://relay.example/actor"}, false); err != nil {
					t.Fatal("URI Undo Block did not clear issuer opt-out", err)
				}
			}
		})
	}
}
