package main

import (
	"os"
	"strings"
	"testing"
)

func TestVersionWithoutConfig(t *testing.T) {
	old := os.Args
	defer func() { os.Args = old }()
	os.Args = []string{"fedispan", "-config", "missing.json", "version"}
	if err := run(); err != nil {
		t.Fatal(err)
	}
}

func TestInitRefusesLegacyDatabase(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.WriteFile("relay.sqlite3", []byte("legacy database"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("config.json", []byte(`{"base_url":"https://fedispan.example","data_dir":"."}`), 0600); err != nil {
		t.Fatal(err)
	}
	old := os.Args
	defer func() { os.Args = old }()
	os.Args = []string{"fedispan", "init"}
	if err := run(); err == nil || !strings.Contains(err.Error(), "legacy database") {
		t.Fatalf("got %v, want explicit migration error", err)
	}
	for _, path := range []string{"fedispan.sqlite3", "actor.pem"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected initialization of %s: %v", path, err)
		}
	}
}
