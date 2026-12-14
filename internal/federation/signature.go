package federation

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net/http"
	"strings"
	"time"
)

func digest(body []byte) string {
	h := sha256.Sum256(body)
	return "SHA-256=" + base64.StdEncoding.EncodeToString(h[:])
}
func PublicPEM(k *rsa.PrivateKey) string {
	b, _ := x509.MarshalPKIXPublicKey(&k.PublicKey)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: b}))
}
func ParsePublic(s string) (*rsa.PublicKey, error) {
	b, _ := pem.Decode([]byte(s))
	if b == nil {
		return nil, fmt.Errorf("bad PEM")
	}
	var k *rsa.PublicKey
	if p, e := x509.ParsePKIXPublicKey(b.Bytes); e == nil {
		k, _ = p.(*rsa.PublicKey)
	} else {
		k, _ = x509.ParsePKCS1PublicKey(b.Bytes)
	}
	if k == nil || k.N.BitLen() < 2048 || k.N.BitLen() > 8192 || k.E < 3 {
		return nil, fmt.Errorf("unsupported RSA key")
	}
	return k, nil
}
func signingString(r *http.Request, names []string) (string, error) {
	parts := make([]string, 0, len(names))
	seen := map[string]bool{}
	for _, n := range names {
		if seen[n] {
			return "", fmt.Errorf("duplicate signed header")
		}
		seen[n] = true
		var v string
		switch n {
		case "(request-target)":
			v = strings.ToLower(r.Method) + " " + r.URL.RequestURI()
		case "host":
			v = r.Host
			if v == "" {
				v = r.URL.Host
			}
		case "date", "digest", "content-type", "accept":
			vals := r.Header.Values(n)
			if len(vals) != 1 {
				return "", fmt.Errorf("missing or repeated signed header")
			}
			v = vals[0]
		case "content-length":
			v = fmt.Sprint(r.ContentLength)
			if r.ContentLength < 0 || len(r.TransferEncoding) != 0 || len(r.Header.Values(n)) > 1 || len(r.Header.Values(n)) == 1 && r.Header.Get(n) != v {
				return "", fmt.Errorf("invalid signed length")
			}
		default:
			return "", fmt.Errorf("unsupported signed header %s", n)
		}
		if v == "" || strings.ContainsAny(v, "\r\n") {
			return "", fmt.Errorf("invalid header")
		}
		parts = append(parts, n+": "+v)
	}
	return strings.Join(parts, "\n"), nil
}
func Sign(r *http.Request, body []byte, keyID string, key *rsa.PrivateKey, now time.Time) error {
	r.Header.Set("Date", now.UTC().Format(http.TimeFormat))
	names := []string{"(request-target)", "host", "date"}
	if r.Method == "POST" {
		r.Header.Set("Digest", digest(body))
		names = append(names, "digest")
	}
	s, e := signingString(r, names)
	if e != nil {
		return e
	}
	h := sha256.Sum256([]byte(s))
	sig, e := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, h[:])
	if e != nil {
		return e
	}
	r.Header.Set("Signature", fmt.Sprintf(`keyId="%s",algorithm="rsa-sha256",headers="%s",signature="%s"`, keyID, strings.Join(names, " "), base64.StdEncoding.EncodeToString(sig)))
	return nil
}

// Strict quoted-parameter parser for draft-cavage signatures, not RFC 9421.
func parseSignature(s string) (map[string]string, error) {
	m := map[string]string{}
	if len(s) > 8192 {
		return nil, fmt.Errorf("signature too large")
	}
	for s != "" {
		s = strings.TrimSpace(s)
		i := strings.IndexByte(s, '=')
		if i < 1 {
			return nil, fmt.Errorf("bad signature")
		}
		n := strings.TrimSpace(s[:i])
		s = strings.TrimSpace(s[i+1:])
		if len(s) < 2 || s[0] != '"' {
			return nil, fmt.Errorf("bad signature quote")
		}
		s = s[1:]
		j := strings.IndexByte(s, '"')
		if j < 0 || strings.ContainsAny(s[:j], "\\\r\n") {
			return nil, fmt.Errorf("bad signature value")
		}
		if _, ok := m[n]; ok {
			return nil, fmt.Errorf("duplicate signature field")
		}
		m[n] = s[:j]
		s = strings.TrimSpace(s[j+1:])
		if s == "" {
			break
		}
		if s[0] != ',' {
			return nil, fmt.Errorf("bad signature separator")
		}
		s = strings.TrimSpace(s[1:])
		if s == "" {
			return nil, fmt.Errorf("trailing comma")
		}
	}
	return m, nil
}

// Preflight verifies cheap body/date/header conditions before any network fetch.
func Preflight(r *http.Request, body []byte, now time.Time) (string, error) {
	if len(r.Header.Values("Signature-Input")) > 0 {
		p, err := preflightMessage(r, body, now)
		return p.keyID, err
	}
	if len(r.Header.Values("Signature")) != 1 {
		return "", fmt.Errorf("signature required")
	}
	m, e := parseSignature(r.Header.Get("Signature"))
	if e != nil {
		return "", e
	}
	if m["algorithm"] != "rsa-sha256" && m["algorithm"] != "hs2019" {
		return "", fmt.Errorf("unsupported algorithm")
	}
	if m["keyId"] == "" || m["signature"] == "" {
		return "", fmt.Errorf("missing key or signature")
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Digest")), []byte(digest(body))) != 1 {
		return "", fmt.Errorf("invalid digest")
	}
	d, e := http.ParseTime(r.Header.Get("Date"))
	if e != nil || d.Before(now.Add(-5*time.Minute)) || d.After(now.Add(5*time.Minute)) {
		return "", fmt.Errorf("stale signature")
	}
	names := strings.Fields(m["headers"])
	for _, name := range names {
		if name == "content-length" && r.ContentLength != int64(len(body)) {
			return "", fmt.Errorf("signed length mismatch")
		}
	}
	for _, req := range []string{"(request-target)", "host", "date", "digest"} {
		found := false
		for _, n := range names {
			if n == req {
				found = true
			}
		}
		if !found {
			return "", fmt.Errorf("missing signed %s", req)
		}
	}
	if _, e = signingString(r, names); e != nil {
		return "", e
	}
	return m["keyId"], nil
}
func Verify(r *http.Request, body []byte, expectedKeyID string, key *rsa.PublicKey, now time.Time) error {
	if len(r.Header.Values("Signature-Input")) > 0 {
		return verifyMessage(r, body, expectedKeyID, key, now)
	}
	id, e := Preflight(r, body, now)
	if e != nil {
		return e
	}
	if id != expectedKeyID {
		return fmt.Errorf("key ID mismatch")
	}
	m, _ := parseSignature(r.Header.Get("Signature"))
	s, e := signingString(r, strings.Fields(m["headers"]))
	if e != nil {
		return e
	}
	b, e := base64.StdEncoding.DecodeString(m["signature"])
	if e != nil {
		return e
	}
	h := sha256.Sum256([]byte(s))
	return rsa.VerifyPKCS1v15(key, crypto.SHA256, h[:], b)
}
