package main

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestLogTimeJST(t *testing.T) {
	var out bytes.Buffer
	at := time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)
	record := slog.NewRecord(at, slog.LevelInfo, "sample", 0)
	if err := logHandler(&out).Handle(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "time=2027-01-01T00:00:00.000+09:00") {
		t.Fatal(out.String())
	}
}
