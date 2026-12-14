package federation

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
)

// These are vocabulary definitions, not fetched contexts. Prefix meanings are
// finite and explicit. Core authorization terms and JSON-LD aliases cannot be
// defined here. See ACTIVITYPUB-COMPATIBILITY.md for sources and limits.
var inlineTerms = func() map[string]any {
	m := map[string]any{
		"ostatus": "http://ostatus.org#", "toot": "http://joinmastodon.org/ns#",
		"schema": "http://schema.org#", "misskey": "https://misskey-hub.net/ns#",
		"gts": "https://gotosocial.org/ns#", "vcard": "http://www.w3.org/2006/vcard/ns#",
		"Key": "sec:Key", "Hashtag": "as:Hashtag", "Emoji": "toot:Emoji",
		"PropertyValue": "schema:PropertyValue", "value": "schema:value",
		"sensitive": "as:sensitive", "manuallyApprovesFollowers": "as:manuallyApprovesFollowers",
		"quoteUrl": "as:quoteUrl", "quoteUri": "http://fedibird.com/ns#quoteUri",
		"_misskey_quote": "https://misskey-hub.net/ns#_misskey_quote",
		"canFeature":     map[string]any{"@id": "https://w3id.org/fep/7aa9#canFeature", "@type": "@id"},
	}
	for _, n := range strings.Fields("atomUri inReplyToAtomUri conversation") {
		m[n] = "ostatus:" + n
	}
	for _, n := range strings.Fields("blurhash discoverable indexable memorial votersCount suspended showFeatured showMedia showRepliesInMedia") {
		m[n] = "toot:" + n
	}
	for _, n := range strings.Fields("_misskey_content _misskey_reaction _misskey_votes _misskey_summary _misskey_followedMessage _misskey_requireSigninToViewContents _misskey_makeNotesFollowersOnlyBefore _misskey_makeNotesHiddenBefore _misskey_license _misskey_talk _misskey_canChat isCat") {
		m[n] = "misskey:" + n
	}
	for _, n := range strings.Fields("movedTo alsoKnownAs") {
		m[n] = map[string]any{"@id": "as:" + n, "@type": "@id"}
	}
	for _, n := range strings.Fields("featured featuredTags") {
		m[n] = map[string]any{"@id": "toot:" + n, "@type": "@id"}
	}
	for _, n := range strings.Fields("interactionPolicy canQuote automaticApproval manualApproval interactingObject interactionTarget") {
		m[n] = map[string]any{"@id": "gts:" + n, "@type": "@id"}
	}
	for _, n := range strings.Fields("quote quoteAuthorization") {
		m[n] = map[string]any{"@id": "https://w3id.org/fep/044f#" + n, "@type": "@id"}
	}
	m["focalPoint"] = map[string]any{"@id": "toot:focalPoint", "@container": "@list"}
	m["attributionDomains"] = map[string]any{"@id": "toot:attributionDomains", "@container": "@set"}
	m["freeText"] = map[string]any{"@id": "misskey:freeText", "@type": "schema:text"}
	for _, n := range []string{"QuoteRequest", "QuoteAuthorization"} {
		m[n] = "https://w3id.org/fep/044f#" + n
	}
	return m
}()

// Sender-specific literal variants verified in Elythia types.go. They change
// only extension vocabularies; no authorization field can be redefined here.
var inlineVariants = map[string]string{
	"schema": "http://schema.org/", "Key": "https://w3id.org/security/v1#Key",
	"Hashtag": AS + "#Hashtag", "sensitive": AS + "#sensitive",
	"quoteUrl": "https://misskey-hub.net/ns#quoteUrl",
	"featured": "toot:featured", "_misskey_quote": "misskey:_misskey_quote",
}

// Friendica's fixed inline vocabulary differs from the other profiles for
// quote. Accept the complete definition only, without aliases or overrides.
var friendicaContext = func() map[string]any {
	m := map[string]any{
		"dfrn":          "http://purl.org/macgirvin/dfrn/1.0/",
		"diaspora":      "https://diasporafoundation.org/ns/",
		"litepub":       "http://litepub.social/ns#",
		"quote":         "https://w3id.org/fep/044f#quote",
		"directMessage": "litepub:directMessage", "EmojiReact": "litepub:EmojiReact",
		"emojiReactions": map[string]any{"@id": "http://fedibird.com/ns#emojiReactions", "@type": "@id"},
	}
	for _, name := range strings.Fields("ostatus vcard toot quoteUri quoteAuthorization QuoteAuthorization QuoteRequest gts interactingObject interactionTarget interactionPolicy canQuote automaticApproval manualApproval featured schema manuallyApprovesFollowers sensitive Hashtag quoteUrl conversation discoverable indexable votersCount PropertyValue value") {
		m[name] = inlineTerms[name]
	}
	return m
}()

// Friendica 2026.05 (stable) omits eight extensions found in develop.
// Match each profile as a whole, never an arbitrary subset or mixture.
var friendicaStableContext = func() map[string]any {
	m := maps.Clone(friendicaContext)
	for _, name := range strings.Fields("QuoteAuthorization QuoteRequest interactingObject interactionTarget EmojiReact emojiReactions indexable votersCount") {
		delete(m, name)
	}
	return m
}()

// Friendica 2026.08-rc, src/Protocol/ActivityPub.php at 92ea60594049.
var friendicaRCContext = func() map[string]any {
	m := maps.Clone(friendicaContext)
	for _, name := range []string{"EmojiReact", "emojiReactions", "votersCount"} {
		delete(m, name)
	}
	return m
}()

var ErrUnknownInlineContext = errors.New("unrecognized original context definition")

func inlineOriginalContext(m map[string]any) error {
	if reflect.DeepEqual(m, friendicaContext) || reflect.DeepEqual(m, friendicaStableContext) || reflect.DeepEqual(m, friendicaRCContext) {
		return nil
	}
	if len(m) > 96 {
		return fmt.Errorf("original inline context limit")
	}
	for k, v := range m {
		expected, ok := inlineTerms[k]
		if variant, ok := inlineVariants[k]; ok && v == variant {
			continue
		}
		if !ok || !reflect.DeepEqual(expected, v) {
			return ErrUnknownInlineContext
		}
	}
	return nil
}

// One policy for LDS and JCS, including nested objects. JSON-LD keyword forms
// other than @context are deliberately excluded: authorization uses compact AP
// fields, not arbitrary aliases or expanded JSON-LD. Bounds apply before crypto.
func originalSemantics(ctx context.Context, doc any) error {
	nodes := 0
	var walk func(any, int) error
	walk = func(v any, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		nodes++
		if nodes > 2048 || depth > 32 {
			return fmt.Errorf("original semantic complexity limit")
		}
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				if k == "directMessage" && val != false {
					return fmt.Errorf("direct messages unsupported")
				}
				if k == "@context" {
					if err := originalContext(val); err != nil {
						return err
					}
					continue
				}
				if strings.HasPrefix(k, "@") || strings.Contains(k, ":") {
					return fmt.Errorf("expanded original fields unsupported")
				}
				if err := walk(val, depth+1); err != nil {
					return err
				}
			}
		case []any:
			for _, val := range x {
				if err := walk(val, depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(doc, 0)
}
