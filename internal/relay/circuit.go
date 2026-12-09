package relay

import "time"

type circuit struct {
	failures int
	until    time.Time
	probe    bool
}

func (a *App) circuitDelay(host string, now time.Time) time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.circuits[host]
	if c == nil || c.failures < 5 {
		return 0
	}
	if now.Before(c.until) {
		return c.until.Sub(now)
	}
	if c.probe {
		return time.Second
	}
	c.probe = true
	return 0
}
func (a *App) circuitResult(host string, failed bool, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !failed {
		delete(a.circuits, host)
		return
	}
	c := a.circuits[host]
	if c == nil {
		c = &circuit{}
		a.circuits[host] = c
	}
	c.failures++
	c.probe = false
	if c.failures >= 5 {
		c.until = now.Add(30 * time.Second)
	}
}
