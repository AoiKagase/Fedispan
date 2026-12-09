package federation

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"time"

	"example.com/fedispan/internal/version"
)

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
		return nil, fmt.Errorf("object lookup failed")
	}
	defer resp.Body.Close()
	media, _, mediaErr := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || mediaErr != nil || (media != MediaType && media != "application/ld+json" && media != "application/json") {
		return nil, fmt.Errorf("invalid object response")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, (256<<10)+1))
	if err != nil || len(body) > 256<<10 {
		return nil, fmt.Errorf("object response too large or unreadable")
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
	if n.ID != id || n.Type != "Note" || !n.ExplicitPublic() || len(n.AttributedTo) != 1 || Host(n.AttributedTo[0]) == "" || Host(n.AttributedTo[0]) != Host(id) {
		return Note{}, fmt.Errorf("referenced Note is not eligible")
	}
	n.Raw = body
	return n, nil
}
