package federation

import "testing"

func TestRejectAmbiguousJSON(t *testing.T) {
	for _, body := range []string{
		`{"id":"https://remote.example/a","type":"Follow","actor":"https://remote.example/actor","actor":"https://other.example/actor","object":"https://fedispan.example/actor"}`,
		`{"id":"https://remote.example/a","type":"Create","actor":"https://remote.example/actor","object":{"id":"https://remote.example/n","id":"https://remote.example/other"}}`,
	} {
		if _, err := Parse([]byte(body)); err == nil {
			t.Fatal("ambiguous JSON accepted")
		}
	}
}
func FuzzParse(f *testing.F) {
	f.Add([]byte(`{"id":"https://remote.example/a","type":"Follow","actor":"https://remote.example/actor","object":"https://fedispan.example/actor"}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) <= 256<<10 {
			_, _ = Parse(b)
		}
	})
}
func FuzzSignatureParameters(f *testing.F) {
	f.Add(`keyId="https://remote.example/actor#key",algorithm="rsa-sha256"`)
	f.Fuzz(func(t *testing.T, s string) { _, _ = parseSignature(s) })
}
func FuzzURL(f *testing.F) {
	f.Add("https://remote.example/inbox")
	f.Fuzz(func(t *testing.T, s string) { _, _ = URL(s) })
}
