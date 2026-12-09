package relay

import (
	"testing"
	"time"
)

func TestCircuitHalfOpenAndRecovery(t *testing.T) {
	a := New(nil, "https://fedispan.example", nil, nil, false)
	now := time.Now()
	for i := 0; i < 5; i++ {
		if a.circuitDelay("remote.example", now) != 0 {
			t.Fatal("opened before threshold")
		}
		a.circuitResult("remote.example", true, now)
	}
	if a.circuitDelay("remote.example", now) <= 0 {
		t.Fatal("failed destination still allowed")
	}
	later := now.Add(31 * time.Second)
	if a.circuitDelay("remote.example", later) != 0 {
		t.Fatal("probe blocked")
	}
	if a.circuitDelay("remote.example", later) <= 0 {
		t.Fatal("concurrent probe allowed")
	}
	a.circuitResult("remote.example", false, later)
	if a.circuitDelay("remote.example", later) != 0 {
		t.Fatal("successful probe did not close circuit")
	}
}
