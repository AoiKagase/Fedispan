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
)

func TestReview3FetchFailureClasses(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		status int
		want   error
	}{{429, ErrFetchTemporary}, {408, ErrFetchTemporary}, {503, ErrFetchTemporary}, {404, ErrFetchNotFound}, {410, ErrFetchNotFound}, {403, ErrFetchPermanent}} {
		c := &http.Client{Transport: resolveTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(""))}, nil
		})}
		if _, err := FetchDocument(context.Background(), c, "https://origin.example/n", "https://relay.example/actor#key", key, ""); !errors.Is(err, tc.want) {
			t.Fatalf("status=%d: %v", tc.status, err)
		}
	}
	c := &http.Client{Transport: resolveTransport(func(*http.Request) (*http.Response, error) { return nil, ErrUnsafeDestination })}
	if _, err := FetchDocument(context.Background(), c, "https://origin.example/n", "https://relay.example/actor#key", key, ""); !errors.Is(err, ErrFetchPermanent) {
		t.Fatal("SSRF refusal was retryable", err)
	}
}
