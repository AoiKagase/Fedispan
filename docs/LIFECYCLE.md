# ActivityPub lifecycle delivery

## SQLite v23

For explicitly configured mutual peers, outbound posts also require a signed
Accept for the current reverse Follow. See [mutual subscriptions](REVIEW16-REPORT.md)
and [reverse Undo and invitation changes](REVIEW16-FIX1-DESIGN.md).

New installations initialize v23 directly. Normal outbound posts require a committed
HTTP success for the current Follow’s Accept at the registered Actor and Inbox.
Posts received before that commit are omitted for this recipient. Inbound admission
and cancellation retain their own rules. Keep the referenced Accept until the
approval ends. See [review 11](REVIEW11-REPORT.md).

The v19 admission window holds per-host normal/control reservations until the
first successful BeginAttempt transaction, with explicit ordering/lineage wait
exceptions. Each cycle selects available destinations and reserves under one
writer transaction. New reference Undo notifications expand directly into pending
deliveries in bounded transactions without outstanding-count limits. A seven-day delivery
lifetime forbids new HTTP attempts; bounded maintenance adds a sixty-second
terminalization grace, independent pending/queued cursors, and process-local active
attempt protection. These changes
do not broaden the v18 acknowledgement contract below. See [review 9](REVIEW9-REPORT.md).

The bounded ready batch orders controls first and interleaves destination turns.
Candidate SQL returns only pending rows while retaining the mixed-state partial
index predicate. Returned candidate counts are bounded; traversal of preceding
queued index entries is not a fixed raw-row budget. This distinction is explicitly
owner-approved and does not add another queue or worker wait manager.

For large membership termination, the owner-approved v18 contract commits the
membership state, old Follow barrier, cancellation instruction and audit event
immediately. Physical cancellation, historical-recipient Undo expansion and final
counts complete in resumable bounded transactions. Pending counts are explicitly
unfinished. POST 410 still requires the exact delivery generation, recipient,
registered Inbox, Follow generation, approved membership and shared eligibility.
GET/CONNECT 410 never triggers termination. New Follow approval never reactivates
old work. Delete/Undo originals and unrelated authors remain protected.

The v17 contract below records the previous atomic physical-cancellation rule;
v18 changes only the approved large-membership boundary described above.

### Historical v17 acknowledgement boundary

In v17, version numbers below identified when a rule was introduced.
Actor Delete alone returns 202 after committing its receipt, permanent actor
barrier and generation/audience-bound cancellation instruction. Undo delivery
rows may expand later. Ordinary Activity acknowledgement and atomic HTTP 410
termination remain unchanged. Durable accounting separates expired unexpanded
recipients, expanded work and delivery outcomes; completion never proves remote
deletion. See [staging](ACTOR-DELETE-STAGING.md) and [release gates](RELEASE-GATES.md).

## Actor deletion and ownership quarantine

Authenticated self-Delete records a permanent actor barrier, withdraws verified
owned Objects and the actor's own boosts, and preserves unrelated authors and
original Delete/Undo bytes. URI, embedded Actor and Actor Tombstone forms cancel
locally; only privacy-safe, independently verified public originals are forwarded
to historical recipients. A user account deletion never withdraws its instance
membership. The enrolled actor's own deletion records `actor_deleted` separately.
Unknown accounts without admitted history do not allocate actor barriers.
Deleted URI reuse and missing-key deletion authentication are unsupported.

Legacy unverified Objects remain intact but quarantined. Their public GET,
delivery, BeginAttempt, Retry and ownership-sensitive ingestion are suppressed.
No ownership reassignment or recipient-history reuse occurs. See
[REVIEW5-REPORT.md](REVIEW5-REPORT.md) and [RETENTION.md](RETENTION.md).

## v12 consistency contract

This section supersedes conflicting v10/v11 ordering and metadata statements.
Follow IDs remain reserved after receipt cleanup. Unknown public Update metadata
is scoped by Object/claimed author, bounded to 10,000 pairs and seven days; no raw
body or per-Activity source/receipt is retained for that unverified observation.
First Create ownership and observed version are checked by canonical HTTPS fetch.
Only canonical verified aliases reserve namespace; legacy hints remain preserved.
Announce attempts in both forwarding modes persist conservative destination
observation barriers, separately from author-original attempts and HTTP success.
Same-version Update recovery requires matching content evidence and no ambiguous
HTTP attempt, with at most three opportunities per destination enrollment/version.
URI Undo Follow/Block is resolved from local records; embedded Note Undo checks
recorded Announce identities without fetching or forwarding embedded content.
Enqueue backoff is durable and separate from HTTP retry; queue payload identity
is enforced before the handler and through public Get inspection.
Legacy poisoned ownership requires a separate safe repair, not automatic reset.
See [REVIEW4-REPORT.md](REVIEW4-REPORT.md) and [RELEASE-GATES.md](RELEASE-GATES.md).


## v10 consistency contract

This section supersedes older v8/v9 ordering restrictions below. See
[REVIEW3-REPORT.md](REVIEW3-REPORT.md) for measured evidence and release gaps.

Observed object version is distinct from admitted Create/Update, queued message,
destination attempt and destination HTTP success. Stale Creates are suppressed
without changing signed bytes. An authenticated Update observed before Create
records only author/version metadata; no deferred raw Update body is retained.
An Update equal to an Announce-observed version may still be admitted. Equal
versions under distinct Activity IDs are deduplicated for the current destination
Follow generation using valid deliveries or durable version evidence. Existing
Activity IDs remain receipt-deduplicated. Unknown/missing times never invent a
new version. Tombstones and private transitions remain irreversible.

BeginAttempt commits a conservative destination/version barrier immediately
before HTTP. A timeout/crash cannot make an older Retry eligible again. v9
non-cancelled deliveries with known Create/Update versions become barriers;
only recorded sent rows become HTTP successes. Unknown legacy attempts have
attempted=0. This is not evidence of remote application effects. Delete/Undo
retain their original expiry/ownership rules and are exempt from stale-version
barriers. Legacy author Publish references participate in predecessor ordering;
unrelated boosts and unknown authors do not.

Administrator Unblock removes only its transport block. It never approves,
clears remote opt-out, or revives jobs. A fresh Follow and approval are required;
remote Block must separately be undone by its issuer. Public reference GET uses
the worker's common message and actor/author policy, including current source
generation, withdrawal, opt-out and communication blocks.

Canonical fetch failures are classified: transient transport/429/408/5xx return
503 with Retry-After:30 and no receipt. Invalid/nonpublic/SSRF and 404/410 are
rejected without a receipt or automatic background retry; a later resend can
be evaluated again. Missing objects immediately after publication can therefore
need an upstream resend; FediSpan does not promise recovery from that race.

Canonical Note/authenticated author metadata binds atomUri globally to an
Object/author. Known alias collision is rejected. Delete with unknown or
mismatched alias performs authorized local withdrawal but does not forward the
unaltered original. A missing alias needs no alias check. Private Update does
not persist alias changes or raw bytes. Embedded Undo Announce must match the
recorded ID, actor and target Object before original forwarding.

## Delivery policy

HTTP request authentication and original-document authentication are separate. A delegated HTTP sender must be invited and enrolled; an independently verified author signature is required when sender and author differ. Unsupported or invalid original signatures are rejected without reference fallback. Temporary original-key retrieval failures return 503 without committing a receipt.

| Input | Verified public original | No original signature |
| --- | --- | --- |
| Create/Note | Original bytes, once per destination | One reference Announce |
| User Announce | Original bytes after canonical public Note lookup | Distinct reference Announce per boosting activity |
| Public Update | Original to historical recipients | Limited re-Announce; recipient edit application is unconfirmed |
| Delete | Public safe URI/Tombstone original to historical recipients; cancel work | Cancel work and Undo only FediSpan's announcements |
| Undo Announce | Public safe URI/minimal embedded original to that boost's historical recipients | Cancel only that boost and Undo its FediSpan announcement |

Create and Update support Note objects. Announce accepts a URI or embedded public Note, and fetches the canonical Note with signed HTTPS GET in both cases. Embedded content must conservatively match all canonical fields except top-level context/signature/proof wrappers; IRI-set audiences and scalar/list author forms are normalized, while attachments and content remain exact JSON-value comparisons. Semantic differences, including an origin edit since embedding, are rejected without rewriting or fallback. It requires matching object ID, a single same-origin author, and explicit Public in `to`. Public only in `cc`, private addressing and follower-only objects are ineligible. Third-party Note origins need not match the boosting actor. Service/Application Announce actors are refused as relay-loop candidates; exact original activity receipts also suppress repeated forwarding. This is a conservative relay policy, not a claim that every bot is a relay.

Control notifications without explicit Public, or with arbitrary embedded control content, are processed only for authorized local withdrawal metadata. Their original bytes are not stored or forwarded. Non-public Update bytes are never passed into persistence. A public-to-private change cannot retract an already delivered author-signed original without a safe author-issued public control activity; FediSpan cannot forge one. It stops future work, erases retained original bytes, and undoes only its own announcements. An HTTP success does not establish remote edit/deletion/visibility effects.

## Original signature profile

| Scheme | Implemented profile | Explicit exclusions |
| --- | --- | --- |
| Legacy/RFC 9421 HTTP | Existing bounded RSA profiles, including separate transport signer | Existing unsupported HTTP algorithms/components remain unsupported |
| RsaSignature2017 | RSA-SHA256 over the concatenated hexadecimal hashes of URDNA2015 signature options and document; exact actor-owned RSA key | Unknown/altered contexts, larger RDF graphs, unsupported key discovery |
| FEP-8b32 | DataIntegrityProof, assertionMethod, eddsa-jcs-2022, RFC 8785 JCS, Ed25519 Multikey from the actor's assertionMethod | DID methods, other suites including mldsa44-jcs-2024, proof chains/previousProof |

Both original schemes, when present together, must verify. Proof verification removes legacy `signature` only from the verification copy as specified by FEP-8b32. RSA verification includes the proof. The earliest explicit expiry applies to queued forwarding. Missing signatures and invalid/null/malformed signatures are distinct. A signature never substitutes for original-author ownership or visibility checks.

Only bundled ActivityStreams, security/v1, identity/v1 and data-integrity/v2 contexts can load. No network context loader exists. Known Mastodon/Misskey/Elythia inline vocabulary definitions are matched exactly by IRI, type and container; aliases, core term redefinitions, nested context arrays and unknown contexts are rejected. The same compact-AP semantic policy applies to JCS/LDS and unsigned parsing. Arbitrary external contexts are never fetched. Multiple attachments or complex interactionPolicy structures may exceed the graph limit; the serializer-profile fixture is not a guarantee for every Mastodon post. JSON is limited to 256 KiB; RDF processing has depth 32, 2048 input nodes/triples, 4 blank nodes and 512 KiB serialized graph/output bounds. Synchronous URDNA2015 cannot be interrupted mid-normalization, so graph bounds are checked before canonicalization. These limits reduce resource amplification and do not constitute an exhaustive canonicalization DoS audit.

The cryptographic primitives use Go's RSA/Ed25519 implementations; JSON-LD uses pinned `github.com/piprate/json-gold v0.9.1` and JCS uses pinned `github.com/cyberphone/json-canonicalization`. Both libraries use Apache-2.0 and pure Go. Context sources and redistributed license texts are in `internal/federation/contexts/LICENSE-SOURCES.txt`. Upstream evidence and unmeasured compatibility are in [ACTIVITYPUB-COMPATIBILITY.md](ACTIVITYPUB-COMPATIBILITY.md).

## Ordering, authorization and recovery

The current schema retains objects.create_seen, per-activity source Actor/Follow, durable message sequence, and administrator communication blocks. Original and generated IDs remain separate. Source receipt IDs are globally deduplicated with actor/type/target consistency checks. Redis still contains delivery ID and generation only; mkq v1.7.0 uses official AddBulk through EnqueueBatch.

An unknown Delete blocks only a later object with that exact author. An unknown Undo blocks only the matching boosting actor/activity. A known object can be edited/deleted only by its recorded author; a boost can be undone only by its recorded actor. Blocking a booster cancels that actor's boosts without withdrawing other users' objects or boosts. Author opt-out still withdraws all that author's public objects.

Public Updates require a valid source version to be forwarded. Missing-version Updates and Update-before-Create are recorded as metadata only, without raw body or delivery. Versions must be representable as nonnegative Unix nanoseconds; future versions beyond five minutes are rejected. Older/equal public edits cannot supersede newer versions. A private Update takes precedence even with a stale timestamp, and an unknown private Update registers an author-scoped withdrawal tombstone. Withdrawn objects never become public again from a delayed Create/Update or manual retry.

Delete, privacy withdrawal and Undo cancel only pending/queued rows; same-generation sent/dead/cancelled states remain immutable. Dead jobs become ineligible for manual retry when their source/object is withdrawn, opted out, superseded, expired, or has no original bytes. Cancellation uses current approved membership for historical destination actors across re-enrollment. Control work is prioritized over ordinary admission capacity. New activities use current source enrollment, while old jobs keep their recorded source Follow. Historical owner Delete/Undo/private withdrawal may be admitted after opt-out or departure, only for known history and past recipients. Hard administrator blocks cover transport source, activity actor and author, including delegated originals, and remain effective during retry and pre-HTTP checks. Relay-generated Undo can still retract our own historical reference at an unblocked destination. Update waits on active unexpired prior author Create/Update at the same object/destination using SQLite sequence and durable dependency waiting; terminal failure permits a later attempt and newer edits supersede older queued edits. mkq Delay does not spend normal attempts. Local object/destination guards serialize all lifecycle sends, with a fresh SQLite eligibility check before HTTP. In-flight requests and ambiguous process/network outcomes can still arrive out of order remotely. Delivery remains at-least-once.

## Retention and administration

`original_retention_hours` defaults to 24 and accepts 1..168. The actual expiry is the earlier of that retention limit and the original signature expiry. One shared SQLite message stores original bytes for all recipients. Raw data is erased after all recipients succeed/cancel, when its publication is withdrawn, or at expiry; valid Delete/Undo originals are protected from publication withdrawal; retryable dead work retains it only until expiry. Expired work never changes to reference delivery. Cleanup runs through the existing minute maintenance loop. Empty-recipient originals are erased before commit.

Tombstones, source activities and recipient metadata outlive body retention because later deletes/undos and duplicate suppression depend on them. Retention is not an absolute disk-capacity limit. Monitor the authenticated original byte gauge and database size. The admin overview and `/admin/metrics` expose fixed activity/mode counts and terminal outcomes without bodies, proof values or new peer labels. Verification/loop counters are process-local and reset on restart; committed terminal delivery counters persist across row cleanup. Destination HTTP errors remain in the authenticated delivery list.

## Migration and rollback

1. Stop the service and create a stopped-service backup of the existing database, actor key and manifest using the existing CLI.
2. Preserve that backup unchanged; verify the existing restore procedure into a new data directory before upgrading production.
3. Start the new binary against the existing data directory. Sequential versioned migrations preserve actor ID, key fingerprint and base_url; v9 migration commits transactionally. v8 Create receipt metadata alone is not evidence of Create admission: an authenticated replay can recover an active suppressed Create with no message when the object is still public and has no admitted Create. No original body is reconstructed from metadata. Old withdrawn objects are not resurrected. All ambiguous pre-v9 suspended members migrate as hard communication blocks; administrator review and fresh enrollment/approval are required to restore communication.
4. Confirm readiness, approved membership, outstanding deliveries and lifecycle metrics. An interrupted migration can be retried; a future schema version is rejected.
5. To roll back, stop the service and restore the pre-upgrade backup into a new directory with the compatible old binary. Never downgrade only `user_version` or overwrite the backup.

Actual remote interoperability and FreeBSD runtime/rc.d operation remain release gates. See [VALIDATION.md](VALIDATION.md) for observed checks rather than inferring success from these design statements.

## Logical erasure and operational limits

Every connection sets secure_delete=1 and wal_autocheckpoint=1000. Minute cleanup requests a PASSIVE checkpoint; a busy reader may keep old WAL pages. No hot-path VACUUM or forced WAL truncation is performed. Deleted body bytes may remain in WAL, backups, filesystem snapshots or device remapping. Monitor authenticated DB/WAL byte gauges, use protected/encrypted backups with an explicit external retention policy, and schedule stopped-service checkpoint/TRUNCATE and VACUUM only after backup/restore verification. Neither these operations nor secure_delete guarantee physical erasure. See [REVIEW-FIXES](REVIEW-FIXES.md) for historical evidence and [RELEASE-GATES](RELEASE-GATES.md) for current blockers.
## Inbox 410 participation termination (schema v11)

This section preserves the atomic termination contract introduced in v11. Only a delivery worker's actual POST result of 410 may request automatic termination. The Store transaction matches the HTTP send snapshot to the still pending/queued delivery ID and job generation, exact recipient Actor, recipient_follow, exact Inbox URI and current approved membership. Shared delivery eligibility, source/author blocks, opt-out and version barriers must still permit the job. A mismatched, superseded or terminal job never changes membership. If correspondence cannot be established, only the still-live delivery is finished as a permanent HTTP failure. Response bodies/remote headers carry no membership authority.

Registered actor Inbox and explicitly registered Shared Inbox use the same exact tuple check. There is no path, Service/Application type, NodeInfo or domain-based classification. A removed user's `/users/.../inbox` or `/ap/users/.../inbox` cannot terminate another actor. An explicitly enrolled actor using such a path can terminate only its own current enrollment. Actor/key/Object/WebFinger/NodeInfo/icon GET 410 never triggers this transition. No discovery or Inbox rewrite is required after 410, and all HTTPS/SSRF/DNS rebinding/redirect restrictions remain unchanged.

The SQLite transaction makes the triggering attempt dead with HTTP 410, sets that membership to left, cancels pending/queued work addressed to that Actor/Follow and active public publication sources from that enrollment, and records inbox_gone, UTC time, Follow and newly cancelled delivery count. The count excludes the triggering dead delivery and counts overlapping source/destination cancellations once. Existing sent/dead/cancelled rows, version attempts, tombstones, Activity IDs and recipient history are preserved. The object itself remains public: enrollment termination is not author deletion. Other sources/boosts and valid pending Delete/Undo originals survive. Our own reference Undo continues to eligible historical peers; the departed Inbox is excluded before any Undo destinations are selected. Legacy reference cancellation is scoped to source Actor/Follow without object-wide withdrawal.

Concurrency and restart are resolved by the SQLite transaction, terminal CAS and a unique actor/Follow inbox_gone event. HTTP and SQLite do not form a distributed transaction. A process exit after receiving 410 but before commit can lose that observation and cause a later POST; recovery must not invent an old 410. Once committed, terminal rows and left membership survive Redis ACK failure, restart, loss or replay. Redis stores only delivery ID/generation; no private mkq keys, bulk API or second queue is added. A failed SQLite transaction returns a retryable worker error, with no claimed successful termination.

410 does not create or remove communication_blocks or optouts, alter allowed_hosts, or generate Undo Follow/Reject to the vanished Inbox. Re-enrollment requires a new signed/validated Follow, passing existing invite/block/opt-out checks, and explicit administrator approval even if auto_approve is enabled. New approval uses a new Follow generation; old dead/cancelled jobs and manual retries cannot revive. Inbox changes become effective only through that validated enrollment; automatic rediscovery is a separate future feature.

Schema v11 adds membership_events. Migration preserves identity and participation and invents no historical termination reason. New remote_unfollow, admin_suspend, remote_block and inbox_gone events are distinct. The authenticated members page shows current state and the most recent 100 history entries across re-enrollment. Events are not automatically pruned. Authenticated `fedispan_lifecycle_inbox_gone_total` is a durable cumulative counter without Actor/Inbox/Object labels. Public participant queries continue to require approved membership and listing consent; the existing public snapshot cache can retain a previous view briefly.

Before migration, stop the service and use the existing protected DB/key/manifest backup/restore procedure. Test restore into a new directory. SQLite snapshots taken after termination retain the event and terminal rows. A backup from before termination cannot retain events accepted after that backup: restoring an older snapshot is point-in-time recovery, not a guarantee that every later departure remains known. Do not downgrade user_version to roll back; restore a compatible pre-upgrade backup with the corresponding binary. See VALIDATION.md for this source's observed checks and untested crash/Redis/OS/remote boundaries.


## Questionの限定対応（SQLite v14）

公開QuestionのCreate/Update/Announceを、既存の所有権・公開範囲・署名検証と共通の取消ポリシーで扱います。同一のsource版では選択肢と内容が同じ場合の票数増加・終了だけを別revisionで管理します。票数減少・再開・内容変更には新しいsource版が必要です。個別投票や投票者情報、非空の埋め込みコレクションは拒否し、受信原本を書き換えません。Noteとの型変更は拒否します。署名正規化上限4は維持し、未対応署名を参照方式へ降格しません。実サーバー互換性は未検証です。詳細は[QUESTION-DESIGN](QUESTION-DESIGN.md)を参照してください。

## Actor Delete限定の202例外（v15）

承認済みの契約により、Actor Deleteだけはreceipt・恒久遮断・対象世代と宛先を拘束したSQLite取消指示のcommit後に202を返す。個別Undo配送行は後続のbounded Txで展開する。通常Activityの202条件とHTTP410の原子性は維持する。詳細は[段階処理の契約と制限](ACTOR-DELETE-STAGING.md)を参照。実測・レビューが完了するまでは公開前ゲートを達成済みとしない。
## 第6次レビュー：通知状態と試行の補足（v16）

段階Actor Deleteは、凍結したActor/Follow/Inboxが現在もapprovedで歴史的宛先である場合にだけ、
原本期限切れの未展開recipientを1回計上する。通知候補確認完了、配送行展開、pending/queued、
HTTP成功sent、dead、cancelled、期限切れ未展開を区別する。旧完了指示の失われた結果は推測しない。
ローカル取消完了を相手側削除完了と表示しない。通常Activityの202とHTTP410確定条件は変更しない。
BeginAttempt後のプロキシ失敗でも版/Question障壁を取り消さない。通信段階と可用性の制約は
[REVIEW6-DESIGN](REVIEW6-DESIGN.md)、回帰は[REVIEW6-REPORT](REVIEW6-REPORT.md)。

## Review 7: retention and notification results

Schema v17 keeps `actor_notification_results` independent of raw messages and terminal deliveries. A frozen candidate has `audience=0`; historical audience verification changes it to `audience=1`. Results distinguish unexpanded, not_targeted, ineligible, expired, pending, queued, sent, dead and cancelled. Migrated checked tuples without a remaining delivery are unknown; missing historical rows are never reconstructed. Finalized timestamps describe local classification or HTTP outcome, not remote deletion effects. Retry updates the matching delivery generation; a successful terminal delivery cannot be revived.

`original_cleanup_due` schedules only original messages with pending/queued deliveries. Insert/state/expiry triggers update it transactionally. It is maintenance data and never grants delivery permission. Finish and forward ingestion clear only their own message; indexed expiry maintenance cancels at most 1000 deliveries and erases at most 1000 nonempty bodies per call, with a two-second context budget. Context deadlines are cancellation budgets, not hard wall-clock guarantees. BeginAttempt, Eligible, Retry and public GET retain expiry and membership checks even while cleanup waits.

Actor Delete maintenance alternates deadline-priority and touched-order turns, preserving failure backoff. This is not a guarantee of timely notification under sustained overload. Ordinary acknowledgement and atomic HTTP410 cancellation contracts are unchanged. Result records do not authorize automatic renotification.
