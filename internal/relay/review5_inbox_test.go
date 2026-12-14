package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/store"
	"io"
	"net/http"
	"testing"
	"time"
)

func TestReview5ActorDeleteOriginalUsesPastAudience(t *testing.T) {
	a, httpKey := lifecycleApp(t)
	ctx := context.Background()
	actor := "https://source.example/alice"
	c := store.IncomingActivity{CanonicalVerified: true, ID: actor + "/create", Actor: actor, Author: actor, Host: "source.example", Kind: "Create", Object: "https://source.example/n", Mode: "reference", Public: true}
	if err := a.Store.Ingest(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := a.Store.Subscribe(ctx, store.Member{Actor: "https://unrelated.example/actor", Host: "unrelated.example", Inbox: "https://unrelated.example/inbox", FollowID: "https://unrelated.example/follow", Target: a.actor()}, true); err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	base := a.HTTP.Transport
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == actor {
			doc, _ := json.Marshal(map[string]any{"id": actor, "type": "Person", "inbox": "https://source.example/inbox", "publicKey": map[string]string{"id": actor + "#key", "owner": actor, "publicKeyPem": federation.PublicPEM(httpKey)}, "assertionMethod": []any{map[string]string{"id": actor + "#ed25519", "type": "Multikey", "controller": actor, "publicKeyMultibase": testMultibase(append([]byte{0xed, 1}, pub...))}}})
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(doc))}, nil
		}
		return base.RoundTrip(r)
	})
	body := signOriginalTest(t, map[string]any{"@context": []any{federation.AS, "https://w3id.org/security/data-integrity/v2"}, "id": actor + "#delete", "type": "Delete", "actor": actor, "object": actor, "to": []string{federation.Public}}, priv)
	if code := signedInbox(t, a, httpKey, string(body), actor); code != 202 {
		t.Fatal(code)
	}
	jobs, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 20)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, j := range jobs {
		d, err := a.Store.Delivery(ctx, j)
		if err != nil {
			t.Fatal(err)
		}
		if d.Kind == "Delete" {
			count++
			if d.Recipient != "https://destination.example/actor" || !bytes.Equal(d.Body, body) {
				t.Fatal("actor delete audience or original changed")
			}
		}
	}
	if count != 1 {
		t.Fatal("expected one historical delete recipient", count)
	}
}

func TestReview5UnavailableDeleteKeyCannotAuthorizeCancellation(t *testing.T) {
	for _, status := range []int{404, 410} {
		a, key := lifecycleApp(t)
		ctx := context.Background()
		actor := "https://source.example/alice"
		c := store.IncomingActivity{CanonicalVerified: true, ID: actor + "/create", Actor: actor, Author: actor, Host: "source.example", Kind: "Create", Object: "https://source.example/n", Mode: "reference", Public: true}
		if err := a.Store.Ingest(ctx, c); err != nil {
			t.Fatal(err)
		}
		a.HTTP.Transport = inboxTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(nil)), Header: http.Header{}}, nil
		})
		body := `{"id":"https://source.example/alice#delete","type":"Delete","actor":"https://source.example/alice","object":"https://source.example/alice"}`
		if code := signedInbox(t, a, key, body, actor); code != 503 {
			t.Fatal("missing key authorized delete", status, code)
		}
		id := a.Base + "/activities/" + store.Hash("reference", c.ID)
		if _, err := a.Store.Announcement(ctx, id); err != nil {
			t.Fatal("404/410 treated as authenticated delete", status, err)
		}
	}
}

func TestReview5AuthenticatedActorCannotOccupyAllWork(t *testing.T) {
	a, key := lifecycleApp(t)
	base := a.HTTP.Transport
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/n" {
			started <- struct{}{}
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
		}
		return base.RoundTrip(r)
	})
	body := `{"id":"https://source.example/create-one","type":"Create","actor":"https://source.example/alice","to":["https://www.w3.org/ns/activitystreams#Public"],"object":{"id":"https://source.example/n","type":"Note","attributedTo":"https://source.example/alice","to":["https://www.w3.org/ns/activitystreams#Public"]}}`
	done := make(chan int, 1)
	defer func() {
		close(release)
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("inflight request did not stop")
		}
	}()
	go func() { done <- signedInbox(t, a, key, body, "https://source.example/alice") }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("canonical fetch not reached")
	}
	// An authenticated repeated sender must be rejected before a second fetch.
	if code := signedInbox(t, a, key, body, "https://source.example/alice"); code != 429 {
		t.Fatalf("actor occupied another expensive slot: %d", code)
	}
}

func TestReview5ActorDeleteInboxIdentity(t *testing.T) {
	for _, object := range []string{`"https://source.example/alice"`, `{"id":"https://source.example/alice","type":"Person","name":"Fictional profile"}`, `{"id":"https://source.example/alice","type":"Tombstone","formerType":"Person"}`} {
		a, key := lifecycleApp(t)
		c := store.IncomingActivity{CanonicalVerified: true, ID: "https://source.example/create", Actor: "https://source.example/alice", Author: "https://source.example/alice", Host: "source.example", Kind: "Create", Object: "https://source.example/n", Mode: "reference", Public: true}
		if err := a.Store.Ingest(context.Background(), c); err != nil {
			t.Fatal(err)
		}
		body := `{"id":"https://source.example/alice#delete","type":"Delete","actor":"https://source.example/alice","to":["https://www.w3.org/ns/activitystreams#Public"],"object":` + object + `}`
		if code := signedInbox(t, a, key, body, c.Actor); code != 202 {
			t.Fatal(code)
		}
		if ok, err := a.Store.ApprovedHost(context.Background(), "source.example"); err != nil || !ok {
			t.Fatal("user delete terminated member", ok, err)
		}
		if err := a.Store.Publish(context.Background(), "https://source.example/late", c.Actor, c.Host, "https://source.example/new"); err == nil {
			t.Fatal("legacy publication revived deleted actor")
		}
	}
}

func TestQuestionEnvelopeCannotCarryVoterMetadata(t *testing.T) {
	a, _ := lifecycleApp(t)
	body := `{"id":"https://source.example/question-create","type":"Create","actor":"https://source.example/alice","to":["https://www.w3.org/ns/activitystreams#Public"],"voters":["https://voter.example/actor"],"object":{"id":"https://source.example/question","type":"Question","attributedTo":"https://source.example/alice","to":["https://www.w3.org/ns/activitystreams#Public"],"oneOf":[{"type":"Note","name":"First","replies":{"type":"Collection","totalItems":0}}]}}`
	act, err := federation.Parse([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	// The shape check belongs before canonical I/O; the default test transport
	// deliberately rejects this URI as a canonical Question.
	err = a.receiveLifecycle(context.Background(), act, []byte(body), "source.example", "", federation.RemoteActor{ID: act.Actor, Type: "Person"}, federation.OriginalVerification{Status: "verified", Kind: "fixture"})
	if !errors.Is(err, errInvalidActivity) {
		t.Fatal("voter envelope not rejected before fetch", err)
	}
}
