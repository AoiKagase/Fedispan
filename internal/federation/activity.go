package federation

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/json"
	"example.com/fedispan/internal/version"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const Public = "https://www.w3.org/ns/activitystreams#Public"
const AS = "https://www.w3.org/ns/activitystreams"

// RelayUsername is independent of the software/binary name and persistent
// actor URI. Previous discovery handles remain aliases.
const RelayUsername = "handler"

type IRIs []string

func (a *IRIs) UnmarshalJSON(b []byte) error {
	if bytes.Equal(b, []byte("null")) {
		*a = nil
		return nil
	}
	var s string
	if json.Unmarshal(b, &s) == nil {
		*a = []string{s}
		return nil
	}
	var ss []string
	if e := json.Unmarshal(b, &ss); e != nil {
		return e
	}
	*a = ss
	return nil
}
func (a IRIs) Has(s string) bool {
	for _, x := range a {
		if x == s {
			return true
		}
	}
	return false
}

type Activity struct {
	ID     string          `json:"id"`
	Type   string          `json:"type"`
	Actor  string          `json:"actor"`
	Object json.RawMessage `json:"object"`
	To     IRIs            `json:"to"`
	CC     IRIs            `json:"cc"`
	Bto    IRIs            `json:"bto"`
	Bcc    IRIs            `json:"bcc"`
}
type Note struct {
	AtomURI      string          `json:"atomUri"`
	ID           string          `json:"id"`
	Type         string          `json:"type"`
	AttributedTo IRIs            `json:"attributedTo"`
	To           IRIs            `json:"to"`
	Bto          IRIs            `json:"bto"`
	Bcc          IRIs            `json:"bcc"`
	CC           IRIs            `json:"cc"`
	Updated      string          `json:"updated"`
	Published    string          `json:"published"`
	Raw          json.RawMessage `json:"-"`
	Poll         *PollEvidence   `json:"-"`
}

func (n Note) ExplicitPublic() bool {
	return n.To.Has(Public) && len(n.Bto) == 0 && len(n.Bcc) == 0
}

// Version preserves source time; receipt time must not make a stale edit newer.
func (n Note) Version() (time.Time, error) {
	s := n.Updated
	if s == "" {
		s = n.Published
	}
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.IsZero() || t.Before(time.Unix(0, 0)) || t.After(time.Unix(0, 1<<63-1)) {
		return time.Time{}, fmt.Errorf("invalid object version")
	}
	return t, nil
}

func (a Activity) AnnouncedObject() (string, json.RawMessage, error) {
	if a.Type != "Announce" || !a.To.Has(Public) || len(a.Bto) != 0 || len(a.Bcc) != 0 {
		return "", nil, fmt.Errorf("only explicit public Announce")
	}
	var id string
	if json.Unmarshal(a.Object, &id) == nil {
		if Host(id) == "" {
			return "", nil, fmt.Errorf("invalid announced URI")
		}
		return id, nil, nil
	}
	var n Note
	if err := json.Unmarshal(a.Object, &n); err != nil || !publicPostType(n.Type) || Host(n.ID) == "" || !n.ExplicitPublic() || len(n.AttributedTo) != 1 || Host(n.AttributedTo[0]) != Host(n.ID) {
		return "", nil, fmt.Errorf("invalid embedded announced Note")
	}
	return n.ID, a.Object, nil
}

// URI Undo targets are resolved from the durable activity ledger, never from
// arbitrary remote data. Embedded targets must name exactly the Undo actor.
func (a Activity) UndoReference() (string, *Activity, error) {
	if a.Type != "Undo" {
		return "", nil, fmt.Errorf("expected Undo")
	}
	var id string
	if json.Unmarshal(a.Object, &id) == nil {
		if ActivityHost(id) == "" || ActivityHost(id) != Host(a.Actor) {
			return "", nil, fmt.Errorf("invalid Undo target")
		}
		return id, nil, nil
	}
	target, err := Parse(a.Object)
	if err != nil || target.Actor != a.Actor || (target.Type != "Announce" && target.Type != "Follow" && target.Type != "Block" && target.Type != "Accept") {
		return "", nil, fmt.Errorf("invalid Undo ownership or type")
	}
	return target.ID, &target, nil
}

// ReverseReference normalizes the reference without fetching its URI. The
// ledger still has to bind the ID to this actor, Inbox and generation.
func (a Activity) ReverseReference(local string) (string, error) {
	if a.Type != "Accept" && a.Type != "Reject" || a.To != nil && !a.To.Has(local) {
		return "", fmt.Errorf("invalid reverse response")
	}
	var id string
	if json.Unmarshal(a.Object, &id) != nil {
		follow, err := Parse(a.Object)
		target, targetErr := follow.FollowTarget()
		if err != nil || targetErr != nil || follow.Type != "Follow" || follow.Actor != local || target != a.Actor ||
			follow.To != nil && (len(follow.To) != 1 || follow.To[0] != a.Actor) {
			return "", fmt.Errorf("invalid embedded reverse Follow")
		}
		id = follow.ID
	}
	if ActivityHost(id) == "" || ActivityHost(id) != Host(local) {
		return "", fmt.Errorf("invalid reverse Follow ID")
	}
	return id, nil
}

func Parse(body []byte) (Activity, error) {
	var a Activity
	if e := strictJSON(body); e != nil {
		return a, e
	}
	var semantic map[string]any
	if e := json.Unmarshal(body, &semantic); e != nil {
		return a, e
	}
	if e := originalSemantics(context.Background(), semantic); e != nil {
		return a, e
	}
	if e := json.Unmarshal(body, &a); e != nil {
		return a, e
	}
	// Preserve explicit null for control messages whose optional audience
	// must include the recipient whenever supplied.
	if _, present := semantic["to"]; present && a.To == nil && (a.Type == "Accept" || a.Type == "Reject" || a.Type == "Undo" || a.Type == "Follow") {
		a.To = IRIs{}
	}
	if Host(a.Actor) == "" || ActivityHost(a.ID) != Host(a.Actor) || a.Type == "" || len(a.Object) == 0 || a.Type != "Update" && (len(a.Bto) > 0 || len(a.Bcc) > 0) {
		return a, fmt.Errorf("invalid activity envelope")
	}
	return a, nil
}

// Activity identifiers may contain fragments (Mastodon's #delete). This is
// identifier validation only; URL keeps rejecting fragments for every fetch.
func ActivityHost(id string) string {
	u, err := url.Parse(id)
	if err != nil {
		return ""
	}
	u.Fragment, u.RawFragment = "", ""
	return Host(u.String())
}
func (a Activity) PublicNote() (Note, error) {
	var n Note
	if a.Type != "Create" || !a.To.Has(Public) || len(a.Bto) > 0 || len(a.Bcc) > 0 {
		return n, fmt.Errorf("only explicit public Create")
	}
	if e := json.Unmarshal(a.Object, &n); e != nil {
		return n, e
	}
	if !publicPostType(n.Type) || Host(n.ID) != Host(a.Actor) || !n.To.Has(Public) || len(n.AttributedTo) != 1 || n.AttributedTo[0] != a.Actor || len(n.Bto) > 0 || len(n.Bcc) > 0 {
		return n, fmt.Errorf("note is not eligible")
	}
	if err := inspectPublicPost(&n, a.Object); err != nil {
		return n, err
	}
	return n, nil
}

// ChangedNote verifies authorship even for a withdrawal. Private addressing is
// inspected only to cancel prior public announcements; it is never forwarded.
func (a Activity) ChangedNote() (Note, bool, error) {
	var n Note
	if a.Type != "Update" {
		return n, false, fmt.Errorf("expected Update")
	}
	// Decode only authorization and addressing until privacy is known. Content,
	// timestamps and aliases cannot prevent retraction of an earlier public copy.
	var minimal struct {
		ID           string `json:"id"`
		Type         string `json:"type"`
		AttributedTo IRIs   `json:"attributedTo"`
		To           IRIs   `json:"to"`
		CC           IRIs   `json:"cc"`
		Bto          IRIs   `json:"bto"`
		Bcc          IRIs   `json:"bcc"`
	}
	if err := json.Unmarshal(a.Object, &minimal); err != nil {
		return n, false, err
	}
	n.ID, n.Type, n.AttributedTo, n.To = minimal.ID, minimal.Type, minimal.AttributedTo, minimal.To
	n.CC, n.Bto, n.Bcc = minimal.CC, minimal.Bto, minimal.Bcc
	if !publicPostType(n.Type) || Host(n.ID) != Host(a.Actor) || len(n.AttributedTo) != 1 || n.AttributedTo[0] != a.Actor {
		return n, false, fmt.Errorf("invalid updated Note ownership")
	}
	public := a.To.Has(Public) && n.To.Has(Public) && len(a.Bto) == 0 && len(a.Bcc) == 0 && len(n.Bto) == 0 && len(n.Bcc) == 0
	if public {
		if err := json.Unmarshal(a.Object, &n); err != nil {
			return n, false, err
		}
		if err := inspectPublicPost(&n, a.Object); err != nil {
			return n, false, err
		}
	}
	return n, public, nil
}
func (a Activity) DeletedObject() (string, error) {
	var id string
	if err := json.Unmarshal(a.Object, &id); err != nil {
		var tombstone struct {
			ID         string `json:"id"`
			Type       string `json:"type"`
			FormerType string `json:"formerType"`
		}
		if err := json.Unmarshal(a.Object, &tombstone); err != nil {
			return "", fmt.Errorf("invalid deleted object")
		}
		if tombstone.Type != "Tombstone" && !(tombstone.ID == a.Actor && actorType(tombstone.Type)) {
			return "", fmt.Errorf("invalid deleted object type")
		}
		if tombstone.ID == a.Actor && tombstone.Type == "Tombstone" && tombstone.FormerType != "" && !actorType(tombstone.FormerType) {
			return "", fmt.Errorf("invalid deleted actor type")
		}
		id = tombstone.ID
	}
	if Host(id) != Host(a.Actor) {
		return "", fmt.Errorf("deleted object origin mismatch")
	}
	return id, nil
}

func actorType(kind string) bool {
	switch kind {
	case "Person", "Service", "Application", "Group", "Organization":
		return true
	}
	return false
}
func (a Activity) FollowTarget() (string, error) {
	var s string
	if e := json.Unmarshal(a.Object, &s); e != nil {
		return "", e
	}
	return s, nil
}

type RemoteActor struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	Inbox     string `json:"inbox"`
	PublicKey struct {
		ID    string `json:"id"`
		Owner string `json:"owner"`
		PEM   string `json:"publicKeyPem"`
	} `json:"publicKey"`
}

func FetchActor(ctx context.Context, c *http.Client, id, keyID, localKeyID string, localKey *rsa.PrivateKey) (RemoteActor, *rsa.PublicKey, error) {
	return FetchActorWithFormat(ctx, c, id, keyID, localKeyID, localKey, "legacy")
}
func FetchActorWithFormat(ctx context.Context, c *http.Client, id, keyID, localKeyID string, localKey *rsa.PrivateKey, format string) (RemoteActor, *rsa.PublicKey, error) {
	var a RemoteActor
	u, e := URL(id)
	if e != nil {
		return a, nil, e
	}
	r, e := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if e != nil {
		return a, nil, e
	}
	r.Header.Set("Accept", MediaType)
	r.Header.Set("User-Agent", version.UserAgent)
	if e = SignWithFormat(r, nil, localKeyID, localKey, time.Now(), format); e != nil {
		return a, nil, e
	}
	resp, e := c.Do(r)
	if e != nil {
		return a, nil, e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return a, nil, fmt.Errorf("actor HTTP %d", resp.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, (256<<10)+1))
	if e != nil || len(b) > 256<<10 {
		return a, nil, fmt.Errorf("actor body too large or unreadable")
	}
	if e = strictJSON(b); e != nil {
		return a, nil, e
	}
	if e = json.Unmarshal(b, &a); e != nil {
		return a, nil, e
	}
	if a.ID != id || a.PublicKey.Owner != id || a.PublicKey.ID != keyID || Host(a.Inbox) != Host(id) || !strings.HasPrefix(keyID, id+"#") {
		return a, nil, fmt.Errorf("actor/key/inbox mismatch")
	}
	k, e := ParsePublic(a.PublicKey.PEM)
	return a, k, e
}
