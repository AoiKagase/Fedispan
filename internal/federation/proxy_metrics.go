package federation

import (
	"fmt"
	"io"
)

func writeProxyMetrics(w io.Writer, s ProxySnapshot) {
	enabled, open := 0, 0
	if s.Enabled {
		enabled = 1
	}
	if s.Breaker != "closed" {
		open = 1
	}
	fmt.Fprintf(w, "fedispan_proxy_enabled %d\nfedispan_proxy_breaker_open %d\n", enabled, open)
	observed, connected := 0, 0
	if s.State != "unknown" && s.State != "disabled" {
		observed = 1
	}
	if s.State == "connected" {
		connected = 1
	}
	fmt.Fprintf(w, "fedispan_proxy_state_observed %d\nfedispan_proxy_connected %d\nfedispan_proxy_scope{scope=%q} 1\n", observed, connected, s.Scope)
	fmt.Fprintf(w, "fedispan_proxy_requests_total %d\nfedispan_proxy_connections_total %d\nfedispan_proxy_failures_total %d\n", s.Requests, s.Connections, s.Failures)
	fmt.Fprintf(w, "fedispan_proxy_authentication_failures_total %d\nfedispan_proxy_connect_failures_total %d\nfedispan_proxy_tls_failures_total %d\nfedispan_proxy_dns_failures_total %d\n", s.AuthenticationFailures, s.ConnectFailures, s.TLSFailures, s.DNSFailures)
	fmt.Fprintf(w, "fedispan_proxy_ambiguous_connect_failures_total %d\n", s.AmbiguousFailures)
}
