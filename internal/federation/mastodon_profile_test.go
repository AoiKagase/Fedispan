package federation

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/piprate/json-gold/ld"
)

// Sign through the library's independent JSON-LD normalization entry point,
// without using FediSpan's context policy/canonicalization/signature verifier.
// This is a serializer-profile regression, not a cross-implementation test.
func signMastodonProfile(t *testing.T, doc map[string]any, key *rsa.PrivateKey, actor string) []byte {
	t.Helper()
	opts := ld.NewJsonLdOptions("")
	opts.Algorithm = "URDNA2015"
	opts.Format = "application/n-quads"
	opts.DocumentLoader = originalLoader{}
	normalize := func(v any) [32]byte {
		var decoded any
		if err := json.Unmarshal(originalTestJSON(t, v), &decoded); err != nil {
			t.Fatal(err)
		}
		out, err := ld.NewJsonLdProcessor().Normalize(decoded, opts)
		if err != nil {
			t.Fatal(err)
		}
		return sha256.Sum256([]byte(out.(string)))
	}
	created := time.Now().UTC().Format(time.RFC3339)
	a := normalize(map[string]any{"@context": "https://w3id.org/identity/v1", "creator": actor + "#main-key", "created": created})
	b := normalize(doc)
	h := sha256.Sum256([]byte(hex.EncodeToString(a[:]) + hex.EncodeToString(b[:])))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, h[:])
	if err != nil {
		t.Fatal(err)
	}
	doc["signature"] = map[string]any{"type": "RsaSignature2017", "creator": actor + "#main-key", "created": created, "signatureValue": base64.StdEncoding.EncodeToString(sig)}
	return originalTestJSON(t, doc)
}

func TestMastodonSignedSerializerProfiles(t *testing.T) {
	actor := "https://author.example/actor"
	id := "https://author.example/statuses/1"
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	v := originalTestVerifier(t, map[string]any{"id": actor, "publicKey": map[string]any{"id": actor + "#main-key", "owner": actor, "publicKeyPem": PublicPEM(key)}})
	extensions := map[string]any{"ostatus": "http://ostatus.org#", "atomUri": "ostatus:atomUri", "inReplyToAtomUri": "ostatus:inReplyToAtomUri", "conversation": "ostatus:conversation", "sensitive": "as:sensitive", "toot": "http://joinmastodon.org/ns#", "votersCount": "toot:votersCount", "quoteUri": "http://fedibird.com/ns#quoteUri", "_misskey_quote": "https://misskey-hub.net/ns#_misskey_quote", "quote": map[string]any{"@id": "https://w3id.org/fep/044f#quote", "@type": "@id"}, "quoteAuthorization": map[string]any{"@id": "https://w3id.org/fep/044f#quoteAuthorization", "@type": "@id"}, "gts": "https://gotosocial.org/ns#", "interactionPolicy": map[string]any{"@id": "gts:interactionPolicy", "@type": "@id"}, "canFeature": map[string]any{"@id": "https://w3id.org/fep/7aa9#canFeature", "@type": "@id"}, "canQuote": map[string]any{"@id": "gts:canQuote", "@type": "@id"}, "automaticApproval": map[string]any{"@id": "gts:automaticApproval", "@type": "@id"}, "manualApproval": map[string]any{"@id": "gts:manualApproval", "@type": "@id"}}
	note := map[string]any{"id": id, "type": "Note", "attributedTo": actor, "to": []string{Public}, "cc": []string{actor + "/followers"}, "content": "<p>serializer profile example</p>", "summary": nil, "inReplyTo": nil, "sensitive": false, "published": "2026-12-09T00:00:00Z", "atomUri": "tag:author.example,2026-12-09:objectId=1:objectType=Status", "interactionPolicy": map[string]any{"canQuote": map[string]any{"automaticApproval": []string{Public}}}, "replies": map[string]any{"id": id + "/replies", "type": "Collection", "first": map[string]any{"id": id + "/replies?page=true", "type": "CollectionPage", "partOf": id + "/replies", "items": []string{}}}, "likes": map[string]any{"id": id + "/likes", "type": "Collection", "totalItems": 0}, "shares": map[string]any{"id": id + "/shares", "type": "Collection", "totalItems": 0}, "attachment": []any{}, "tag": []any{}}
	for _, kind := range []string{"Create", "Update", "Delete", "Announce", "Undo"} {
		t.Run(kind, func(t *testing.T) {
			doc := map[string]any{"@context": []any{AS, "https://w3id.org/security/v1", extensions}, "id": id + "/" + kind, "type": kind, "actor": actor, "to": []string{Public}, "object": note}
			switch kind {
			case "Update":
				note["updated"] = "2026-12-09T00:01:00Z"
			case "Delete":
				doc["id"] = id + "#delete"
				doc["object"] = map[string]any{"id": id, "type": "Tombstone", "atomUri": note["atomUri"]}
			case "Announce":
				doc["object"] = id
			case "Undo":
				doc["object"] = map[string]any{"id": id + "/Announce", "type": "Announce", "actor": actor, "object": id, "to": []string{Public}}
			}
			body := signMastodonProfile(t, doc, key, actor)
			act, err := Parse(body)
			if err != nil {
				t.Fatal(err)
			}
			result, err := v.Verify(context.Background(), body, actor, time.Now())
			if err != nil || result.Status != "verified" {
				t.Fatalf("%s signature: %+v %v", kind, result, err)
			}
			if act.Type != kind {
				t.Fatal("parsed activity type differs from signature profile")
			}
		})
	}
}

func TestInlineVocabularyHasExpectedRDFMeaning(t *testing.T) {
	doc := map[string]any{"@context": []any{AS, map[string]any{"ostatus": "http://ostatus.org#", "atomUri": "ostatus:atomUri", "sensitive": "as:sensitive"}}, "id": "https://author.example/note", "type": "Note", "atomUri": "tag:author.example,2026-12-09:one", "sensitive": true}
	result, err := originalRDF(context.Background(), doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		`<https://author.example/note> <http://ostatus.org#atomUri> "tag:author.example,2026-12-09:one" .`,
		`<https://author.example/note> <https://www.w3.org/ns/activitystreams#sensitive> "true"^^<http://www.w3.org/2001/XMLSchema#boolean> .`,
		`<https://author.example/note> <http://www.w3.org/1999/02/22-rdf-syntax-ns#type> <https://www.w3.org/ns/activitystreams#Note> .`,
	} {
		if !strings.Contains(string(result), line+"\n") {
			t.Fatalf("RDF meaning missing %s in %s", line, result)
		}
	}
}

func BenchmarkMastodonRDFProfile(b *testing.B) {
	doc := map[string]any{"@context": []any{AS, map[string]any{"ostatus": "http://ostatus.org#", "atomUri": "ostatus:atomUri", "sensitive": "as:sensitive"}}, "id": "https://author.example/note", "type": "Note", "atomUri": "tag:author.example,2026-12-09:one", "sensitive": true, "content": "<p>benchmark</p>"}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := originalRDF(context.Background(), doc); err != nil {
			b.Fatal(err)
		}
	}
}

func FuzzOriginalContextPolicy(f *testing.F) {
	f.Add(`{"@context":["https://www.w3.org/ns/activitystreams",{"ostatus":"http://ostatus.org#","atomUri":"ostatus:atomUri"}],"id":"https://author.example/n","type":"Note","atomUri":"tag:author.example,2026-12-09:one"}`)
	f.Add(`{"@context":{"actor":"https://evil.example/actor"}}`)
	f.Fuzz(func(t *testing.T, body string) {
		if len(body) > 16384 || strictJSON([]byte(body)) != nil {
			return
		}
		var doc map[string]any
		if json.Unmarshal([]byte(body), &doc) != nil || doc == nil {
			return
		}
		// No keys/network. Exercise both the shared policy and bounded RDF path.
		if originalSemantics(context.Background(), doc) == nil {
			_, _ = originalRDF(context.Background(), doc)
		}
	})
}
