package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOriginalRetentionConfigBounds(t *testing.T) {
	for _, tc := range []struct {
		value string
		ok    bool
	}{{"", true}, {",\"original_retention_hours\":1", true}, {",\"original_retention_hours\":168", true}, {",\"original_retention_hours\":0", false}, {",\"original_retention_hours\":169", false}} {
		p := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(p, []byte(`{"base_url":"https://relay.example"`+tc.value+`}`), 0600); err != nil {
			t.Fatal(err)
		}
		c, err := load(p)
		if (err == nil) != tc.ok {
			t.Fatalf("%s: accepted=%v want=%v", tc.value, err == nil, tc.ok)
		}
		if err == nil && tc.value == "" && c.OriginalRetentionHours != 24 {
			t.Fatal("default original retention")
		}
	}
}
