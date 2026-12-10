package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"time"

	"example.com/fedispan/internal/federation"
	jcs "github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
)

func testMultibase(b []byte) string {
	const alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	n := new(big.Int).SetBytes(b)
	base := big.NewInt(58)
	mod := new(big.Int)
	var out []byte
	for n.Sign() > 0 {
		n.QuoRem(n, base, mod)
		out = append(out, alphabet[mod.Int64()])
	}
	for _, v := range b {
		if v != 0 {
			break
		}
		out = append(out, '1')
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return "z" + string(out)
}

func signOriginalTest(t *testing.T, document map[string]any, key ed25519.PrivateKey) []byte {
	t.Helper()
	actor := document["actor"].(string)
	proof := map[string]any{"type": "DataIntegrityProof", "cryptosuite": "eddsa-jcs-2022", "verificationMethod": actor + "#ed25519", "proofPurpose": "assertionMethod", "created": time.Now().UTC().Format(time.RFC3339)}
	config := map[string]any{}
	for k, v := range proof {
		config[k] = v
	}
	config["@context"] = document["@context"]
	canonicalHash := func(value any) [32]byte {
		b, e := json.Marshal(value)
		if e != nil {
			t.Fatal(e)
		}
		b, e = jcs.Transform(b)
		if e != nil {
			t.Fatal(e)
		}
		return sha256.Sum256(b)
	}
	p, d := canonicalHash(config), canonicalHash(document)
	message := append(p[:], d[:]...)
	proof["proofValue"] = testMultibase(ed25519.Sign(key, message))
	document["proof"] = proof
	b, e := json.MarshalIndent(document, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	return b
}

func TestSignedOriginalDeliveryPreservesBytesAndRelayHTTPSignature(t *testing.T) {
	a, httpKey := lifecycleApp(t)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	actor := "https://source.example/one"
	transport := a.HTTP.Transport
	var delivered []byte
	a.HTTP = &http.Client{Transport: inboxTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			delivered, _ = io.ReadAll(r.Body)
			if err := federation.Verify(r, delivered, a.keyID(), &a.Key.PublicKey, time.Now()); err != nil {
				t.Fatal("relay HTTP signature", err)
			}
			return &http.Response{StatusCode: 202, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		if r.URL.String() == actor {
			body, _ := json.Marshal(map[string]any{"id": actor, "type": "Person", "inbox": "https://source.example/inbox", "publicKey": map[string]string{"id": actor + "#key", "owner": actor, "publicKeyPem": federation.PublicPEM(httpKey)}, "assertionMethod": []any{map[string]string{"id": actor + "#ed25519", "type": "Multikey", "controller": actor, "publicKeyMultibase": testMultibase(append([]byte{0xed, 0x01}, pub...))}}})
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{federation.MediaType}}, Body: io.NopCloser(bytes.NewReader(body))}, nil
		}
		if r.URL.String() == "https://source.example/n" {
			body := `{"id":"https://source.example/n","type":"Note","attributedTo":"https://source.example/one","to":["https://www.w3.org/ns/activitystreams#Public"],"atomUri":"tag:source.example,2026-12-09:objectId=1:objectType=Status","content":"public example"}`
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{federation.MediaType}}, Body: io.NopCloser(strings.NewReader(body))}, nil
		}
		return transport.RoundTrip(r)
	})}
	body := signOriginalTest(t, map[string]any{"@context": []any{federation.AS, "https://w3id.org/security/data-integrity/v2", map[string]any{"ostatus": "http://ostatus.org#", "atomUri": "ostatus:atomUri"}}, "id": "https://source.example/create/original", "type": "Create", "actor": actor, "to": []string{federation.Public}, "object": map[string]any{"id": "https://source.example/n", "type": "Note", "attributedTo": actor, "to": []string{federation.Public}, "atomUri": "tag:source.example,2026-12-09:objectId=1:objectType=Status", "content": "public example"}}, priv)
	workingTransport := a.HTTP.Transport
	lookups := 0
	a.HTTP.Transport = inboxTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" && r.URL.String() == actor {
			lookups++
			if lookups == 2 {
				return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
			}
		}
		return workingTransport.RoundTrip(r)
	})
	if code := signedInbox(t, a, httpKey, string(body), actor); code != 503 {
		t.Fatalf("temporary original key lookup: %d", code)
	}
	a.HTTP.Transport = workingTransport
	if code := signedInbox(t, a, httpKey, string(body), actor); code != 202 {
		t.Fatalf("original rejected: %d", code)
	}
	jobs, err := a.Store.Batch(context.Background(), "pending", time.Now().Unix(), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("one forwarding mode: %d %v", len(jobs), err)
	}
	d, err := a.Store.Delivery(context.Background(), jobs[0])
	if err != nil || d.Mode != "original" || !bytes.Equal(d.Body, body) {
		t.Fatal("raw bytes or mode changed", err)
	}
	if out := a.Deliver(context.Background(), jobs[0]); out.Err != nil {
		t.Fatal(out.Err)
	}
	if !bytes.Equal(delivered, body) {
		t.Fatal("delivery rebuilt original JSON")
	}
	mutated := bytes.Replace(body, []byte("public example"), []byte("tampered example"), 1)
	if code := signedInbox(t, a, httpKey, string(mutated), actor); code != 401 {
		t.Fatalf("tampered original status: %d", code)
	}
	// Exercise every original lifecycle branch through the real HTTP verifier,
	// transactional ledger and worker, including the byte-preserving POST.
	for _, tc := range []struct {
		id, kind string
		object   any
	}{
		{"update/1", "Update", map[string]any{"id": "https://source.example/n", "type": "Note", "attributedTo": actor, "to": []string{federation.Public}, "updated": time.Now().UTC().Format(time.RFC3339Nano), "content": "edited public example"}},
		{"delete/1", "Delete", map[string]any{"id": "https://source.example/n", "type": "Tombstone", "atomUri": "tag:source.example,2026-12-09:objectId=1:objectType=Status"}},
		{"boost/1", "Announce", "https://origin.example/n"},
		{"undo/1", "Undo", "https://source.example/boost/1"},
		{"boost/2", "Announce", "https://origin.example/n"},
		{"undo/2", "Undo", map[string]any{"@context": federation.AS, "id": "https://source.example/boost/2", "type": "Announce", "actor": actor, "to": []string{federation.Public}, "object": "https://origin.example/n", "published": time.Now().UTC().Format(time.RFC3339)}},
	} {
		activityID := "https://source.example/" + tc.id
		if tc.kind == "Delete" {
			activityID = "https://source.example/n#delete"
		}
		raw := signOriginalTest(t, map[string]any{"@context": []any{federation.AS, "https://w3id.org/security/data-integrity/v2", map[string]any{"ostatus": "http://ostatus.org#", "atomUri": "ostatus:atomUri"}}, "id": activityID, "type": tc.kind, "actor": actor, "to": []string{federation.Public}, "object": tc.object}, priv)
		if code := signedInbox(t, a, httpKey, string(raw), actor); code != 202 {
			t.Fatalf("%s rejected: %d", tc.kind, code)
		}
		jobs, err = a.Store.Batch(context.Background(), "pending", time.Now().Unix(), 10)
		if err != nil || len(jobs) != 1 {
			t.Fatalf("%s jobs=%d err=%v", tc.kind, len(jobs), err)
		}
		if out := a.Deliver(context.Background(), jobs[0]); out.Err != nil {
			t.Fatal(tc.kind, out.Err)
		}
		if !bytes.Equal(delivered, raw) {
			t.Fatal(tc.kind, "original altered or no POST")
		}
	}
}
