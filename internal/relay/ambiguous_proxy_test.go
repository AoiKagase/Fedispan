package relay

import (
	"testing"
	"time"
)

func TestAmbiguousProxyBackoffIsDestinationScoped(t *testing.T) {
	a := New(nil, "https://relay.example", nil, nil, false)
	now := time.Now()
	a.ambiguousProxyResult("blocked.example", true, now, now)
	if d := a.ambiguousProxyDelay("blocked.example", now); d < 30*time.Second || d > time.Minute {
		t.Fatal("missing initial backoff", d)
	}
	if a.ambiguousProxyDelay("healthy.example", now) != 0 {
		t.Fatal("healthy recipient stopped")
	}
	later := now.Add(time.Minute)
	if a.ambiguousProxyDelay("blocked.example", later) != 0 {
		t.Fatal("probe not admitted")
	}
	if a.ambiguousProxyDelay("blocked.example", later) == 0 {
		t.Fatal("concurrent probe admitted")
	}
	a.ambiguousProxyResult("blocked.example", true, later, later)
	if a.ambiguousProxyDelay("blocked.example", later) < time.Minute {
		t.Fatal("backoff did not grow")
	}
	a.ambiguousProxyResult("blocked.example", false, now, later)
	if a.ambiguousProxyDelay("blocked.example", later) == 0 {
		t.Fatal("old success cleared newer failure")
	}
	for i := 0; i < 20; i++ {
		a.ambiguousProxyResult("blocked.example", true, later, later)
	}
	if a.ambiguousProxyDelay("blocked.example", later) > 10*time.Minute {
		t.Fatal("backoff is unbounded")
	}
	a.ambiguousProxyResult("blocked.example", false, later, later)
	if a.ambiguousProxyDelay("blocked.example", later) != 0 {
		t.Fatal("fresh success did not recover")
	}
}

func TestOldRequestCannotReleaseNewAmbiguousProxyProbe(t *testing.T) {
	a := New(nil, "https://relay.example", nil, nil, false)
	now := time.Now()
	_, old := a.ambiguousProxyPermit("blocked.example", now)
	a.ambiguousProxyResult("blocked.example", true, now, now)
	later := now.Add(time.Minute)
	delay, probe := a.ambiguousProxyPermit("blocked.example", later)
	if delay != 0 || probe == 0 {
		t.Fatal("missing probe lease")
	}
	a.releaseAmbiguousProxyProbe("blocked.example", old)
	if delay, _ = a.ambiguousProxyPermit("blocked.example", later); delay == 0 {
		t.Fatal("old request released newer probe")
	}
	a.releaseAmbiguousProxyProbe("blocked.example", probe)
	if delay, _ = a.ambiguousProxyPermit("blocked.example", later); delay != 0 {
		t.Fatal("owner could not release probe")
	}
}
