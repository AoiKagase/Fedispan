package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"example.com/fedispan/internal/config"
	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/store"
)

func TestMutualSignedInbox(t *testing.T) {
	for _, kind := range []string{"plain", "fragment", "reject"} {
		t.Run(kind, func(t *testing.T) { testMutualResponse(t, kind) })
	}
}
func testMutualResponse(t *testing.T, variant string) {
	a, key := lifecycleApp(t)
	ctx := context.Background()
	const peer = "https://peer.example"
	const actor = peer + "/user"
	m := store.Member{Actor: actor, Host: "peer.example", Inbox: peer + "/inbox", FollowID: peer + "/f", Target: a.actor()}
	a.Allowed[m.Host] = true
	a.AutoApprove = true
	a.MutualPeers = []config.MutualPeer{{Actor: actor, Mode: "mutual_account", IncomingTarget: "actor"}}
	typ, inbox := "Person", m.Inbox
	a.HTTP = &http.Client{Transport: inboxTransport(func(r *http.Request) (*http.Response, error) {
		id := r.URL.String()
		if id != actor && id != peer+"/other" {
			t.Fatal("unexpected fetch")
		}
		doc, _ := json.Marshal(map[string]any{"id": id, "type": typ, "inbox": inbox, "publicKey": map[string]string{"id": id + "#key", "owner": id, "publicKeyPem": federation.PublicPEM(key)}})
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{federation.MediaType}}, Body: io.NopCloser(strings.NewReader(string(doc)))}, nil
	})}
	post := func(signer, id, kind, obj string, want int) {
		t.Helper()
		to := a.actor()
		if kind == "Announce" {
			to = federation.Public
		}
		body := fmt.Sprintf(`{"id":%q,"actor":%q,"type":%q,"object":%s,"to":%q}`, peer+"/"+id, signer, kind, obj, to)
		if got := signedInbox(t, a, key, body, signer); got != want {
			t.Fatalf("%s: got %d, want %d", kind, got, want)
		}
	}
	quote := func(s string) string { return fmt.Sprintf("%q", s) }
	typ = "Application"
	post(actor, "f", "Follow", quote(a.actor()), 403)
	typ = "Service"
	post(peer+"/other", "f", "Follow", quote(a.actor()), 403)
	post(actor, "f", "Follow", quote(federation.Public), 403)
	typ = "Person"
	post(actor, "f", "Follow", quote(a.actor()), 202)
	post(actor, "f", "Follow", quote(a.actor()), 202)
	if approved, err := a.Store.ApprovedSource(ctx, m.Host, actor, actor); err != nil || approved {
		t.Fatal("auto approval", err)
	}
	if err := a.Store.MutualAction(ctx, "approve", m, "mutual_account", ""); err != nil {
		t.Fatal(err)
	}
	post(peer+"/other", "ann", "Announce", quote("https://origin.example/n"), 403)
	next := func() (string, string) {
		t.Helper()
		jobs, err := a.Store.Batch(ctx, "pending", time.Now().Unix(), 10)
		if err != nil || len(jobs) != 1 {
			t.Fatal("unexpected batch", len(jobs), err)
		}
		job := jobs[0]
		d, err := a.Store.Delivery(ctx, job)
		if err != nil {
			t.Fatal(err)
		}
		var activity federation.Activity
		if err = json.Unmarshal(d.Body, &activity); err != nil {
			t.Fatal(err)
		}
		ok, err := a.Store.BeginAttempt(ctx, job)
		if err != nil || !ok {
			t.Fatal("attempt", err)
		}
		a.Store.EndAttempt(job)
		if err = a.Store.Finish(ctx, job, "sent", ""); err != nil {
			t.Fatal(err)
		}
		return activity.ID, string(d.Body)
	}
	next()
	reverse, follow := next()
	post(actor, "accept", "Accept", "["+quote(reverse)+"]", 422)
	post(actor, "accept", "Accept", strings.Replace(follow, actor, peer+"/other", 1), 422)
	inbox = peer + "/changed"
	post(actor, "accept", "Accept", quote(reverse), 403)
	inbox = m.Inbox
	if variant == "reject" {
		post(actor, "user#rejects/follows/1", "Reject", follow, 202)
		post(actor, "user#rejects/follows/1", "Reject", quote(reverse), 202)
		states, err := a.Store.MutualStates(ctx)
		if err != nil || states[actor].Phase != "closed" || states[actor].Reason != "reverse_rejected" {
			t.Fatal("reject not recorded", err)
		}
		post(actor, "user#rejects/follows/2", "Reject", follow, 409)
		return
	}
	acceptID, undoID := "accept", "undo"
	if variant == "fragment" {
		acceptID, undoID = "user#accepts/follows/1", "user#undo"
	}
	if variant == "fragment" {
		body := fmt.Sprintf(`{"id":"https://other.example/user#accepts/follows/1","actor":%q,"type":"Accept","object":%q}`, actor, reverse)
		if got := signedInbox(t, a, key, body, actor); got < 400 || got >= 500 {
			t.Fatal("foreign response", got)
		}
	}
	post(actor, acceptID, "Accept", follow, 202)
	if variant == "fragment" {
		post(actor, acceptID, "Reject", follow, 409)
	}
	post(actor, acceptID, "Accept", quote(reverse), 202)
	post(actor, "accept2", "Accept", quote(reverse), 409)
	accept := fmt.Sprintf(`{"id":%q,"type":"Accept","actor":%q,"object":%q}`, peer+"/"+acceptID, actor, reverse)
	post(actor, undoID, "Undo", accept, 202)
	post(actor, undoID, "Undo", quote(peer+"/"+acceptID), 202)
	if approved, err := a.Store.ApprovedSource(ctx, m.Host, actor, actor); err != nil || approved {
		t.Fatal("undo did not close membership", err)
	}
}
