package relay

import (
	"context"
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/store"
)

func (a *App) friendicaActor() string { return a.Base + "/friendica/actor" }

// Pre-authentication input must never appear in logs. Bound each fixed
// reason separately so malformed JSON cannot suppress context diagnostics.
func (a *App) logFriendicaParseError(err error, now time.Time) {
	slot, reason := 0, "invalid_activity"
	if errors.Is(err, federation.ErrUnknownInlineContext) {
		slot, reason = 1, "unknown_inline_context"
	}
	a.mu.Lock()
	logNow := !now.Before(a.friendicaParseLog[slot])
	if logNow {
		a.friendicaParseLog[slot] = now.Add(time.Minute)
	}
	a.mu.Unlock()
	if logNow {
		slog.Warn("friendica inbox parse rejected", "reason", reason)
	}
}

// Resolve the local inbox before fetching a key. An unregistered signer is
// only a candidate until its Follow and remote actor have been verified.
func (a *App) inboxPeer(ctx context.Context, dedicated bool, host, signer string, act federation.Activity) (string, error) {
	peer := a.FriendicaPeers[host]
	if peer != "" {
		if !dedicated || a.FriendicaKey == nil || !a.Allowed[host] {
			return "", store.ErrForbidden
		}
		return peer, nil
	}
	if a.FriendicaKey == nil || !a.Store.ManualApproval() {
		if dedicated {
			return "", store.ErrForbidden
		}
		return "", nil
	}
	registered, err := a.Store.FriendicaMember(ctx, host)
	if err != nil {
		return "", errTransportUnavailable
	}
	if !dedicated {
		if registered != "" {
			return "", store.ErrForbidden
		}
		return "", nil
	}
	for _, p := range a.MutualPeers {
		if federation.Host(p.Actor) == host {
			return "", store.ErrForbidden
		}
	}
	if registered != "" {
		return registered, nil
	}
	if act.Type != "Follow" || signer != act.Actor {
		return "", store.ErrForbidden
	}
	return signer, nil
}

func (a *App) fetchIdentity(peer string) (string, *rsa.PrivateKey) {
	if peer != "" && a.FriendicaKey != nil {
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
	// LocalTarget comes from the exact recipient and Follow generation,
	// including Reject jobs for members who have already left.
	peer := a.FriendicaPeers[federation.Host(d.Recipient)]
	if a.FriendicaKey == nil || (peer != "" && peer != d.Recipient) || (peer == "" && !a.Store.ManualApproval()) {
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
