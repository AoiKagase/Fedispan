package federation

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Build a Cavage signature without Sign or signingString. Header order is
// intentionally different from the default outgoing order.
func TestReview12SignedRequest(t *testing.T) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1700000000, 0).UTC()
	const id = "https://peer.example/actor#key"
	body := []byte(`{"type":"Follow"}`)
	h := sha256.Sum256(body)
	digest := "SHA-256=" + base64.StdEncoding.EncodeToString(h[:])
	r, err := http.NewRequest("POST", "https://relay.example/inbox?item=a%2Fb", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("dIGest", digest)
	r.Header.Set("DATE", now.Format(http.TimeFormat))
	r.Header.Set("Content-Type", MediaType)
	base := "digest: " + digest + "\n(request-target): post /inbox?item=a%2Fb\ncontent-type: " + MediaType + "\nhost: relay.example\ndate: " + r.Header.Get("Date")
	hash := sha256.Sum256([]byte(base))
	sig, err := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, hash[:])
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Signature", fmt.Sprintf(`keyId="%s",algorithm="rsa-sha256",headers="digest (request-target) content-type host date",signature="%s"`, id, base64.StdEncoding.EncodeToString(sig)))
	for _, offset := range []int{-301, -300, 0, 300, 301} {
		err = Verify(r, body, id, &k.PublicKey, now.Add(time.Duration(offset)*time.Second))
		if (err == nil) != (offset >= -300 && offset <= 300) {
			t.Fatalf("offset %d: %v", offset, err)
		}
	}
	for name, change := range map[string]func(*http.Request){
		"method":    func(q *http.Request) { q.Method = "GET" },
		"query":     func(q *http.Request) { q.URL.RawQuery = "item=a/b" },
		"path":      func(q *http.Request) { q.URL.Path = "/other" },
		"host":      func(q *http.Request) { q.Host = "other.example" },
		"media":     func(q *http.Request) { q.Header.Set("Content-Type", "application/json") },
		"duplicate": func(q *http.Request) { q.Header.Add("Digest", digest) },
		"missing":   func(q *http.Request) { q.Header.Del("Date") },
		"repeated name": func(q *http.Request) {
			q.Header.Set("Signature", strings.Replace(q.Header.Get("Signature"), "host date", "host host date", 1))
		},
	} {
		q := r.Clone(t.Context())
		change(q)
		if Verify(q, body, id, &k.PublicKey, now) == nil {
			t.Error(name)
		}
	}
}
