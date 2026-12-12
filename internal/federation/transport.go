package federation

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const MediaType = "application/activity+json"

var ErrUnsafeDestination = errors.New("unsafe federation destination")

// Strict prototype policy: DNS HTTPS origins, port 443 only, no credentials,
// fragments or redirects. Never use an environment HTTP proxy for federation.
func URL(s string) (*url.URL, error) {
	u, e := url.Parse(s)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.Fragment != "" || u.Hostname() == "" || u.Hostname() != strings.ToLower(u.Hostname()) || strings.HasSuffix(u.Hostname(), ".") || strings.ContainsAny(u.Hostname(), "%\\") || u.Port() != "" && u.Port() != "443" || !strings.Contains(u.Hostname(), ".") {
		return nil, fmt.Errorf("invalid HTTPS URL")
	}
	if _, e := netip.ParseAddr(u.Hostname()); e == nil {
		return nil, fmt.Errorf("IP literal forbidden")
	}
	for _, label := range strings.Split(u.Hostname(), ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return nil, fmt.Errorf("invalid DNS host")
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return nil, fmt.Errorf("invalid DNS host")
			}
		}
	}
	return u, nil
}
func Host(s string) string {
	u, e := URL(s)
	if e != nil {
		return ""
	}
	return u.Hostname()
}

var denied = []netip.Prefix{netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20")}
var globalV6 = netip.MustParsePrefix("2000::/3")

func publicIP(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.Is6() && !globalV6.Contains(a) {
		return false
	}
	for _, p := range denied {
		if p.Contains(a) {
			return false
		}
	}
	return true
}
func NewHTTPClient() *http.Client {
	return newHTTPClient(nil)
}

func newHTTPClient(dial func(context.Context, string, string) (net.Conn, error)) *http.Client {
	d := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	t := &http.Transport{Proxy: nil, ForceAttemptHTTP2: true, MaxIdleConns: 128, MaxIdleConnsPerHost: 4, MaxConnsPerHost: 8, IdleConnTimeout: 60 * time.Second, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 10 * time.Second, MaxResponseHeaderBytes: 64 << 10, DisableCompression: true,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dialDirect(ctx, network, addr, net.DefaultResolver.LookupNetIP, d.DialContext)
		}}
	if dial != nil {
		t.DialContext = dial
	}
	return &http.Client{Transport: t, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func dialDirect(ctx context.Context, network, addr string, lookup func(context.Context, string, string) ([]netip.Addr, error), connect func(context.Context, string, string) (net.Conn, error)) (net.Conn, error) {
	host, port, e := net.SplitHostPort(addr)
	if e != nil || port != "443" {
		return nil, ErrUnsafeDestination
	}
	// A pooled transport may keep dialing after the initiating request ends.
	// Bound DNS and all numeric attempts together.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, e := lookup(ctx, "ip", host)
	if e != nil {
		return nil, e
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("no addresses")
	}
	for _, ip := range ips {
		if !publicIP(ip) {
			return nil, ErrUnsafeDestination
		}
	}
	var last error
	deadline, _ := ctx.Deadline()
	for i, ip := range ips {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// Leave time for fallback when the first address family is unreachable.
		attempt, stop := context.WithTimeout(ctx, time.Until(deadline)/time.Duration(len(ips)-i))
		c, e := connect(attempt, network, net.JoinHostPort(ip.String(), port))
		stop()
		if e == nil {
			return c, nil
		}
		last = e
	}
	return nil, last
}
