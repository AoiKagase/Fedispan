package federation

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"testing"
	"time"
)

func TestMastodonInlineContext(t *testing.T) {
	// ContextHelper's atom_uri, sensitive, and media focal_point definitions.
	good := map[string]any{"ostatus": "http://ostatus.org#", "atomUri": "ostatus:atomUri", "sensitive": "as:sensitive", "toot": "http://joinmastodon.org/ns#", "focalPoint": map[string]any{"@container": "@list", "@id": "toot:focalPoint"}}
	if err := originalContext(good); err != nil {
		t.Fatalf("known Mastodon definitions rejected: %v", err)
	}
	for _, bad := range []any{
		[]any{[]any{AS}},
		map[string]any{"actor": "https://evil.example/actor"},
		map[string]any{"sensitive": "https://evil.example/sensitive"},
		map[string]any{"toot": "https://evil.example/"},
		map[string]any{"@vocab": "https://evil.example/"},
		map[string]any{"focalPoint": map[string]any{"@container": "@set", "@id": "toot:focalPoint"}},
		map[string]any{"object": nil},
	} {
		if err := originalContext(bad); err == nil {
			t.Fatalf("unsafe context accepted: %#v", bad)
		}
	}
}

func TestMastodonInteractionPolicyContext(t *testing.T) {
	// NoteSerializer requests the entire interaction_policies extension, even
	// when canFeature is not used by that Note's payload.
	extensions := map[string]any{"gts": "https://gotosocial.org/ns#", "interactionPolicy": map[string]any{"@id": "gts:interactionPolicy", "@type": "@id"}, "canFeature": map[string]any{"@id": "https://w3id.org/fep/7aa9#canFeature", "@type": "@id"}, "canQuote": map[string]any{"@id": "gts:canQuote", "@type": "@id"}, "automaticApproval": map[string]any{"@id": "gts:automaticApproval", "@type": "@id"}, "manualApproval": map[string]any{"@id": "gts:manualApproval", "@type": "@id"}}
	if err := originalContext(extensions); err != nil {
		t.Fatal("Mastodon Note context rejected", err)
	}
}

func TestOriginalJCSRejectsUnsafeContextWithValidSignature(t *testing.T) {
	now := time.Now()
	actorID := "https://author.example/actor"
	keyID := actorID + "#ed25519"
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	v := originalTestVerifier(t, map[string]any{"id": actorID, "assertionMethod": []any{map[string]any{"id": keyID, "type": "Multikey", "controller": actorID, "publicKeyMultibase": originalEncode58(append([]byte{0xed, 1}, pub...))}}})
	for _, bad := range []any{
		[]any{AS, map[string]any{"actor": "https://evil.example/actor"}},
		"https://unknown.example/context",
		[]any{AS, map[string]any{"@base": "https://evil.example/"}},
	} {
		doc := map[string]any{"@context": bad, "id": actorID + "/activity", "actor": actorID, "type": "Create", "object": map[string]any{"id": actorID + "/note", "type": "Note", "to": []string{Public}}}
		proof := map[string]any{"type": "DataIntegrityProof", "cryptosuite": "eddsa-jcs-2022", "verificationMethod": keyID, "proofPurpose": "assertionMethod", "created": now.Format(time.RFC3339)}
		config := originalCopy(proof)
		config["@context"] = doc["@context"]
		a, _ := originalJCS(config)
		b, _ := originalJCS(doc)
		ah, bh := sha256.Sum256(a), sha256.Sum256(b)
		proof["proofValue"] = originalEncode58(ed25519.Sign(key, append(ah[:], bh[:]...)))
		doc["proof"] = proof
		if _, err := v.Verify(context.Background(), originalTestJSON(t, doc), actorID, now); err == nil {
			t.Fatalf("cryptographically valid unsafe context accepted: %#v", bad)
		}
	}
}

func TestParseRejectsCaseFoldedAuthorizationFields(t *testing.T) {
	for _, field := range []string{`"Actor":"https://evil.example/alice"`, `"OBJECT":"https://evil.example/note"`, `"To":["https://www.w3.org/ns/activitystreams#Public"]`} {
		body := []byte(`{"id":"https://author.example/activity","actor":"https://author.example/alice","type":"Create","object":"https://author.example/note",` + field + `}`)
		if _, err := Parse(body); err == nil {
			t.Fatalf("case alias accepted: %s", body)
		}
	}
}

func TestOriginalRDFRequiresActivityStreamsMeaning(t *testing.T) {
	// Without AS, raw actor/object/to fields have no signed RDF meaning.
	for _, c := range []any{nil, "https://w3id.org/security/v1", []any{"https://w3id.org/identity/v1"}} {
		doc := map[string]any{"actor": "https://author.example/actor", "type": "Create", "object": "https://author.example/note", "to": []string{Public}}
		if c != nil {
			doc["@context"] = c
		}
		if _, err := originalRDF(context.Background(), doc); err == nil {
			t.Fatalf("unbound authorization fields accepted: %#v", c)
		}
	}
}

func TestMastodonDeleteActivityFragmentID(t *testing.T) {
	body := []byte(`{"@context":["https://www.w3.org/ns/activitystreams",{"ostatus":"http://ostatus.org#","atomUri":"ostatus:atomUri"}],"id":"https://author.example/users/alice/statuses/1#delete","type":"Delete","actor":"https://author.example/users/alice","to":["https://www.w3.org/ns/activitystreams#Public"],"object":{"id":"https://author.example/users/alice/statuses/1","type":"Tombstone","atomUri":"tag:author.example,2026-12-09:objectId=1:objectType=Status"}}`)
	if _, err := Parse(body); err != nil {
		t.Fatal("Mastodon DeleteNoteSerializer ID rejected", err)
	}
	// Permitting identifiers never permits fragment-bearing fetch URLs.
	if _, err := URL("https://author.example/users/alice/statuses/1#delete"); err == nil {
		t.Fatal("fetch URL policy weakened")
	}
}

func TestUnsignedActivityCannotRedefinePublicAudience(t *testing.T) {
	body := []byte(`{"@context":["https://www.w3.org/ns/activitystreams",{"to":"https://evil.example/private"}],"id":"https://author.example/create","actor":"https://author.example/alice","type":"Create","to":["https://www.w3.org/ns/activitystreams#Public"],"object":{"id":"https://author.example/note","type":"Note","attributedTo":"https://author.example/alice","to":["https://www.w3.org/ns/activitystreams#Public"]}}`)
	if _, err := Parse(body); err == nil {
		t.Fatal("unsigned context redefined public addressing")
	}
}

func TestElythiaKnownSenderDefinitions(t *testing.T) {
	// types.go's sending context differs from InboxCompactContext. These are
	// the sender-specific definitions; shared Misskey terms are tested above.
	definitions := map[string]any{"schema": "http://schema.org/", "Key": "https://w3id.org/security/v1#Key", "Hashtag": AS + "#Hashtag", "sensitive": AS + "#sensitive", "quoteUrl": "https://misskey-hub.net/ns#quoteUrl", "_misskey_talk": "misskey:_misskey_talk", "_misskey_canChat": "misskey:_misskey_canChat", "QuoteRequest": "https://w3id.org/fep/044f#QuoteRequest", "QuoteAuthorization": "https://w3id.org/fep/044f#QuoteAuthorization"}
	if err := originalContext(definitions); err != nil {
		t.Fatal("known Elythia sending definitions rejected", err)
	}
	definitions["schema"] = "https://evil.example/"
	if err := originalContext(definitions); err == nil {
		t.Fatal("Elythia prefix remapping accepted")
	}
}
