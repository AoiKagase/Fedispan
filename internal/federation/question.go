package federation

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// PollEvidence contains hashes and aggregate counters, never choice text or
// voter identities. Revision ordering is separate from the author's timestamp.
type PollEvidence struct {
	Shape    string
	Votes    []int64
	Voters   int64
	Closed   bool
	Deadline string
}

const MaxPollCount int64 = 1<<53 - 1

func questionPrivacy(doc any, envelope bool) error {
	nodes := 0
	var walk func(any, int, string, bool) error
	walk = func(v any, depth int, path string, choice bool) error {
		nodes++
		if nodes > 2048 || depth > 32 {
			return fmt.Errorf("Question complexity limit")
		}
		switch x := v.(type) {
		case map[string]any:
			root := path == "" || envelope && path == "object"
			if !root && !choice {
				if _, ok := x["actor"]; ok {
					return fmt.Errorf("embedded voter/activity unsupported")
				}
				if _, ok := x["attributedTo"]; ok {
					return fmt.Errorf("embedded attribution unsupported")
				}
				if value, present := x["type"]; present && value != nil {
					kind, ok := value.(string)
					if !ok {
						return fmt.Errorf("embedded type unsupported")
					}
					switch kind {
					case "Note", "Question", "Person", "Service", "Application", "Group", "Organization", "Actor", "Create", "Update", "Announce", "Vote":
						return fmt.Errorf("embedded voter/activity unsupported")
					}
				}
			}
			for key, value := range x {
				if key == "@context" {
					if err := originalContext(value); err != nil {
						return err
					}
					continue
				}
				lower := strings.ToLower(key)
				if strings.Contains(lower, "voter") && lower != "voterscount" || strings.Contains(lower, "voted") || lower == "ownvotes" || lower == "myvote" || lower == "votes" {
					return fmt.Errorf("voter information unsupported")
				}
				if lower == "voterscount" && value != nil {
					if _, err := pollCount(value); err != nil {
						return err
					}
				}
				if lower == "items" || lower == "ordereditems" || lower == "members" {
					if value != nil {
						values, ok := value.([]any)
						if !ok || len(values) != 0 {
							return fmt.Errorf("embedded collection members unsupported")
						}
					}
				}
				child := key
				if path != "" {
					child = path + "." + key
				}
				isChoices := root && (!envelope || path == "object") && (key == "oneOf" || key == "anyOf")
				if err := walk(value, depth+1, child, isChoices); err != nil {
					return err
				}
			}
		case []any:
			for _, value := range x {
				if err := walk(value, depth+1, path+"[]", choice); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(doc, 0, "", false)
}

// QuestionEnvelope rejects side-channel ballot metadata as well as data inside
// the Question object. It validates, and never strips, the signed envelope.
func QuestionEnvelope(raw []byte) error {
	if strictJSON(raw) != nil {
		return fmt.Errorf("invalid Question envelope")
	}
	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil || doc == nil {
		return fmt.Errorf("invalid Question envelope")
	}
	allowed := map[string]bool{}
	for _, key := range strings.Fields("@context id type actor object to cc bto bcc published updated signature proof") {
		allowed[key] = true
	}
	for key := range doc {
		if !allowed[key] {
			return fmt.Errorf("unsupported Question envelope field")
		}
	}
	return questionPrivacy(doc, true)
}

func publicPostType(kind string) bool { return kind == "Note" || kind == "Question" }

func inspectPublicPost(n *Note, raw json.RawMessage) error {
	if n.Type == "Question" {
		p, err := QuestionEvidence(raw)
		if err != nil {
			return err
		}
		n.Poll = &p
	} else {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(raw, &obj); err != nil {
			return err
		}
		for _, key := range []string{"oneOf", "anyOf"} {
			if v, ok := obj[key]; ok && !bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
				return fmt.Errorf("poll choices require Question")
			}
		}
	}
	n.Raw = raw
	return nil
}

func pollCount(value any) (int64, error) {
	n, ok := value.(json.Number)
	if !ok {
		return 0, fmt.Errorf("invalid poll count")
	}
	count, err := n.Int64()
	if err != nil || count < 0 || count > MaxPollCount {
		return 0, fmt.Errorf("invalid poll count")
	}
	return count, nil
}

// QuestionEvidence validates the aggregate-only profile without rewriting raw
// bytes. Unknown choice/replies fields cannot smuggle ballots into originals.
func QuestionEvidence(raw json.RawMessage) (PollEvidence, error) {
	p := PollEvidence{Voters: -1}
	if len(raw) > 256<<10 || !utf8.Valid(raw) || strictJSON(raw) != nil {
		return p, fmt.Errorf("invalid Question JSON")
	}
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&obj); err != nil || obj == nil || obj["type"] != "Question" {
		return p, fmt.Errorf("invalid Question")
	}
	allowed := map[string]bool{}
	for _, key := range strings.Fields("@context id type attributedTo to cc bto bcc published updated name content contentMap summary summaryMap url inReplyTo attachment tag replies likes shares sensitive context conversation atomUri inReplyToAtomUri oneOf anyOf votersCount endTime closed _misskey_content source _misskey_quote quoteUrl quoteUri quote quoteAuthorization interactionPolicy generator audience mediaType signature proof htmlMfm") {
		allowed[key] = true
	}
	for key := range obj {
		if !allowed[key] {
			return p, fmt.Errorf("unsupported Question field")
		}
	}
	if err := questionPrivacy(obj, false); err != nil {
		return p, err
	}
	var choices []any
	count := 0
	for _, key := range []string{"oneOf", "anyOf"} {
		value, exists := obj[key]
		if !exists || value == nil {
			delete(obj, key)
			continue
		}
		var ok bool
		choices, ok = value.([]any)
		if !ok {
			return p, fmt.Errorf("invalid Question choices")
		}
		count++
	}
	if count != 1 || len(choices) < 1 || len(choices) > 32 {
		return p, fmt.Errorf("invalid Question choices")
	}
	names := map[string]bool{}
	for _, value := range choices {
		choice, ok := value.(map[string]any)
		if !ok {
			return p, fmt.Errorf("invalid Question choice")
		}
		for key := range choice {
			if key != "type" && key != "name" && key != "replies" && key != "_misskey_votes" {
				return p, fmt.Errorf("unsupported Question choice field")
			}
		}
		name, ok := choice["name"].(string)
		if !ok || strings.TrimSpace(name) == "" || len(name) > 2048 || names[name] || choice["type"] != "Note" {
			return p, fmt.Errorf("invalid Question choice")
		}
		names[name] = true
		replies, ok := choice["replies"].(map[string]any)
		if !ok || replies["type"] != "Collection" {
			return p, fmt.Errorf("invalid Question tally")
		}
		for key := range replies {
			if key != "type" && key != "totalItems" {
				return p, fmt.Errorf("voter enumeration unsupported")
			}
		}
		tally, err := pollCount(replies["totalItems"])
		if err != nil {
			return p, err
		}
		p.Votes = append(p.Votes, tally)
		if extra, ok := choice["_misskey_votes"]; ok {
			n, err := pollCount(extra)
			if err != nil || n != tally {
				return p, fmt.Errorf("inconsistent Question tally")
			}
			delete(choice, "_misskey_votes")
		}
		delete(replies, "totalItems")
	}
	if value, exists := obj["votersCount"]; exists && value != nil {
		n, err := pollCount(value)
		if err != nil {
			return p, err
		}
		p.Voters = n
	}
	delete(obj, "votersCount")
	parseDate := func(value any) (string, error) {
		s, ok := value.(string)
		if !ok {
			return "", fmt.Errorf("invalid Question deadline")
		}
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return "", fmt.Errorf("invalid Question deadline")
		}
		return t.UTC().Format(time.RFC3339Nano), nil
	}
	if value, exists := obj["endTime"]; exists && value != nil {
		date, err := parseDate(value)
		if err != nil {
			return p, err
		}
		p.Deadline = date
	}
	if value, exists := obj["closed"]; exists && value != nil {
		if closed, ok := value.(bool); ok {
			p.Closed = closed
		} else {
			date, err := parseDate(value)
			if err != nil {
				return p, err
			}
			if p.Deadline != "" && date != p.Deadline {
				return p, fmt.Errorf("inconsistent Question deadline")
			}
			p.Deadline = date
			p.Closed = true
		}
	}
	for _, key := range []string{"@context", "signature", "proof", "closed", "endTime"} {
		delete(obj, key)
	}
	encoded, err := json.Marshal(obj)
	if err != nil {
		return p, err
	}
	digest := sha256.Sum256(encoded)
	p.Shape = hex.EncodeToString(digest[:])
	return p, nil
}
