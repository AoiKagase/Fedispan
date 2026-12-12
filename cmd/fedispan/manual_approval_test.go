package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestManualApprovalConfig(t *testing.T) {
	for _, tc := range []struct {
		extra         string
		valid, manual bool
	}{
		{"", true, false},
		{`,"participation_policy":"invite_only"`, true, false},
		{`,"participation_policy":"manual_approval"`, true, true},
		{`,"participation_policy":"manual_approval","auto_approve":true`, false, false},
		{`,"participation_policy":"open"`, false, false},
	} {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(`{"base_url":"https://relay.example"`+tc.extra+"}"), 0600); err != nil {
			t.Fatal(err)
		}
		c, err := load(path)
		if (err == nil) != tc.valid || err == nil && c.manualApproval() != tc.manual {
			t.Fatalf("%s: %v", tc.extra, err)
		}
	}
}
