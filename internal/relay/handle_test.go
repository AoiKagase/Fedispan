package relay

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestHandlerDiscoveryAndLegacyAliases(t *testing.T) {
	a := New(nil, "https://fedispan.example", nil, nil, false)
	for _, username := range []string{"handler", "fedispan", "relay"} {
		w := httptest.NewRecorder()
		a.Routes().ServeHTTP(w, httptest.NewRequest("GET", "https://fedispan.example/.well-known/webfinger?resource=acct:"+username+"@fedispan.example", nil))
		var doc struct {
			Subject string `json:"subject"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil || w.Code != 200 || doc.Subject != "acct:"+username+"@fedispan.example" {
			t.Fatalf("%s discovery: %d %v", username, w.Code, err)
		}
	}
}
