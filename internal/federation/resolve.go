package federation

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"time"

	"example.com/fedispan/internal/version"
)

var (
	ErrFetchTemporary = errors.New("temporary object lookup failure")
	ErrFetchNotFound  = errors.New("object not found")
	ErrFetchPermanent = errors.New("object lookup rejected")
)

func fetchTransportError(err error) error {
	if errors.Is(err, ErrFetchLimited) {
		return ErrFetchLimited
	}
	if errors.Is(err, ErrUnsafeDestination) {
		return ErrFetchPermanent
	}
	var n net.Error
	if errors.As(err, &n) && (n.Timeout() || n.Temporary()) || errors.Is(err, context.DeadlineExceeded) {
		return ErrFetchTemporary
	}
	// Other connection failures can recover; malformed data never reaches here.
	return ErrFetchTemporary
}

// FetchDocument uses the same production SSRF-safe client as actor lookups.
// An injected client is a test seam, never a production local-network bypass.
func FetchDocument(ctx context.Context, client *http.Client, id, keyID string, key *rsa.PrivateKey, format string) ([]byte, error) {
	if _, err := URL(id); err != nil {
		return nil, err
	}
	r, err := http.NewRequestWithContext(ctx, "GET", id, nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("Accept", MediaType)
	r.Header.Set("User-Agent", version.UserAgent)
	if err := SignWithFormat(r, nil, keyID, key, time.Now(), format); err != nil {
		return nil, err
	}
	resp, err := client.Do(r)
	if err != nil {
		return nil, fetchTransportError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 || resp.StatusCode == 410 {
		return nil, ErrFetchNotFound
	}
	if resp.StatusCode == 408 || resp.StatusCode == 429 || resp.StatusCode >= 500 {
		return nil, ErrFetchTemporary
	}
	media, _, mediaErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || mediaErr != nil || (media != MediaType && media != "application/ld+json" && media != "application/json") {
		return nil, ErrFetchPermanent
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, (256<<10)+1))
	if err != nil {
		return nil, fetchTransportError(err)
	}
	if len(body) > 256<<10 {
		return nil, ErrFetchPermanent
	}
	if err := strictJSON(body); err != nil {
		return nil, err
	}
	return body, nil
}

func FetchPublicNote(ctx context.Context, client *http.Client, id, keyID string, key *rsa.PrivateKey, format string) (Note, error) {
	var n Note
	body, err := FetchDocument(ctx, client, id, keyID, key, format)
	if err != nil {
		return n, err
	}
	var semantic map[string]any
	if err := json.Unmarshal(body, &semantic); err != nil {
		return n, err
	}
	if err := originalSemantics(ctx, semantic); err != nil {
		return n, err
	}
	if err := json.Unmarshal(body, &n); err != nil {
		return n, err
	}
	if n.ID != id || !publicPostType(n.Type) || !n.ExplicitPublic() || len(n.AttributedTo) != 1 || Host(n.AttributedTo[0]) == "" || Host(n.AttributedTo[0]) != Host(id) {
		return Note{}, fmt.Errorf("referenced Note is not eligible")
	}
	n.Raw = body
	if err := inspectPublicPost(&n, body); err != nil {
		return Note{}, err
	}
	return n, nil
}
