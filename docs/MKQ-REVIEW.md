# mkq v1.7.0 独立レビュー（第8次）

確認日: 2026-12-11。対象は `internal/mkqadapter` と mkq v1.7.0、commit
`005baca069ba25e2db6ede70e6bba5482064b5c0`。依存キャッシュのソースと上流の公開情報を読み合わせた。
本レビュー単独では実Redis障害注入・長時間負荷を実施していない。

## 判定

SQLite正本、決定的ID、公式 `AddBulk`、入力ごとの結果処理は維持する。
`AddBulk` の成功応答は保存payloadやキュー所属の証明ではない。
保存identityの照合と配送直前のSQLite認可が必要であり、HASH存在だけでは配送進行を保証できない。
以下の重大度はFediSpanへの影響であり、上流の契約違反を意味しない。

| ID | 重大度・分類 | 確認した事実 | 影響・対応 |
| --- | --- | --- | --- |
| MKQ-01 | 中 / API制約・確認済み | `addedJob` は `Data: payload` を返す。custom ID衝突時も入力payloadが返り、保存値ではない | 返却ID/Data一致だけでは保存identityを証明できない。`Get` の保存値照合とworkerのidentity拒否を維持。既存Issue #189へ追加証拠を整理 |
| MKQ-02 | 高 / API制約・確認済み、発生経路は未実測 | `Get` はHASHのみを読む。全キュー集合から外れた未完了HASHも取得できる | `Inspect` は `Pending` とし、同じIDの再投入もHASH存在により復元されない。公開APIに原子的な所属確認が必要 |
| MKQ-03 | 中 / FediSpan側分類不足・レビュー時に確認 | payloadのJSON構文/型エラーは `Get` から戻るが、当初の `Inspect` は一般エラーとして返す | 型付きJSONエラーだけをidentity異常へ分類し隔離する。Redis通信障害・未知エラーを恒久破損に変換しない |
| MKQ-04 | 情報 / API特性・確認済み | `Delay` は失敗試行を消費せず、fetchNext後はmarkerを補完する | SQLiteの待機条件と認可を正本とする。遅延期限やmarkerを配送認可に利用しない |
| MKQ-05 | 情報 / 最適化候補・未採用 | `SharedWaiter` は同一キュー・同一Client内の待ち受けを共有する明示オプション | 現FediSpanは1 Workerの複数dispatcherで、オプション未採用。効率改善候補だが実測なしに必須変更としない |

MKQ-03の第8次修正と実Redis試験の最終状態は `REVIEW8-REPORT.md` および
`VALIDATION.md` を正本とする。この文書の「レビュー時」は修正前に確認した状態を示す。

## AddBulkと保存identity

mkq `queue.go:217-256` は全入力を先に検証し、最大1000件ずつpipelineへ送る。
pipelineはトランザクションではない。`BulkAddError.Errs` は入力順の結果であり、
batch全体への `errors.Is(err, ErrDuplicateJob)` だけでは混在する失敗を判定できない。
FediSpan `bulk.go` は個別エラー・長さ・IDを確認し、未知のbatchエラーを全件成功にしない。

mkq `queue.go:378-400` は返却Jobを入力payloadから構築する。
`addStandardJob-9.lua:94-96` はcustom IDのHASH存在時に `handleDuplicatedJob` へ進み、
同関数は既存payloadを返さずIDを返す。このcustom IDの衝突はdedup keyの衝突と同義ではなく、
`ErrDuplicateJob` の有無で保存payloadの一致を推定できない。
FediSpanの `identity_redis_test.go` は異なるpayloadを同じIDで登録した後も
投入応答が成功しうることを明示している。これは試験コードの確認であり今回の実Redis実測ではない。

`Inspect` は `Queue.Get` の保存payloadと期待IDを照合し、workerの `runJob` も
`j.ID == j.Data.ID()` を要求する。この防御により異なる配送ID/世代を誤配送しない。
ただしenqueue応答の時点では保存identityは未確認であり、SQLiteの `queued` はHTTP成功ではない。
全成功投入へのread-back追加はコストとraceを伴うため、導入するなら不明応答の解消や明確な衝突を対象にし、
workerのSQLite CASと認可を省略しない。

## HASHだけ残るジョブとdecode失敗

mkq `queue.go:511-524` の `Get` は `HGETALL` を1回実施するだけで、
wait/active/delayed/prioritized/completed/failedの所属やlockを返さない。
`JobState` の時刻は欠落時にゼロ値となる。従って正常な未処理HASHと孤立HASHを
このAPIだけで区別できず、FediSpanの未完了判定は進行可能性の証明ではない。
同じIDの `AddBulk` も既存HASHへ短絡するため孤立の修復にはならない。

これは正常なmkq操作で孤立が生成されるという再現結果ではない。
Redisの部分復元、外部ツールによる状態変更、未知の障害からの復旧で検討すべきAPI制約である。
`ListJobs` による集合のページ巡回は公開APIだが、boundedかつ原子的な単一ID検証ではなく、
巡回中の移動もあるため不在を直ちに孤立と断定しない。
年齢だけで `Missing` として再投入したり世代を更新したりすると、遅いactiveジョブと重複する危険がある。
自動修復せず認証済み運用確認とSQLite正本からの復旧手順へ回すのが安全な暫定策となる。
本番コードから内部RedisキーやLuaへアクセスしてはならない。

mkq `worker.go:2224-2241` の `buildJob` はpayloadが存在すればdecodeし、
失敗を `%w` で返す。`job_data.go:91-110` は通常payloadに `json.Unmarshal` を用いる。
従って `errors.As` で `*json.SyntaxError` / `*json.UnmarshalTypeError` を区別できる。
payload欠落・空・nullはゼロ値となり、FediSpanの `validJob` が拒否する。
型不整合はhandler shim (`worker.go:2213-2220`) の内部で起きるため、
FediSpan handlerへ届く前に再試行され、通常の12試行予算を使う可能性がある。
再照合時もdecodeできなければterminal timestampを読めず、分類しない限り当該行は不明のまま残る。
現Reconcileは個別エラー行をローテーションするため、他行を永久に塞ぐとは判断しない。

## Delay・fetchNext・marker・SharedWaiter

`errors.go:90-124` の `Delay` は `DelayedError` を返し、失敗試行を消費しない。
`worker.go:1864-1869` はskip-attemptを指定する。
`worker.go:1876-1916` は遅延移動とfetchNextを同じLua呼び出しに含め、
次ジョブを得た場合に元の遅延期限のmarkerを補完する。
したがって「失敗再試行は必ず1往復」とは言えない。上流の説明はmarker補完込み2往復である。

`fetchNextFlag` (`worker.go:1791-1795`) は停止後の先取りを止めるが、checkとEVAL間のraceは残る。
Drainでは先取り済み1件を処理し (`770-798`)、Stopでは放棄する先取りlockをbest-effortで解放する
(`1803-1821`)。遅延markerの停止時引継ぎ (`502-534`) もbest-effortである。
Redis障害中の引継ぎや急停止後の即時実行を保証するものではなく、stalled回収等を待つ場合がある。
この境界をHTTP実行前のSQLite CASで保護する設計を維持する。

`shared_waiter.go:17-37,88-115` は共有待ち受けを提供し、最後のWorkerの停止後にloopを閉じる。
世代ごとにwake keyを分け、停止と再起動の重なりを扱う (`54-68,118-156`)。
FediSpan `Adapter.Start` は `WithSharedWaiter` を渡さないため、現在はdispatcher数だけ
blocking接続を使う。`Open` は並行数+16のpoolを確保する。
現本番起動は1回のStartであり、複数Worker動的増減の接続不足を確認したものではない。
共有化する場合は同一Client/Queueの1 waiterをAdapterが所有し、停止・再起動・marker障害試験を追加する。

## 上流照合

GitHub connectorの読み取りでIssue本文、状態、release、developを確認した。投稿・コメント・変更は行っていない。
2026-12-11時点でv1.7.0のannotated tagが参照するcommitとdevelopはともに対象commitであり、
developに対象以後の修正があるとは確認されなかった。

| 上流 | 確認した状態と範囲 |
| --- | --- |
| [v1.7.0](https://github.com/Elythia-Network/mkq/releases/tag/v1.7.0) / [develop](https://github.com/Elythia-Network/mkq/tree/005baca069ba25e2db6ede70e6bba5482064b5c0) | 2026-12-09公開。AddBulk、SharedWaiter、遅延retryのfetchNextを追加。CHANGELOGとローカルコードを照合 |
| [#149](https://github.com/Elythia-Network/mkq/issues/149) / [#150](https://github.com/Elythia-Network/mkq/issues/150) | 両方closed。前者は遅延retryの2往復化、後者は期限を待つdispatcherの限定とmarker引継ぎ。旧性能問題を未修正として再報告しない |
| [#151](https://github.com/Elythia-Network/mkq/issues/151) / [#153](https://github.com/Elythia-Network/mkq/issues/153) | 両方closed。公式AddBulkとraw payload口、共有marker待ち受けが実装済み。FediSpanの二項目payloadではraw本文口の導入は不要 |
| [#154](https://github.com/Elythia-Network/mkq/issues/154) | closed。取得失敗後の待機をIdlePollIntervalから分離。本文の下流releaseチェックは未完了のまま残るため、closedだけで下流検証まで完了とは扱わない |
| [#168](https://github.com/Elythia-Network/mkq/issues/168) | closed。Drain試験の注入対象と起動直後のstalled走査の競合を調査したIssue。本文はテストの問題を対象とし、Drain実装の新規不具合を証明しない |

## 検証範囲と残存ゲート

`go test ./internal/mkqadapter -count=1` は成功した（2026-12-11）。
Redisを要求するテストはこの実行では環境変数未指定のためskipとなる。
保存payload衝突、孤立HASH、decode破損、Redis停止/再起動/データ消失、Drainのrace、
SharedWaiter接続削減・遅延を今回の通常試験成功で実測済みとしない。
既存の実環境・長時間負荷・相互接続ゲートは `RELEASE-GATES.md` を維持する。

## 最新open Issueと追加証拠（追確認）

GitHub connectorの読み取りで [#189](https://github.com/Elythia-Network/mkq/issues/189)、
[#190](https://github.com/Elythia-Network/mkq/issues/190)、
[#191](https://github.com/Elythia-Network/mkq/issues/191) の本文とopen状態を確認した。
それぞれ新規/既存投入識別、単一IDの実所属API、型付きdecodeエラーの要望であり、
今回の3草案と主題が一致する。新規重複Issueは作らず、既存Issue向け追加証拠案へ整理した。
この独立レビュー担当は投稿・コメントを行っていない。

親担当はRedis 8.0.2、対象mkq commit固定で、衝突、人工HASH孤立/IDのみ欠損、
部分失敗、reply lossのunknown、保存JSON破損、SCRIPT FLUSH、pause/delay、
遅延fetchNext後のmarker障害を実測したと報告した。
最小再現は `internal/mkqadapter/upstream_probe_test.go` と `decode_redis_test.go`。
これは親担当の実行報告であり、本担当自身の再実行ではない。
exactな条件・観測JSON・最終suite結果は親が整理する検証資料を正本とする。

marker障害の親報告値は遅延約29.925秒、健全Job継続、AttemptsMade=0であり、
即時復旧の証拠ではない。上流が記載するmarker不在時の最大約30秒待ちに整合する。
SharedWaiterの16条件比較では保持接続削減が明確でないため、FediSpanでの採用効果を確認済みとせず未導入を維持する。
内部状態を人工破損したprobeは、正常操作から孤立が生じる原因を証明しない。

既存Issue向け追加証拠案は `MKQ-UPSTREAM-ISSUE-PROPOSALS.md`。
投稿前に検証資料と再現条件を照合する。
