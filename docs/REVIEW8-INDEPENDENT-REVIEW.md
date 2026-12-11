# 第8次修正の独立レビュー

親による最終検証追記: 実行コード凍結後のLinux実Redis通常/raceは各571成功・失敗0・明示性能試験6skip。vet/govulncheck/tidy-diff/verify、Linux/FreeBSD CGO無効ビルドも成功。本文/配送/一般解除をそれぞれ1万・10万・100万件で測定し残存0。これらは親担当の実測であり、本レビュー担当が独立に実行した結果ではない。検査対象fingerprintと初回失敗はREVIEW8-TEST-RESULTS.jsonを参照。

確認日: 2026-12-11。対象は保守ループ分離、期限原本清掃の反復、管理台帳cache、
mkq保存payloadのdecode分類。実装変更は行わず、現在の差分をソースから確認した。
通常Go試験は親担当が実行しているため、このレビューでは重複実行していない。

## 判定と指摘

最終仕様判定: **適合（ソース確認範囲）**。
承認済みv18の即時遮断と段階清掃、Follow世代隔離、原本・第三者保護、
SQLite正本、公式mkq境界を維持している。

最終品質判定: **独立コードレビューPASS、最終検証ゲートは親の結果待ち**。
指摘した共有予算、Undo fanout、会計、poison task、touched indexは修正を再確認した。
未修正の重大コード指摘は残っていない。
最終HEADの全suite・race・index追加後focused回帰の実行結果はこの担当で再実行していない。
実機・相互接続・外部プロキシIP秘匿・長時間負荷・本番SLOの未達は引き続きrelease gateに残る。

| ID | 重大度 | 状態・根拠 | 対応 |
| --- | --- | --- | --- |
| IR8-01 | 中 / 修正再確認済み | 当初はactorとexpiryで同じ2秒contextとstartを共有し、actorが500ms以上使うとexpiryが実行されなかった。親の修正後は各500msの別contextと独立startになった | ソース上は期限切れactor処理がexpiry予算を消費しなくなった。長時間処理の実測は親の検証記録を参照 |
| IR8-02 | 制約 | `RunMaintenance` はRedis outboxから独立したgoroutineだが、内部では1秒保守と1分retentionを直列実行。retentionはsample2秒+cleanup8秒の予算を持つ | 「1秒以内の清掃完了」を保証しない。周期、実行予算、backlog追従時間を区別し、実負荷で測る |
| IR8-03 | 未検証 | JSON型判定はInspector本体へ追加済み。helper試験は型付きエラー分類を確認するが、実Redisに保存された型不整合payloadをGet→Inspector→SQLite隔離まで通す実測は本担当では実施していない | 親の実Redis検証結果を `VALIDATION.md` に記録。未知/通信エラーを恒久破損にしない |

IR8-01は修正前スナップショットの指摘と修正後ソースの追確認を分けて記録した。
新たな認可バイパス、秘密の保存、terminal状態の上書きを指定差分からは確認していない。
これは未検証の実機・相互接続・長時間負荷ゲートを解消する判定ではない。

## 保守goroutineとoutbox

`cmd/fedispan/main.go` は `RunOutbox` と `RunMaintenance` を別goroutineで起動し、
停止時は共通キャンセル後に両方のdone channelを待つ。
`outboxCycle` からローカルActor清掃が取り除かれ、Redis呼び出しの20/30秒予算に
Actor Deleteの後続展開が直接巻き込まれない構造となる。
ただしSQLite接続は1本で共有するため、goroutine分離はDB待ちの解消や完全なQoS分離を意味しない。

`retentionCycle` は `SampleQueue` が失敗しても `Cleanup` を呼び、両エラーを
`errors.Join` で返す。両処理は親contextから別々に期限を作るため、sampleが自身の2秒予算を
使い切ってもcleanupに新しい8秒予算が残る。親contextが停止済みならcleanupも停止する。
`TestRetentionSurvivesQueueSampleFailure` はsample用INSERTをfixture triggerで失敗させ、
古いreceiptがcleanupされることを確認する試験であり、目的に適合する。

レビュー時の `localMaintenanceCycle` ではactorが最大8反復・250ms判定、expiryが最大8反復・
500ms判定だが、ループ判定は呼出しの前だけで、1回の処理時間をその値に制限しない。
actor側の単一transactionが500msを超える場合もexpiryに実行機会が必要である。
単にエラー後にexpiryのコードへ進むだけでは、この公平性を満たせない（IR8-01）。

`AdvanceActorDeletions` は永続cursor、touched、失敗時retry_afterにより個々のtaskを進める。
DB満杯等でretry metadata保存も失敗すると、特定taskのバックオフが保証されない。
期限優先とtouched順の切替は公平性の方策であり、任意の到着率で全taskの完了期限を保証するものではない。

## 期限切れ原本の清掃

`CleanupOriginalsBatch` は既存の2秒transaction期限を維持し、配送取消件数または
原本消去件数が1000件に達したかを返す。全backlogのcountを追加しない。
期限切れ配送の取消と原本body消去は同じtransactionで実施され、tombstoneやActor削除台帳を
この変更で消す処理は追加していない。

返却boolは「次の件が実在する証明」ではなく「今回の上限に達したので次の確認が有用」の意味となる。
ちょうど1000件なら次回が空でも安全である。配送取消1000件とbody消去1000件は別々の上限であり、
1原本の大きなfanoutではbodyを先に消去し、残りの期限切れ配送は後続batchで取消されうる。
配送直前の既存原本期限・本文存在ポリシーがその間の送信を拒否することを前提にする。

1秒保守内の反復はbacklog追従を改善するが、transaction待ち・trigger負荷・同時受信・
大規模fanoutの実行時間はこのソースレビューから確定できない。
LIMITは書換件数の上限であり、一般にDBの全読取計算量や絶対時間の上限ではない。

## 管理cacheと監視

`ledgerSnapshot` は `TryLock` 失敗時にatomic pointerの直前公開値を返し、
samplerの終了を待つscrapeの列を作らない。新しいmapを集計し、正常時にのみ
正常観測値へ置き換える。公開済みmapを変更する処理は対象経路で見つからなかった。
失敗試行でもattemptedを更新し、observedは最後の正常取得時刻を保つ。

busy時のerrorは `errLedgerSampling` で区別され、metricsは
`sample_success=0` / `sample_stale=1` に加えて `sample_in_progress=1` と
`sample_available` を出す。初回未取得と古い正常値の利用を見分けられる。
失敗cacheのTTL、独立500ms query期限、固定aggregate名が維持され、
cacheは診断専用で配送認可に利用されていない。

`TestBusyLedgerSamplerRetainsSuccessfulObservation` は正常取得後にmutexを保持し、
busy呼出しでも前回observedとstatsが返ることを確認する。競合全体のrace検証は親の試験結果を参照する。

## mkq decode分類

`Adapter.Inspect` は `Queue.Get` のエラー時、`storedDecodeError` が認めた
`*json.SyntaxError` または `*json.UnmarshalTypeError` を `ErrStoredIdentity` へ変換する。
判定は `errors.As` でwrapを透過し、文言一致には依存しない。
Redisの通信エラー、timeout、context cancellation、一般errorは従来の不明結果に残る。
保存されたraw payloadやdecoder詳細をSQLiteのlast_errorへそのまま記録しない。

これはInspectorへの実装追加であり、helperだけを追加した状態ではない。
`Reconcile` の既存identity異常分岐により当該配送を隔離し、他行を進められる。
mkq内のtyped handler shimがdecodeに失敗する際の再試行方針自体は変更していない。
HASHだけ孤立したジョブも引き続きGetだけでは検出できず、decode修正で解決したとは扱わない。

## Actor Delete候補台帳の重複排除（追加レビュー）

`stageActorNotificationTx` の変更は、全候補を `actor_notification_results` へ
`unexpanded/audience=0` として重複INSERTする処理を取り除く。
新規候補の凍結tupleは引き続き `actor_cancellation_members` に保存され、
receipt、恒久Actor削除、通知message、task/cursorと同じ受付transactionで確定する。
スキーマ変更やuser_version更新は追加されず、v17を維持する。

確認済みaudienceへの移行は `expandActorAudienceRow` で行われる。
履歴の著者/Actor対応と隔離状態を検証してから凍結recipientを引き、
`notification_checked=1`、現在の完全一致参加判定、expired/ineligible結果、
または配送INSERTと永続結果triggerを同一transactionに含める。
結果保存が失敗すればchecked/cursorもロールバックするので、
「checkedだけ確定して結果がない」という新しいクラッシュ窓はこの変更から見つからなかった。

通知原本が期限切れでも履歴走査は継続し、確認済みtupleは `expired` として記録される。
原本bodyを既に消去しても、履歴・凍結tuple・Actor削除台帳から分類できる。
候補tupleを削除するmembers phaseはlifecycle/activity履歴の走査後に到達し、
checkedのaudience結果は候補表の清掃後も独立した永続表に残る。
未確認候補を恒久的なaudience結果と同一視しない設計となる。

旧DBの結果行を削除するmigrationや、unknownを送信成功に補完する処理は追加されていない。
ただし既存 `advanceActorRows` の正常進行では、members phaseで旧
`unexpanded/audience=0` を `not_targeted` に更新する。
そのため「既存結果は今後一切変化しない」という説明は正確ではない。
正確な範囲は「既存の通常進行を維持し、新しい移行・削除・推測修復を追加しない」である。

`TestActorDeleteDoesNotDuplicateCandidateLedger` は受付後の候補表存在、
永続表の候補重複ゼロ、展開後の確認audience存在を確認する。
既存の期限切れrollback試験、期限切れ結果GC後保持試験、旧unknown移行試験も関連する。
本担当では試験を実行しておらず、RED→修正の実行証跡は親の検証記録を参照する。
指定変更から新規の結果欠落や世代混同は確認していない。

## JSON必須項目とRedis障害probe（追加レビュー）

`jobqueue.Job.UnmarshalJSON` はpointer fieldで存在を識別し、DeliveryID未指定/空/null、
generation未指定/null/負値を `ErrStoredIdentity` として拒否する。
明示generation=0は有効で、未知fieldは許容する。型の誤りはJSONの型付きエラーを保ち、
Inspectorはtyped errorに加えて `errors.Is(ErrStoredIdentity)` も恒久identity異常へ分類する。
これにより欠落generationをゼロ値とみなして保存済みIDと一致させる問題を防ぐ。
worker再構築段階の失敗方針は依然mkq側であり、handlerの前段でretryされうる点は変わらない。

`upstream_probe_test.go` はFediSpanのstore/handler/Jobを使用せず、独立payloadでmkqを試す。
内部キー変更はopt-inの使い捨てRedis用testに限定され、本番アクセス追加は見られない。
HASHのみ/IDのみ、custom ID衝突、pause/delay/NOSCRIPTのsource-derived仮説を
実Redisへ照合する用途に合う。`SCRIPT FLUSH` はサーバー全体へ作用するため、
テスト用Redisを他用途と共有しない前提が必要である。

probeのcompleted/failedは内部キーで人工的に作る状態であり、正常なterminal遷移の再現ではない。
HASH孤立も故意に構成するため「正常mkq操作が孤立を発生させた」という証拠にはならない。
paused/delayed試験は2回のcallback数を確認するが、ID集合の確認を加えると、
片方の重複通知で他方の欠落を隠す可能性まで検出できる。
試験実行結果、race、停止/再起動の証跡は親の記録を参照し、この読取レビューでは成功を主張しない。

## 承認済みmembership段階化（v18追加レビュー）

この追加レビューは、HTTP410/参加解除の原子性契約変更がユーザーから明示承認された後の実装を対象とする。
従来v11の「残存配送・source取消まで同時commit」という条件から、
member遮断・対象410配送dead・event/task確定を即時commitし、後続物理清掃を段階化する変更である。
Actor Deleteの候補重複排除はv17のままだが、この別変更により現行SchemaVersionは18となる。

| ID | 重大度 | レビュー時に確認した点 | 対応 |
| --- | --- | --- | --- |
| IR8-04 | 高 / 修正再確認済み | 当初の `membershipReferenceUndoTx` は全履歴recipientを1Txで処理していた。修正後はmessage1件・recipient最大128件と永続recipient_cursorを使う | Undo配送INSERTとcursorが同Tx。大fanoutの実時間は親の試験記録で確認する |
| IR8-05 | 中 / 修正再確認済み | 当初はmaintenanceのUPDATE件数だけ加算し、worker先行取消が漏れた。修正後はpending/queued→cancelledのtriggerで対象Follow・max rowidへ拘束して会計 | 直接RowsAffected加算は除去済み。1遷移が同eventへ重複加算されない構造 |
| IR8-06 | 中 / 修正再確認済み | 当初は失敗taskが先頭に残った。修正後は失敗時generic retry_after/failures/touchedを独立500ms contextで確定する | DB満杯等でretry metadata自体が書けない限界は残るが、通常のpoison taskが他taskを永久に遮る構造を改善 |
| IR8-07 | 高 / 今回実装の性能不具合・修正再確認済み | cursor窓UPDATEにstate indexが選ばれ、各窓で全pending/queued集合を走査する計画だった。親担当が複数message fixtureでも10分timeoutを観測 | UPDATEをNOT INDEXEDにしてINTEGER PRIMARY KEYのrowid範囲へ固定。production SQL定数を使うEXPLAIN回帰を追加。修正後1百万件再測定は別ゲート |
| IR8-08 | 中 / 既存期限清掃の性能不具合・修正再確認済み | 本文清掃に全original期限索引が選ばれ、消去済みprefixを再走査。親担当は修正前の100万本文清掃約111秒を報告 | positive-body部分索引をINDEXED BYで指定。対象述語・1000件上限は維持。production SQLのEXPLAIN回帰を追加 |

`stageMembershipNeeded` は配送/message/sourceの各先頭65行だけを数え、全履歴countを避ける。
全体のいずれかが65行以上なら段階化し、小規模は従来同期経路となる。
段階受付は対象Actor/Followへmemberstateを設定し、eventとmax rowid付きtaskを同Txで作る。
410経路は従来の配送ID/世代/recipient/Follow/Inbox完全一致と共通認可を先に再検証し、
当該配送deadとstage commitをまとめる。コミット失敗時にchanged=trueを返さない処理も維持する。

配送phaseは凍結max_delivery以下を128rowずつ走査し、recipient対象Followまたは
CUA送信元対象Followだけを取消す。送信済み/dead/cancelledを上書きしない。
message/source phaseも対象FollowとCUAへ限定し、Delete/Undo原本や別sourceのObject所有権を
変更するSQLは追加していない。rowid cursorとevent加算・phase更新は同Txであり、
途中rollbackでcursorだけ進むことはない。

共通の `messagePolicySQL` は送信元Follow+approved、`deliveryPolicySQL` は
recipient Follow+Inbox+approvedを要求する。
`Eligible`、`BeginAttempt`、RetryGeneration、公開Announcement GETがこのポリシーを使うため、
清掃未完了でも旧Followの稼働権限を現在memberstateへ引き継がない。
新Follow承認後も旧message.source_followおよびdelivery.recipient_followが不一致となる。
既に認可されHTTP実行中の処理を後からネットワーク上で取り消す保証ではない。

独自Undoは過去deliveryと現在memberのActor/Follow/Inboxが一致する宛先だけを選ぶ。
これにより新しいFollowやInboxへ旧通知を移さない。
Undoのmessageはsource_actor/source_activityを持たず、既存の独自Undo例外を使う一方、
宛先の現在参加状態・通信遮断は配送直前に再確認する。
修正後はrecipient上限に達したときmessage rowid cursorを進めずrecipient_cursorのみ進め、
同じmessageの次batchを継続する。上限未満になってからmessage cursorを進める。
クラッシュ後の再実行は決定的Undo/message/delivery IDとINSERT OR IGNOREにより重複行を作らない。

GCはmembership task未完了時にdelivery/message削除を全体的にpinし、
cursorのrowid空間とUndo用履歴を保護する。安全側だが、1件の失敗taskが残るだけで
全台帳のterminal GCを遅らせるためIR8-06の回避と監視が必要となる。
原本期限消去は継続するが、対象はoriginalで、独自Undo構築に使うreference本文は消去しない。

`migrateMembershipStaging` は新規table/indexとuser_version18を追加し、
既存eventやterminal結果の再解釈を行わない。
既存のmigration試験にはSchemaVersion参照もあるが、v17以下fixtureのreopen、
再開中task、GC pin、再Followと遅延worker、Undo fanoutの新規試験が必要である。
レビュー時は試験追加中であり、合格判定は親の検証記録を参照する。

管理UIでは途中の取消件数を最終件数と混同しない表示が必要である。
当初 `MembershipEvent.Completed` は取得済みだがmembership.htmlでは未表示だったため、
親へ表示追加を依頼し、その後 `Completed=false` の取消配送数へ「集計中・未確定」が付く修正を再確認した。
Actor Deleteの進行は別のActorCancellations表示を正本とする。

## 追確認

### 最終差分と親担当の検証報告

#### rowid範囲UPDATEの追加修正

親担当の追加実測で、v18段階配送取消UPDATEに
`SEARCH deliveries USING INDEX deliveries_state_updated(state=?)` が選ばれ、
128行cursor窓ごとに全pending/queued候補を読み直す性能不具合が判明した。
複数message fixtureでも10分timeoutとなった修正前結果は、既存mkq/API制約ではなく、
**A: 今回追加したFediSpan実装の性能不具合**として扱う。
先行の全suite成功は小規模/通常試験の結果で、この性能問題がないことを証明していなかった。

修正後の `membershipDeliveryCancelSQL` は `UPDATE deliveries NOT INDEXED` を使い、
二次state indexを避けてINTEGER PRIMARY KEYのrowid窓を対象とする。
独立ソース確認では、変更前後の取消条件であるrowid下限/上限、pending/queued CAS、
recipient Actor+FollowまたはCUA source Actor+Followの条件は不変だった。
endは先行の `rowid<=max_delivery ORDER BY rowid LIMIT 128` で取得した最後のrowidであり、
凍結した上限を越えて新しい配送へ更新が漏れる変更はない。
trigger会計、cursor、event/phase更新も同じtransactionのままである。

`TestMembershipCancellationUsesBoundedRowidPlan` はproductionと同じSQL定数の
EXPLAIN QUERY PLANを取得し、`SEARCH deliveries USING INTEGER PRIMARY KEY` を要求する。
親担当は旧SQLでstate index選択によるRED、修正後の全membership focused GREENを報告した。
本担当はsourceと試験構造を確認し、試験は再実行していない。
この追加修正後の1百万件性能結果は次節の親報告値を参照し、最終全suite/raceは親の最終記録を待つ。
rowid窓の選択が有界になっても、trigger・相関query・DB待ちまで無条件の実時間上限を保証するとは述べない。

#### 期限切れ本文の部分索引指定

親担当が既存R7由来のbody清掃にactual production SQLのEXPLAIN回帰を適用し、
`messages_original_expiry` ではなく `messages_original_due` が選ばれるREDを確認した。
後者は空本文も含むため、繰返しbatchで消去済みprefixの再走査が増える。
修正前の100万本文清掃約111秒は親担当の実測報告であり、
今回新設したmembership UPDATEのIR8-07とは別の既存性能問題として記録する。

修正後 `expiredBodyCleanupSQL` はsubqueryへ
`INDEXED BY messages_original_expiry` を追加してpositive-body部分索引を使う。
独立確認ではmode='original'、length(body)>0、original_expires<=at、期限/id順、
LIMIT1000の述語・順序・上限が同じで、reference本文へ範囲を広げない。
期限切れoriginalのDelete/Undoも含みうる既存の消去対象を変更したものではない。
body消去は従来どおり論理消去であり、物理媒体やバックアップからの完全消去を保証しない。

`expiredDeliveryCleanupSQL` は元からdue索引→message→delivery message索引の経路であり、
今回はproduction定数化とEXPLAIN回帰追加が中心となる。
pending/queued限定CAS、due期限・original mode・message期限、1000件上限を維持し、
sent/dead/cancelledへ状態上書きする変更はない。
本文UPDATEと配送取消は同じcleanup transactionに残る。

`TestExpiryCleanupUsesPositiveBodyIndex` と `TestExpiryDeliveryCleanupLooksUpMessage` は
各production SQLをEXPLAINし、それぞれ部分索引とdelivery message lookupを要求する。
`TestReview8ExpiryDeliveryScale` は1万/10万/100万件の期限切れoriginalへ配送を付け、
bounded batchを反復してpending/queued残存ゼロを確認し経過時間を記録する。
本担当は試験構造とSQL scopeを確認し、再実行していない。

NOT INDEXED修正後のmembership100万件について親担当から、
admission=2.049ms、cleanup=30618.283ms、steps=7815、remaining=0の報告を受けた。
約30.618秒はこの合成fixtureの結果であり、本番や任意fanoutでの完了期限ではない。
期限清掃索引修正・新測定追加後のfinal4全suite/raceはこの追記時点で実行中である。
先行snapshotの成功と、この最終修正後の成功を取り違えない。

保守metricsはactor/membership/expiry/retention/samplingの固定5kindだけを使い、
atomic counterと既存Histogramへ記録する。台帳query、Actor/Inbox/Follow等の動的label、
生エラー文字列を含まない。samplerとretention、Actorとmembershipとexpiryは
それぞれ自身のduration/errorを記録し、前段の失敗を後段の失敗へ誤分類しない。
counterはプロセス内の周期観測であり、永続的な清掃済み行数や成功配送数ではない。

最終確認でmembership taskの `max(touched)` を使う順序番号更新に対し、
当初indexが `(completed,touched,event_id)` だけだった点を親へ報告した。
completed条件を持たないmaxの計算にはtouched単独indexが必要であり、
完了履歴の増加で毎phaseの履歴走査を増やさない対策として追加を依頼し、
その後 `membership_cancellation_touched ON membership_cancellations(touched)` の追加を再確認した。
行数LIMITだけでこの計算量まで有界と説明しない。

追加されたv18回帰のソースを読み、途中snapshot/restore、worker先行取消の会計、
進捗更新rollback後の新Follow承認、v17移行、261recipientを128件ずつ展開してsnapshot再開、
poison task後のsibling進行をそれぞれ検証する構成を確認した。
新たな認可バイパスや既存世代の再活性化を最終差分からは確認していない。

親担当から、これらのWindows focused試験成功、および新性能/Marker試験追加前のsnapshotで
Linux通常/race各567件、vet/govulncheck、依存tidy差分確認、module verify、crossbuild成功の報告を受けた。
最終全suiteはこの追記時点で親が再実行中であり、これらの件数を最終HEAD合格とは扱わない。
本担当が再実行・独立再現した結果ではない。最終実行記録は親の検証資料を正本とする。

mkq marker障害は親報告で遅延約29.925秒、健全Job継続、AttemptsMade=0となり、
marker喪失時に上流が記載する約30秒のidle待ち境界に整合する。
SharedWaiterの16条件比較は保持接続数の明確な削減を示さず、未導入判断を維持する。
1.2秒の短い待機区間やpool再利用に影響される比較であり、長時間の接続・CPU削減や
本番SLOが確認されたとは解釈しない。

上流open Issue #189/#190/#191の本文をGitHub connectorで確認し、
mkq担当文書は新規重複Issue案から既存Issue向け追加証拠案へ更新した。投稿はしていない。

IR8-01: 親へ修正提案を連絡し、その後のソースを再確認した。
actor用contextをキャンセルしてからexpiry用500ms contextを新規作成し、startもリセットする。
v18追加前は各500msだったが、最終追加差分ではActor・membership・expiryへ
各2秒の独立contextを割り当てている。各ループは最大8反復・各250msの開始判定となり、
Actorやmembershipのエラー後もexpiryへ進む。
共通の親contextが停止済みなら両方停止する設計は維持する。

WSL内の一時Go/Redisツール探索は本担当では未実施。配置場所を推測して検証済みとしない。
実Redis・実機・負荷試験の成功は、親の実行記録と既存release gateで管理する。
