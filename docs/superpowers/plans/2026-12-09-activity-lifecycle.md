# Activity lifecycle implementation plan

> **For agentic workers:** Use superpowers:subagent-driven-development or superpowers:executing-plans. User delegated design decisions and requested continuous implementation.

**Goal:** Extend public activity relay with independently verified original forwarding and durable lifecycle state.

**Architecture:** Extend the existing SQLite transactional outbox, shared message bodies, generation CAS and local lineage guard. Keep original bytes only for verified public activities. Keep reference announcements as the unsigned path. Invalid/unsupported original signatures never fall back.

**Tech stack:** Go >=1.27.4, net/http, modernc SQLite, mkq v1.6.0, Redis. Investigate established JSON-LD/JCS libraries before adding pinned dependencies.

**Spec:** User-supplied ActivityPub lifecycle requirements; existing docs/DESIGN.md and AGENTS.md remain binding.

## Constraints and decisions

- Preserve identity, existing UI/CLI, EnqueueBatch, adapter-only mkq imports and commit-before-202.
- Distinguish activity IDs, object IDs, authors and boost actors. Unknown deletes/undos are actor-scoped tombstones, never domain-wide authorization.
- Expired originals terminate without rewriting or unsigned fallback. Raw public bodies are shared in SQLite and erased when no retryable work remains or retention expires.
- Keep strict HTTPS/DNS protection and bounded context loading. Unknown cryptosuites are rejected. No independent queue or invented upstream API.
- Work in the existing clean checkout on a dedicated branch; no additional checkout or user environment paths are recorded in artifacts.

## Review focus

Duplicate and ambiguous JSON; mixed valid/invalid signatures; delayed create/announce after tombstone; private updates with stale timestamps; cancellation racing retry or an in-flight delivery.

## Tasks

- [x] **Original verification** — new internal/federation/original*.go and tests; pinned canonicalization dependencies. Expose `OriginalVerifier.Verify(ctx, body, actor, now) (OriginalVerification, error)` with none/verified status, kind and expiry. Separate HTTP/original verification. Verify RSA2017 and eddsa-jcs-2022 with known vectors and tampering tests; reject other suites. Run federation tests and mod verification.
- [x] **Persistent lifecycle** — internal/store/lifecycle_forward.go, versioned migrations in store.go, regressions. Add source activities, actor-scoped tombstones, ordering metadata, original/reference mode, expiry and history-preserving recipients. Add RED tests for delete-before-create, stale update, individual boost undo, migration and terminal retry protection. Run store tests before and after changes.
- [x] **Inbox and delivery** — federation activity parsing and relay handlers. Select exactly one mode per incoming activity, preserve public raw bytes, independently authenticate transport sender, verify referenced public objects with bounded SSRF-safe GET, reject relay loops, cancel pending work and serialize by object/destination. Add HTTP regressions and run all packages.
- [x] **Operations and documentation** — retention limits/configuration, authenticated aggregate metrics, compatibility/error counters; preserve UI. Record upstream evidence, supported suites, migrations, test procedures and unverified interoperability in README, AGENTS, DESIGN, IMPLEMENTATION and VALIDATION.
- [x] **Verification and review** — go fmt, tidy, mod verify, tests, race, vet, govulncheck, disposable Redis recovery, Linux/FreeBSD CGO0 builds, independent security/lifecycle review. Record only observed results and remaining external checks. Inspect changed content for sensitive values.

## Execution evidence

- Baseline: Go 1.27.5; `go test ./...` passed (10 packages). No pre-existing working-tree changes.
- Research: Mastodon official security docs and current linked_data_signature/object_integrity_proof source read; FEP-8b32 and Misskey renderer read. Web tool failed; direct official HTTP reads succeeded. Remaining upstream research is pending.
- Ruling: user explicitly waived further design confirmation; routine reversible implementation decisions proceed without additional approval.

## Final evidence and residual acceptance

Windows full suite: 110 tests passed. Linux full race suite passed with disposable Redis 8.0.2 and all recovery opt-ins; verbose adapter tests, vet, govulncheck v1.10.0 and Linux/FreeBSD CGO0 trimpath builds passed. After the last embedded Undo change, affected Linux race tests and both builds passed again. Independent review found one Important booster opt-out gap; regression tests failed before and passed after correction. Unicode replacement ambiguity and the old-backup fixture were likewise reproduced and fixed. New authenticated UI aggregates were HTTP-tested, not browser-tested.

External interoperability, Pleroma source retrieval and FreeBSD runtime remain unverified. Limited signature contexts/suites, metadata-only unversioned/early updates, and the inability to retract another actor signed original using a private Update are documented in docs/LIFECYCLE.md and docs/VALIDATION.md. No merge or publication requested; preserve the local feature branch.
