# Security reporting

FediSpan is pre-release software. No production-readiness claim is made.
Known release blockers and validation limits are in docs/RELEASE-GATES.md.

SQLite v13 quarantines legacy Objects without matching verified ownership.
Quarantine never grants a new owner or reuses old recipient/control history.
Actor deletion requires authentication of the exact actor URI. A failed key
lookup or remote 404/410 is not proof of deletion; no stale-key fallback exists.
Deleted actor URIs are not automatically reactivated. Unknown control targets
have bounded admission; known public-history retractions retain priority.
Pre-authentication key-fetch fairness and independent signature fixtures remain
release gates; authenticated-source limits alone do not solve that load stage.

The project owner must configure and publish a private security-reporting
channel before release. A reporting address and response commitment have not
been selected in this repository. Do not post credentials, private keys, private
activities or sensitive instance details in a public issue.

Do not relax HTTPS, signature/Digest, key ownership, SSRF, JSON-LD resource bounds,
enrollment generations, durable version/tombstone barriers or administrator
authentication to work around compatibility failures.
