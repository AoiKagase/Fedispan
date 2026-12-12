package federation

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	jcs "github.com/cyberphone/json-canonicalization/go/src/webpki.org/jsoncanonicalizer"
	"github.com/piprate/json-gold/ld"
)

var ErrOriginalUnsupported = errors.New("unsupported original signature")
var ErrOriginalUnavailable = errors.New("original signing key temporarily unavailable")
var ErrOriginalRDFLimit = errors.New("original RDF resource limit")

type OriginalVerification struct {
	Status  string
	Kind    string
	Expires time.Time
}
type OriginalVerifier struct {
	HTTP            *http.Client
	KeyID           string
	Key             *rsa.PrivateKey
	SignatureFormat string
}

//go:embed contexts/*.jsonld
var originalContexts embed.FS

// Only these immutable bundled contexts can be loaded. No remote JSON-LD I/O occurs.
// Public context sources: www.w3.org/ns/activitystreams, w3id.org/security/v1,
// github.com/web-payments/web-payments.org (contexts/identity-v1.jsonld), and
// github.com/w3c/vc-data-integrity (contexts/data-integrity/v2).
// JSON-gold v0.9.1 and cyberphone/json-canonicalization are Apache-2.0 Go
// implementations. The cryptographic operations use the Go standard library.
type originalLoader struct{}

func (originalLoader) LoadDocument(u string) (*ld.RemoteDocument, error) {
	names := map[string]string{"https://www.w3.org/ns/activitystreams": "activitystreams", "https://w3id.org/security/v1": "security-v1", "https://w3id.org/identity/v1": "identity-v1", "https://w3id.org/security/data-integrity/v2": "data-integrity-v2"}
	name, ok := names[u]
	if !ok {
		return nil, fmt.Errorf("unknown original context")
	}
	b, err := originalContexts.ReadFile("contexts/" + name + ".jsonld")
	if err != nil {
		return nil, err
	}
	var doc any
	if err = json.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	return &ld.RemoteDocument{DocumentURL: u, Document: doc}, nil
}

func originalMap(v any) (map[string]any, error) {
	m, ok := v.(map[string]any)
	if !ok || m == nil {
		return nil, fmt.Errorf("invalid original signature object")
	}
	return m, nil
}
func originalCopy(m map[string]any, omit ...string) map[string]any {
	n := map[string]any{}
	for k, v := range m {
		n[k] = v
	}
	for _, k := range omit {
		delete(n, k)
	}
	return n
}
func originalString(m map[string]any, k string) string { s, _ := m[k].(string); return s }

func originalDate(m map[string]any, now time.Time) (time.Time, error) {
	var expiry time.Time
	for _, name := range []string{"created", "expires"} {
		if value, ok := m[name]; ok {
			s, ok := value.(string)
			if !ok {
				return expiry, fmt.Errorf("invalid original date")
			}
			d, err := time.Parse(time.RFC3339Nano, s)
			if err != nil {
				return expiry, fmt.Errorf("invalid original date")
			}
			if name == "created" && d.After(now.Add(5*time.Minute)) {
				return expiry, fmt.Errorf("future original signature")
			}
			if name == "expires" {
				expiry = d
				if !d.After(now) {
					return expiry, fmt.Errorf("expired original signature")
				}
			}
		}
	}
	return expiry, nil
}

func (v OriginalVerifier) Verify(ctx context.Context, body []byte, actor string, now time.Time) (OriginalVerification, error) {
	none := OriginalVerification{Status: "none"}
	if len(body) > 256<<10 {
		return none, fmt.Errorf("original body too large")
	}
	if !utf8.Valid(body) {
		return none, fmt.Errorf("invalid original UTF-8")
	}
	if err := strictJSON(body); err != nil {
		return none, err
	}
	// Validate the raw document before encoding/json can replace malformed
	// Unicode escapes. Canonicalizing a decoded/re-encoded document alone would
	// let invalid raw bytes verify as a signed replacement-character document.
	if _, err := jcs.Transform(body); err != nil {
		return none, fmt.Errorf("invalid original canonical JSON")
	}
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil || doc == nil {
		return none, fmt.Errorf("invalid original document")
	}
	_, hasSig := doc["signature"]
	_, hasProof := doc["proof"]
	if !hasSig && !hasProof {
		return none, nil
	}
	if err := originalSemantics(ctx, doc); err != nil {
		return none, err
	}
	if _, err := URL(actor); err != nil {
		return none, err
	}
	if a := originalString(doc, "actor"); a != "" && a != actor {
		return none, fmt.Errorf("original actor mismatch")
	}
	result := OriginalVerification{Status: "verified"}
	setExpiry := func(d time.Time) {
		if !d.IsZero() && (result.Expires.IsZero() || d.Before(result.Expires)) {
			result.Expires = d
		}
	}
	if hasSig {
		sig, err := originalMap(doc["signature"])
		if err != nil {
			return none, err
		}
		if originalString(sig, "type") != "RsaSignature2017" {
			return none, ErrOriginalUnsupported
		}
		expiry, err := originalDate(sig, now)
		if err != nil {
			return none, err
		}
		setExpiry(expiry)
		key, err := v.originalKey(ctx, actor, originalString(sig, "creator"), false)
		if err != nil {
			return none, err
		}
		pub, err := ParsePublic(originalString(key, "publicKeyPem"))
		if err != nil {
			return none, err
		}
		options := originalCopy(sig, "type", "id", "signatureValue")
		options["@context"] = "https://w3id.org/identity/v1"
		a, err := originalRDF(ctx, options)
		if err != nil {
			return none, err
		}
		b, err := originalRDF(ctx, originalCopy(doc, "signature"))
		if err != nil {
			return none, err
		}
		ah, bh := sha256.Sum256(a), sha256.Sum256(b)
		hashed := sha256.Sum256([]byte(hex.EncodeToString(ah[:]) + hex.EncodeToString(bh[:])))
		signature, err := base64.StdEncoding.Strict().DecodeString(originalString(sig, "signatureValue"))
		if err != nil {
			return none, fmt.Errorf("invalid original signature encoding")
		}
		if err = rsa.VerifyPKCS1v15(pub, crypto.SHA256, hashed[:], signature); err != nil {
			return none, fmt.Errorf("invalid original RSA signature")
		}
		result.Kind = "RsaSignature2017"
	}
	if hasProof {
		proofs := []any{doc["proof"]}
		if a, ok := doc["proof"].([]any); ok {
			proofs = a
		}
		if len(proofs) == 0 || len(proofs) > 4 {
			return none, fmt.Errorf("invalid original proof count")
		}
		for _, p := range proofs {
			proof, err := originalMap(p)
			if err != nil {
				return none, err
			}
			if originalString(proof, "type") != "DataIntegrityProof" || originalString(proof, "cryptosuite") != "eddsa-jcs-2022" {
				return none, ErrOriginalUnsupported
			}
			if originalString(proof, "proofPurpose") != "assertionMethod" {
				return none, fmt.Errorf("invalid original proof purpose")
			}
			if _, ok := proof["previousProof"]; ok {
				return none, ErrOriginalUnsupported
			}
			expiry, err := originalDate(proof, now)
			if err != nil {
				return none, err
			}
			setExpiry(expiry)
			key, err := v.originalKey(ctx, actor, originalString(proof, "verificationMethod"), true)
			if err != nil {
				return none, err
			}
			if originalString(key, "type") != "Multikey" {
				return none, ErrOriginalUnsupported
			}
			pub, err := originalBase58(originalString(key, "publicKeyMultibase"))
			if err != nil || len(pub) != 34 || pub[0] != 0xed || pub[1] != 1 {
				return none, fmt.Errorf("invalid original Ed25519 multikey")
			}
			if proofContext, present := proof["@context"]; present {
				a, err := originalJCS(proofContext)
				if err != nil {
					return none, err
				}
				b, err := originalJCS(doc["@context"])
				if err != nil || string(a) != string(b) {
					return none, fmt.Errorf("original proof context mismatch")
				}
			}
			options := originalCopy(proof, "proofValue")
			options["@context"] = doc["@context"]
			a, err := originalJCS(options)
			if err != nil {
				return none, err
			}
			b, err := originalJCS(originalCopy(doc, "proof", "signature"))
			if err != nil {
				return none, err
			}
			ah, bh := sha256.Sum256(a), sha256.Sum256(b)
			message := append(ah[:], bh[:]...)
			signature, err := originalBase58(originalString(proof, "proofValue"))
			if err != nil || !ed25519.Verify(ed25519.PublicKey(pub[2:]), message, signature) {
				return none, fmt.Errorf("invalid original Ed25519 signature")
			}
		}
		if result.Kind != "" {
			result.Kind += "+"
		}
		result.Kind += "eddsa-jcs-2022"
	}
	return result, nil
}

func originalJCS(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return jcs.Transform(b)
}

func originalRDF(ctx context.Context, doc map[string]any) ([]byte, error) {
	// RDF canonicalization is synchronous. First expand with bounded input, then
	// bound the RDF graph before starting expensive blank-node permutations.
	if err := originalSemantics(ctx, doc); err != nil {
		return nil, err
	}
	nodes := 0
	var check func(any, int) error
	check = func(value any, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		nodes++
		if depth > 32 || nodes > 2048 {
			return ErrOriginalRDFLimit
		}
		switch x := value.(type) {
		case map[string]any:
			for k, val := range x {
				if k == "@context" {
					if err := originalContext(val); err != nil {
						return err
					}
					continue
				}
				if err := check(val, depth+1); err != nil {
					return err
				}
			}
		case []any:
			for _, val := range x {
				if err := check(val, depth+1); err != nil {
					return err
				}
			}
		case string:
			if strings.HasPrefix(x, "_:") {
				return fmt.Errorf("blank original RDF nodes unsupported")
			}
		}
		return nil
	}
	if err := check(doc, 0); err != nil {
		return nil, err
	}
	opts := ld.NewJsonLdOptions("")
	opts.Algorithm = "URDNA2015"
	opts.Format = "application/n-quads"
	opts.DocumentLoader = originalLoader{}
	opts.SafeMode = true
	expanded, err := ld.NewJsonLdProcessor().ToRDF(doc, opts)
	if err != nil {
		return nil, fmt.Errorf("original RDF expansion: %w", err)
	}
	nquads, ok := expanded.(string)
	if !ok || len(nquads) > 512<<10 || strings.Count(nquads, "\n") > 2048 {
		return nil, ErrOriginalRDFLimit
	}
	blankNodes := map[string]bool{}
	for _, id := range originalBlankNode.FindAllString(nquads, -1) {
		blankNodes[id] = true
	}
	if len(blankNodes) > 4 {
		return nil, ErrOriginalRDFLimit
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	opts.InputFormat = "application/n-quads"
	result, err := ld.NewJsonLdProcessor().Normalize(nquads, opts)
	if err != nil {
		return nil, fmt.Errorf("original RDF canonicalization: %w", err)
	}
	s, ok := result.(string)
	if !ok || len(s) > 512<<10 {
		return nil, ErrOriginalRDFLimit
	}
	return []byte(s), ctx.Err()
}

var originalBlankNode = regexp.MustCompile(`_:[A-Za-z0-9_]+`)

func originalContext(value any) error {
	switch x := value.(type) {
	case string:
		_, err := (originalLoader{}).LoadDocument(x)
		return err
	case []any:
		if len(x) > 8 {
			return fmt.Errorf("original context limit")
		}
		for _, v := range x {
			if _, nested := v.([]any); nested {
				return fmt.Errorf("nested original context arrays unsupported")
			}
			if err := originalContext(v); err != nil {
				return err
			}
		}
		return nil
	case map[string]any:
		return inlineOriginalContext(x)
	default:
		return fmt.Errorf("inline original contexts unsupported")
	}
}

func (v OriginalVerifier) originalKey(ctx context.Context, actor, keyID string, assertion bool) (map[string]any, error) {
	u, err := url.Parse(keyID)
	if err != nil || keyID == "" {
		return nil, fmt.Errorf("invalid original key ID")
	}
	u.Fragment = ""
	if _, err = URL(u.String()); err != nil {
		return nil, err
	}
	// Fetch the author document, never infer ownership from the key URL host.
	target, err := URL(actor)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", target.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", MediaType)
	if v.Key == nil {
		return nil, fmt.Errorf("original key fetch signing key required")
	}
	format := v.SignatureFormat
	if format == "" {
		format = "legacy"
	}
	if err = SignWithFormat(req, nil, v.KeyID, v.Key, time.Now(), format); err != nil {
		return nil, err
	}
	c := v.HTTP
	if c == nil {
		c = NewHTTPClient()
	}
	client := *c
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, ErrFetchLimited) {
			return nil, ErrFetchLimited
		}
		return nil, ErrOriginalUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 && resp.StatusCode <= 599 {
			return nil, ErrOriginalUnavailable
		}
		return nil, fmt.Errorf("original actor HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, (256<<10)+1))
	if err != nil || len(b) > 256<<10 {
		return nil, fmt.Errorf("original actor body limit")
	}
	if err = strictJSON(b); err != nil {
		return nil, err
	}
	var doc map[string]any
	if err = json.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	if originalString(doc, "id") != actor {
		return nil, fmt.Errorf("original actor ID mismatch")
	}
	field := "publicKey"
	owner := "owner"
	if assertion {
		field = "assertionMethod"
		owner = "controller"
	}
	values := []any{doc[field]}
	if a, ok := doc[field].([]any); ok {
		values = a
	}
	for _, value := range values {
		if s, ok := value.(string); ok && s == keyID && assertion {
			for _, candidate := range []string{"verificationMethod"} {
				entries := []any{doc[candidate]}
				if a, ok := doc[candidate].([]any); ok {
					entries = a
				}
				for _, entry := range entries {
					if m, ok := entry.(map[string]any); ok && originalString(m, "id") == keyID && originalString(m, owner) == actor {
						return m, nil
					}
				}
			}
		}
		if m, ok := value.(map[string]any); ok && originalString(m, "id") == keyID && originalString(m, owner) == actor {
			return m, nil
		}
	}
	return nil, fmt.Errorf("original key not authorized by author")
}

func originalBase58(s string) ([]byte, error) {
	if len(s) < 2 || len(s) > 128 || s[0] != 'z' {
		return nil, fmt.Errorf("invalid base58btc")
	}
	const alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	n := new(big.Int)
	for _, c := range s[1:] {
		i := strings.IndexRune(alphabet, c)
		if i < 0 {
			return nil, fmt.Errorf("invalid base58btc")
		}
		n.Mul(n, big.NewInt(58))
		n.Add(n, big.NewInt(int64(i)))
	}
	zeros := 0
	for _, c := range s[1:] {
		if c != '1' {
			break
		}
		zeros++
	}
	return append(make([]byte, zeros), n.Bytes()...), nil
}
