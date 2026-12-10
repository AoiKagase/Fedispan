# Actor Delete durable staged cancellation

**Goal:** commit permanent actor denial and a generation-bound cancellation intent before Actor Delete 202; finish bounded SQLite maintenance after acceptance.
**Architecture:** schema v15 adds cancellation cursors and frozen member snapshots. Existing Outbox runs SQLite maintenance before Redis work. A bounded small-database synchronous path preserves the old behavior. No new delivery queue or body copy is introduced.
**Tech Stack:** Go, database/sql, SQLite, existing mkq adapter.
**Spec:** ../../ACTOR-DELETE-STAGING-PROPOSAL.md (approved contract).

## Global constraints

- Normal Activity 202 and worker HTTP410 atomicity stay unchanged. Actor URI deletion is permanent; no implicit host block.
- Frozen target Follow differs from HTTP forwarder Follow. Maintenance matches source_actor/source_follow, existing message identity, immutable verified ownership, and current recipient Actor/Follow/Inbox. Recovered Create with a different source survives an old source cancellation.
- Pending/queued cancelled by the barrier cannot become sent/dead or record HTTP-success evidence. Existing attempt evidence and terminal rows remain immutable.
- Reference bodies and historical delivery evidence are pinned until expansion. Original expiry is never extended. Delete/Undo originals, unrelated objects/sources, ownership quarantine, aliases, version barriers and tombstones survive.
- Authoring uses only fictitious domains and project-relative paths. No release, tag, deployment, license decision or actual remote interoperability claim.

## Interfaces and implementation decisions

- `Store.AdvanceActorDeletions(ctx, limit) error` commits at most one bounded cursor batch (1..128 items); retry after any rollback uses the same durable cursor. Scheduler selects least recently advanced tasks to avoid starvation.
- Actor intent records target Follow, rowid high-water marks for messages/deliveries/sources/objects/tentative metadata, phase/cursor, processed cancellations and completion time. Captured upper bounds plus permanent actor barrier keep ownership scope stable. Message source is immutable; mutable source rows are matched against the frozen target enrollment, never against a saved bare ID.
- Snapshot up to 1024 approved member tuples on acceptance. More members return capacity error with full rollback; no truncated snapshot. Snapshot includes candidates, never grants audience: historical evidence still required before each Undo/Delete delivery.
- Each phase scans rowid ranges rather than filtering an unbounded collection. Reference expansion uses a message cursor plus member cursor. Undo/message IDs and delivery IDs remain deterministic. Cancellation is by individual delivery ID+generation+pending/queued CAS.
- Raw original Actor Delete creates its shared message at acceptance and a separate history-expansion intent. Its frozen candidates and history upper bounds belong to that authenticated notification (also on first public-original upgrade). A pending notification pins the original only until normal expiry. No expiry downgrade.
- Original CUD erasure, source cancellation and object withdrawal are separate bounded phases. Recipient-only removal is limited to the deleted member's captured Follow. Per-event cancellation counts accrue from that enrollment scope; UI shows that count as provisional until maintenance completes.
- Any pending actor intent broadly pins old message/delivery records from normal GC. This conservative pin is released at completion; normal original TTL still runs. Physical pending rows continue counting toward capacity. Undo controls retain the existing control-delivery capacity exception; disk-full rolls the batch back and remains pending.
- Synchronous path is allowed only when each potentially scanned table has at most 64 rows, measured by LIMIT 65. Otherwise staged path is mandatory. Acceptance work is independent of activity count except bounded snapshots and indexed lookups.

## Review focus

Five critical failure classes: stale worker finalization after barrier; source/recipient generation drift; cursor commit failure or restart/restore; reference/evidence GC before Undo expansion; premature completion under Redis/disk/capacity failure. Also inspect SQL query complexity, ownership quarantine, original Delete upgrade and controls, and notification audience freezing.

## Task 1: migration, receipt and bounded admission

Files: internal/store/actor_delete_staging.go, actor_delete.go, store.go; internal/store/actor_delete_staging_test.go.
- [ ] RED tests: TestActorDeleteStagedAdmission, TestActorDeleteStagedAdmissionRollback, TestActorDeleteStagedMigration.
- [ ] Add idempotent v15 migration; create intent and snapshots in the same receipt/barrier transaction; fast member retirement with durable pending history. Small bounded synchronous path remains available.
- [ ] Run focused tests and existing actor-delete tests; inspect schema rollback/backup version handling. Commit.

## Task 2: immediate barrier and late workers

Files: internal/store/store.go, lifecycle_forward.go, question_delivery.go.
- [ ] RED tests: TestActorDeleteStagedLateFinish, TestActorDeleteStagedSourceRecovery.
- [ ] Finish checks actor cancellation before success evidence; keep terminal rows unchanged. Pending old-source Update does not suppress a valid same-version recovery; attempt and success barriers remain.
- [ ] Run focused tests plus store suite. Commit.

## Task 3: bounded expansion and physical cleanup

Files: internal/store/actor_delete_staging.go, public.go, lifecycle_forward.go.
- [ ] RED tests: TestActorDeleteStagedResume, TestActorDeleteStagedFrozenRecipients, TestActorDeleteStagedControlUpgrade, TestActorDeleteStagedBatchRollback.
- [ ] Implement bounded references, deliveries, sources, objects, tentative and historical audience phases with deterministic IDs and same-transaction cursors; frozen Follow/Inbox snapshots; preserve unrelated source and control originals.
- [ ] Pin message/delivery evidence during pending work, preserve original expiry. Test close/reopen and backup/restore, batch rollback/retry, duplicate Delete and capacity/disk error recovery. Commit.

## Task 4: scheduler and authenticated progress

Files: internal/relay/outbox.go, internal/webui/server.go, internal/webui/assets/membership.html; existing relevant tests.
- [ ] RED tests for maintenance with Redis unavailable and authenticated pending progress visibility.
- [ ] Run one bounded maintenance cycle before Redis work with a short SQLite context. Add fixed aggregate counters and bounded admin progress; distinguish local cleanup from remote effect and provisional counts.
- [ ] Run relay/webui/store tests, vet. Commit.

## Task 5: measured verification, review, merge and cleanup

Files: benchmark test and docs/VALIDATION.md, README.md, docs/RELEASE-GATES.md, docs/LIFECYCLE.md; measurement artifact with synthetic data only.
- [ ] Measure million-row acceptance and full maintenance separately; add reference workload and cancellation/kill/restore coverage. Report actual limits, not generic scalability success.
- [ ] Full unit and race with disposable Redis, vet, tidy diff, vulnerability check, Linux/FreeBSD CGO=0 builds. Inspect changed artifacts for confidential values.
- [ ] Fresh independent whole-branch review, resolve critical/important findings with RED/GREEN tests. Verify and commit all changes.
- [ ] Merge into master, normal push with existing authorized credential helper, verify CI, remove only owned worktree/branch. Keep real-server and FreeBSD runtime gates open.

Self-review: admission, late Finish, generation CAS, bounded scanning, pin/expiry, control upgrade, restart/backup and Redis-independent scheduling each have explicit implementation and test steps. No required field is deferred to a future design decision.
