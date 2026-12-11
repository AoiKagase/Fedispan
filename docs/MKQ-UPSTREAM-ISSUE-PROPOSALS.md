# mkq既存Issue向け追加証拠案（未投稿）

2026-12-11、mkq v1.7.0 / commit `005baca069ba25e2db6ede70e6bba5482064b5c0` の
ソース確認に基づく相談案。developも同commitであることを読み取りで確認した。
以下の追加証拠・補足案は未投稿であり、上流の契約違反を断定する報告ではない。
GitHub connectorで既存open Issue #189/#190/#191の本文を確認し、主題が一致したため、
新規Issue案から既存Issueへ添付する証拠案へ変更した。重複Issueを作らない。
各案は既存Issue #149/#150/#151/#153/#154/#168の修正を取り消したり再報告したりするものではない。

## #189への補足: Add/AddBulkの既存ID応答と保存payload

対象: [既存Issue #189](https://github.com/Elythia-Network/mkq/issues/189)（open）。
同Issueは新規作成・custom ID抑止・dedup・失敗・不明の入力単位識別を既に要望している。
以下はAPI要望の再投稿ではなく再現条件と観測範囲の補足案である。

分類: ドキュメント/API証拠の改善。重大度: 中。

### Background

`Queue.AddBulk` and `Queue.Add` return a `Job[T]` constructed from the submitted payload
(`queue.go:378-400`). When a custom job ID already exists, the standard add Lua script
returns that ID without reading the stored payload (`addStandardJob-9.lua:94-96`).
The returned `Data` therefore describes the new request, not necessarily the existing job.
The comment inside `addedJob` acknowledges this for deduplication hits, but callers using
`WithJobID` can also see this behavior without `ErrDuplicateJob`.

### Public API reproduction proposal

1. Create a disposable queue with a concrete payload type containing an ID and generation.
2. Add payload A using `WithJobID("example-job")`.
3. Add payload B with a different ID/generation using the same custom job ID, through both Add and AddBulk.
4. Compare returned `Job.Data` with `Queue.Get("example-job").Data` and check the per-entry error.

Expected source-derived result: returned `Data` can be B while stored `Data` remains A.
The parent review run reports this result on Redis 8.0.2 with mkq v1.7.0 for waiting,
synthetically completed, and synthetically failed records. See
`internal/mkqadapter/upstream_probe_test.go`. The independent reviewer did not rerun it.
The completed/failed fixtures are injected states, not normal terminal transition tests.

### Request

Document explicitly on exported Add/AddBulk APIs that a returned Job is an acknowledgement
and may contain submitted rather than stored data when an existing ID is returned.
Add regression tests for custom-ID collision, separate from deduplication-key collision.
If a richer result is considered, distinguish added/existing/unknown without suggesting that
payload equality was verified. Any change should preserve wire compatibility and avoid
silently replacing existing job data.

### Downstream mitigation

The downstream keeps a durable SQLite outbox and verifies stored identity via Queue.Get and
again in the worker. AddBulk response equality is not treated as proof of delivery or stored identity.

## #190への補足: HASHのみ孤立状態と不明結果の診断

対象: [既存Issue #190](https://github.com/Elythia-Network/mkq/issues/190)（open）。
同IssueはGetJobState相当および複数ID照合を既に要望している。

分類: API追加の相談。重大度: 高い復旧可用性影響。正常操作での発生は未証明。

### Background

`Queue.Get` reads only the job HASH (`queue.go:511-524`). A matching unfinished HASH
cannot distinguish a queued/active/delayed job from a HASH absent from all queue collections.
Re-adding the same custom ID returns the existing ID and does not reattach an orphan.
`ListJobs` can inspect public buckets, but a bounded page scan is not an atomic per-ID snapshot;
absence during concurrent movement is not proof that the job is orphaned.

This is an inspection/recovery capability request. We have not established that normal mkq
operations create such an orphan. A partial restore or external administrative intervention
is an example of a state requiring diagnosis, not a measured production incident.

### Reproduction proposal

Use an upstream-owned disposable Redis fixture to construct a valid job HASH absent from
all queue collections, then call only public APIs from the reproduction client.
Confirm Queue.Get succeeds, AddBulk with the same ID does not reattach it, and a worker
does not receive it. Keep all fixture mutation inside the disposable upstream test setup;
do not recommend private-key mutation as a downstream production workaround.
The parent review run reports that the synthetic HASH-only job remains unrepaired after
re-add, while an ID-only fault does not prevent a healthy sibling from running.
The minimum probe is `internal/mkqadapter/upstream_probe_test.go`; this is parent-run
evidence, not an independently repeated experiment or a cause analysis of normal mkq behavior.

### Request

Consider a public bounded per-ID state/diagnostic API reporting collection membership,
lock validity, terminal status, and an explicit unknown/inconsistent result. Prefer one coherent
snapshot and avoid decoding T merely to inspect state. State names and consistency semantics
should be documented before downstream code relies on them.
Any repair API should be separately designed with lock/CAS semantics; this proposal does not
request automatically requeueing every old job or removing existing data.

### Downstream mitigation

Keep SQLite authoritative. Do not classify a long-running job as missing based only on age,
or allocate a replacement generation automatically. Route suspected inconsistency to
authenticated operator review and documented restore procedures until a safe public API exists.

## #191への補足: 型付きdecode分類と意味的必須項目

対象: [既存Issue #191](https://github.com/Elythia-Network/mkq/issues/191)（open）。
同Issueはcustom unmarshalerを含む型付きdecodeエラーと元エラーのunwrap維持を既に要望している。

分類: 診断APIとterminal error policyの相談。重大度: 中。

### Background

`buildJob` wraps payload decoding errors (`worker.go:2224-2229`). Queue.Get returns that
error before returning JobState; a terminal job with invalid payload cannot be inspected
through the typed API. The handler shim rebuilds the job before invoking the application
handler (`worker.go:2213-2220`), so an application cannot mark such a decode error
unrecoverable inside its handler. Repeated retries may consume the retry budget even when
the bytes cannot be decoded by that payload schema.

### Public API reproduction proposal

1. Define a queue with a map or raw JSON payload type and store a payload whose generation is a string.
2. Define the same disposable queue name with a struct payload type whose generation is an integer.
3. Call Get and start a typed worker; record whether the application handler is invoked and how attempts progress.
4. After failure, inspect whether JobState can be retrieved without successfully decoding the payload.

This uses schema mismatch through public APIs; no downstream private-key access is required.
The parent review run reports saved malformed/type-mismatched JSON and missing semantic
identity fields being rejected by FediSpan's Inspector on Redis 8.0.2.
See `internal/mkqadapter/decode_redis_test.go` and `internal/jobqueue/decode_test.go`.
FediSpan's required-field validation is downstream policy; it is not evidence that mkq
must reject every schema-specific semantic error. The independent reviewer did not rerun it.

### Request

Consider an exported payload decode error type/sentinel that wraps its underlying error,
and an untyped metadata/state inspection API that does not require decoding T.
Document whether decode errors retry or are terminal, and consider an explicit caller policy
for permanent schema mismatch. Custom unmarshaler failures can be transient, so changing
all reconstruction failures to unrecoverable globally would require compatibility review.
Do not log raw payloads as part of the diagnostic API.

### Downstream mitigation

With the default JSON decoder, use errors.As to identify `*json.SyntaxError` and
`*json.UnmarshalTypeError`, quarantine that delivery identity, and continue processing siblings.
Preserve unknown errors and Redis transport failures as unknown/retryable inspection results.
Do not match error strings or persist raw decoder messages containing confidential payload details.

## 投稿前に追加する証拠

| 項目 | 現状 |
| --- | --- |
| バージョン、commit、ソース箇所 | 確認済み。本文に記載 |
| 既存Issue・developとの重複 | 指定6 Issueはclosed、developは同commit。#189/#190/#191はopenかつ同主題のため、既存Issue向け補足へ変更 |
| 実Redisの最小再現と期待/観測差 | 親担当がRedis 8.0.2で実測を報告。最小再現パスを上記に記載。exact観測JSONは親の検証資料と照合してから添付する |
| marker/Drain境界 | 親担当はmarker障害で約29.925秒遅延、健全Job継続、AttemptsMade=0を報告。即時復旧ではなく上流の約30秒待ち境界に整合。#168のテスト競合と混同しない |
| FediSpan側回避策 | SQLite正本・identity照合・認可・不明結果保留を維持。最終修正状態は第8次報告参照 |

投稿はユーザーから明示的に指示された場合だけ行う。提案のための依存更新、fork、
本番Redis内部キー/Luaへのアクセスは行わない。
