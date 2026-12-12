package federation

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type budgetTransport func(*http.Request) (*http.Response, error)

func (f budgetTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFetchBudgetHostAndGlobal(t *testing.T) {
	gets := 0
	base := &http.Client{Transport: budgetTransport(func(*http.Request) (*http.Response, error) {
		gets++
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})}
	c := WithFetchLimits(base)
	b := c.Transport.(*fetchBudgetTransport)
	at := time.Now()
	b.now = func() time.Time { return at }
	get := func(host string, want bool) {
		t.Helper()
		resp, err := c.Get("https://" + host + "/actor")
		if resp != nil {
			resp.Body.Close()
		}
		if want && err != nil || !want && !errors.Is(err, ErrFetchLimited) {
			t.Fatalf("want admitted=%v, got %v", want, err)
		}
	}
	for i := 0; i < 4; i++ {
		get("one.example", true)
	}
	get("one.example:443", false)
	if gets != 4 {
		t.Fatal("rejected fetch reached transport", gets)
	}
	for _, h := range []string{"two.example", "three.example", "four.example"} {
		for i := 0; i < 4; i++ {
			get(h, true)
		}
	}
	get("five.example", false)
	at = at.Add(500 * time.Millisecond)
	get("one.example", true)
	get("one.example", false)
	// Delivery client remains independent from the fetch budget.
	resp, err := base.Get("https://one.example/actor")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

func TestFetchBudgetStateBoundAndRefill(t *testing.T) {
	at := time.Now()
	b := &fetchBudgetTransport{hosts: map[string]fetchBucket{}, total: fetchBucket{tokens: 16, at: at}, now: func() time.Time { return at }}
	for i := 0; i < 100; i++ {
		b.hosts[string(rune(i+1))] = fetchBucket{tokens: 0, at: at}
	}
	if b.allow("new.example") || len(b.hosts) != 100 {
		t.Fatal("host state cap bypassed")
	}
	at = at.Add(2 * time.Second)
	if !b.allow("new.example") || len(b.hosts) != 100 {
		t.Fatal("replenished entry not reusable")
	}
	for i := 0; i < 3; i++ {
		if !b.allow("new.example") {
			t.Fatal("burst missing")
		}
	}
	if b.allow("new.example") {
		t.Fatal("eviction granted extra burst")
	}
}

func TestFetchBudgetErrorPropagation(t *testing.T) {
	c := WithFetchLimits(&http.Client{Transport: budgetTransport(func(*http.Request) (*http.Response, error) { return nil, ErrFetchLimited })})
	// Resolver and original verification must preserve the rate limit category.
	if !errors.Is(fetchTransportError(ErrFetchLimited), ErrFetchLimited) {
		t.Fatal("resolver lost limit")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, _ := http.NewRequestWithContext(ctx, "GET", "https://one.example/actor", nil)
	if _, err := c.Do(r); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestFetchBudgetAllFetchPaths(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	c := WithFetchLimits(&http.Client{Transport: budgetTransport(func(*http.Request) (*http.Response, error) { return nil, ErrFetchLimited })})
	ctx := context.Background()
	actor := "https://one.example/actor"
	keyID := actor + "#key"
	if _, _, err := FetchActorWithFormat(ctx, c, actor, keyID, keyID, key, "legacy"); !errors.Is(err, ErrFetchLimited) {
		t.Fatal("transport key lost limit", err)
	}
	if _, err := (OriginalVerifier{HTTP: c, KeyID: keyID, Key: key}).originalKey(ctx, actor, keyID, false); !errors.Is(err, ErrFetchLimited) {
		t.Fatal("original key lost limit", err)
	}
	if _, err := FetchDocument(ctx, c, "https://one.example/n", keyID, key, "legacy"); !errors.Is(err, ErrFetchLimited) {
		t.Fatal("document lost limit", err)
	}
	if _, err := FetchPublicNote(ctx, c, "https://one.example/n", keyID, key, "legacy"); !errors.Is(err, ErrFetchLimited) {
		t.Fatal("canonical note lost limit", err)
	}
	if _, err := FetchServerMetadata(ctx, c, actor); !errors.Is(err, ErrFetchLimited) {
		t.Fatal("metadata lost limit", err)
	}
}
