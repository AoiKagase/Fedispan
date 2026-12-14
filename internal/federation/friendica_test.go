package federation

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFriendicaSignedLength(t *testing.T) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	const id = "https://friend.example/friendica#main-key"
	now := time.Now()
	const body = "{}"
	r := httptest.NewRequest("POST", "https://relay.example/friendica/inbox", strings.NewReader(body))
	date := now.UTC().Format(http.TimeFormat)
	r.Header.Set("Date", date)
	r.Header.Set("Digest", digest([]byte(body)))
	text := fmt.Sprintf("(request-target): post /friendica/inbox\ndate: %s\ncontent-length: 2\ndigest: %s\nhost: relay.example", date, r.Header.Get("Digest"))
	h := sha256.Sum256([]byte(text))
	sig, err := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, h[:])
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Signature", fmt.Sprintf(`keyId="%s",algorithm="rsa-sha256",headers="(request-target) date content-length digest host",signature="%s"`, id, base64.StdEncoding.EncodeToString(sig)))
	if err = Verify(r, []byte(body), id, &k.PublicKey, now); err != nil {
		t.Fatal(err)
	}
	r.ContentLength = 3
	if _, err = Preflight(r, []byte(body), now); err == nil {
		t.Fatal("incorrect length")
	}
	r.ContentLength = 2
	r.Header.Set("Content-Length", "3")
	if _, err = Preflight(r, []byte(body), now); err == nil {
		t.Fatal("conflicting header")
	}
}

func TestFriendicaFixedVocabulary(t *testing.T) {
	terms := map[string]any{}
	for k, v := range friendicaContext {
		terms[k] = v
	}
	doc := map[string]any{"@context": []any{AS, "https://w3id.org/security/v1", terms}, "actor": "https://friend.example/friendica", "id": "https://friend.example/f", "type": "Follow", "object": "https://relay.example/friendica/actor", "instrument": map[string]any{"id": "https://friend.example/friendica", "type": "Application"}}
	parse := func() error { b, _ := json.Marshal(doc); _, err := Parse(b); return err }
	if err := parse(); err != nil {
		t.Fatal(err)
	}
	if _, err := originalRDF(t.Context(), doc); err != nil {
		t.Fatal(err)
	}
	testFriendicaOriginal(t, doc)
	doc["directMessage"] = true
	if parse() == nil {
		t.Fatal("direct message accepted")
	}
	delete(doc, "directMessage")
	terms["actor"] = "as:object"
	if parse() == nil {
		t.Fatal("alias accepted")
	}
	delete(terms, "actor")
	terms["litepub"] = "https://other.example/"
	if parse() == nil {
		t.Fatal("changed namespace accepted")
	}
}

func testFriendicaOriginal(t *testing.T, doc map[string]any) {
	t.Helper()
	const actor = "https://author.example/actor"
	const creator = actor + "#main-key"
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	v := originalTestVerifier(t, map[string]any{"id": actor, "publicKey": map[string]any{"id": creator, "owner": actor, "publicKeyPem": PublicPEM(k)}})
	message := originalCopy(doc)
	message["actor"] = actor
	message["id"] = "https://author.example/f"
	message["to"] = []any{"https://relay.example/friendica/actor"}
	now := time.Now()
	options := map[string]any{"@context": "https://w3id.org/identity/v1", "nonce": strings.Repeat("a", 64), "creator": creator, "created": now.UTC().Format(time.RFC3339)}
	hash := func(m map[string]any) string {
		rdf, e := originalRDF(t.Context(), m)
		if e != nil {
			t.Fatal(e)
		}
		return fmt.Sprintf("%x", sha256.Sum256(rdf))
	}
	sum := sha256.Sum256([]byte(hash(options) + hash(message)))
	sig, err := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	delete(options, "@context")
	options["type"] = "RsaSignature2017"
	options["signatureValue"] = base64.StdEncoding.EncodeToString(sig)
	message["signature"] = options
	if result, e := v.Verify(t.Context(), originalTestJSON(t, message), actor, now); e != nil || result.Status != "verified" {
		t.Fatal("signed Follow", e)
	}
	message["object"] = "https://relay.example/actor"
	if _, e := v.Verify(t.Context(), originalTestJSON(t, message), actor, now); e == nil {
		t.Fatal("modified target")
	}
}
