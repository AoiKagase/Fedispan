# FediSpan outbound proxy design

Status: approved for implementation on 2026-12-11, including config authentication.

## Intent and constraints

Prevent disclosure of the relay origin address to federation HTTP peers by routing
selected outbound traffic through an explicitly configured forward proxy. Preserve
the existing DNS/public-IP checks, signatures, TLS verification, SQLite v15 ledger,
mkq v1.7.0 AddBulk, delivery generations and Actor Delete staging contract.
Existing release gates remain open unless separately measured and resolved.

The user additionally requires proxy authentication from the configuration file,
alongside environment variables. Real credentials must never be written into
tracked project materials, logs, generated reports or test fixtures.

## Approaches

1. Recommended: implement bounded HTTP/HTTPS CONNECT negotiation beneath the
   existing HTTP transport. Resolve federation DNS locally, validate every answer,
   and tunnel to a validated numeric address. The transport retains the original
   hostname for destination TLS, request signing and HTTP pooling. SOCKS5 uses the
   same validated numeric destinations.
2. Standard transport proxy routing by hostname is simpler but lets the proxy
   resolve the destination again. It does not satisfy the requested binding of
   validated IP to actual destination and is rejected for that reason.

The first approach was approved. No interception
TLS, hostname rewrite, direct fallback or production SSRF test bypass is allowed.

## Configuration and credential precedence

Illustrative configuration; values below are placeholders, never real secrets:

```json
{
  "outbound_proxy": {
    "enabled": true,
    "url": "https://proxy.example.net:8443",
    "scope": "all",
    "username": "<PROXY_USERNAME>",
    "password": "<PROXY_PASSWORD>"
  }
}
```

Omitted configuration or enabled=false preserves direct mode. Enabled with an
omitted scope defaults to all; supported scopes are all and delivery. Reject
invalid schemes, ports, URL credentials, paths other than an empty path, queries,
fragments, partial credentials and malformed hostnames during startup. Permit
explicit local/VPN proxy endpoints without relaxing federation destination rules.
Support http, https and socks5; do not offer remote destination DNS resolution.

Credentials are selected as a pair. If either FEDISPAN_PROXY_USERNAME or
FEDISPAN_PROXY_PASSWORD is present, require both to be present and nonempty;
use that pair exclusively. Otherwise use the config username/password pair,
requiring both nonempty or both absent. Never combine sources. Reject control
characters and protocol-specific invalid lengths/characters. Use Basic proxy
authentication for HTTP/HTTPS CONNECT and username/password authentication for
SOCKS5. No other proxy authentication protocols are promised.

Runtime configuration containing real secrets must be supplied outside source
control, use owner-only permissions where supported, and be excluded from
FediSpan backup/export and release tooling. Examples contain empty credentials
or explicit placeholders. Do not add a credential editor to the web UI. Credential
rotation requires process restart. Describe cleartext HTTP/SOCKS5 authentication
risks and recommend HTTPS or a protected VPN path.

## Routing and destination security

Use one outbound HTTP policy configured at application startup, with separate
delivery and fetch clients sharing the appropriate transports. All mode applies
to POSTs and every federation fetch, including actor/signing keys, originals,
canonical Objects and server metadata. Delivery mode proxies only delivery POSTs;
document that fetches may reveal the origin address. Review all constructors and
nil-client fallbacks, including OriginalVerifier, to prevent bypass of all mode.
Default HTTP clients and ambient HTTP_PROXY/HTTPS_PROXY/ALL_PROXY/NO_PROXY have no
effect. Redis, SQLite, incoming HTTP and local administration are outside scope.

Retain current HTTPS DNS-name destination URLs and port 443 restriction. IPv4 and
IPv6 refer to resolved endpoint addresses; do not newly permit literal-IP ActivityPub
URLs. Validate every DNS answer before any connection; one unsafe answer rejects
the destination. CONNECT authority and SOCKS5 requests use the selected numeric
address and port, including correct IPv6 encoding. If an address fails, subsequent
attempts may use only validated addresses through the same configured proxy.
No proxy-side destination hostname lookup is used. Local DNS remains required;
DNS and public DNS records can disclose network information independently.

Proxy TLS validates the proxy hostname. Destination TLS independently validates
the original federation hostname. Keep request URL, Host, request-target, SNI,
Digest, Content-Digest and all existing signature/original bytes unchanged. Proxy
authorization exists only on the proxy negotiation, never inside the tunnel.
Never inject origin-address forwarding headers. Reject redirects as today.

## Connection management

Reuse net/http pooling, HTTP/2 negotiation and existing response/body timeouts.
Bound proxy TCP connect, proxy TLS, CONNECT/SOCKS negotiation and destination TLS
individually, initially at five seconds each within the existing total request
timeout. Cap CONNECT response headers at 16 KiB. Strictly parse CONNECT status and
reject malformed responses; non-2xx never produces an origin HTTP response.
Ensure buffered bytes are preserved correctly when handing off the tunnel.
Context cancellation closes in-progress negotiation connections immediately;
clear negotiation deadlines before returning a successful tunnel. Close every
failed connection and idle transports during shutdown.

The builder may settle internal helper structure, parser details, test seams and
whether the already available SOCKS library safely supports context cancellation.
Adding/updating a dependency requires official API, maintenance, license and
security checks; no dependency update is required merely to add CONNECT.

## Failure classification and queue behavior

Use bounded, sanitized error categories: proxy DNS/connect/TLS/authentication/
negotiation, destination DNS/TLS/HTTP and unsafe destination. Never format proxy
URLs, credentials, raw proxy responses or arbitrary network errors into persisted
errors, logs, UI, metrics or queue results. CONNECT 410/407/403/429/503 are proxy
errors and cannot reach HandleInboxGone. Only verified destination POST 410 follows
the existing ledger, inbox and Follow-generation checks.

Add a process-wide proxy breaker and bounded half-open probing, separately from
recipient circuits. Proxy failures do not count as recipient failures. Known
proxy unavailability delays jobs without consuming ordinary recipient retries;
classify an in-flight proxy failure similarly, retaining ledger identity and
BeginAttempt-before-HTTP ordering. Existing explicit expiry/retention rules still
apply; proxy outages must not mass-mark destinations dead through exhausted retry
budgets. Define races between completed requests and an opening breaker in tests.
Cancellation and SSRF rejections are not proxy-health failures. Fetch outages use
existing temporary-unavailable handling, including 503/Retry-After where applicable.

## Authenticated administration and observability

Expose enabled/scope, last observed proxy state (initially unknown), breaker state,
proxied request count, proxy connection/auth/negotiation failure counts, connection
duration and jobs currently deferred by the proxy breaker only in authenticated
administration/metrics. Use fixed bounded category labels; expose no endpoint,
credential, origin IP, actor or per-delivery labels. Define deferred jobs as current
SQLite-eligible pending deliveries held by the breaker, not lifetime deferrals;
compute the count without a new authoritative queue or secret-bearing DB fields.
No active probe may bypass the proxy. Public status pages reveal no proxy details.

## Verification and delivery

Build dedicated local HTTP, HTTPS and SOCKS proxies plus TLS destinations. Test
authentication precedence, startup rejection, redaction, validated numeric target,
IPv4/IPv6, destination Host/SNI/signatures, untouched original bytes, HTTP/2,
keep-alive, cancellation and resource cleanup. Test mixed/unsafe DNS answers,
rebinding, mapped addresses, redirects, malformed/oversized CONNECT, proxy and
destination certificate failures, ambient proxy variables and no direct fallback.
Use internal test injection for local endpoints without a production bypass.

Cover all/delivery routing with actual tunnel traffic, proxy 410 versus destination
410, outage/recovery/breaker/retries, old jobs, Redis restart, AddBulk, Actor Delete,
Delete/Undo and shutdown. Run project-required normal/race/vet/tidy-diff/verify/
govulncheck, disposable Redis and CGO-disabled Linux/FreeBSD builds; CI and release
candidate/SBOM checks require observed execution. Record every blocked or skipped
check. Compare direct and proxied connection reuse/latency with a repeatable local
benchmark; do not infer external performance or real origin secrecy from it.

Update README, AGENTS, config.example.json, DESIGN, IMPLEMENTATION, VALIDATION,
RELEASE-GATES, SECURITY and CHANGELOG; add OUTBOUND-PROXY with Linux/FreeBSD proxy
setup, ACLs, authentication, TLS, destination restrictions, DNS, firewall allowlists,
outage behavior and log privacy. Preserve previous unresolved review gates.
External proxy egress/IP verification, real Squid interoperability, FreeBSD runtime
and unavailable CI must remain explicitly unverified until measured. Proxy operators
can see the origin IP; ingress/DNS/other protocols require separate controls.

## Approval boundary

This document records the approved design and requested config-file authentication.
Design approval does not establish test success, real proxy interoperability or
origin IP concealment. Verification evidence is recorded separately in VALIDATION.
