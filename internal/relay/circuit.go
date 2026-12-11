package relay

import "time"

type circuit struct {
	failures int
	until    time.Time
	probe    bool
	lease    uint64
	failedAt time.Time
}

func (a *App) circuitPermit(host string, now time.Time) (time.Duration, uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.circuits[host]
	if c == nil || c.failures < 5 {
		return 0, 0
	}
	if now.Before(c.until) {
		return c.until.Sub(now), 0
	}
	if c.probe {
		return time.Second, 0
	}
	c.probe = true
	a.circuitSequence++
	c.lease = a.circuitSequence
	return 0, c.lease
}

func (a *App) releaseCircuitProbe(host string, lease uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c := a.circuits[host]; lease != 0 && c != nil && c.lease == lease {
		c.probe = false
	}
}

func (a *App) circuitResult(host string, failed bool, lease uint64, started, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.circuits[host]
	// A previous request must not finish a newer recovery probe or clear a
	// failure observed after that request started.
	if c != nil && (lease != 0 && c.lease != lease || started.Before(c.failedAt)) {
		return
	}
	if !failed {
		delete(a.circuits, host)
		return
	}
	if c == nil {
		c = &circuit{}
		a.circuits[host] = c
	}
	c.failures++
	if lease != 0 && c.lease == lease {
		c.probe = false
	}
	c.failedAt = now
	if c.failures >= 5 {
		c.until = now.Add(30 * time.Second)
	}
}
