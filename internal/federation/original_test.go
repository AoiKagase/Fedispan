package federation

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"strings"
	"testing"
	"time"

	jcs "github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
)

func TestOriginalRejectsRawUnicodeReplacementAttacks(t *testing.T) {
	if _, err := jcs.Transform([]byte(`{"content":"\ud800"}`)); err == nil {
		t.Fatal("JCS raw validator accepted lone surrogate")
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	actorID := "https://author.example/actor"
	keyID := actorID + "#ed25519"
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	actor := map[string]any{"id": actorID, "assertionMethod": []any{map[string]any{"id": keyID, "type": "Multikey", "controller": actorID, "publicKeyMultibase": originalEncode58(append([]byte{0xed, 1}, pub...))}}}
	v := originalTestVerifier(t, actor)
	doc := map[string]any{"@context": "https://www.w3.org/ns/activitystreams", "id": "https://author.example/activity/1", "type": "Create", "actor": actorID, "object": map[string]any{"id": "https://author.example/object/1", "type": "Note", "content": "\ufffd"}}
	proof := map[string]any{"type": "DataIntegrityProof", "cryptosuite": "eddsa-jcs-2022", "verificationMethod": keyID, "proofPurpose": "assertionMethod", "created": now.Format(time.RFC3339)}
	config := originalCopy(proof)
	config["@context"] = doc["@context"]
	a, err := originalJCS(config)
	if err != nil {
		t.Fatal(err)
	}
	b, err := originalJCS(doc)
	if err != nil {
		t.Fatal(err)
	}
	ah, bh := sha256.Sum256(a), sha256.Sum256(b)
	proof["proofValue"] = originalEncode58(ed25519.Sign(key, append(ah[:], bh[:]...)))
	doc["proof"] = proof
	body := originalTestJSON(t, doc)
	if got, err := v.Verify(context.Background(), body, actorID, now); err != nil || got.Status != "verified" {
		t.Fatalf("valid replacement-character signature: %+v %v", got, err)
	}
	for _, attack := range []struct {
		name        string
		replacement []byte
	}{{"lone-surrogate", []byte(`\ud800`)}, {"invalid-utf8", []byte{0xff}}} {
		t.Run(attack.name, func(t *testing.T) {
			tampered := bytes.Replace(body, []byte("\ufffd"), attack.replacement, 1)
			if bytes.Equal(tampered, body) {
				t.Fatal("attack did not modify signed body")
			}
			if got, err := v.Verify(context.Background(), tampered, actorID, now); err == nil {
				t.Fatalf("accepted invalid raw Unicode as %+v", got)
			}
		})
	}
}

type originalRoundTrip func(*http.Request) (*http.Response, error)

func (f originalRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func originalEncode58(b []byte) string {
	const alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	n := new(big.Int).SetBytes(b)
	s := ""
	for n.Sign() > 0 {
		r := new(big.Int)
		n.QuoRem(n, big.NewInt(58), r)
		s = string(alphabet[r.Int64()]) + s
	}
	for _, v := range b {
		if v != 0 {
			break
		}
		s = "1" + s
	}
	return "z" + s
}
func originalTestVerifier(t *testing.T, actor map[string]any) OriginalVerifier {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return OriginalVerifier{Key: key, KeyID: "https://relay.example/actor#key", HTTP: &http.Client{Transport: originalRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://author.example/actor" {
			t.Errorf("fetch author independently: %s", r.URL)
		}
		b, _ := json.Marshal(actor)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}, nil
	})}}
}
func originalTestJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestOriginalJCSW3CVector(t *testing.T) {
	// W3C vc-di-eddsa TestVectors/eddsa-jcs-2022/proofConfigJCS.json
	proof := map[string]any{"type": "DataIntegrityProof", "cryptosuite": "eddsa-jcs-2022", "created": "2023-02-24T23:36:38Z", "verificationMethod": "did:key:z6MkrJVnaZkeFzdQyMZu1cgjg7k1pZZ6pvBQ7XJPt4swbTQ2#z6MkrJVnaZkeFzdQyMZu1cgjg7k1pZZ6pvBQ7XJPt4swbTQ2", "proofPurpose": "assertionMethod", "@context": []any{"https://www.w3.org/ns/credentials/v2", "https://www.w3.org/ns/credentials/examples/v2"}}
	b, err := originalJCS(proof)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(b)
	if hex.EncodeToString(h[:]) != "66ab154f5c2890a140cb8388a22a160454f80575f6eae09e5a097cabe539a1db" {
		t.Fatalf("W3C canonical proof hash: %x", h)
	}
	pub, err := originalBase58("z6MkrJVnaZkeFzdQyMZu1cgjg7k1pZZ6pvBQ7XJPt4swbTQ2")
	if err != nil {
		t.Fatal(err)
	}
	signature, err := originalBase58("z2HnFSSPPBzR36zdDgK8PbEHeXbR56YF24jwMpt3R1eHXQzJDMWS93FCzpvJpwTWd3GAVFuUfjoJdcnTMuVor51aX")
	if err != nil {
		t.Fatal(err)
	}
	combined, _ := hex.DecodeString("66ab154f5c2890a140cb8388a22a160454f80575f6eae09e5a097cabe539a1db59b7cb6251b8991add1ce0bc83107e3db9dbbab5bd2c28f687db1a03abc92f19")
	if !ed25519.Verify(ed25519.PublicKey(pub[2:]), combined, signature) {
		t.Fatal("W3C signature vector failed")
	}
}

func TestOriginalRDFBoundsBlankNodes(t *testing.T) {
	doc := map[string]any{"@context": "https://www.w3.org/ns/activitystreams", "type": "Create", "object": map[string]any{"type": "Note", "content": "message"}}
	if _, err := originalRDF(context.Background(), doc); err != nil {
		t.Fatalf("small anonymous graph: %v", err)
	}
	objects := []any{}
	for range 8 {
		objects = append(objects, map[string]any{"type": "Note", "content": "message"})
	}
	doc["object"] = objects
	if _, err := originalRDF(context.Background(), doc); err == nil {
		t.Fatal("accepted canonicalization permutation attack")
	}
}

func TestOriginalEd25519VerificationAndTampering(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	actorID := "https://author.example/actor"
	keyID := actorID + "#ed25519"
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	actor := map[string]any{"id": actorID, "assertionMethod": []any{map[string]any{"id": keyID, "type": "Multikey", "controller": actorID, "publicKeyMultibase": originalEncode58(append([]byte{0xed, 1}, pub...))}}}
	v := originalTestVerifier(t, actor)
	doc := map[string]any{"@context": []any{"https://www.w3.org/ns/activitystreams", "https://w3id.org/security/v1", "https://w3id.org/security/data-integrity/v2"}, "id": "https://author.example/activity/1", "type": "Create", "actor": actorID, "object": map[string]any{"id": "https://author.example/object/1", "type": "Note", "content": "public message"}}
	proof := map[string]any{"type": "DataIntegrityProof", "cryptosuite": "eddsa-jcs-2022", "verificationMethod": keyID, "proofPurpose": "assertionMethod", "created": now.Format(time.RFC3339), "expires": now.Add(time.Hour).Format(time.RFC3339)}
	config := originalCopy(proof)
	config["@context"] = doc["@context"]
	a, _ := originalJCS(config)
	b, _ := originalJCS(doc)
	ah, bh := sha256.Sum256(a), sha256.Sum256(b)
	proof["proofValue"] = originalEncode58(ed25519.Sign(key, append(ah[:], bh[:]...)))
	doc["proof"] = proof
	body := originalTestJSON(t, doc)
	got, err := v.Verify(context.Background(), body, actorID, now)
	if err != nil || got.Status != "verified" || got.Kind != "eddsa-jcs-2022" || !got.Expires.Equal(now.Add(time.Hour)) {
		t.Fatalf("valid proof: %+v %v", got, err)
	}
	// FEP-8b32: insert proof before generating the legacy signature.
	actor["publicKey"] = map[string]any{"id": actorID + "#rsa", "owner": actorID, "publicKeyPem": PublicPEM(v.Key)}
	rsaOptions := map[string]any{"creator": actorID + "#rsa", "created": now.Format(time.RFC3339), "expires": now.Add(30 * time.Minute).Format(time.RFC3339), "@context": "https://w3id.org/identity/v1"}
	ra, err := originalRDF(context.Background(), rsaOptions)
	if err != nil {
		t.Fatal(err)
	}
	rb, err := originalRDF(context.Background(), doc)
	if err != nil {
		t.Fatal(err)
	}
	rah, rbh := sha256.Sum256(ra), sha256.Sum256(rb)
	rh := sha256.Sum256([]byte(hex.EncodeToString(rah[:]) + hex.EncodeToString(rbh[:])))
	rs, err := rsa.SignPKCS1v15(rand.Reader, v.Key, crypto.SHA256, rh[:])
	if err != nil {
		t.Fatal(err)
	}
	legacy := originalCopy(rsaOptions, "@context")
	legacy["type"], legacy["signatureValue"] = "RsaSignature2017", base64.StdEncoding.EncodeToString(rs)
	doc["signature"] = legacy
	combined, err := v.Verify(context.Background(), originalTestJSON(t, doc), actorID, now)
	if err != nil || combined.Kind != "RsaSignature2017+eddsa-jcs-2022" || !combined.Expires.Equal(now.Add(30*time.Minute)) {
		t.Fatalf("combined verification: %+v %v", combined, err)
	}
	delete(doc, "signature")
	proof["@context"] = "https://unknown.example/context"
	if _, err = v.Verify(context.Background(), originalTestJSON(t, doc), actorID, now); err == nil {
		t.Fatal("accepted tampered proof context")
	}
	delete(proof, "@context")
	if _, err = v.Verify(context.Background(), body, actorID, now.Add(time.Hour)); err == nil {
		t.Fatal("accepted expired proof")
	}
	doc["type"] = "Delete"
	if _, err = v.Verify(context.Background(), originalTestJSON(t, doc), actorID, now); err == nil {
		t.Fatal("accepted tampered activity")
	}
	doc["type"] = "Create"
	doc["signature"] = map[string]any{"type": "unsupported"}
	if _, err = v.Verify(context.Background(), originalTestJSON(t, doc), actorID, now); err == nil {
		t.Fatal("mixed invalid signature downgraded")
	}
	delete(doc, "signature")
	actor["assertionMethod"].([]any)[0].(map[string]any)["controller"] = "https://author.example/other"
	if _, err = v.Verify(context.Background(), body, actorID, now); err == nil {
		t.Fatal("accepted same-domain different owner")
	}
}

func TestOriginalRSA2017VerificationAndTampering(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	actorID := "https://author.example/actor"
	keyID := actorID + "#main-key"
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	actor := map[string]any{"id": actorID, "publicKey": map[string]any{"id": keyID, "owner": actorID, "publicKeyPem": PublicPEM(key)}}
	v := originalTestVerifier(t, actor)
	doc := map[string]any{"@context": []any{"https://www.w3.org/ns/activitystreams", "https://w3id.org/security/v1"}, "id": "https://author.example/activity/1", "type": "Create", "actor": actorID, "object": "https://author.example/object/1"}
	sig := map[string]any{"type": "RsaSignature2017", "creator": keyID, "created": now.Format(time.RFC3339), "expires": now.Add(time.Hour).Format(time.RFC3339)}
	options := originalCopy(sig, "type")
	options["@context"] = "https://w3id.org/identity/v1"
	a, err := originalRDF(context.Background(), options)
	if err != nil {
		t.Fatal(err)
	}
	b, err := originalRDF(context.Background(), doc)
	if err != nil {
		t.Fatal(err)
	}
	ah, bh := sha256.Sum256(a), sha256.Sum256(b)
	hashed := sha256.Sum256([]byte(hex.EncodeToString(ah[:]) + hex.EncodeToString(bh[:])))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hashed[:])
	if err != nil {
		t.Fatal(err)
	}
	sig["signatureValue"] = base64.StdEncoding.EncodeToString(signature)
	doc["signature"] = sig
	body := originalTestJSON(t, doc)
	got, err := v.Verify(context.Background(), body, actorID, now)
	if err != nil || got.Kind != "RsaSignature2017" {
		t.Fatalf("valid RSA: %+v %v", got, err)
	}
	doc["type"] = "Delete"
	if _, err = v.Verify(context.Background(), originalTestJSON(t, doc), actorID, now); err == nil {
		t.Fatal("accepted tampered RSA")
	}
	doc["type"] = "Create"
	doc["@context"] = "https://unknown.example/context"
	if _, err = v.Verify(context.Background(), originalTestJSON(t, doc), actorID, now); err == nil {
		t.Fatal("accepted untrusted context")
	}
	doc["@context"] = []any{"https://www.w3.org/ns/activitystreams", "https://w3id.org/security/v1"}
	sig["created"] = "invalid"
	if _, err = v.Verify(context.Background(), originalTestJSON(t, doc), actorID, now); err == nil {
		t.Fatal("accepted invalid created")
	}
}

func TestOriginalRejectsPresentInvalidSignatures(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	v := OriginalVerifier{}
	result, err := v.Verify(context.Background(), []byte(`{"actor":"https://author.example/actor"}`), "https://author.example/actor", now)
	if err != nil || result.Status != "none" {
		t.Fatalf("unsigned: %+v %v", result, err)
	}
	for _, body := range []string{`{"signature":null}`, `{"proof":null}`, `{"proof":[]}`, `{"proof":{"type":"DataIntegrityProof","cryptosuite":"unknown"}}`, `{"signature":{"type":"Unknown"}}`, `{"proof":{},"proof":{}}`} {
		if _, err := v.Verify(context.Background(), []byte(body), "https://author.example/actor", now); err == nil {
			t.Fatalf("accepted invalid: %s", body)
		}
	}
	_, err = v.Verify(context.Background(), []byte(`{"proof":{"type":"DataIntegrityProof","cryptosuite":"unknown"}}`), "https://author.example/actor", now)
	if !errors.Is(err, ErrOriginalUnsupported) {
		t.Fatalf("unsupported suite: %v", err)
	}
}

func TestOriginalKeyUnavailableClassification(t *testing.T) {
	actor := "https://author.example/actor"
	v := originalTestVerifier(t, map[string]any{"id": actor})
	for _, status := range []int{429, 500, 503, 404, 403} {
		v.HTTP.Transport = originalRoundTrip(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
		})
		_, err := v.originalKey(context.Background(), actor, actor+"#key", false)
		want := status == 429 || status >= 500
		if errors.Is(err, ErrOriginalUnavailable) != want {
			t.Fatalf("HTTP %d unavailable=%v: %v", status, want, err)
		}
	}
	v.HTTP.Transport = originalRoundTrip(func(*http.Request) (*http.Response, error) { return nil, errors.New("temporary transport failure") })
	if _, err := v.originalKey(context.Background(), actor, actor+"#key", false); !errors.Is(err, ErrOriginalUnavailable) {
		t.Fatalf("transport unavailable: %v", err)
	}
}
