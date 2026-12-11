package relay

import (
	"testing"
	"time"
)

func circuitTestDelay(a *App, host string, at time.Time) time.Duration {
	delay, _ := a.circuitPermit(host, at)
	return delay
}

func circuitTestResult(a *App, host string, failed bool, at time.Time) {
	a.circuitResult(host, failed, 0, at, at)
}

func TestCircuitHalfOpenAndRecovery(t *testing.T) {
	a := New(nil, "https://fedispan.example", nil, nil, false)
	now := time.Now()
	for i := 0; i < 5; i++ {
		if circuitTestDelay(a, "remote.example", now) != 0 {
			t.Fatal("opened before threshold")
		}
		circuitTestResult(a, "remote.example", true, now)
	}
	if circuitTestDelay(a, "remote.example", now) <= 0 {
		t.Fatal("failed destination still allowed")
	}
	later := now.Add(31 * time.Second)
	if circuitTestDelay(a, "remote.example", later) != 0 {
		t.Fatal("probe blocked")
	}
	if circuitTestDelay(a, "remote.example", later) <= 0 {
		t.Fatal("concurrent probe allowed")
	}
	circuitTestResult(a, "remote.example", false, later)
	if circuitTestDelay(a, "remote.example", later) != 0 {
		t.Fatal("successful probe did not close circuit")
	}
}
