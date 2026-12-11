# FediSpan implementation progress

## Outbound proxy

`internal/federation/proxy*.go` implements explicit HTTP/HTTPS CONNECT and SOCKS5,
numeric-IP destination pinning, independent proxy TLS, bounded negotiation and a
shared fail-closed breaker. `cmd/fedispan` resolves environment/config credential
pairs and installs distinct fetch/delivery clients. `relay` delays proxy failures
without classifying CONNECT status codes as destination responses. Authenticated
web administration exposes sanitized state/counters and a SQLite policy-derived
waiting gauge. No schema or queue payload changes. Operational constraints and
unverified external compatibility are recorded in [OUTBOUND-PROXY](OUTBOUND-PROXY.md).

## Current: review 5 / SQLite v14

Actor Delete, legacy ownership quarantine/read-only audit, pre-admission
tombstone checks, minimal private Update parsing, bounded Outbox cycles and
result finalization, source-set cancellation, admission fairness and bounded
metadata cleanup are implemented. Current evidence and all retained limitations
are in [REVIEW5-REPORT.md](REVIEW5-REPORT.md) and [RELEASE-GATES.md](RELEASE-GATES.md).
Earlier review/version descriptions below are historical. Question has a limited
profile described below; additional signature suites, actor replacement and
missing-key authentication remain absent.

## Current pre-release hardening: SQLite v12

See [REVIEW4-REPORT.md](REVIEW4-REPORT.md) for implementation evidence and
[RELEASE-GATES.md](RELEASE-GATES.md) for unresolved release blockers.
Durable Follow identity, bounded tentative ownership, canonical metadata trust,
Announce observation barriers, content-aware Update recovery, enqueue backoff,
stored-job identity checks and storage admission were added. Legacy poisoned
ownership is not automatically reassigned. Older version sections are historical.


## mkq v1.7.0 adoption

The adapter now calls official Queue.AddBulk while preserving EnqueueBatch's ordered per-input contract. BulkAddError is inspected per entry; a batch-level duplicate never acknowledges failures. Missing Jobs, wrong IDs/payloads, malformed result lengths and transport-only errors remain unconfirmed. The deterministic IDs, options, SQLite CAS and reference-only payload are unchanged. Empty/cancelled batches do not call Redis.

mkq is v1.7.0 and go-redis is v9.24.1; tidy/verify passed using the user-populated cache. The checksum change also includes the upstream-required go.yaml.in/yaml/v3 v3.0.6. Other direct dependency versions are unchanged. The source/API/release were reviewed; shared waiters and a second queue backend were not added. Local result-mapping tests passed; real Redis payload/options/replay checks are opt-in. See the latest VALIDATION entry for updated-source checks and remaining gates. The working files now incorporate master's v11/HTTP 410 commit 62a605c. Git metadata updates remain blocked in this environment; see the integration entry in VALIDATION.md.

## Worktree continuation: batch contract and measurement (history)

Development continues from `6717382` on `codex/development`; the separate HTTP 410 work is excluded. Pump now keeps SQLite's input identities private and validates the complete response before any acknowledgement. Regressions cover missing/extra/reordered/duplicate results, generation changes, producer input mutation, noncontiguous partial success and concurrent terminal transitions.

Batch-size duration histograms and confirmed/unconfirmed item counters are exported through the existing authenticated metrics route. Fixed labels contain no peer or delivery identity. The opt-in enqueue benchmark also reports sampled p50/p95/p99. These are producer measurements, not durable unique jobs or HTTP delivery results.

Upstream Issue #151 is completed and the v1.7.0 release/API/go.mod were read. Adoption is blocked by module-proxy DNS failure in this environment; mkq v1.6.0 and all dependency versions remain unchanged. The official AddBulk implementation is **not** active. See DESIGN.md for the verified API and migration gates, and VALIDATION.md for this source's checks. Existing real-server, Redis crash recovery, Linux race and FreeBSD runtime evidence is not newly claimed by this change.

## Inbox Gone (current schema v11)

Worker POST 410 now invokes a transactional Store transition, matching its immutable send snapshot to the current delivery ID/generation, recipient Actor, exact registered Inbox, Follow generation, approved membership and shared lifecycle/block/version policy. Generic GET failures never terminate participation. The triggering delivery becomes dead; pending/queued destination and publication-source work for that enrollment is cancelled. Source cancellation reuses existing lifecycle helpers, preserves third-party objects and control originals, and routes our own Undo only to remaining approved peers. Legacy references are cancelled without withdrawing the referenced object.

Schema v11 adds persistent membership_events for inbox_gone / remote_unfollow / admin_suspend / remote_block, timestamps, Follow generations and cancellation counts. Authenticated administration renders the most recent 100 events across re-enrollment, a waiting-to-rejoin state, and a fixed-name cumulative inbox_gone_total metric. No public diagnostic exposure or peer labels. Old events are not inferred at migration. A fresh Follow following Gone always requires administrator approval, even when auto approval is configured. No block, opt-out, invite or endpoint rewrite.

Added Store rollback/concurrency/snapshot/migration/lifecycle tests, worker Transport status/path/GET/late-response/rejoin tests, actual subprocess exits before/after the SQLite boundary, a real-Redis opt-in residual-job regression, and authenticated UI history/metrics tests. Older-schema fixtures now also remove v11 objects. See the newest VALIDATION entry for measured results; previous Linux/race/Redis success below does not validate these changes. Existing GitHub Actions will run the additional tests through the existing full-suite gates when this source is pushed; no remote success is asserted.

## Third review pass (current schema v10)

The current implementation supersedes the v9 pass below. See
[REVIEW3-REPORT.md](REVIEW3-REPORT.md) for reproduction, tests and release gates.
Store migrations add separate admitted versions, message version/author,
atomUri binding and a durable destination/Follow-generation version ledger.
No identity or queue backend changes. The old-backup fixture now removes v10
columns when constructing a genuine v1 database; v7 backup ordering, v8 replay
and v9 outcome barriers have regression coverage.

Administrator Unblock is available through CLI and existing authenticated,
CSRF-protected confirmation/action routes. It does not approve or clear remote
Block. Fetch failure classes, shared public-GET policy, stale Retry refusal
messages and fixed-label diagnostics are implemented. Original signatures,
SSRF validation and Delete/Undo retention remain mandatory.

Linux race with disposable Redis, crash/restart/data-loss/backup recovery,
govulncheck and CGO-disabled Linux/FreeBSD builds were rerun for this pass.
GitHub Actions now describes the same gates; its remote execution has not been
triggered. Real server federation, FreeBSD runtime, browser acceptance and
long-duration capacity measurements remain unverified.

## External review fix pass

Current schema is v9. Announce-discovered objects, admitted Creates, per-activity source membership and explicit administrator communication blocks are separated. Public edits use current enrollment; old jobs keep their recorded Follow generation. Control originals survive subsequent withdrawals. Historical owner controls can be admitted after opt-out/leave without bypassing hard blocks. Relay-generated Undo can still retract our references at unblocked historical destinations.

Known inline contexts and compact AP semantic checks are shared by RSA/JCS and unsigned parsing. Mastodon atomUri/#delete and five RSA serializer-shaped profiles have local regressions. Embedded Note content is compared with its canonical HTTPS representation; no implicit fallback. Durable message sequence controls edit dependencies via existing mkq Delay. Admin aggregates include discovery, ordering, control backlog and DB/WAL bytes. Connection-level secure_delete and maintenance PASSIVE checkpoints were added.

See REVIEW-FIXES.md and the newest VALIDATION entry for this change's measured checks and blockers. The older successful Linux/Redis/race/vulnerability checks below do not validate this new source. No release-readiness claim or dependency update.

## Release plan

1. Fault recovery: real worker stall, enqueue/HTTP crash boundaries, retry generations, SQLite migrations, exclusive data-directory access, stopped-service backup and restore.
2. Federation: strict input validation, lifecycle tracking, Update/Delete/visibility changes, subscription termination, signature compatibility.
3. Operations: authenticated administration, readiness and metrics, circuit breaker, bounded cleanup.
4. Interoperability: measured tests against Mastodon, Misskey, Elythia, Iceshrimp.NET, Pleroma and Akkoma.
5. Release gate: full Go/Redis checks, Linux/FreeBSD runtime checks and documented limitations.

## Invariants

SQLite remains authoritative. Acknowledgement follows commit. mkq v1.6.0 stays pinned; only mkqadapter imports it. EnqueueBatch retains ordered per-input results and deterministic delivery/generation IDs. Official AddBulk adoption is conditional on verified upstream support. No production HTTP security bypass.

## Current execution

- Activity lifecycle extension: schema v8, independently verified RSA2017/eddsa-jcs-2022 originals, shared byte-preserving public bodies, actor-scoped Delete/Undo tombstones, public source-version ordering, per-boost cancellation and persistent recipients. Existing mkq/EnqueueBatch and delivery generations remain unchanged.
- Non-public originals are not retained. Missing-version public Updates and Update-before-Create are metadata-only. Unsupported/invalid original signatures never fall back; temporary key-fetch failures return 503. Original retention defaults to 24 hours (1..168 configurable), bounded by signature expiry. See LIFECYCLE.md for supported profiles and migration/rollback.
- Added authenticated lifecycle/mode/terminal aggregates and body byte usage without remote-application claims. Verification counters are process-local; delivery counters persist. The earlier v7-only/reference-only descriptions below are historical baseline evidence.
- Current lifecycle checks passed: Windows 110 tests; Linux race with disposable Redis and opt-in recovery; verbose mkqadapter Redis tests; vet; govulncheck v1.10.0; Linux/FreeBSD amd64 CGO0 trimpath builds. Independent review and regressions fixed booster opt-out, Unicode signature ambiguity and the old-backup fixture. Actual federation interoperability and browser verification of new admin aggregates remain unperformed.

- Added passing process-crash/stall tests and HTTP-success-before-commit crash tests. Linux backup/restore tests passed before later schema additions; rerun all checks for final source.
- Added schema migrations through v7, connection-local PRAGMAs, OS advisory locks, stopped-service backup/restore with identity checks, generation-checked retry. Immutable terminal delivery events preserve historical failures across retry; backlog samples distinguish unknown from zero. Recipient identity is retained in terminal history for correct per-destination metrics.
- Added duplicate-JSON rejection, public Update/Delete withdrawal and Undo announcements, server termination and per-user Block/Undo Block opt-out. Added a bounded RSA RFC 9421 request profile; round-trip/base tests exist; final full checks pending.
- Added public status/API, consent-controlled listing, source-volume charts and authenticated admin templates. Argon2id x/crypto v0.60.0 requires x/sys v0.50.0; mkq remains v1.6.0. Added circuit breaker and retention maintenance.
- Latest UI requirements: dark navy/teal; no promotional headline or topology; main relay-wide time-series chart; compact source-volume sparklines at right of each participant row; server icons, display name/domain/software/version/registration metadata; participation instructions for Mastodon >=5 handle, older Mastodon/Misskey inbox, Pleroma/Akkoma actor.
- Canonical handle is now handler@<PUBLIC_HOST>, with fedispan and relay discovery aliases retained. Actor URI/key remain unchanged.
- docs/ui-preview.html and production templates now have the main graph switch, per-source received/delivered sparklines, metadata/icon presentation, error labels, participation instructions and bounded internal list scrolling. Live preview uses synthetic data; it is not the backend's measured status.
- Browser tooling was restored with a temporary compatibility junction at the former checkout name. The junction was removed nonrecursively after verification and the fedispan checkout was verified intact. Future shell work must explicitly use the current checkout directory. Browser inventory and legacy reference were inspected; no real server identities were copied into fixtures.
- The dedicated local preview server serves only the synthetic design HTML on loopback; its browser tab is a design deliverable, not production status. Keep it available for review.
- Passed: gofmt; tidy -diff with no changes; mod verify; Windows unit suite; Linux race suite with all opt-in Redis tests, including simultaneous SQLite/Redis loss and backup recovery; vet; govulncheck; Linux/FreeBSD CGO0 trimpath builds; five short fuzz targets and sequential enqueue baseline. Independent review and regression fix pass are recorded below. Real server and FreeBSD runtime tests remain unavailable.
- Existing basic Go, Redis restart and cross-build results are recorded in VALIDATION.md; they are not evidence for new changes.
- External interoperability and operating-system runtime verification require separate test environments. Do not claim public-release readiness without these results.
- Git was initially absent. It was subsequently initialized at the user's request; the initial commit records the source, documentation, and go.sum.

## Final review and fix pass

- Independent read-only review found four important issues: cancellation ordering/stale eligibility, shared Undo audience, withdrawn public Announce reads, and refusal of supported older snapshots. No critical or minor findings were reported.
- A final local privacy check also found that a shared-readable data directory could expose the private ledger to other OS users; added a failing Unix permission regression and reject such directories before opening the lock/database.
- A final migration check found that a wrong base_url could migrate an older database before being rejected. Added a failing regression and validate existing identity before schema writes; new database identity is committed with the initial schema.
- A re-enrollment regression found cancellation skipped a previously delivered Actor after its Follow changed. Cancellation now targets that Actor's current approved membership, while normal delivery retains its original Follow check. The HTTP lineage guard remains stable across Follow changes.
- Ruling: use connection-direction traffic as the default while the optional direction question is unanswered: received is peer to FediSpan; delivered/errors are FediSpan to that peer. Cost: callers wanting origin-attributed fanout totals need a separate metric. A failing direction/error attribution regression was added before the query change.
- Added failing regressions for stale eligibility/retry/public reads/shared audience and older backup restore; implemented fixes. Added a paused HTTP-send test verifying Undo waits for the local in-flight Announce. No claim of cross-process or ambiguous-network ordering.
- Instance Block IDs are now recorded. Matching Undo Block leaves participation disabled until a new Follow and administrator approval; it does not auto-approve.
- Restores accept supported older schemas in a read-only source check, migrate only the destination, and verify identity again. Legacy snapshots without an independently recorded key fingerprint are rejected instead of silently binding an arbitrary key.
- Historical ruling: implementation initially used the existing non-Git checkout, without fabricated commits or a worktree. The later user-requested Git initialization and initial commit supersede that limitation.
- Ruling: retain active-public cancellation bookkeeping beyond configured retention and prioritize withdrawal work over normal admission limits. Cost: retention is not a disk-capacity ceiling; workload/capacity testing remains a release gate.
- Ruling: instance Undo Block requires fresh enrollment, and unverifiable legacy keys require external verification. Cost: explicit administrator recovery/enrollment rather than automatic resumption.
- External federation interoperability, FreeBSD runtime, exhaustive signature/SSRF conformance and remote ordering under ambiguous failures are not inferred from unit/static checks. Existing at-least-once guarantees remain the boundary.

## Decisions

- Implementation used the existing checkout while Git metadata was absent; Git was initialized afterwards at the user's request.
- Recovery tests may inject a transport or synchronization barrier only in test code. Test keys are generated in temporary directories and never checked in.


## Questionの限定対応（SQLite v14）

公開QuestionのCreate/Update/Announceを、既存の所有権・公開範囲・署名検証と共通の取消ポリシーで扱います。同一のsource版では選択肢と内容が同じ場合の票数増加・終了だけを別revisionで管理します。票数減少・再開・内容変更には新しいsource版が必要です。個別投票や投票者情報、非空の埋め込みコレクションは拒否し、受信原本を書き換えません。Noteとの型変更は拒否します。署名正規化上限4は維持し、未対応署名を参照方式へ降格しません。実サーバー互換性は未検証です。詳細は QUESTION-DESIGN.md（docs内）を参照してください。
## 第6次レビュー追記（SQLite v16）

プロキシの原因不明CONNECT応答を`connect_response`として共有breakerから分離する。
検証済みの次の数値IPを試し、直接fallbackは行わない。
Actor Deleteの通知指示には期限切れ未展開recipient・展開数・状態別会計を追加し、配送行GC後も保持する。
管理overview/metricsは単一の5秒cacheと合計500msのquery予算を共有する。配送判断は常にSQLiteで再検証する。
詳細・移行前の証拠欠損・未実装事項は[第6次設計](REVIEW6-DESIGN.md)と[報告](REVIEW6-REPORT.md)。
