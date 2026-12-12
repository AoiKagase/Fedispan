package relay

import (
	"context"
	"encoding/json"
	"example.com/fedispan/internal/federation"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestManualApprovalPublicFollow(t *testing.T) {
	for _, decision := range []string{"Accept", "Reject"} {
		t.Run(decision, func(t *testing.T) {
			a, key := lifecycleApp(t)
			ctx := context.Background()
			const actor = "https://peer.example/users/relay"
			const follow = `{"actor":"https://peer.example/users/relay","object":"https://www.w3.org/ns/activitystreams#Public","id":"https://peer.example/activities/follow-relay/test","type":"Follow","@context":["https://www.w3.org/ns/activitystreams","https://w3id.org/security/v1",{"toot":"http://joinmastodon.org/ns#","misskey":"https://misskey-hub.net/ns#","gts":"https://gotosocial.org/ns#"}]}`
			const post = `{"actor":"https://peer.example/users/relay","object":"https://peer.example/note","id":"https://peer.example/announce","type":"Announce","to":["https://www.w3.org/ns/activitystreams#Public"]}`
			gets, posts := 0, 0
			a.HTTP = &http.Client{Transport: inboxTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method == "POST" {
					posts++
					var msg struct{ Type string }
					if err := json.NewDecoder(r.Body).Decode(&msg); err != nil || msg.Type != decision || r.URL.String() != actor+"/inbox" {
						t.Fatal("wrong control delivery", msg.Type, err)
					}
					return &http.Response{StatusCode: 202, Body: http.NoBody, Header: http.Header{}}, nil
				}
				gets++
				b, _ := json.Marshal(map[string]any{"id": actor, "type": "Application", "inbox": actor + "/inbox", "publicKey": map[string]string{"id": actor + "#key", "owner": actor, "publicKeyPem": federation.PublicPEM(key)}})
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{federation.MediaType}}, Body: io.NopCloser(strings.NewReader(string(b)))}, nil
			})}
			if signedInbox(t, a, key, follow, actor) != 403 || gets != 0 {
				t.Fatal("default must remain closed")
			}
			a.Store.EnableManualApproval()
			if signedInbox(t, a, key, post, actor) != 403 || signedInbox(t, a, key, follow, "https://peer.example/other") != 403 || gets != 0 {
				t.Fatal("unexpected key fetch")
			}
			for i := 0; i < 2; i++ {
				if status := signedInbox(t, a, key, follow, actor); status != 202 {
					t.Fatal(status)
				}
			}
			if signedInbox(t, a, key, post, actor) != 403 || gets != 2 {
				t.Fatal("pending host could submit posts")
			}
			if err := a.Store.CheckInvitations(ctx, a.Allowed); err != nil {
				t.Fatal(err)
			}
			jobs, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 10)
			if err != nil || len(jobs) != 0 {
				t.Fatal("premature delivery", err)
			}
			if decision == "Accept" {
				err = a.Store.Approve(ctx, actor)
			} else {
				err = a.Store.Reject(ctx, actor)
			}
			if err != nil {
				t.Fatal(err)
			}
			jobs, err = a.Store.Batch(ctx, "pending", time.Now().Unix(), 10)
			if err != nil || len(jobs) != 1 {
				t.Fatal(len(jobs), err)
			}
			if out := a.Deliver(ctx, jobs[0]); out.Err != nil || posts != 1 {
				t.Fatal("control delivery", out.Err, posts)
			}
			if decision == "Accept" {
				if err := a.Store.Publish(ctx, "https://source.example/post", "https://source.example/author", "source.example", "https://source.example/object"); err != nil {
					t.Fatal(err)
				}
				jobs, err = a.Store.Batch(ctx, "pending", time.Now().Unix(), 10)
				if err != nil || len(jobs) != 2 {
					t.Fatal("new peer missing after Accept", len(jobs), err)
				}
			} else if signedInbox(t, a, key, post, actor) != 403 {
				t.Fatal("rejected host could post")
			}
		})
	}
}

func TestManualApprovalBudget(t *testing.T) {
	a := &App{}
	if !a.acquireApplication() || !a.acquireApplication() || a.acquireApplication() {
		t.Fatal("concurrent budget")
	}
	a.releaseApplication()
	a.releaseApplication()
	for i := 0; i < 2; i++ {
		if !a.acquireApplication() {
			t.Fatal("unexpected throttle")
		}
		a.releaseApplication()
	}
	if a.acquireApplication() {
		t.Fatal("window exhausted")
	}
	a.applicationWindow = time.Now().Add(-11 * time.Second)
	if !a.acquireApplication() {
		t.Fatal("window did not reset")
	}
}
