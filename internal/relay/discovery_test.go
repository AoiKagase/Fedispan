package relay

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDiscoveryRegistration(t *testing.T) {
	m := http.NewServeMux()
	(&App{}).registerDiscovery(m)
	for _, path := range []string{"/inbox", "/outbox", "/admin", "/healthz", "/activities/a", "/followers", "/following"} {
		for _, method := range []string{"GET", "POST"} {
			if _, pattern := m.Handler(httptest.NewRequest(method, path, nil)); pattern != "" {
				t.Fatal("non-discovery route registered", pattern)
			}
		}
	}
}
