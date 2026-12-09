package relay

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/store"
)

func TestUndoWaitsForInFlightAnnouncement(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "fedispan.sqlite3"), "https://fedispan.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, host := range []string{"source.example", "destination.example"} {
		if err := s.Subscribe(ctx, store.Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: "https://fedispan.example/actor"}, true); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if err := s.Finish(ctx, j, "sent", ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Publish(ctx, "https://source.example/create", "https://source.example/author", "source.example", "https://source.example/note"); err != nil {
		t.Fatal(err)
	}
	jobs, err = s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal(err)
	}
	original := jobs[0]
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	a := New(s, "https://fedispan.example", key, map[string]bool{"source.example": true, "destination.example": true}, false)
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	defer once.Do(func() { close(release) })
	var cancellations atomic.Int32
	a.HTTP = &http.Client{Transport: crashTransport(func(r *http.Request) (*http.Response, error) {
		var activity struct {
			Type string `json:"type"`
		}
		if err := json.NewDecoder(r.Body).Decode(&activity); err != nil {
			return nil, err
		}
		if activity.Type == "Announce" {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		} else if activity.Type == "Undo" {
			cancellations.Add(1)
		}
		return &http.Response{StatusCode: 204, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	finished := make(chan jobqueue.Outcome, 1)
	go func() { finished <- a.Deliver(ctx, original) }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := s.ChangeObject(ctx, store.ObjectChange{Activity: "https://source.example/delete", Actor: "https://source.example/author", Host: "source.example", Object: "https://source.example/note", Kind: "Delete"}); err != nil {
		t.Fatal(err)
	}
	jobs, err = s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatal(err)
	}
	undo := jobs[0]
	if o := a.Deliver(ctx, undo); o.Delay <= 0 || o.Err != nil {
		t.Fatal("Undo did not wait for original HTTP completion", o)
	}
	if cancellations.Load() != 0 {
		t.Fatal("Undo overtook in-flight announcement")
	}
	once.Do(func() { close(release) })
	select {
	case o := <-finished:
		if o.Err != nil {
			t.Fatal(o.Err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if o := a.Deliver(ctx, undo); o.Err != nil || o.Delay > 0 {
		t.Fatal(o)
	}
	if cancellations.Load() != 1 {
		t.Fatal("missing cancellation after HTTP completed")
	}
	d, err := s.Delivery(ctx, original)
	if err != nil || d.State != "cancelled" {
		t.Fatal("original completion overwrote cancellation", err)
	}
}
