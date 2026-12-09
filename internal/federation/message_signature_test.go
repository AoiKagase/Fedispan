package federation

import (
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestMessageSignatureRoundTripAndTampering(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"type":"Follow"}`)
	now := time.Unix(1800000000, 0)
	r, err := http.NewRequest("POST", "https://remote.example/inbox", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", MediaType)
	id := "https://source.example/actor#key"
	if err := SignMessage(r, body, id, key, now); err != nil {
		t.Fatal(err)
	}
	if got, err := Preflight(r, body, now); err != nil || got != id {
		t.Fatal("preflight", got, err)
	}
	if err := Verify(r, body, id, &key.PublicKey, now); err != nil {
		t.Fatal(err)
	}
	if err := Verify(r, []byte("tampered"), id, &key.PublicKey, now); err == nil {
		t.Fatal("body tampering accepted")
	}
	r.URL.Path = "/other"
	if err := Verify(r, body, id, &key.PublicKey, now); err == nil {
		t.Fatal("target tampering accepted")
	}
	r.URL.Path = "/inbox"
	if err := Verify(r, body, id, &key.PublicKey, now.Add(6*time.Minute)); err == nil {
		t.Fatal("expired signature accepted")
	}
	r.Header.Add("Signature-Input", r.Header.Get("Signature-Input"))
	if _, err := Preflight(r, body, now); err == nil {
		t.Fatal("duplicate input accepted")
	}
}
func TestTruncatedSignatureDictionaryDoesNotPanic(t *testing.T) {
	r, _ := http.NewRequest("GET", "https://remote.example/actor", nil)
	r.Header.Set("Signature-Input", `sig1=("@method" "@target-uri");created=1800000000;keyid="https://source.example/actor#key";alg="rsa-v1_5-sha256"`)
	r.Header.Set("Signature", "sig1=:")
	if _, err := Preflight(r, nil, time.Unix(1800000000, 0)); err == nil {
		t.Fatal("truncated signature accepted")
	}
}

func FuzzMessageSignaturePreflight(f *testing.F) {
	f.Add(`sig1=("@method" "@target-uri");created=1800000000;keyid="https://source.example/actor#key";alg="rsa-v1_5-sha256"`, "sig1=:", "")
	f.Fuzz(func(t *testing.T, input, signature, contentDigest string) {
		if len(input) > 9000 || len(signature) > 5000 || len(contentDigest) > 1000 {
			return
		}
		r, _ := http.NewRequest("POST", "https://remote.example/inbox", nil)
		r.Header.Set("Signature-Input", input)
		r.Header.Set("Signature", signature)
		r.Header.Set("Content-Digest", contentDigest)
		_, _ = Preflight(r, []byte("test"), time.Unix(1800000000, 0))
	})
}
func TestMessageSignatureBase(t *testing.T) {
	r, _ := http.NewRequest("GET", "https://remote.example/actor?x=1", nil)
	input := `sig1=("@method" "@target-uri");created=1800000000;keyid="https://source.example/actor#key";alg="rsa-v1_5-sha256"`
	p, err := parseMessageInput(input)
	if err != nil {
		t.Fatal(err)
	}
	got, err := messageBase(r, p)
	want := "\"@method\": GET\n\"@target-uri\": https://remote.example/actor?x=1\n\"@signature-params\": (\"@method\" \"@target-uri\");created=1800000000;keyid=\"https://source.example/actor#key\";alg=\"rsa-v1_5-sha256\""
	if err != nil || got != want {
		t.Fatalf("base mismatch: %q %v", got, err)
	}
	for _, bad := range []string{input + `;created=1800000001`, strings.Replace(input, `"@target-uri"`, `"@method"`, 1), input + `,sig2=("@method")`} {
		if _, err := parseMessageInput(bad); err == nil {
			t.Fatal("ambiguous signature input accepted")
		}
	}
}
func FuzzMessageSignatureInput(f *testing.F) {
	f.Add(`sig1=("@method" "@target-uri");created=1800000000;keyid="https://source.example/actor#key";alg="rsa-v1_5-sha256"`)
	f.Fuzz(func(t *testing.T, s string) { _, _ = parseMessageInput(s) })
}
