package webui

import (
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestUninvitedAdministrativeRestrictions(t *testing.T) {
	v := &server{allowed: map[string]bool{}}
	for _, op := range []string{"suspend", "listing-hide", "approve", "listing-show", "unblock"} {
		r := httptest.NewRequest("POST", "https://relay.example/admin/action", nil)
		r.PostForm = url.Values{"action": {op}, "argument": {"https://excluded.example/actor"}}
		_, _, err := v.validateAction(r)
		want := op == "suspend" || op == "listing-hide"
		if (err == nil) != want {
			t.Fatalf("%s allowed=%v, want %v", op, err == nil, want)
		}
	}
}
