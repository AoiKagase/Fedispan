package federation

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// NoteFingerprint is a conservative content comparison, not a signature or RDF
// semantic hash. Number spellings and fields remain exact; proof wrappers do not.
func NoteFingerprint(raw json.RawMessage) (string, error) {
	var object map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&object); err != nil {
		return "", err
	}
	for _, key := range []string{"@context", "signature", "proof"} {
		delete(object, key)
	}
	encoded, err := json.Marshal(object)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}
