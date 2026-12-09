package federation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// strictJSON rejects duplicate names at every depth, including escaped names.
// No JSON-LD contexts are fetched or expanded as part of parsing.
func strictJSON(body []byte) error {
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	var value func(int) error
	value = func(depth int) error {
		if depth > 64 {
			return fmt.Errorf("JSON nesting limit exceeded")
		}
		token, err := d.Token()
		if err != nil {
			return err
		}
		delim, ok := token.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			seen := map[string]bool{}
			for d.More() {
				key, err := d.Token()
				if err != nil {
					return err
				}
				name, ok := key.(string)
				if !ok || seen[name] {
					return fmt.Errorf("duplicate or invalid JSON member")
				}
				for _, canonical := range strings.Fields("id type actor object attributedTo to cc bto bcc signature proof publicKey publicKeyPem owner controller assertionMethod verificationMethod inbox sharedInbox updated published formerType deleted atomUri") {
					if strings.EqualFold(name, canonical) && name != canonical {
						return fmt.Errorf("noncanonical JSON member casing")
					}
				}
				seen[name] = true
				if err := value(depth + 1); err != nil {
					return err
				}
			}
		case '[':
			for d.More() {
				if err := value(depth + 1); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("invalid JSON delimiter")
		}
		_, err = d.Token()
		return err
	}
	if err := value(0); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return fmt.Errorf("trailing JSON data")
	}
	return nil
}
