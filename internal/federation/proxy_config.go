package federation

import (
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// ProxyConfig is startup-only configuration. Credentials are never exported by JSON.
type ProxyConfig struct {
	Enabled  bool   `json:"enabled"`
	URL      string `json:"url"`
	Scope    string `json:"scope"`
	Username string `json:"username"`
	Password string `json:"password"`
}

func (c ProxyConfig) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Enabled bool   `json:"enabled"`
		Scope   string `json:"scope"`
	}{c.Enabled, c.Scope})
}

// ResolveProxyCredentials selects complete credential pairs, never a mixture.
// lookup distinguishes absent from explicitly empty environment variables.
func ResolveProxyCredentials(c ProxyConfig, lookup func(string) (string, bool)) (ProxyConfig, error) {
	if lookup != nil {
		user, up := lookup("FEDISPAN_PROXY_USERNAME")
		password, pp := lookup("FEDISPAN_PROXY_PASSWORD")
		if up || pp {
			if !up || !pp || user == "" || password == "" {
				return ProxyConfig{}, errors.New("proxy environment credentials require a nonempty pair")
			}
			c.Username, c.Password = user, password
		}
	}
	if _, err := c.endpoint(); err != nil {
		return ProxyConfig{}, err
	}
	if c.Enabled && c.Scope == "" {
		c.Scope = "all"
	}
	return c, nil
}

func (c ProxyConfig) endpoint() (*url.URL, error) {
	invalid := func() (*url.URL, error) { return nil, errors.New("invalid outbound proxy configuration") }
	if c.Scope != "" && c.Scope != "all" && c.Scope != "delivery" {
		return invalid()
	}
	if (c.Username == "") != (c.Password == "") || len(c.Username) > 255 || len(c.Password) > 255 || strings.Contains(c.Username, ":") {
		return invalid()
	}
	for _, s := range []string{c.Username, c.Password} {
		for _, r := range s {
			if r < 32 || r == 127 {
				return invalid()
			}
		}
	}
	if c.URL == "" {
		if c.Enabled || c.Username != "" {
			return invalid()
		}
		return nil, nil
	}
	u, err := url.Parse(c.URL)
	if err != nil || u.Opaque != "" || u.User != nil || u.Hostname() == "" || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(u.Hostname(), "%\\\r\n\t ") {
		return invalid()
	}
	switch u.Scheme {
	case "http", "https", "socks5":
	default:
		return invalid()
	}
	if _, err := netip.ParseAddr(u.Hostname()); err != nil {
		if len(u.Hostname()) > 253 || strings.HasSuffix(u.Hostname(), ".") {
			return invalid()
		}
		for _, label := range strings.Split(u.Hostname(), ".") {
			if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
				return invalid()
			}
			for _, r := range label {
				if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
					return invalid()
				}
			}
		}
	}
	port := u.Port()
	if port == "" {
		switch u.Scheme {
		case "http":
			port = "80"
		case "https":
			port = "443"
		case "socks5":
			port = "1080"
		}
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 || strings.HasSuffix(u.Host, ":") {
		return invalid()
	}
	u.Host = net.JoinHostPort(u.Hostname(), port)
	return u, nil
}
