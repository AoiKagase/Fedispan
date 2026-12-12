# Changelog

## Unreleased — SQLite v23

- Start with a new database. Older databases and backups cannot be upgraded in place.
- Use discovery mode for public information before opening the federation inbox.
- Start normal delivery after successful Accept delivery. Explicit mutual subscriptions also require an authenticated reverse Accept.
- See [operating instructions](docs/OPERATIONS.md) for invitation changes and shutdown.

## Earlier development — membership cancellation

- SQLite v18 stages large membership cancellation after committing the membership barrier, durable instruction and audit event. Preserve POST identity validation and old Follow isolation.
- Bound physical cancellation, recipient Undo expansion and source cleanup with persistent cursors, retry backoff and durable outcome accounting.
- Run local cancellation/expiry independently of Redis; continue retention after diagnostic sampling failure and drain bounded expiry batches.
- Keep the last successful monitoring sample available during concurrent sampling.
- Quarantine typed JSON corruption and missing saved job identity fields without classifying transport errors as corruption.
- Keep new Actor Delete candidates only in their frozen task snapshot; preserve confirmed audience evidence and legacy unknown results.
- Add independent mkq fault probes and opt-in expiry, membership, Delay and SharedWaiter measurements. Keep formal release and public relay gates closed.

## Earlier development — retention

- Adopt the MIT product license and include LICENSE in unsigned candidates.
- SQLite v17 preserves frozen Actor Delete notification results independently of payload GC.
- Separate lightweight monitoring from fallible ledger aggregates; label stale samples.
- Bound expiry maintenance using an active-original schedule; clean delivery completion locally.
- Back off ambiguous proxy failures per destination with jitter and probe leases.
- Recheck public consent on cached responses and cache public aggregation failures.
- Alternate deadline-priority Actor Delete work with ordinary cleanup.


## Earlier development — cancellation accounting

- Keep ambiguous CONNECT/SOCKS target responses separate from the shared proxy
  breaker; preserve retries across validated destination IPs and CONNECT 410 isolation.
- SQLite v16 persists staged Actor Delete expiry omissions and delivery outcome
  counts after terminal-row cleanup; distinguish expansion from remote effects.
- Share a five-second bounded ledger sample between administration and metrics,
  including failed samples, and expose its observation timestamp.
- Preserve existing lifecycle contracts and release gates. Deadline-priority
  scheduling, general staged membership cancellation, safe legacy ownership repair,
  external federation, FreeBSD runtime and prolonged E2E load remain outstanding.

## Unreleased — outbound proxy

- Add explicit HTTP/HTTPS CONNECT and SOCKS5 routing with all/delivery scopes.
- Support config credentials and complete environment credential-pair precedence;
  reject URL authentication and sanitize administrative diagnostics.
- Pin tunnels to validated public IPs; retain destination TLS/signatures, disallow
  direct fallback and separate proxy outages/CONNECT 410 from recipient lifecycle.
- Add shared proxy breaker and authenticated monitoring. Real external IP privacy,
  production proxy interoperability and FreeBSD runtime remain unverified.

## Unreleased

SQLite v14 adds actor-scoped account deletion and permanent publication barriers,
legacy ownership quarantine and a read-only ownership audit. Tombstones precede
stale Create admission; private Update cancellation ignores ancillary type errors
while retaining strict identity and audience parsing. Outbox result persistence
uses bounded independent deadlines, drains bounded batches, reserves ordinary
delivery capacity and continues reconciliation past individual failures.
Admission and bounded cleanup cover tentative metadata and unknown control
claims. Bulk cancellation avoids per-source SQL loops for membership removal.
See [known limitations](docs/LIMITATIONS.md) for the current status.

SQLite v12 adds durable Follow identity history, bounded tentative ownership,
verified canonical metadata, Announce observation barriers and enqueue backoff.
Inbox control handling, stored queue identity validation and storage admission
checks are hardened.

Release remains blocked by legacy poisoned ownership repair and outstanding
interoperability, FreeBSD operation and long-running validation gates.
