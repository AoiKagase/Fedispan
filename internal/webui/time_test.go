package webui

import (
	"testing"
	"time"

	"example.com/fedispan/internal/displaytime"
)

func TestJSTMidnight(t *testing.T) {
	at := time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)
	if got := displaytime.OptionalUnix(at.Unix()); got != "2027-01-01 00:00:00 JST" {
		t.Fatal(got)
	}
	if got := displaytime.OptionalUnix(0); got != "なし" {
		t.Fatal(got)
	}
	start := at.Add(-time.Hour)
	if chartHours(start, 0) != "23:00" || chartHours(start, 1) != "00:00" {
		t.Fatal("chart hours must wrap at JST midnight")
	}
}
