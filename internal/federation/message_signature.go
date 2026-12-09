package federation

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// This is a deliberately bounded RFC 9421 request profile: one signature,
// RSA, no component parameters, and an authenticated full request target.
// Unsupported profiles fail closed; Legacy fallback is never attempted.
type messageInput struct {
	label, params, keyID, algorithm string
	created, expires                int64
	hasCreated, hasExpires          bool
	components                      []string
}

func sfQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
func sfString(s string) (string, int, error) {
	if len(s) < 2 || s[0] != '"' {
		return "", 0, fmt.Errorf("expected structured string")
	}
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			return b.String(), i + 1, nil
		}
		if c < 0x20 || c > 0x7e {
			return "", 0, fmt.Errorf("invalid structured string")
		}
		if c == '\\' {
			i++
			if i >= len(s) || (s[i] != '\\' && s[i] != '"') {
				return "", 0, fmt.Errorf("invalid structured escape")
			}
			c = s[i]
		}
		b.WriteByte(c)
	}
	return "", 0, fmt.Errorf("unterminated structured string")
}
func sfKey(s string) bool {
	if s == "" || !(s[0] >= 'a' && s[0] <= 'z' || s[0] == '*') {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.ContainsRune("_.*-", c)) {
			return false
		}
	}
	return true
}
func parseMessageInput(s string) (messageInput, error) {
	var p messageInput
	bad := func() (messageInput, error) { return p, fmt.Errorf("unsupported or ambiguous message signature input") }
	if len(s) > 8192 || strings.ContainsAny(s, "\r\n") {
		return bad()
	}
	s = strings.TrimSpace(s)
	i := strings.IndexByte(s, '=')
	if i < 1 || !sfKey(s[:i]) {
		return bad()
	}
	p.label = s[:i]
	s = s[i+1:]
	if !strings.HasPrefix(s, "(") {
		return bad()
	}
	s = s[1:]
	seen := map[string]bool{}
	var canonical []string
	for {
		s = strings.TrimLeft(s, " ")
		if strings.HasPrefix(s, ")") {
			s = s[1:]
			break
		}
		name, n, err := sfString(s)
		if err != nil || seen[name] || len(p.components) >= 16 {
			return bad()
		}
		seen[name] = true
		p.components = append(p.components, name)
		canonical = append(canonical, sfQuote(name))
		s = s[n:]
		if s == "" || s[0] != ' ' && s[0] != ')' {
			return bad()
		}
	}
	if len(canonical) == 0 {
		return bad()
	}
	p.params = "(" + strings.Join(canonical, " ") + ")"
	parameters := map[string]bool{}
	for s != "" {
		if s[0] != ';' {
			return bad()
		}
		s = strings.TrimLeft(s[1:], " ")
		eq := strings.IndexByte(s, '=')
		if eq < 1 {
			return bad()
		}
		name := s[:eq]
		if !sfKey(name) || parameters[name] {
			return bad()
		}
		parameters[name] = true
		s = s[eq+1:]
		switch name {
		case "keyid", "alg", "nonce", "tag":
			value, n, err := sfString(s)
			if err != nil {
				return bad()
			}
			s = s[n:]
			p.params += ";" + name + "=" + sfQuote(value)
			if name == "keyid" {
				p.keyID = value
			}
			if name == "alg" {
				p.algorithm = value
			}
		case "created", "expires":
			end := strings.IndexByte(s, ';')
			if end < 0 {
				end = len(s)
			}
			value := s[:end]
			if len(value) == 0 || len(value) > 15 {
				return bad()
			}
			for _, digit := range value {
				if digit < '0' || digit > '9' {
					return bad()
				}
			}
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil || n < 0 {
				return bad()
			}
			s = s[end:]
			p.params += ";" + name + "=" + strconv.FormatInt(n, 10)
			if name == "created" {
				p.created = n
				p.hasCreated = true
			} else {
				p.expires = n
				p.hasExpires = true
			}
		default:
			return bad()
		}
	}
	return p, nil
}
func messageBase(r *http.Request, p messageInput) (string, error) {
	if r.URL.Scheme != "" && r.URL.Scheme != "https" {
		return "", fmt.Errorf("HTTPS target required")
	}
	authority := r.Host
	if authority == "" {
		authority = r.URL.Host
	}
	if authority == "" || strings.ContainsAny(authority, "\r\n") {
		return "", fmt.Errorf("invalid authority")
	}
	authority = strings.ToLower(authority)
	var lines []string
	for _, component := range p.components {
		var value string
		switch component {
		case "@method":
			value = r.Method
		case "@target-uri":
			value = "https://" + authority + r.URL.RequestURI()
		case "@authority":
			value = authority
		case "@scheme":
			value = "https"
		case "@path":
			value = r.URL.EscapedPath()
			if value == "" {
				value = "/"
			}
		case "@query":
			value = "?" + r.URL.RawQuery
		case "content-digest", "content-type", "date":
			values := r.Header.Values(component)
			if len(values) != 1 {
				return "", fmt.Errorf("missing or repeated covered header")
			}
			value = strings.Trim(values[0], " \t")
		default:
			return "", fmt.Errorf("unsupported covered component")
		}
		if value == "" || strings.ContainsAny(value, "\r\n") {
			return "", fmt.Errorf("invalid covered value")
		}
		lines = append(lines, sfQuote(component)+": "+value)
	}
	lines = append(lines, `"@signature-params": `+p.params)
	return strings.Join(lines, "\n"), nil
}
func preflightMessage(r *http.Request, body []byte, now time.Time) (messageInput, error) {
	var p messageInput
	if len(r.Header.Values("Signature-Input")) != 1 || len(r.Header.Values("Signature")) != 1 {
		return p, fmt.Errorf("one message signature required")
	}
	var err error
	p, err = parseMessageInput(r.Header.Get("Signature-Input"))
	if err != nil {
		return p, err
	}
	if p.keyID == "" || !p.hasCreated || p.created < now.Add(-5*time.Minute).Unix() || p.created > now.Add(5*time.Minute).Unix() {
		return p, fmt.Errorf("missing key or stale message signature")
	}
	if p.algorithm != "rsa-v1_5-sha256" && p.algorithm != "rsa-pss-sha512" {
		return p, fmt.Errorf("unsupported message signature algorithm")
	}
	if p.hasExpires && (p.expires < now.Unix() || p.expires < p.created || p.expires-p.created > 300) {
		return p, fmt.Errorf("invalid signature expiry")
	}
	covered := map[string]bool{}
	for _, name := range p.components {
		covered[name] = true
	}
	if !covered["@method"] || !(covered["@target-uri"] || covered["@authority"] && covered["@path"] && (r.URL.RawQuery == "" && !r.URL.ForceQuery || covered["@query"])) {
		return p, fmt.Errorf("full request target must be signed")
	}
	if r.Method == "POST" {
		if !covered["content-digest"] || len(r.Header.Values("Content-Digest")) != 1 {
			return p, fmt.Errorf("covered content digest required")
		}
		hash := sha256.Sum256(body)
		want := "sha-256=:" + base64.StdEncoding.EncodeToString(hash[:]) + ":"
		if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(r.Header.Get("Content-Digest"))), []byte(want)) != 1 {
			return p, fmt.Errorf("invalid content digest")
		}
	}
	if _, err := messageBase(r, p); err != nil {
		return p, err
	}
	if _, err := messageSignatureBytes(r, p.label); err != nil {
		return p, err
	}
	return p, nil
}
func messageSignatureBytes(r *http.Request, label string) ([]byte, error) {
	s := strings.TrimSpace(r.Header.Get("Signature"))
	prefix := label + "=:"
	if len(s) > 4096 || len(s) < len(prefix)+1 || !strings.HasPrefix(s, prefix) || !strings.HasSuffix(s, ":") {
		return nil, fmt.Errorf("invalid signature dictionary")
	}
	b, err := base64.StdEncoding.Strict().DecodeString(s[len(prefix) : len(s)-1])
	if err != nil || len(b) < 256 || len(b) > 1024 {
		return nil, fmt.Errorf("invalid RSA signature bytes")
	}
	return b, nil
}
func verifyMessage(r *http.Request, body []byte, keyID string, key *rsa.PublicKey, now time.Time) error {
	p, err := preflightMessage(r, body, now)
	if err != nil {
		return err
	}
	if p.keyID != keyID {
		return fmt.Errorf("key ID mismatch")
	}
	base, err := messageBase(r, p)
	if err != nil {
		return err
	}
	signature, err := messageSignatureBytes(r, p.label)
	if err != nil {
		return err
	}
	if p.algorithm == "rsa-pss-sha512" {
		hash := sha512.Sum512([]byte(base))
		return rsa.VerifyPSS(key, crypto.SHA512, hash[:], signature, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: crypto.SHA512})
	}
	hash := sha256.Sum256([]byte(base))
	return rsa.VerifyPKCS1v15(key, crypto.SHA256, hash[:], signature)
}
func SignMessage(r *http.Request, body []byte, keyID string, key *rsa.PrivateKey, now time.Time) error {
	if strings.ContainsAny(keyID, "\r\n") {
		return fmt.Errorf("invalid key ID")
	}
	components := []string{"@method", "@target-uri"}
	if r.Method == "POST" {
		hash := sha256.Sum256(body)
		r.Header.Set("Content-Digest", "sha-256=:"+base64.StdEncoding.EncodeToString(hash[:])+":")
		components = append(components, "content-digest")
	}
	if r.Header.Get("Content-Type") != "" {
		components = append(components, "content-type")
	}
	quoted := make([]string, len(components))
	for i, c := range components {
		quoted[i] = sfQuote(c)
	}
	input := "sig1=(" + strings.Join(quoted, " ") + ");created=" + strconv.FormatInt(now.Unix(), 10) + ";expires=" + strconv.FormatInt(now.Add(5*time.Minute).Unix(), 10) + ";keyid=" + sfQuote(keyID) + `;alg="rsa-v1_5-sha256"`
	p, err := parseMessageInput(input)
	if err != nil {
		return err
	}
	base, err := messageBase(r, p)
	if err != nil {
		return err
	}
	hash := sha256.Sum256([]byte(base))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, hash[:])
	if err != nil {
		return err
	}
	r.Header.Del("Digest")
	r.Header.Set("Signature-Input", input)
	r.Header.Set("Signature", "sig1=:"+base64.StdEncoding.EncodeToString(signature)+":")
	return nil
}
func SignWithFormat(r *http.Request, body []byte, keyID string, key *rsa.PrivateKey, now time.Time, format string) error {
	if format == "rfc9421" {
		return SignMessage(r, body, keyID, key, now)
	}
	if format != "" && format != "legacy" {
		return fmt.Errorf("unknown signature format")
	}
	r.Header.Del("Signature-Input")
	r.Header.Del("Content-Digest")
	return Sign(r, body, keyID, key, now)
}
