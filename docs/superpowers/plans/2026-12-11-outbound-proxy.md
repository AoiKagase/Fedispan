# Outbound Proxy Implementation Plan

> **For agentic workers:** Use superpowers:executing-plans inline, with a fresh whole-change review before completion. Track the checks below as evidence becomes available.

**Goal:** Implement fail-closed HTTP/HTTPS CONNECT and SOCKS5 federation routing, with config/environment authentication.

**Architecture:** Validate every destination DNS answer and tunnel to a numeric IP beneath net/http. Separate delivery/fetch clients share a proxy policy and breaker; preserve ledger and signature contracts.

**Tech Stack:** Go 1.27.4+, net/http, crypto/tls, existing SQLite and mkq v1.7.0. No new dependencies planned.

**Spec:** ../specs/2026-12-10-outbound-proxy-design.md (approved with config authentication addition).

## Global Constraints

- SQLite v15, mkq v1.7.0, official AddBulk and EnqueueBatch remain unchanged.
- No production SSRF bypass, direct fallback, TLS interception, credential logging or real confidential fixture data.
- Support CGO-disabled Linux/FreeBSD; distinguish local tests, external interoperability and real egress secrecy.
- Preserve unresolved RELEASE-GATES and all original Activity/signature bytes.

## Review Focus

- Partial or empty environment credentials must not silently mix with config credentials.
- Buffered CONNECT parsing must not lose bytes, overread indefinitely or leak connections on cancellation.
- Proxy errors, including CONNECT 410, must never be interpreted as destination HTTP responses.
- A shared proxy outage must delay jobs without consuming recipient retries or opening recipient breakers.
- All-mode key/original/metadata fetches must not use a direct fallback.

## Task 1: Credential configuration and policy

Files: internal/federation/proxy_config.go, proxy_config_test.go; cmd/fedispan/main.go and config tests.
Interface: ProxyConfig{Enabled, URL, Scope, Username, Password}; ResolveProxyCredentials(ProxyConfig, lookup) (ProxyConfig,error); NewOutboundClients(ProxyConfig) (*OutboundClients,error).

- [x] Add failing table tests for defaults, bad URL/scope/partial credentials and environment precedence.
- [x] Run focused tests and observe missing symbols/assertion failures.
- [x] Implement strict validation with sanitized errors; wire startup config and example.
- [x] Run federation/config tests; inspect diff for credential exposures.

## Task 2: Numeric-IP tunnels and fail-closed transport

Files: internal/federation/proxy.go, proxy_socks.go, proxy_test.go, transport.go.
Interfaces: OutboundClients{Delivery, Fetch *http.Client}; CloseIdleConnections(); Snapshot() ProxySnapshot; ProxyError with bounded Category; internal context-aware tunnel dialers.

- [x] Build local TLS destinations and HTTP/HTTPS/SOCKS5 fixtures; first verify missing proxy routing fails.
- [x] Implement validated numeric destinations, independent TLS layers, bounded CONNECT parsing, auth isolation, deadlines/cancellation and pooled HTTP/2.
- [x] Test IPv4/IPv6, unsafe/mixed DNS, rebinding, environment immunity, invalid TLS, oversized/malformed responses, auth rejection, keep-alive and no fallback.
- [x] Run focused federation tests and local latency/reuse benchmark.

## Task 3: Routing, breaker and lifecycle

Files: internal/relay/relay.go, proxy.go and proxy_test.go; cmd/fedispan/main.go; original.go as required.
Interfaces: App delivery client and proxy snapshot callback; ProxyError to Delay conversion; OutboundClients shared process breaker.

- [x] Add failing worker tests for proxy 410, proxy outage, recovery and all/delivery fetch routing.
- [x] Install policy clients before workers/server; sanitize network errors; check proxy breaker before BeginAttempt; proxy failures return Delay without recipient breaker updates.
- [x] Preserve destination 410, original verification, Actor Delete, Delete/Undo and old job checks; close idle connections after drain.
- [x] Run relay/store/mkqadapter regressions and disposable Redis tests when available.

## Task 4: Authenticated administration and operational documents

Files: internal/webui/server.go, assets/page.html, proxy tests; internal/telemetry/proxy.go; README.md, AGENTS.md, config.example.json, docs/{DESIGN,IMPLEMENTATION,VALIDATION,RELEASE-GATES,OUTBOUND-PROXY}.md, SECURITY.md, CHANGELOG.md.

- [x] Add auth/privacy tests proving proxy state appears only in administration/metrics.
- [x] Expose bounded proxy counters, connection histogram, breaker state and current eligible waiting delivery count without sensitive labels.
- [x] Document config auth, environment precedence, local DNS, proxy ACLs, firewall allowlists, Linux/FreeBSD, privacy and unresolved real-world tests.
- [x] Run webui/telemetry tests and changed-content confidentiality inspection.

## Task 5: Required verification and independent review

- [x] gofmt, go test ./..., go test -race ./..., go vet ./..., go mod tidy -diff, go mod verify and govulncheck ./....
- [x] Disposable Redis, Linux/FreeBSD CGO-disabled builds, candidate/SBOM generation and CI where available; record exact limitations and do not borrow prior evidence.
- [x] Fresh independent review; fix material findings with regression tests, then rerun affected checks.
- [x] Inspect final diff and generated deliverables, update evidence and report remaining release gates.

## Execution ledger

- Design approval: user instructed implementation to proceed; config authentication is included.
- Native inline execution selected to avoid interface overlap; independent final review is required.
- Initial checkout: clean except this task's design document. Git metadata initially denied branch creation; retry uses approval review.
- Baseline: go test ./... started; pending result.
- Research: official net/http, TLS and SOCKS RFC lookup attempted; browser network response failed. Local Go standard-library source will be inspected alongside RFC retrieval retry.

### Verified execution status

- Tasks 1–4 complete: config/environment pair selection, bounded numeric tunnels, scoped routing, shared breaker/recipient separation, authenticated diagnostics and operational documents.
- Task 5 local gates complete: final Linux disposable-Redis unit/race each 505 pass, 0 fail, 0 skip; format/vet/tidy-diff/verify/govulncheck and release-tool Python regressions PASS. Machine-readable source fingerprint: docs/OUTBOUND-PROXY-RESULTS.json.
- Review rulings: separate SOCKS destination REP3–6 from proxy failure; retain original request cancellation across net/http dial detachment; abort raw TCP on failed nested TLS to avoid close-notify stalls. Each was reproduced before correction and checked by an independent reviewer.
- Ruling: metrics stay with the per-application federation policy and reuse telemetry.Histogram, avoiding a second global policy/state source. Work stays on a dedicated codex branch in the current checkout; no unrelated changes were present. No schema, queue identity, module or dependency changes.
- Task 5 complete: code commit 827562d, GitHub Actions run 48588129317, all four jobs PASS; CI unit/race each 505 PASS, 0 fail, 0 skip. Both clean CI candidates/SBOMs downloaded and checked, including four checksums per target. Canonical committed-source Linux/FreeBSD binaries match CI; raw working-copy CRLF differences are documented without rewriting unrelated files.
- Final scope: source implementation and feasible local/CI gates complete. External IP secrecy, Squid interoperability, FreeBSD runtime, prolonged load, signing/publication and the pre-existing release blockers remain explicitly unverified/unapproved.
