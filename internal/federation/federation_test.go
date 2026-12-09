package federation

import (
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestSignature(t *testing.T) {
	k, e := rsa.GenerateKey(rand.Reader, 2048)
	if e != nil {
		t.Fatal(e)
	}
	r, _ := http.NewRequest("POST", "https://relay.example/inbox?x=1", nil)
	b := []byte(`{"hello":1}`)
	now := time.Now()
	id := "https://remote.example/actor#main-key"
	if e = Sign(r, b, id, k, now); e != nil {
		t.Fatal(e)
	}
	if e = Verify(r, b, id, &k.PublicKey, now); e != nil {
		t.Fatal(e)
	}
	if Verify(r, []byte("tampered"), id, &k.PublicKey, now) == nil {
		t.Fatal("tamper accepted")
	}
	if Verify(r, b, id, &k.PublicKey, now.Add(10*time.Minute)) == nil {
		t.Fatal("old signature accepted")
	}
	r.URL.RawQuery = "x=2"
	if Verify(r, b, id, &k.PublicKey, now) == nil {
		t.Fatal("request target not bound")
	}
}
func TestSSRF(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "::1", "::ffff:127.0.0.1", "100.64.1.1", "64:ff9b::a00:1", "2002:a00:1::1", "192.0.2.1"} {
		if publicIP(netip.MustParseAddr(s)) {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"https://user@remote.example/", "http://remote.example/", "https://127.0.0.1/", "https://remote.example:8443/", "https://remote.example./"} {
		if _, e := URL(s); e == nil {
			t.Fatal(s)
		}
	}
	if !publicIP(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("public IP blocked")
	}
}
func TestPublicOnly(t *testing.T) {
	s := `{"id":"https://a.example/activity/1","type":"Create","actor":"https://a.example/u","to":["` + Public + `"],"object":{"id":"https://a.example/n/1","type":"Note","attributedTo":"https://a.example/u","to":"` + Public + `"}}`
	a, e := Parse([]byte(s))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.PublicNote(); e != nil {
		t.Fatal(e)
	}
	a, e = Parse([]byte(strings.Replace(s, `"to":["`+Public+`"]`, `"cc":["`+Public+`"]`, 1)))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = a.PublicNote(); e == nil {
		t.Fatal("unlisted accepted")
	}
}
