package federation

import (
	"encoding/json"
	"testing"
)

func TestAnnouncePublicObjectForms(t *testing.T) {
	for _, object := range []string{`"https://origin.example/notes/1"`, `{"id":"https://origin.example/notes/1","type":"Note","attributedTo":"https://origin.example/user","to":["https://www.w3.org/ns/activitystreams#Public"]}`} {
		a, err := Parse([]byte(`{"id":"https://boost.example/a/1","actor":"https://boost.example/user","type":"Announce","to":["https://www.w3.org/ns/activitystreams#Public"],"object":` + object + `}`))
		if err != nil {
			t.Fatal(err)
		}
		id, _, err := a.AnnouncedObject()
		if err != nil || id != "https://origin.example/notes/1" {
			t.Fatalf("object: %q %v", id, err)
		}
	}
	for _, audience := range []string{`"cc":["https://www.w3.org/ns/activitystreams#Public"]`, `"to":["https://boost.example/followers"]`, `"to":["https://www.w3.org/ns/activitystreams#Public"],"bcc":["https://boost.example/private"]`} {
		var a Activity
		if err := json.Unmarshal([]byte(`{"type":"Announce","object":"https://origin.example/n",`+audience+`}`), &a); err != nil {
			t.Fatal(err)
		}
		if _, _, err := a.AnnouncedObject(); err == nil {
			t.Fatal("ineligible audience accepted")
		}
	}
}

func TestUndoAnnounceReferenceAndOwnership(t *testing.T) {
	for _, object := range []string{`"https://boost.example/a/1"`, `{"id":"https://boost.example/a/1","type":"Announce","actor":"https://boost.example/user","object":"https://origin.example/n"}`} {
		a := Activity{Type: "Undo", Actor: "https://boost.example/user", Object: json.RawMessage(object)}
		id, _, err := a.UndoReference()
		if err != nil || id != "https://boost.example/a/1" {
			t.Fatalf("undo: %s %v", id, err)
		}
	}
	a := Activity{Type: "Undo", Actor: "https://boost.example/other", Object: json.RawMessage(`{"id":"https://boost.example/a/1","type":"Announce","actor":"https://boost.example/user","object":"https://origin.example/n"}`)}
	if _, _, err := a.UndoReference(); err == nil {
		t.Fatal("other actor could undo boost")
	}
}

func TestNoteVersionAndExplicitVisibility(t *testing.T) {
	n := Note{Updated: "2026-12-09T01:02:03Z", To: IRIs{Public}}
	v, err := n.Version()
	if err != nil || v.IsZero() {
		t.Fatal("valid version rejected", err)
	}
	n.Updated = "yesterday"
	if _, err := n.Version(); err == nil {
		t.Fatal("invalid version accepted")
	}
	if !n.ExplicitPublic() {
		t.Fatal("explicit public rejected")
	}
	n.Bcc = IRIs{"https://origin.example/private"}
	if n.ExplicitPublic() {
		t.Fatal("private address accepted")
	}
}
