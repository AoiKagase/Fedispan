package relay

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"example.com/fedispan/internal/jobqueue"
	"example.com/fedispan/internal/store"
)

type crashTransport func(*http.Request) (*http.Response, error)

func (f crashTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type crashAfterSuccess struct{ io.ReadCloser }

func (b crashAfterSuccess) Read([]byte) (int, error) { os.Exit(73); return 0, io.EOF }

func TestHTTPCommitCrashRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	path := os.Getenv("FEDISPAN_HTTP_CRASH_DB")
	helper := path != ""
	if !helper {
		path = filepath.Join(t.TempDir(), "fedispan.sqlite3")
	}
	s, err := store.Open(ctx, path, "https://fedispan.example")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if !helper {
		for _, host := range []string{"source.example", "destination.example"} {
			err = s.Subscribe(ctx, store.Member{Actor: "https://" + host + "/actor", Host: host, Inbox: "https://" + host + "/inbox", FollowID: "https://" + host + "/follow", Target: "https://fedispan.example/actor"}, true)
			if err != nil {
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
	}
	jobs, err := s.Batch(ctx, "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("pending: %v %v", jobs, err)
	}
	j := jobs[0]
	if helper {
		if os.Getenv("FEDISPAN_HTTP_CRASH_MODE") == "before_attempt" {
			d, err := s.Delivery(ctx, j)
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := s.Eligible(ctx, d); err != nil || !ok {
				t.Fatal(ok, err)
			}
			os.Exit(73)
		}
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		a := New(s, "https://fedispan.example", k, map[string]bool{"source.example": true, "destination.example": true}, false)
		// Local HTTP routing is confined to the injected test transport. The
		// production SSRF-protected client is never modified.
		a.HTTP = &http.Client{Transport: crashTransport(func(r *http.Request) (*http.Response, error) {
			if os.Getenv("FEDISPAN_HTTP_CRASH_MODE") == "before_post" {
				os.Exit(73)
			}
			request, err := http.NewRequestWithContext(r.Context(), r.Method, os.Getenv("FEDISPAN_HTTP_CRASH_ENDPOINT"), r.Body)
			if err != nil {
				return nil, err
			}
			request.Header = r.Header.Clone()
			response, err := http.DefaultClient.Do(request)
			if err == nil && os.Getenv("FEDISPAN_HTTP_CRASH_MODE") == "crash" && response.StatusCode == 204 {
				response.Body = crashAfterSuccess{response.Body}
			}
			return response, err
		})}
		if outcome := a.Deliver(ctx, j); outcome.Err != nil {
			t.Fatal(outcome.Err)
		}
		return
	}
	var mu sync.Mutex
	var received [][]byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 256<<10))
		if err != nil {
			w.WriteHeader(400)
			return
		}
		mu.Lock()
		received = append(received, body)
		mu.Unlock()
		w.WriteHeader(204)
	}))
	defer server.Close()
	child := func(mode string) {
		t.Helper()
		c := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestHTTPCommitCrashRecovery$")
		c.Env = append(os.Environ(), "FEDISPAN_HTTP_CRASH_DB="+path, "FEDISPAN_HTTP_CRASH_ENDPOINT="+server.URL, "FEDISPAN_HTTP_CRASH_MODE="+mode)
		output, err := c.CombinedOutput()
		if mode != "recover" {
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 73 {
				t.Fatalf("missing HTTP crash boundary: %v %s", err, output)
			}
		} else if err != nil {
			t.Fatalf("recovery child: %v %s", err, output)
		}
	}
	for _, mode := range []string{"before_attempt", "before_post"} {
		child(mode)
		d, err := s.Delivery(ctx, j)
		mu.Lock()
		count := len(received)
		mu.Unlock()
		if err != nil || d.State != "pending" || count != 0 {
			t.Fatal(mode, d.State, count, err)
		}
	}
	child("crash")
	d, err := s.Delivery(ctx, j)
	if err != nil || d.State != "pending" {
		t.Fatalf("crash recorded success: %s %v", d.State, err)
	}
	child("recover")
	d, err = s.Delivery(ctx, j)
	if err != nil || d.State != "sent" {
		t.Fatalf("recovery: %s %v", d.State, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(received) != 2 || !bytes.Equal(received[0], received[1]) {
		t.Fatal("at-least-once resend must retain identical announcement")
	}
	if err := s.Transition(ctx, jobqueue.Job{DeliveryID: j.DeliveryID, Generation: j.Generation}, "pending", "queued", ""); err != nil {
		t.Fatal(err)
	}
	d, err = s.Delivery(ctx, j)
	if err != nil || d.State != "sent" {
		t.Fatal("late producer acknowledgement overwrote sent")
	}
}
