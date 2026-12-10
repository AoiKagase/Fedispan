package federation

import (
	"net/url"
	"strings"
	"time"
	"unicode"
)

// AtomURINamespace is necessary but not proof of author ownership. Callers
// must also verify the alias through the canonical public Object.
func AtomURINamespace(alias, object, author string) bool {
	origin := Host(object)
	if origin == "" || Host(author) != origin || len(alias) > 2048 || strings.IndexFunc(alias, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return false
	}
	if _, err := URL(alias); err == nil {
		return Host(alias) == origin
	}
	u, err := url.Parse(alias)
	if err != nil || u.Scheme != "tag" || u.Fragment != "" {
		return false
	}
	parts := strings.SplitN(u.Opaque, ":", 2)
	if len(parts) != 2 || parts[1] == "" {
		return false
	}
	authority := strings.Split(parts[0], ",")
	if len(authority) != 2 || authority[0] != origin {
		return false
	}
	for _, layout := range []string{"2006", "2006-01", "2006-01-02"} {
		if _, err = time.Parse(layout, authority[1]); err == nil {
			return true
		}
	}
	return false
}
