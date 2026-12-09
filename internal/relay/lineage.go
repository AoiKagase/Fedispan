package relay

// One process owns this data directory. Serializing each object's destination
// prevents its cancellation from overtaking a still-running local HTTP send.
func (a *App) acquireLineage(key string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lineages[key] {
		return false
	}
	a.lineages[key] = true
	return true
}
func (a *App) releaseLineage(key string) { a.mu.Lock(); delete(a.lineages, key); a.mu.Unlock() }
