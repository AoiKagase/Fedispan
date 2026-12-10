package federation

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProxyConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name string
		c    ProxyConfig
		bad  bool
	}{
		{name: "absent"},
		{name: "default all", c: ProxyConfig{Enabled: true, URL: "https://proxy.example:8443"}},
		{name: "local proxy", c: ProxyConfig{Enabled: true, URL: "http://127.0.0.1:3128", Scope: "delivery"}},
		{name: "socks", c: ProxyConfig{Enabled: true, URL: "socks5://[::1]:1080"}},
		{name: "missing endpoint", c: ProxyConfig{Enabled: true}, bad: true},
		{name: "userinfo", c: ProxyConfig{Enabled: true, URL: "http://placeholder:placeholder@proxy.example:3128"}, bad: true},
		{name: "remote DNS", c: ProxyConfig{Enabled: true, URL: "socks5h://proxy.example:1080"}, bad: true},
		{name: "bad scope", c: ProxyConfig{Enabled: true, URL: "http://proxy.example:3128", Scope: "unknown"}, bad: true},
		{name: "path", c: ProxyConfig{Enabled: true, URL: "http://proxy.example:3128/path"}, bad: true},
		{name: "query", c: ProxyConfig{Enabled: true, URL: "http://proxy.example:3128?secret=placeholder"}, bad: true},
		{name: "partial", c: ProxyConfig{Enabled: true, URL: "http://proxy.example:3128", Username: "placeholder"}, bad: true},
		{name: "colon username", c: ProxyConfig{Enabled: true, URL: "http://proxy.example:3128", Username: "a:b", Password: "placeholder"}, bad: true},
		{name: "control", c: ProxyConfig{Enabled: true, URL: "http://proxy.example:3128", Username: "placeholder", Password: "test\nvalue"}, bad: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := ResolveProxyCredentials(tc.c, func(string) (string, bool) { return "", false })
			if (err != nil) != tc.bad {
				t.Fatalf("validation error=%v bad=%v", err, tc.bad)
			}
			if !tc.bad && c.Enabled && c.Scope == "" {
				t.Fatal("missing default scope")
			}
			if err != nil && strings.Contains(err.Error(), "placeholder") {
				t.Fatal("error leaked input")
			}
		})
	}
}

func TestProxyCredentialPrecedence(t *testing.T) {
	c := ProxyConfig{Enabled: true, URL: "https://proxy.example:8443", Username: "config-user", Password: "config-test-secret"}
	for _, tc := range []struct {
		name string
		env  map[string]string
		user string
		bad  bool
	}{
		{name: "config", user: "config-user"},
		{name: "environment", env: map[string]string{"FEDISPAN_PROXY_USERNAME": "env-user", "FEDISPAN_PROXY_PASSWORD": "env-test-secret"}, user: "env-user"},
		{name: "partial", env: map[string]string{"FEDISPAN_PROXY_USERNAME": "env-user"}, bad: true},
		{name: "empty", env: map[string]string{"FEDISPAN_PROXY_USERNAME": "", "FEDISPAN_PROXY_PASSWORD": ""}, bad: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveProxyCredentials(c, func(k string) (string, bool) { v, ok := tc.env[k]; return v, ok })
			if (err != nil) != tc.bad {
				t.Fatalf("unexpected validation: %v", err)
			}
			if err == nil && got.Username != tc.user {
				t.Fatal("wrong credential source")
			}
			b, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(b), "test-secret") || strings.Contains(string(b), "config-user") || strings.Contains(string(b), "env-user") {
				t.Fatal("marshaled config leaked credentials")
			}
		})
	}
}
