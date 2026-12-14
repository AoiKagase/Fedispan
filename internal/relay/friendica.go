package relay

import (
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/store"
)

func (a *App) friendicaActor() string { return a.Base + "/friendica/actor" }

func (a *App) fetchIdentity(host string) (string, *rsa.PrivateKey) {
	if a.FriendicaPeers[host] != "" && a.FriendicaKey != nil {
		return a.friendicaActor() + "#main-key", a.FriendicaKey
	}
	return a.keyID(), a.Key
}

func (a *App) registerFriendica(m *http.ServeMux) {
	if a.FriendicaKey == nil {
		return
	}
	m.HandleFunc("GET /friendica/actor", func(w http.ResponseWriter, r *http.Request) {
		actor := a.friendicaActor()
		jsonResponse(w, 200, federation.MediaType, map[string]any{
			"@context": []any{federation.AS, "https://w3id.org/security/v1", map[string]string{"toot": "http://joinmastodon.org/ns#", "discoverable": "toot:discoverable"}},
			"id":       actor, "type": "Service", "preferredUsername": "friendica-relay", "name": "FediSpan", "discoverable": false,
			"inbox": a.Base + "/friendica/inbox", "outbox": a.Base + "/friendica/outbox",
			"publicKey": map[string]string{"id": actor + "#main-key", "owner": actor, "publicKeyPem": federation.PublicPEM(a.FriendicaKey)},
		})
	})
	m.HandleFunc("POST /friendica/inbox", a.inbox)
	for _, p := range []string{"/friendica/inbox", "/friendica/outbox"} {
		m.HandleFunc("GET "+p, func(w http.ResponseWriter, r *http.Request) {
			jsonResponse(w, 200, federation.MediaType, map[string]any{"@context": federation.AS, "id": a.Base + p, "type": "OrderedCollection", "totalItems": 0, "orderedItems": []any{}})
		})
	}
	m.HandleFunc("GET /friendica/activities/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if len(id) != 64 {
			http.NotFound(w, r)
			return
		}
		body, err := a.Store.FriendicaAnnouncement(r.Context(), a.Base+"/activities/"+id, a.Allowed)
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err == nil {
			body, err = a.friendicaActivity(body, "Announce")
		}
		if err != nil {
			http.Error(w, "activity unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", federation.MediaType)
		_, _ = w.Write(body)
	})
}

// Render only locally generated reference messages. Original signed activities
// are passed through byte-for-byte, including original Delete and Undo.
func (a *App) friendicaActivity(body []byte, kind string) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, err
	}
	id, _ := doc["id"].(string)
	prefix := a.Base + "/activities/"
	if doc["actor"] != a.actor() || doc["type"] != kind || !strings.HasPrefix(id, prefix) || len(id) != len(prefix)+64 {
		return nil, store.ErrForbidden
	}
	doc["actor"] = a.friendicaActor()
	doc["id"] = a.Base + "/friendica/activities/" + strings.TrimPrefix(id, prefix)
	switch kind {
	case "Accept", "Reject":
		follow, ok := doc["object"].(map[string]any)
		if !ok || follow["type"] != "Follow" || follow["object"] != a.friendicaActor() {
			return nil, store.ErrForbidden
		}
	case "Announce":
		delete(doc, "cc")
	case "Undo":
		nested, err := json.Marshal(doc["object"])
		if err != nil {
			return nil, err
		}
		converted, err := a.friendicaActivity(nested, "Announce")
		if err != nil {
			return nil, err
		}
		doc["object"] = json.RawMessage(converted)
		delete(doc, "cc")
	default:
		return nil, store.ErrForbidden
	}
	return json.Marshal(doc)
}

func (a *App) deliveryIdentity(d *store.Delivery) (string, *rsa.PrivateKey, error) {
	if d.LocalTarget != a.friendicaActor() {
		if a.FriendicaPeers[federation.Host(d.Recipient)] != "" {
			return "", nil, store.ErrForbidden
		}
		return a.keyID(), a.Key, nil
	}
	if a.FriendicaKey == nil || a.FriendicaPeers[federation.Host(d.Recipient)] != d.Recipient {
		return "", nil, store.ErrForbidden
	}
	if d.Mode != "original" {
		body, err := a.friendicaActivity(d.Body, d.Kind)
		if err != nil {
			return "", nil, err
		}
		d.Body = body
	}
	return a.friendicaActor() + "#main-key", a.FriendicaKey, nil
}
