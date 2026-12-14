package relay

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"example.com/fedispan/internal/federation"
	"example.com/fedispan/internal/store"
	"example.com/fedispan/internal/telemetry"
)

func lifecycleKind(kind string) bool {
	switch kind {
	case "Create", "Announce", "Update", "Delete", "Undo":
		return true
	}
	return false
}

// authenticateTransport deliberately verifies the HTTP sender independently of
// the activity author. Only a valid embedded author proof permits delegation.
func (a *App) authenticateTransport(ctx context.Context, r *http.Request, body []byte, localHost string, act federation.Activity) (federation.RemoteActor, *rsa.PublicKey, string, error) {
	keyID, err := federation.Preflight(r, body, time.Now())
	if err != nil {
		return federation.RemoteActor{}, nil, "", err
	}
	parts := strings.SplitN(keyID, "#", 2)
	if len(parts) != 2 || parts[1] == "" || federation.Host(parts[0]) == "" {
		return federation.RemoteActor{}, nil, "", store.ErrForbidden
	}
	host := federation.Host(parts[0])
	dedicated := r.URL.Path == "/friendica/inbox"
	if host == localHost {
		return federation.RemoteActor{}, nil, "", store.ErrForbidden
	}
	peer, err := a.inboxPeer(ctx, dedicated, host, parts[0], act)
	if err != nil {
		return federation.RemoteActor{}, nil, "", err
	}
	// A member's users may authenticate their own posts, never a Follow.
	authorPost := dedicated && parts[0] != peer
	if authorPost {
		if !lifecycleKind(act.Type) || parts[0] != act.Actor {
			return federation.RemoteActor{}, nil, "", store.ErrForbidden
		}
		ok, err := a.Store.FriendicaSource(ctx, host, peer, act.Type)
		if err != nil {
			return federation.RemoteActor{}, nil, "", errTransportUnavailable
		}
		if !ok {
			return federation.RemoteActor{}, nil, "", store.ErrForbidden
		}
	}
	localKeyID, localKey := a.fetchIdentity(peer)
	if !a.Allowed[host] || dedicated && a.FriendicaPeers[host] == "" {
		if !a.Store.ManualApproval() {
			return federation.RemoteActor{}, nil, "", store.ErrForbidden
		}
		if act.Type == "Follow" {
			target, e := act.FollowTarget()
			validTarget := target == a.actor() || target == federation.Public
			if dedicated {
				validTarget = target == a.friendicaActor()
			}
			if e != nil || !validTarget || parts[0] != act.Actor {
				return federation.RemoteActor{}, nil, "", store.ErrForbidden
			}
			if !a.acquireApplication() {
				return federation.RemoteActor{}, nil, "", errTransportBusy
			}
			defer a.releaseApplication()
		} else {
			ok, e := a.Store.ManualSender(ctx, host, parts[0], act.Type)
			if e != nil {
				return federation.RemoteActor{}, nil, "", errTransportUnavailable
			}
			if !ok {
				return federation.RemoteActor{}, nil, "", store.ErrForbidden
			}
		}
	}

	if allowed, e := a.Store.CommunicationAllowed(ctx, host); e != nil {
		return federation.RemoteActor{}, nil, "", errTransportUnavailable
	} else if !allowed {
		return federation.RemoteActor{}, nil, "", store.ErrForbidden
	}
	// This is a budget for the allowed retrieval destination, not authenticated
	// Actor authority. Only HTTP signature verification grants the latter.
	if !a.acquireKeyFetch(host) {
		return federation.RemoteActor{}, nil, "", errTransportBusy
	}
	defer a.releaseKeyFetch(host)
	fetchCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	remote, key, err := federation.FetchActorWithFormat(fetchCtx, a.HTTP, parts[0], keyID, localKeyID, localKey, a.SignatureFormat)
	if err != nil {
		if errors.Is(err, federation.ErrFetchLimited) {
			return remote, nil, "", federation.ErrFetchLimited
		}
		return remote, nil, "", errTransportUnavailable
	}
	if err = federation.Verify(r, body, keyID, key, time.Now()); err != nil {
		return remote, nil, "", err
	}
	if authorPost && remote.Type != "Person" {
		return remote, nil, "", store.ErrForbidden
	}
	return remote, key, peer, nil
}

func (a *App) acceptActivity(w http.ResponseWriter, r *http.Request, act federation.Activity, body []byte, localHost string) {
	if federation.Host(act.Actor) == localHost {
		telemetry.LifecycleLoop.Add(1)
		http.Error(w, "local actor cannot be relayed", 403)
		return
	}
	switch act.Type {
	case "Follow", "Block", "Create", "Announce", "Update", "Delete", "Undo", "Accept", "Reject":
	default:
		http.Error(w, "activity unsupported", 422)
		return
	}
	// Retain cheap public-envelope rejection before any network or cryptography.
	if act.Type == "Announce" {
		if _, _, err := act.AnnouncedObject(); err != nil {
			http.Error(w, "not an explicit public Announce", 422)
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	if allowed, e := a.Store.CommunicationAllowed(ctx, federation.Host(act.Actor)); e != nil {
		http.Error(w, "authorization unavailable", 503)
		return
	} else if !allowed {
		http.Error(w, "source communication blocked", 403)
		return
	}
	remote, _, peer, err := a.authenticateTransport(ctx, r, body, localHost, act)
	if err != nil {
		code := 401
		if errors.Is(err, store.ErrForbidden) {
			code = 403
		}
		if errors.Is(err, errTransportUnavailable) {
			code = 503
			w.Header().Set("Retry-After", "5")
		}
		if errors.Is(err, errTransportBusy) || errors.Is(err, federation.ErrFetchLimited) {
			code = 429
			w.Header().Set("Retry-After", "5")
		}
		http.Error(w, "transport authentication failed", code)
		return
	}
	host := federation.Host(remote.ID)
	// Only the verified transport identity can consume an individual budget.
	// Claimed activity.actor/keyId alone never reserves another actor's slot.
	if !a.acquireIncoming(host, remote.ID) {
		w.Header().Set("Retry-After", "5")
		http.Error(w, "authenticated source busy", 429)
		return
	}
	defer a.releaseIncoming(host, remote.ID)
	ordinary := act.Type == "Create" || act.Type == "Announce"
	if act.Type == "Update" {
		_, public, parseErr := act.ChangedNote()
		ordinary = parseErr == nil && public
	}
	if ordinary {
		approved, err := a.Store.ApprovedSource(ctx, host, remote.ID, act.Actor)
		if err != nil {
			http.Error(w, "authorization unavailable", 503)
			return
		}
		if !approved {
			http.Error(w, "source not approved", 403)
			return
		}
	}
	keyID, key := a.fetchIdentity(peer)
	verification, err := (federation.OriginalVerifier{HTTP: a.HTTP, KeyID: keyID, Key: key, SignatureFormat: a.SignatureFormat}).Verify(ctx, body, act.Actor, time.Now())
	if err != nil {
		if errors.Is(err, federation.ErrFetchLimited) {
			w.Header().Set("Retry-After", "5")
			http.Error(w, "outbound fetch busy", 429)
			return
		}
		if errors.Is(err, federation.ErrOriginalRDFLimit) {
			telemetry.NormalizationLimited.Add(1)
		}
		if errors.Is(err, federation.ErrOriginalUnavailable) {
			w.Header().Set("Retry-After", "30")
			http.Error(w, "original verification temporarily unavailable", 503)
			return
		}
		code := 401
		if errors.Is(err, federation.ErrOriginalUnsupported) {
			telemetry.OriginalUnsupported.Add(1)
			code = 422
		} else {
			telemetry.OriginalInvalid.Add(1)
		}
		http.Error(w, "original signature rejected", code)
		return
	}
	if verification.Status == "verified" {
		telemetry.OriginalVerified.Add(1)
	}
	if remote.ID != act.Actor && (verification.Status != "verified" || !lifecycleKind(act.Type)) {
		http.Error(w, "original actor not authenticated", 401)
		return
	}
	if lifecycleKind(act.Type) && act.Type != "Undo" {
		err = a.receiveLifecycle(ctx, act, body, host, peer, remote, verification)
	} else {
		err = a.receiveControl(ctx, act, body, host, peer, remote, verification)
	}
	if err != nil {
		switch {
		case errors.Is(err, federation.ErrFetchLimited):
			w.Header().Set("Retry-After", "5")
			http.Error(w, "outbound fetch busy", 429)
		case errors.Is(err, store.ErrApplicationLimit):
			w.Header().Set("Retry-After", "60")
			http.Error(w, "membership application limit reached", 429)
		case errors.Is(err, store.ErrForbidden):
			http.Error(w, "activity not authorized or public", 403)
		case errors.Is(err, store.ErrConflict):
			http.Error(w, "activity conflicts with recorded state", 409)
		case errors.Is(err, errInvalidActivity):
			http.Error(w, "invalid activity object", 422)
		default:
			slog.Warn("inbox persistence or resolution failed")
			w.Header().Set("Retry-After", "30")
			http.Error(w, "unable to process activity", 503)
		}
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

var errInvalidActivity = errors.New("invalid activity")
var errTransportUnavailable = errors.New("transport actor unavailable")
var errTransportBusy = errors.New("transport key retrieval busy")

// Reserve fetch capacity for established members. Unauthenticated applicants
// share a fixed budget without allocating per-host state.
func (a *App) acquireApplication() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if now.Sub(a.applicationWindow) >= 10*time.Second {
		a.applicationWindow = now
		a.applicationCount = 0
	}
	if a.applicationCount >= 4 || a.applicationFetches >= 2 {
		return false
	}
	a.applicationCount++
	a.applicationFetches++
	return true
}
func (a *App) releaseApplication() { a.mu.Lock(); a.applicationFetches--; a.mu.Unlock() }

func (a *App) acquireKeyFetch(host string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.keyFetchHosts[host] >= 2 {
		return false
	}
	if a.keyFetchHosts == nil {
		a.keyFetchHosts = make(map[string]int)
	}
	a.keyFetchHosts[host]++
	return true
}

func (a *App) releaseKeyFetch(host string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.keyFetchHosts[host] <= 1 {
		delete(a.keyFetchHosts, host)
	} else {
		a.keyFetchHosts[host]--
	}
}

func (a *App) acquireIncoming(host, actor string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.incomingHosts[host] >= 2 || a.incomingActors[actor] >= 1 {
		return false
	}
	a.incomingHosts[host]++
	a.incomingActors[actor]++
	return true
}
func (a *App) releaseIncoming(host, actor string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.incomingHosts[host]--
	a.incomingActors[actor]--
	if a.incomingHosts[host] == 0 {
		delete(a.incomingHosts, host)
	}
	if a.incomingActors[actor] == 0 {
		delete(a.incomingActors, actor)
	}
}

func (a *App) receiveLifecycle(ctx context.Context, act federation.Activity, body []byte, host, peer string, remote federation.RemoteActor, v federation.OriginalVerification) error {
	keyID, key := a.fetchIdentity(peer)
	c := store.IncomingActivity{ID: act.ID, Actor: act.Actor, Host: host, Kind: act.Type, Mode: "reference", Signature: v.Kind, Retention: a.OriginalRetention}
	var n federation.Note
	var err error
	switch act.Type {
	case "Create":
		n, err = act.PublicNote()
		if err != nil {
			return errInvalidActivity
		}
		c.Public = true
		c.Object = n.ID
		c.Author = act.Actor
	case "Announce":
		id, embedded, e := act.AnnouncedObject()
		if e != nil {
			return errInvalidActivity
		}
		if allowed, e := a.Store.CommunicationAllowed(ctx, federation.Host(id)); e != nil {
			return e
		} else if !allowed {
			return store.ErrForbidden
		}
		// Service/Application actors are not user boosts. Forwarded original
		// activities retain receipt IDs, which bound duplicates between relays.
		kind := remote.Type
		if remote.ID != act.Actor {
			doc, e := federation.FetchDocument(ctx, a.HTTP, act.Actor, keyID, key, a.SignatureFormat)
			if e != nil {
				return e
			}
			var original struct{ ID, Type string }
			if json.Unmarshal(doc, &original) != nil || original.ID != act.Actor {
				return errInvalidActivity
			}
			kind = original.Type
		}
		if kind == "Service" || kind == "Application" {
			telemetry.LifecycleLoop.Add(1)
			return store.ErrForbidden
		}
		n, err = federation.FetchPublicNote(ctx, a.HTTP, id, keyID, key, a.SignatureFormat)
		if err != nil {
			if errors.Is(err, federation.ErrFetchLimited) {
				return err
			}
			if errors.Is(err, federation.ErrFetchTemporary) {
				telemetry.FetchTemporary.Add(1)
				return err
			}
			telemetry.FetchPermanent.Add(1)
			return store.ErrForbidden
		}
		if len(embedded) > 0 {
			if err = federation.MatchEmbeddedNote(ctx, embedded, n); err != nil {
				return errInvalidActivity
			}
		}
		c.Object = id
		c.Author = n.AttributedTo[0]
		c.Public = true
	case "Update":
		n, c.Public, err = act.ChangedNote()
		if err != nil {
			return errInvalidActivity
		}
		c.Object = n.ID
		c.Author = act.Actor
	case "Delete":
		c.Object, err = act.DeletedObject()
		if err != nil {
			return errInvalidActivity
		}
		c.Author = act.Actor
		c.Public = act.To.Has(federation.Public) && len(act.Bto) == 0 && len(act.Bcc) == 0 && safeControlObject(act.Object, "Tombstone") && safeControlEnvelope(body)
		if c.Object == act.Actor {
			// Embedded Actors may contain private profile data. Accept their local
			// cancellation, but only URI/minimal Tombstone originals are forwarded.
			c.Public = act.To.Has(federation.Public) && len(act.Bto) == 0 && len(act.Bcc) == 0 && safeActorDeleteObject(act.Object) && safeControlEnvelope(body)
		}
		var tombstone struct {
			AtomURI string `json:"atomUri"`
		}
		if json.Unmarshal(act.Object, &tombstone) == nil {
			c.AtomURI = tombstone.AtomURI
		}
	default:
		return errInvalidActivity
	}
	if act.Type == "Create" || act.Type == "Update" || act.Type == "Announce" {
		c.ObjectType = n.Type
		if c.Public {
			c.Question = n.Poll
		}
		if c.Public && c.ObjectType == "Question" {
			if federation.QuestionEnvelope(body) != nil {
				return errInvalidActivity
			}
			var envelope map[string]json.RawMessage
			if json.Unmarshal(body, &envelope) != nil || !safeControlProofs(envelope) {
				return errInvalidActivity
			}
		}
		if c.Public && n.AtomURI != "" && !safeAtomURI(n.AtomURI) {
			return errInvalidActivity
		}
		if c.Public {
			c.AtomURI = n.AtomURI
		}
		if c.Public {
			c.Version, err = n.Version()
			if err != nil || c.Version.After(time.Now().Add(5*time.Minute)) {
				return errInvalidActivity
			}
		}
	}
	// Same-origin IDs and a valid signature authenticate the claimant, not the
	// owner of an unknown Object. Confirm first Create and all alias claims at
	// the canonical HTTPS resource before allowing durable ownership/reservation.
	if c.Public && (act.Type == "Create" || act.Type == "Update" && c.AtomURI != "") {
		known, err := a.Store.CanonicalAuthor(ctx, c.Object)
		if err != nil {
			return err
		}
		if known != "" && known != c.Author {
			return store.ErrForbidden
		}
		if known == "" || c.AtomURI != "" {
			canonical, err := federation.FetchPublicNote(ctx, a.HTTP, c.Object, keyID, key, a.SignatureFormat)
			if err != nil {
				if errors.Is(err, federation.ErrFetchLimited) {
					return err
				}
				if errors.Is(err, federation.ErrFetchTemporary) {
					return err
				}
				return store.ErrForbidden
			}
			if canonical.AttributedTo[0] != c.Author {
				return store.ErrForbidden
			}
			if canonical.Type != c.ObjectType {
				return store.ErrForbidden
			}
			c.ObservedQuestion = canonical.Poll
			c.ObservedVersion, err = canonical.Version()
			if err != nil || c.ObservedVersion.After(time.Now().Add(5*time.Minute)) {
				return store.ErrForbidden
			}
			if c.AtomURI != "" && canonical.AtomURI != c.AtomURI {
				return store.ErrForbidden
			}
			if c.AtomURI == "" && federation.AtomURINamespace(canonical.AtomURI, c.Object, c.Author) {
				c.AtomURI = canonical.AtomURI
			}
		}
		c.CanonicalVerified = true
	}
	if act.Type == "Announce" {
		c.CanonicalVerified = true
	}
	if v.Status == "verified" && c.Public {
		c.Mode = "original"
		c.Body = body
		c.Expires = v.Expires
	}
	if act.Type == "Update" && c.Public {
		c.Fingerprint, err = federation.NoteFingerprint(act.Object)
		if err != nil {
			return errInvalidActivity
		}
	}
	if c.Public {
		c.ActivityDigest, err = federation.NoteFingerprint(body)
	} else {
		metadata, _ := json.Marshal([]string{c.ID, c.Actor, c.Kind, c.Object, c.Author, c.Target})
		var digest [32]byte
		digest = sha256.Sum256(metadata)
		c.ActivityDigest = hex.EncodeToString(digest[:])
	}
	if err != nil {
		return errInvalidActivity
	}
	return a.Store.Ingest(ctx, c)
}

func safeActorDeleteObject(raw json.RawMessage) bool {
	var id string
	if json.Unmarshal(raw, &id) == nil {
		return federation.Host(id) != ""
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return false
	}
	for key := range obj {
		if key != "id" && key != "type" && key != "formerType" && key != "deleted" {
			return false
		}
	}
	var typ string
	if json.Unmarshal(obj["type"], &typ) != nil || typ != "Tombstone" {
		return false
	}
	delete(obj, "formerType")
	clean, err := json.Marshal(obj)
	return err == nil && safeControlObject(clean, "Tombstone")
}

// Delete and Undo can be non-public control notifications. In that case only
// metadata/cancellation is accepted. Do not retain arbitrary embedded content.
func safeControlObject(raw json.RawMessage, kind string) bool {
	var id string
	if json.Unmarshal(raw, &id) == nil {
		if kind == "Announce" {
			return federation.ActivityHost(id) != ""
		}
		return federation.Host(id) != ""
	}
	var value map[string]json.RawMessage
	if json.Unmarshal(raw, &value) != nil {
		return false
	}
	allowed := map[string]bool{"id": true, "type": true, "formerType": true, "deleted": true, "atomUri": true}
	if kind == "Announce" {
		allowed = map[string]bool{"@context": true, "id": true, "type": true, "actor": true, "object": true, "to": true, "cc": true, "published": true, "signature": true, "proof": true}
	}
	for k := range value {
		if !allowed[k] {
			return false
		}
	}
	var objectID, objectType string
	if json.Unmarshal(value["id"], &objectID) != nil || federation.ActivityHost(objectID) == "" || json.Unmarshal(value["type"], &objectType) != nil || objectType != kind {
		return false
	}
	if kind == "Tombstone" {
		for k, raw := range value {
			var s string
			if json.Unmarshal(raw, &s) != nil || len(s) > 2048 || s == "" {
				return false
			}
			switch k {
			case "formerType":
				if s != "Note" && s != "Question" && s != "Article" && s != "Page" {
					return false
				}
			case "deleted":
				if _, err := time.Parse(time.RFC3339Nano, s); err != nil {
					return false
				}
			case "atomUri":
				if !safeAtomURI(s) {
					return false
				}
			}
		}
	}
	if kind == "Announce" {
		if audience, present := value["to"]; present {
			var to federation.IRIs
			if json.Unmarshal(audience, &to) != nil || !to.Has(federation.Public) {
				return false
			}
		}
		var target string
		if json.Unmarshal(value["object"], &target) != nil || federation.Host(target) == "" {
			return false
		}
		var actor string
		if json.Unmarshal(value["actor"], &actor) != nil || federation.Host(actor) == "" {
			return false
		}
		for _, field := range []string{"to", "cc"} {
			if raw, ok := value[field]; ok {
				var audience federation.IRIs
				if json.Unmarshal(raw, &audience) != nil {
					return false
				}
				for _, id := range audience {
					if id != federation.Public && federation.Host(id) == "" {
						return false
					}
				}
			}
		}
		if raw, ok := value["published"]; ok {
			var stamp string
			if json.Unmarshal(raw, &stamp) != nil {
				return false
			}
			if _, err := time.Parse(time.RFC3339Nano, stamp); err != nil {
				return false
			}
		}
		if !safeControlProofs(value) {
			return false
		}
	}
	return true
}

func safeControlEnvelope(body []byte) bool {
	var value map[string]json.RawMessage
	if json.Unmarshal(body, &value) != nil {
		return false
	}
	for key := range value {
		switch key {
		case "@context", "id", "type", "actor", "object", "to", "cc", "published", "signature", "proof":
		default:
			return false
		}
	}
	if raw, ok := value["published"]; ok {
		var stamp string
		if json.Unmarshal(raw, &stamp) != nil {
			return false
		}
		if _, err := time.Parse(time.RFC3339Nano, stamp); err != nil {
			return false
		}
	}
	return safeControlProofs(value)
}

func safeControlProofs(value map[string]json.RawMessage) bool {
	for _, field := range []string{"signature", "proof"} {
		raw, ok := value[field]
		if !ok {
			continue
		}
		items := []json.RawMessage{raw}
		if field == "proof" && len(raw) > 0 && raw[0] == '[' {
			if json.Unmarshal(raw, &items) != nil {
				return false
			}
		}
		if len(items) == 0 || len(items) > 4 {
			return false
		}
		for _, item := range items {
			var proof map[string]json.RawMessage
			if json.Unmarshal(item, &proof) != nil || proof == nil {
				return false
			}
			for key, val := range proof {
				if key == "@context" {
					continue
				}
				switch key {
				case "id", "type", "creator", "created", "expires", "signatureValue", "cryptosuite", "verificationMethod", "proofPurpose", "proofValue":
				default:
					return false
				}
				var s string
				if json.Unmarshal(val, &s) != nil || s == "" || len(s) > 4096 {
					return false
				}
			}
		}
	}
	return true
}

// atomUri is legacy metadata, never an alternate object ID or ownership claim.
func safeAtomURI(s string) bool {
	if len(s) == 0 || len(s) > 2048 || strings.IndexFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return false
	}
	if _, err := federation.URL(s); err == nil {
		return true
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "tag" || u.Fragment != "" {
		return false
	}
	parts := strings.SplitN(u.Opaque, ":", 2)
	if len(parts) != 2 || parts[1] == "" {
		return false
	}
	authorityDate := strings.Split(parts[0], ",")
	if len(authorityDate) != 2 || authorityDate[0] == "" {
		return false
	}
	for _, layout := range []string{"2006", "2006-01", "2006-01-02"} {
		if _, err := time.Parse(layout, authorityDate[1]); err == nil {
			return true
		}
	}
	return false
}

func (a *App) receiveControl(ctx context.Context, act federation.Activity, body []byte, host, peer string, remote federation.RemoteActor, v federation.OriginalVerification) error {
	local := a.actor()
	if peer != "" {
		ownUndo := act.Type == "Undo" && remote.ID == act.Actor && remote.Type == "Person"
		if (remote.ID != peer && !ownUndo) || a.FriendicaKey == nil || act.Type == "Accept" || act.Type == "Reject" {
			return store.ErrForbidden
		}
		local = a.friendicaActor()
	}
	switch act.Type {
	case "Accept", "Reject":
		ref, err := act.ReverseReference(a.actor())
		if err != nil {
			return errInvalidActivity
		}
		if remote.ID != act.Actor {
			return store.ErrForbidden
		}
		return a.Store.RespondMutual(ctx, act.ID, act.Actor, remote.Inbox, act.Type, ref)
	case "Follow", "Block":
		target, err := act.FollowTarget()
		if err != nil {
			return errInvalidActivity
		}
		if act.Type == "Block" {
			if target != local {
				return errInvalidActivity
			}
			return a.Store.Block(ctx, act.ID, act.Actor)
		}
		if target != local && (peer != "" || target != federation.Public) {
			return errInvalidActivity
		}
		member := store.Member{Actor: act.Actor, Host: host, Inbox: remote.Inbox, FollowID: act.ID, Target: target}
		if peer != "" {
			if act.Actor != peer || remote.Type != "Application" && remote.Type != "Service" {
				return store.ErrForbidden
			}
			return a.Store.Subscribe(ctx, member, false)
		}
		for _, p := range a.MutualPeers {
			if federation.Host(p.Actor) != host {
				continue
			}
			server := p.Mode == "mutual_server" && (remote.Type == "Service" || remote.Type == "Application")
			account := p.Mode == "mutual_account" && (remote.Type == "Person" || remote.Type == "Service")
			if remote.ID != p.Actor || act.Actor != p.Actor || !server && !account ||
				!(p.IncomingTarget == "actor" && target == a.actor() || server && p.IncomingTarget == "public" && target == federation.Public) {
				return store.ErrForbidden
			}
			return a.Store.SubscribeMutual(ctx, member, p.Mode)
		}
		if remote.Type != "Service" && remote.Type != "Application" {
			return errInvalidActivity
		}
		return a.Store.Subscribe(ctx, member, a.AutoApprove)
	case "Undo":
		id, target, err := act.UndoReference()
		if err != nil {
			return errInvalidActivity
		}
		if peer != "" && remote.ID != peer {
			if target != nil && target.Type != "Announce" {
				return store.ErrForbidden
			}
			if target == nil {
				known, e := a.Store.KnownAnnounce(ctx, id)
				if e != nil && !errors.Is(e, sql.ErrNoRows) {
					return e
				}
				if e != nil || known.Actor != act.Actor {
					return store.ErrForbidden
				}
			}
		}
		undoAccept := target != nil && target.Type == "Accept"
		if target == nil {
			undoAccept, err = a.Store.MutualAcceptKnown(ctx, id)
			if err != nil {
				return err
			}
		}
		if undoAccept {
			if remote.ID != act.Actor {
				return store.ErrForbidden
			}
			if act.To != nil && !act.To.Has(a.actor()) {
				return errInvalidActivity
			}
			var expected []string
			if target != nil {
				ref, err := target.ReverseReference(a.actor())
				if err != nil {
					return errInvalidActivity
				}
				expected = []string{ref}
			}
			return a.Store.RespondMutual(ctx, act.ID, act.Actor, remote.Inbox, "UndoAccept", id, expected...)
		}
		if target == nil {
			kind, object, e := a.Store.ControlReference(ctx, id, act.Actor)
			if e != nil {
				return e
			}
			if kind == "Follow" {
				return a.Store.Undo(ctx, act.ID, act.Actor, id, object)
			}
			if kind == "Block" {
				return a.Store.UndoBlock(ctx, act.ID, act.Actor, id)
			}
		}
		if target != nil && (target.Type == "Follow" || target.Type == "Block") {
			object, e := target.FollowTarget()
			if e != nil || object != local && (peer != "" || target.Type != "Follow" || object != federation.Public) {
				return errInvalidActivity
			}
			if target.Type == "Block" {
				return a.Store.UndoBlock(ctx, act.ID, act.Actor, id)
			}
			return a.Store.Undo(ctx, act.ID, act.Actor, id, object)
		}
		known, err := a.Store.KnownAnnounce(ctx, id)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil && known.Actor != act.Actor {
			return store.ErrForbidden
		}
		if err == nil && target != nil {
			object, e := undoAnnounceObject(target.Object)
			if e != nil || object != known.Object {
				return store.ErrForbidden
			}
		}
		c := store.IncomingActivity{ID: act.ID, Actor: act.Actor, Host: host, Kind: "Undo", Target: id, Object: known.Object, Author: known.Author, Mode: "reference", Signature: v.Kind, Retention: a.OriginalRetention}
		if v.Status == "verified" && act.To.Has(federation.Public) && safeControlObject(act.Object, "Announce") && safeControlEnvelope(body) {
			c.Mode = "original"
			c.Public = true
			c.Body = body
			c.Expires = v.Expires
		}
		return a.Store.Ingest(ctx, c)
	}
	return errInvalidActivity
}

// Undo authorization uses recorded identities, never a fresh fetch of a Note
// which may already be deleted. Embedded content is not forwarded by this path.
func undoAnnounceObject(raw json.RawMessage) (string, error) {
	var id string
	if json.Unmarshal(raw, &id) == nil && federation.Host(id) != "" {
		return id, nil
	}
	var note struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &note) != nil || (note.Type != "Note" && note.Type != "Question") || federation.Host(note.ID) == "" {
		return "", errInvalidActivity
	}
	return note.ID, nil
}
