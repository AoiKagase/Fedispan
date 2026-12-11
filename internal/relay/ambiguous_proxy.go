package relay

import (
	"math/rand/v2"
	"time"
)

type ambiguousProxyCircuit struct {
	failures        int
	until, failedAt time.Time
	probe           bool
	lease           uint64
}

// Ambiguous tunnel failures neither open the shared proxy circuit nor spend
// recipient retry attempts. Only one request per destination probes recovery.
func (a *App) ambiguousProxyDelay(host string, at time.Time) time.Duration {
	delay, _ := a.ambiguousProxyPermit(host, at)
	return delay
}

func (a *App) ambiguousProxyPermit(host string, at time.Time) (time.Duration, uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.ambiguousProxy[host]
	if c == nil {
		return 0, 0
	}
	if at.Before(c.until) {
		return c.until.Sub(at), 0
	}
	if c.probe {
		return time.Second, 0
	}
	c.probe = true
	a.ambiguousSequence++
	c.lease = a.ambiguousSequence
	return 0, c.lease
}

func (a *App) ambiguousProxyResult(host string, failed bool, started, at time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.ambiguousProxy[host]
	if !failed {
		if c != nil && !started.Before(c.failedAt) {
			delete(a.ambiguousProxy, host)
		}
		return
	}
	if a.ambiguousProxy == nil {
		a.ambiguousProxy = map[string]*ambiguousProxyCircuit{}
	}
	if c == nil {
		c = &ambiguousProxyCircuit{}
		a.ambiguousProxy[host] = c
	}
	if c.failures < 6 {
		c.failures++
	}
	delay := 30 * time.Second * time.Duration(1<<uint(c.failures-1))
	delay += time.Duration(rand.Float64() * float64(delay) / 4)
	if delay > 10*time.Minute {
		delay = 10 * time.Minute
	}
	c.until, c.failedAt, c.probe = at.Add(delay), at, false
}

func (a *App) releaseAmbiguousProxyProbe(host string, lease uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c := a.ambiguousProxy[host]; lease != 0 && c != nil && c.lease == lease {
		c.probe = false
	}
}
