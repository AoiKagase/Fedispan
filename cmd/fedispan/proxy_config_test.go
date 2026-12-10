package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestConfigProxyAuthentication(t *testing.T) {
	t.Setenv("FEDISPAN_PROXY_USERNAME", "environment-user")
	t.Setenv("FEDISPAN_PROXY_PASSWORD", "environment-password")
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(`{"base_url":"https://relay.example","outbound_proxy":{"enabled":true,"url":"https://proxy.example:8443","username":"config-user","password":"config-password"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.OutboundProxy.Scope != "all" || c.OutboundProxy.Username != "environment-user" || c.OutboundProxy.Password != "environment-password" {
		t.Fatal("proxy config/credential precedence incorrect")
	}
	t.Setenv("FEDISPAN_PROXY_PASSWORD", "")
	if _, err := load(p); err == nil {
		t.Fatal("empty environment credentials accepted")
	}
}

func TestConfigProxySecretsRequirePrivateFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permission semantics")
	}
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(`{"base_url":"https://relay.example","outbound_proxy":{"enabled":true,"url":"https://proxy.example:8443","username":"config-user","password":"config-password"}}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := load(p); err == nil {
		t.Fatal("world-readable credential configuration accepted")
	}
}
