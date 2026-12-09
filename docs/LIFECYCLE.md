# ActivityPub lifecycle delivery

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

SQLite schema v9 extends v8 source/signature/tombstone/version/recipient metadata with objects.create_seen, per-activity source Actor/Follow, durable message sequence, and administrator communication blocks. Original and generated IDs remain separate. Source receipt IDs are globally deduplicated with actor/type/target consistency checks. Redis still contains delivery ID and generation only; mkq v1.6.0 and EnqueueBatch are unchanged.

An unknown Delete blocks only a later object with that exact author. An unknown Undo blocks only the matching boosting actor/activity. A known object can be edited/deleted only by its recorded author; a boost can be undone only by its recorded actor. Blocking a booster cancels that actor's boosts without withdrawing other users' objects or boosts. Author opt-out still withdraws all that author's public objects.

Public Updates require a valid source version to be forwarded. Missing-version Updates and Update-before-Create are recorded as metadata only, without raw body or delivery. Versions must be representable as nonnegative Unix nanoseconds; future versions beyond five minutes are rejected. Older/equal public edits cannot supersede newer versions. A private Update takes precedence even with a stale timestamp, and an unknown private Update registers an author-scoped withdrawal tombstone. Withdrawn objects never become public again from a delayed Create/Update or manual retry.

Delete, privacy withdrawal and Undo cancel only pending/queued rows; same-generation sent/dead/cancelled states remain immutable. Dead jobs become ineligible for manual retry when their source/object is withdrawn, opted out, superseded, expired, or has no original bytes. Cancellation uses current approved membership for historical destination actors across re-enrollment. Control work is prioritized over ordinary admission capacity. New activities use current source enrollment, while old jobs keep their recorded source Follow. Historical owner Delete/Undo/private withdrawal may be admitted after opt-out or departure, only for known history and past recipients. Hard administrator blocks cover transport source, activity actor and author, including delegated originals, and remain effective during retry and pre-HTTP checks. Relay-generated Undo can still retract our own historical reference at an unblocked destination. Update waits on active unexpired prior author Create/Update at the same object/destination using SQLite sequence; terminal failure permits a later attempt and newer edits supersede older queued edits. mkq Delay does not spend normal attempts. Local object/destination guards serialize all lifecycle sends, with a fresh SQLite eligibility check before HTTP. In-flight requests and ambiguous process/network outcomes can still arrive out of order remotely. Delivery remains at-least-once.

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

Every connection sets secure_delete=1 and wal_autocheckpoint=1000. Minute cleanup requests a PASSIVE checkpoint; a busy reader may keep old WAL pages. No hot-path VACUUM or forced WAL truncation is performed. Deleted body bytes may remain in WAL, backups, filesystem snapshots or device remapping. Monitor authenticated DB/WAL byte gauges, use protected/encrypted backups with an explicit external retention policy, and schedule stopped-service checkpoint/TRUNCATE and VACUUM only after backup/restore verification. Neither these operations nor secure_delete guarantee physical erasure. See REVIEW-FIXES.md for tests, source evidence, conservative migration cases and remaining release gates.
