# Security reporting

## Outbound proxy privacy

Explicit proxies never fall back to direct federation connections. Destination DNS
is resolved locally, all answers must pass the existing public-IP policy, and the
proxy receives a numeric destination. Ambient proxy variables have no effect.
HTTPS proxy TLS and destination TLS are verified independently. Proxy CONNECT
errors cannot trigger Inbox 410 departure. Authentication can come from runtime
config or a complete environment pair; environment takes precedence. URL userinfo
is rejected. Keep secret-bearing runtime config outside source control, owner-only
on Unix, and outside backups/artifacts. Proxy endpoints and credentials are never
administrative output or metric labels. Use HTTPS or a protected VPN for secrets.
The proxy operator still sees the origin address. Local DNS, ingress and public
records can disclose it separately. Use a firewall allowlist for defense in depth;
see [OUTBOUND-PROXY](docs/OUTBOUND-PROXY.md). External egress privacy is unverified.

FediSpan is pre-release software. No production-readiness claim is made.
See [known limitations](docs/LIMITATIONS.md) for deployment and interoperability constraints.

SQLite v13 quarantines legacy Objects without matching verified ownership.
Quarantine never grants a new owner or reuses old recipient/control history.
Actor deletion requires authentication of the exact actor URI. A failed key
lookup or remote 404/410 is not proof of deletion; no stale-key fallback exists.
Deleted actor URIs are not automatically reactivated. Unknown control targets
have bounded admission; known public-history retractions retain priority.
Pre-authentication key-fetch fairness and independent signature fixtures remain
release gates; authenticated-source limits alone do not solve that load stage.

## Reporting a vulnerability

Open this repository’s **Security** tab and select **Report a vulnerability**
to submit a private report through GitHub Private Vulnerability Reporting (PVR).
Do not report vulnerabilities in public issues. Omit credentials, private keys,
private activities and sensitive instance details from your report.
We have no fixed timeframe for an initial response.

Do not relax HTTPS, signature/Digest, key ownership, SSRF, JSON-LD resource bounds,
enrollment generations, durable version/tombstone barriers or administrator
authentication to work around compatibility failures.

## Review 7 boundary

SQLite v17 keeps notification results and permanent deletion barriers independently of disposable payloads. Cleanup scheduling and monitoring caches never authorize federation delivery. Ambiguous tunnel failures retain fail-closed behavior and cannot trigger Inbox Gone membership removal. The MIT product license does not settle the signing key, upstream distribution obligations or formal publication approval. Those owner decisions remain open.
