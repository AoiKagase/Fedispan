# 第9次レビュー作業報告

基準: `a3541bd`。第8次の通常/race各571成功・失敗0・skip6は過去証拠として保全する。
R9-01・遮断probe・R9-06・R9-04・R9-05・R9-08を実装した。最終通常/raceと1万/10万件HTTP E2E比較は成功。未実施・未検証を成功と扱わない。配布候補の結果は末尾へ記録する。

## 実施条件と進捗

1. R9-01: 修正・保存層回帰成功。Note/Question、送信元再参加/別参加者転送の両経路を検証。
2. 遮断probe: 修正・relay回帰成功。leaseで取得/解放/結果を拘束。
3. R9-06/Undo・R9-04: 実装・Windows全体/Linux実Redis統合成功後に投入窓を有効化した。1万/10万件HTTP E2E比較も成功。
4. R9-05・R9-08: 索引走査・最小表示を実装し関連回帰成功。取消の実Runner規模測定も完了した。
5. R9-02/R9-03/同期Undo迂回は報告のみ。R9-07と第8次以前の残課題は対象外。

最新の所有者条件を優先する。予約解放は初回BeginAttempt成功Tx、終端/取消/世代変更、または順序/lineage待ち。接続枠/遮断/proxy待ちは保持する。宛先通常4・制御2を初期値とし、全体窓・probe候補巡回は導入しない。全体11万件は監視値のみで拒否に使わない。
v19は予約表・Follow/Inboxを含む未展開Undo台帳・承認済み索引2本に限定する。台帳残件中は取消/通知完了と表示しない。追加スキーマ・契約変更が必要なら当該項目を停止して報告する。

## 検証記録

開始時のWindows通常 `go test -count=1 ./...` は成功。R9差分の証拠ではない。
専用ブランチ作成はsandbox内のGit参照書込拒否後、承認された権限で成功した。
R9-01の新規試験は20条件。未試行/機会数上限の8条件で新配送0件・期待1件のREDを確認した。試行後失敗・結果不明・sentの12条件は従来の抑止を維持した。修正後の対象試験は成功し、物理取消完了後の再転送で証拠が失われない検査も追加した。`go test -count=1 ./internal/store` は成功（31.688秒）。
未試行配送の同版判定/機会数だけに現在の送信元Follow・approved照合を追加し、試行/成功証拠は独立して維持した。Noteの過去source取消後も証拠を参照できるよう、source状態の条件を未試行側へ限定した。
以下は各項目着手時の関連検証記録。最終の全体/race・配布候補・上流確認は末尾へまとめる。

遮断probeはDB triggerでBeginAttemptの証拠INSERTを失敗させ、HTTP未実行でも宛先probeが残るREDを確認した。deferでlease解放し、proxy経路の無条件probe解除も除去した。古いleaseのrelease/成功/失敗が新しいprobeを解放しない試験を追加した。初回修正では成功側がlease検査より先にcircuitを削除することを試験で検出し、成功/失敗共通の検査へ修正した。`go test -count=1 ./internal/relay` 成功（11.994秒）。

## 公開判断

正式公開・公開リレー運用の判断は別々に保留。実機・実相互接続・外部proxy秘匿・長時間試験の未達を合成試験で置換しない。push、Release、タグ、本番展開、上流投稿は行わない。

## R9-06/Undoの実装前設計

1. 予約表は配送ID/世代を主キーとし、再予約ごとのtoken、宛先ホスト、制御区分、held/released、時刻、待機区分を保持する。同じheld予約を再利用し、遅延ackはtoken一致時だけ配送状態を確定する。BeginAttemptの証拠確定と解放は同一Tx。終端/世代/参加変更による解放もSQLiteの変更と原子的に扱う。本文やproxy設定は保存しない。
2. 単一Outboxの候補抽出SQLに取消条件を足さない。枠満杯は既存投入backoffへ短い待機を記録して他宛先へ譲る。Outbox自身のTxは起床通知を発生させず、外部のcommitと解放通知は1要素channelへ集約する。再試行/Delayの観測は確定したRedis所属と区別する。
3. 通常容量はUndo以外（Delete/Accept/Reject含む）のpending/queuedを計数する。Store開始時とRedis非依存の周期保守で再集計し、その間は受付見込み分の加算だけを行う。減算や監視cacheを認可へ流用しない。総数11万は監視だけで拒否しない。Undo超過が通常投稿/承認を止めるREDを100005配送のfixtureで確認した。
4. 未展開Undo台帳はtask種別/ID・元message・recipient・Follow・Inboxを保持する。一般解除とActor Deleteの参照Undo展開に共用し、現在の資格を再照合する。満杯の宛先は候補を保存して他宛先へ進み、台帳自体が満杯ならcursorを止める。台帳残件はtask完了を妨げ、候補表削除後も必要なtupleを保持する。
5. 索引2本はpending/queuedだけを対象にrecipient/Followとmessageを支援し、v19の同じ移行へ含める。その他の同期Undo生成は今回変更せず、上限迂回として報告する。

所有者の追加判断: BeginAttempt成功後にHTTPクライアントが返すProxyErrorは解放済みの枠を戻さず、枠外の再試行待ちとする。送信前のproxy待機は枠を保持する。前者まで保持すると、BeginAttempt成功Txでの解放と両立しないため確認した。
R9-06の途中検証では、旧版fixtureにv19構造が残る移行失敗、部分索引を新たに選ぶEXPLAIN、通知宛先0件時の壊れた参照JSON検出漏れを確認した。fixtureの旧構造化、message_id検索という試験目的の維持、空audienceでも参照JSON検証を行う修正後、store/relay全体は成功（23.267秒/10.928秒）。

R9-06の新規証拠: 10候補を容量2で処理すると旧実装はUndo10配送を生成するRED。修正後は2配送と8候補を保持し、snapshot復元後に欠落/重複なく10配送へ展開できた。Actor Delete候補表の削除後も3候補のFollow/Inboxを保存し、再参加後の別Follow/Inboxへ転用しない。接続枠/遮断のDelayで通常4予約を保持し、16停止宛先があっても健全宛先の8投稿が配送された。これらのHTTPは試験transportであり、実サーバー相互接続ではない。
CLIの旧バックアップfixtureもv19構造を除外して修正し、Windows `go test -count=1 ./...` は全package成功（store 27.585秒、relay 12.393秒）。Linux実Redisの結果はこのWindows成功へ含めず、次に記録する。

R9-06のLinux実Redis対象回帰は成功（mkqadapter 32.354秒、store 10.055秒、relay 8.234秒）。専用Redis 8.0.2とLinux Go 1.27.5、既存govulncheck v1.10.0を確認した。環境の実パスや接続設定は本書へ保存しない。

## R9-04 配送最大寿命

BeginAttemptが7日超過を許可するREDを確認し、現在世代のcreatedをTx内で再検査する。新規HTTP開始は7日で禁止、保守によるdead化は7日+60秒以降とし、原本期限は延長しない。既存state/updated/id索引を最大1000行ずつ走査し、metadataの永続cursorで再開する。1分保守の最大8反復/250ms開始予算/2秒contextで実施し、年齢からRedis孤立や再投入を判断しない。

60秒猶予だけの実装で、HTTP進行中に保守時計を期限より先へ進めると成功証拠が0件になるREDを確認した。必要性が再現されたため、BeginAttemptのcommit前からHTTP結果確定まで世代別のプロセス内guardを保持する。期限保守だけがguardを参照し、配送認可へ流用しない。commit失敗・HTTP終了で解放する。プロセス喪失後の結果不明は成功として補完しない。

修正後のstore/relay通常試験は成功（24.062秒/11.652秒）。過去のReject資格fixtureがcreated=1だったため、期限ではなく資格を検証する現在時刻へ修正した。新規期限fixtureの複文バインド誤りも分割して修正。実Redis5状態試験はSQLite driverの試験側import不足で初回失敗し、明示import後に再実行した。

実Redisのwaiting/orphan HASH/paused/delayed/初回試行前activeの5状態は成功（0.187秒）。HASH再投入が所属を直さないことと、SQLite期限保守だけでdead・予約解放が確定すること、遅延workerが送信を始めないこと、明示Retryの新created/世代を許可することを確認した。猶予がHTTP開始期間を延ばさず、cursor確定失敗でdead化と予約解放がrollbackされる試験も成功した。

有効化前の統合で、旧v18のqueued行が予約0件になるRED、段階Actor Deleteのcommit後に予約1件が残るREDを追加確認した。v19の同じ予約表へ、実試行証拠のない旧queuedをlegacy_unknownとして保守的に引継ぐ。元から初期窓を超える旧バックログは消去せず、次の実試行または期限確定で減る。過去のunknownを実試行成功と推測しない。Actor Deleteのreceiptと予約解放を同じSQLite commitへ拘束する予約用triggerも追加した。HTTP成功やFinishの取消障壁は変更していない。

統合後のWindows通常全体は成功（store 25.435秒、relay 13.499秒）、Linux実Redis対象回帰は成功（mkqadapter 32.429秒、store 10.274秒、relay 8.639秒）。この結果を受け、serveのworker開始前に投入窓を有効化する。初回移行時の旧バックログを新しい窓内件数だったと報告しない。

## R9-05 有界取消と実Runner

終端履歴5000行の後にある対象pending配送が最初の旧ページで取消されないREDと、旧SQLがpending recipient/Follow索引を使わないEXPLAINのREDを確認した。宛先ページはrecipient/Followの部分索引から最大1000配送を選び、送信元ページはsource Actor/Followのmessage索引とpending message索引で再開する。messageとUndo候補は各128までとし、同じTx内で複数messageを進める。旧global cursorは対象索引の先頭から再開し、既cancelled行は再計上しない。凍結上限・新Follow・Delete/Undo原本の保護を維持する。

候補のSELECTだけを索引化した初回測定では、UPDATEがstate索引へ戻り全pendingを再走査した。EXPLAINのREDで確認し、選択済みrowidだけをNOT INDEXEDで更新する実行計画へ固定した。初回の100万APIは98.219秒、100万Runnerは途中停止であり修正後の証拠ではない。修正後EXPLAINはINTEGER PRIMARY KEYのrowid一致を確認した。

周期は1秒、最大8反復/250ms開始予算を維持する。空のActor/参加解除は読み取り専用のready probeでwriter Txを開かず、通知・取消の再認可は各Tx内で行う。容量再集計と原本保守は別途必要なまま残す。

測定はLinux Go 1.27.5の合成SQLite台帳。複数messageへ分散するが、同じ公開object/参照bodyを複製した構造試験であり、署名検証済みの百万投稿や本番SLOではない。100万未完了配送は通常受付上限を超える人工負荷。連続APIと実RunMaintenanceを分ける。1万API 295.038ms/Runner 2266.360ms、10万API 3461.822ms/Runner 14003.682ms、100万API 34384.825ms/Runner 133105.969msで各残存0。

修正後の受信側測定は全6条件成功。100万Runnerも133105.969msで完了し、残存0、取消100万件。1万/10万/100万の受付はAPI条件0.382/0.417/0.361ms、Runner条件0.484/0.411/0.430ms。連続API反復は14/104/1004回。Runner周期を外した数値を実Runner完了時間へ読み替えない。テスト全体251.026秒にはfixture準備も含まれる。

送信元の実Runner測定も全4条件成功。1万原本26155.720ms・参照41282.243ms、10万原本257123.299ms・参照560326.927ms。受付は順に0.547/0.376/0.473/0.580ms。残存原本bodyは0、生成Undoは原本条件0・参照条件で各1万/10万。これは合成messageの取消/展開とSQL完了sinkの測定であり、HTTP成功の実測ではない。参照条件では別SQL writerのsinkとの併用中にgenericな保守延期警告を観測した。未計測の原因をmkq/Redis障害や本番の単一writer性能へ読み替えない。全体890.644秒にはfixture準備を含む。

HTTP E2E比較は、実Redis/Outbox/WorkerとTLS sinkを使い、配送署名/Digestをsinkで検証する。入力側はHTTP署名付き要求をInbox handlerへ通し、取得用のActor/Noteは試験transportで供給する。外部Fediverse/proxy/IP秘匿の証拠ではない。初回は試験証明書の名前が宛先と一致せずTLS接続で失敗したため中止。試験内で20個の予約ドメインをSANに持つ証明書を生成し、検証無効化やURL/Host/SNIの書換えをせずに修正した。送信エラーを早期検出する検査も追加して再実行し、以下の条件を完走した。

1万配送/20宛先のHTTP E2E比較は両条件成功。窓なし153148.946ms・65.296配送/秒、窓あり59030.481ms・169.404配送/秒。受付p95/p99は23.864/45.926msと44.700/58.775ms、配送p95/p99は132879.841/138615.703msと22646.341/25546.594ms。20件の制御Undoのp95/p99は898.645/898.645msと225.372/225.372ms。Redisコマンドは409701と422570。受付遅延とRedisコストは増えており、全指標が改善したとは扱わない。HTTP署名/Digest失敗0、各通常1万とUndo20がsentへ確定した。小標本・単発であり本番SLOではない。

10万配送比較は両条件成功。通常各10万と制御Undo各20がsentへ確定し、HTTP署名/Digest検証失敗0。測定開始時の実装は9dd0ee4であり、実行中の変更は管理表示とDeleteの見積り加算である。共有開発環境で対象回帰と静的レビューも実施したため、独占CPU条件の厳密なbenchmarkや本番SLOとは扱わない。

| 10万配送・20宛先 | 窓なし | 窓あり |
| --- | ---: | ---: |
| 完了ms | 1565222.733 | 484094.366 |
| 通常配送/秒 | 63.889 | 206.571 |
| 受付p95/p99 ms | 37.259 / 71.840 | 52.170 / 88.682 |
| 配送p95/p99 ms | 1423799.907 / 1484361.158 | 350807.678 / 424916.313 |
| 制御Undo p95/p99 ms | 927.075 / 927.075 | 313.510 / 313.510 |
| Redisコマンド | 3951842 | 3993638 |

この単発条件ではスループットと配送/制御待ちが改善し、受付遅延とRedisコマンドは増加した。1万/10万で全指標の改善や障害時の長期公平性を保証しない。

長期の投入判定で終端予約を毎回走査しないよう、予約だけの整理を追加した。64配送を終端化しても予約64行が残るREDを確認。終端または配送世代変更ではticketを同じTxで削除し、遅延ackはticket不在と配送state/世代CASで無効化する。再試行/順序待ちの非終端ticketは再予約tokenのため保持する。HTTP試行/成功の証拠は別台帳のまま保持し、遅延ack後もsent64件・HTTP成功証拠64件が残るGREENを確認した。新しい表・索引は追加していない。

接続枠が埋まっていると先行配送待ちの判定より先にDelayへ進み、Updateが投入枠を保持するREDを確認した。先行配送の再検査を接続枠取得より前へ移し、最終認可は引き続きBeginAttemptで行う。単一の失敗Createと同版系列のUpdate 4件、複数Createの再試行、lineage待ちで枠が解放され、別投稿とDeleteが配送できる試験が成功。接続待ち・遮断待ちは枠を保持し、16停止宛先があっても健全な宛先へ配送できる。変更後のLinux store/relay関連回帰は10.326秒/9.009秒で成功した。

READMEは所有者の追加指示により導入・起動・認証/承認・バックアップと設定資料へのリンクだけへ整理した。レビュー履歴、内部構成、開発用検証手順はREADMEから除外し、既存資料と本書に保持する。READMEローカルリンクの欠落0、末尾空白修正後のdiff検査は成功した。

## R9-08 最小監視

参加解除とActor削除・通知について、未完了指示の最古の作成時刻と最大連続失敗数だけを追加した。順番制御用touchedを時刻へ読み替えず、完了済みの指示は除外する。監視cacheを配送認可へ流用しない。管理画面と固定名metricsは既存の認証・集計cacheを使う。指示別の識別情報やcursorの公開は追加しない。

投入窓の運用確認には、通常/制御の保留予約、未展開Undo、5分以上の予約滞留警告、直近に観測した再試行/Delay件数を表示する。観測待機数はRedisの現在件数ではないと明記する。空の集計・完了済み除外・通知タスク含有の集計と認証付き画面/metricsのRED→GREENを確認した。未展開Undoを持つ指示は完了表示にしない。

## 独立レビューと追補

基準a3541bdからd158747までを別agentが読み取り専用で確認した。性能試験と競合させないため、レビュー担当は試験・変更を行っていない。確定したImportantは1件。Deleteを容量拒否から除外する既存動作により、周期再集計までのnon-Undo見積り加算も省略されていた。通常Delete・段階Actor通知・Delete Retryで過小見積りのREDを確認した。

Deleteの受付/Retryは上限でも拒否せず、予定配送を見積りに加算する。Actor通知も展開時に加算する。rollbackや重複候補による過大見積りは従来どおり周期再集計で回復し、完了時には減算しない。上限直前/上限到達後の通常Delete・手動Retry・Actor通知のGREENを確認した。再確認では同期Actor DeleteとupgradeはforwardTx経由、残る直接INSERTはUndoであることを確認し、同型漏れは見当たらなかった。Critical/Minorの確定指摘はなく、残る全体検証は本書末尾に記録する。

レビューで対象外とした項目は、所有者指定のR9-02/R9-03・同期Undoの契約変更、R9-07と過去残課題、未完了の実Redis/HTTP性能・実相互接続である。対象外を修正済みとは扱わない。

## 報告のみ: R9-02 / R9-03 / 同期Undo経路

### R9-02 遅延結果と取消

コード上の事実: `Store.Finish`は既存Actor Delete障壁に該当すると要求されたsentをcancelledへ変更し、その後の`state == sent`によるHTTP成功証拠の記録を通らない。`recordVersion`/Question証拠の成功更新もpending/queued行を前提とする。既存`TestActorDeleteStagedLateFinish`等は取消状態を保つが、実HTTP 2xxを別の結果証拠として保存する保証ではない。一般参加解除へ同じ障壁を追加していない。

一般解除commit後のAddBulk ackやReconcileは現在状態/世代のCASを守る一方、物理取消前の行はqueued/pending/deadへ遷移し得る。配送直前の参加/版認可は残るため、この状態表示だけを配送可能性と解釈しない。取消や原本期限処理が先に終端化した場合の遅延HTTP成功証拠の扱いは未解決。新Follow・Actor Delete・原本清掃の組合せを含む完全なHTTP競合matrixを修正済みとは扱わない。

所有者指定により報告のみ。解決案は「取消の論理状態と実HTTP結果を分離し、結果を試行identityへ拘束する」ことだが、v19の承認範囲を超える永続証拠や契約変更を実装していない。今回のプロセス内guardはR9-04の新しい配送寿命保守だけに使い、既存取消契約を変更しない。

### R9-03 同期/段階経路

コード上の事実: 分岐は対象Actorの件数ではなく、deliveries/messages/activity_sourcesのどれかが全体65行に達したかで決まる。同期`terminateTx`はfollow空指定を使い、過去世代のsource/recipientや旧形式Objectのwithdrawへ範囲が広がる。段階経路は対象Followと凍結上限に拘束する。Delete/Undo保護、過去宛先への参照Undo、再参加との関係に差がある。R9-05は段階経路の走査方法だけを変更し、この差を解消済みとはしない。

小規模fixtureにより同期経路を通る既存試験の例:

1. `TestOutboxLifecycle`
2. `TestInstanceBlockUndoRequiresNewFollow`
3. `TestReview3BlockedFollowRequiresExplicitUnblock`
4. `TestReview3SameVersionReachesReenrolledUnattemptedPeer`
5. `TestInboxGoneLifecycleScopeAndRestore`

これはfixtureと呼出しの静的確認であり、全testの分岐coverage実測ではない。同期経路を廃止する場合、即時の物理取消/確定件数を期待する試験は「即時資格禁止・未完了指示」と「後続完了」へ分ける必要がある。旧形式/過去世代/第三者著者を同期側の広い条件へ合わせず、証拠付き所有権とFollow世代を基準に別途契約を決める。廃止は所有者承認前に行わない。

### optOutTx / withdrawTx / referenceUndosTx

コード上の事実: 非参加ユーザーのBlockから`optOutTx`へ進むと、著者の全公開Objectを収集し、同一Txで`withdrawTx`とsource取消を繰り返す。`withdrawTx`と`referenceUndosTx`は各対象の全宛先を展開し、新しい段階Undo枠/未展開台帳を経由しない。通常容量からUndoを分離したため、この急増だけで通常投稿・参加承認を拒否しないが、同期Tx時間、DB容量、Undoの総量はなお上限外となり得る。総11万は拒否条件ではない。

案のみ: 本人の不可逆な非公開化/遮断・取消指示を先にcommitし、所有権・source/recipient世代・既存の原本権限を凍結した有界workerへ物理取消と参照Undoを移す。退会と異なる著者単位の指示・監査・再開契約が必要になるため、既存の本人取消を容量で拒否したり、広い述語を段階タスクへそのまま移したりしない。今回この契約変更は実装しない。

R9-07は所有者指定により見送り。pending抽出SQLに論理取消の条件を追加していない。

## 最終一括検証

Linux Go 1.27.5、使い捨てRedis 8.0.2、govulncheck v1.10.0で実施。Go JSONのTest付きpass/fail/skipイベントを集計し、packageイベントは加算していない。

| 検査 | 結果 |
| --- | --- |
| gofmt / tidy / tidy-diff / verify | 成功。go.mod/go.sum変更なし |
| go vet ./... | 成功 |
| go test -count=1 ./... | 627成功・失敗0・skip9、44.488秒 |
| go test -race -count=1 ./... | 627成功・失敗0・skip9、344.501秒。race検出なし |
| govulncheck ./... | 成功、検出なし |
| Python配布/測定ツール試験 | 9成功・失敗0 |

skip9は既存の任意性能試験6件と第9次のHTTP E2E/送信元/受信側規模試験3件。第9次は別実行した上記実測であり、通常/raceの成功数へ重複加算しない。第8次の通常/race各571成功・失敗0・skip6と過去成果物は変更していない。

実Redisのバッチ・重複ID・identity/JSON破損・HASH孤立・Marker障害・stall/Drain、Redis停止/再起動/消失、投入後/HTTP結果前後のプロセスクラッシュ、SQLite FULL・旧版移行・snapshot復元、旧Follow/新Follow・Note/Question・遅延結果の既存回帰を含む。追加した`TestReview9WindowRedisLossReusesHeldReservations`は、接続待ち中のqueued4件を維持し、この試験専用Redis名前空間を消失させた後、Missing照合によって同じ4配送/世代を再投入できることを通常/raceで確認した。時間だけで再投入せず、他の試験名空間は変更しない。本番にRedis内部キー操作を追加していない。

GitHubは[run 48721565546](https://github.com/AoiKagase/Fedispan/actions/runs/48721565546)が最新で、基準a3541bdの4job（security、linux、Linux build、FreeBSD build）は全成功。今回の枝はpushしておらず、このCIを今回差分の成功証拠へ流用しない。[mkq最新Release](https://github.com/Elythia-Network/mkq/releases/latest)はv1.7.0、[189](https://github.com/Elythia-Network/mkq/issues/189)・[190](https://github.com/Elythia-Network/mkq/issues/190)・[191](https://github.com/Elythia-Network/mkq/issues/191)はopenのまま。依存更新・重複Issue・上流投稿は行っていない。既存の上流補足案を維持する。

未達: 複数解除/Actor Delete/通常配送とRedis・proxy停止・SQLite FULL・長期GC pinを組み合わせた全条件の規模別HTTP性能matrixは未実施。個別fault回帰と合成Runner測定をその代用にしない。六実装相互接続、独立署名fixture、外部proxyの実IP秘匿、FreeBSD実機、Valkey、長時間障害/継続流入、既存の鍵/所有権/安全性台帳/GC課題は公開ゲートとして残す。

### 未署名配布候補

clean入力`bb1da9afec873ecd7aef5aae0d6fca4d95b6a934`からLinux/FreeBSD amd64・CGO無効で生成し、両OSの反復ビルド一致、CycloneDX SBOM、検出ライセンス一覧、製品LICENSE、全checksumを検証した。候補はソース管理外の専用領域に保持する。manifestの`source_dirty=false`・`release_approved=false`を確認し、この記録の追記は文書だけである。

初回は生成自体が成功したが`source_dirty=true`によりclean条件で失敗した。WSLの既定Git設定はCRLFの4ファイルを差分と認識したためで、行末を除いた差分は0だった。Windowsと同じ`core.autocrlf=input`を生成プロセスにだけ設定し、同じソースから再生成した。既存ファイルの改行やGitの永続設定を変更していない。初回411.134秒、再生成299.920秒。再生成前後の入力fingerprintと両バイナリhashは一致した。

| 対象 | SHA-256 | SBOM依存component数 |
| --- | --- | ---: |
| Linux amd64 | `843053d29710f6c3aa50ef4cf7101a776064c6d0280cd32cb41d477815076685` | 22 |
| FreeBSD amd64 | `6e22a937896b43d7d735b2cc71fc1049e35813f05677ef19e4a5d0243719a92d` | 24 |

入力fingerprint: `46ff1b19a443245adf2647639d4e405ffa179837d5f83ef13bd6fdf7e51cf3bd`。最終manifest SHA-256: `670e6736772e2bdffa4c2acb1db952420a08d93dca15746ab22a0a76972cc1b0`。同一環境の反復一致であり、独立再現ビルド・第三者ライセンス条件の審査完了・署名・タグ・公開承認とは区別する。

変更した文書のローカル参照、差分空白、追加内容のローカルパス/秘密値パターンを検査した。READMEは導入情報だけの71行を維持し、整備後の追記は0。第9次の新規文書は本書1本のみ。試験用RedisはPIDを照合して当該プロセスだけ停止した。正式公開・公開リレー運用は引き続き別々に保留し、push・Release・タグ・本番展開・上流投稿は行っていない。

## 第9次追加修正（基準 b401f76）

6項目を指定順に独立コミットし、最後に全体検証する。新規の表・索引・設定は追加しない。スキーマv20はsource予約triggerの差替えのみ。R9-02、R9-03、R9-07、同期Undo経路の段階化は対象外。以下は上の過去検証とは別の証拠である。

### 1. source予約trigger

相関副問い合わせによる予約走査をREDで検出し、v20のtuple INへ変更してGREEN。v19移行自体は変更していない。実行計画は予約主キーのSEARCH、messages_source_activity、deliveries_messageを使用し、相関なし。held/released各5万件の予約と128件のCreate取消を同一Txでcommitする試験は、v18起点4ms、v19起点15msで成功（Windows Go 1.27.5、初回測定）。保存層の通常試験は成功（27.762秒）。

member/actor triggerはともに予約表SCANと相関SCALAR SUBQUERYを使用するが、内側のdelivery/message/sourceは主キーSEARCH。sourceの128回反復とは頻度が異なるため、現段階では変更していない。この単発走査の負荷は最終規模測定でも確認する。

### 2. 空き宛先の選択

満杯時の書き込み2行を検出するREDから、書き込み0行のGREENへ修正した。周期の選択・予約を同じTxへまとめ、heldを一度走査して宛先/制御区分別に集計し、そのTx内で最終枠確認する。既存deliveries_pending_recipientで次のrecipientへseekし、最大128宛先を巡回する。満杯の両枠を持つ宛先は配送内容を走査しない。その他はFollow/rowid順に通常16行、片枠が満杯のときは最大128行まで確認し、backoff・通常/制御枠を適用する。updated順のソートとwindow_full更新を廃止。held pendingの不明結果は枠が満杯でも先に再照合候補へ戻す。現メンバーの承認状態・現Followによる候補の切り捨ては行わない。

停止16宛先・通常5万件・両枠満杯の回帰では、健全宛先の新しい通常配送とDeleteを1.998msで選択、書き込みはその2予約のみ。不明held結果の再選択も成功。実行計画は宛先部分索引SEARCH、message/retry主キーSEARCH、一時ソートなし。Pumpの部分成功・identity照合・キャンセル後確定などの対象回帰も成功。実Redis試験はこの段階では環境未指定のためskipであり、最終検証で別記する。

### 3. Undo上限と新規未展開台帳の廃止

既存Undo 10,001件があると一般解除が未完了のままになるREDを再現。全体/宛先/未展開上限とUndo容量見積り、新規台帳挿入を削除した。v18同様にpending配送を直接生成し、既存128件上限・資格照合・cursorと同じTxでcommitする。表とundo_waitは残し、v19の凍結tupleを読み取って排出する。展開にCheckStorageCapacityは追加せず、SQLite FULLのrollback/再試行を維持する。

停止10宛先に各1,100件超のUndoを生成する回帰で一般解除完了、健全宛先へのUndo候補選択、原本GC処理の再開を確認（6.46秒）。DB容量抑止状態でも取消は完了。v19台帳残件の再open→展開→完了、旧Follow候補の排出と新Followへの非継承、snapshot重複防止、既存Actor DeleteのFULL/rollback回帰もGREEN（対象群11.77秒）。遠隔HTTP受理の証拠とは区別する。

### 4. 期限保守の独立cursor

pendingのupdatedを更新し続けるとqueuedがdeadにならないREDを再現。毎周期pendingとqueuedの両方を各limit件ずつ処理するよう変更し、既存metadataへqueued専用cursorを保存した。旧単一cursorがqueuedを指していた場合も初回に引き継ぐ。表・索引・設定は追加していない。期限切れqueuedのdead化とheld枠返却、grace、snapshot再開、失敗commitのrollback、処理中HTTP成功との競合回帰がGREEN。予算は状態ごとであり、従来の合計limitとは区別する。

### 5. 起床の削減

対象のないReleaseとidle保守が起床するREDから、両方無起床のGREENへ修正。Releaseはheldの存在確認がfalseならTxを開かず、存在時もTxの実変更があったcommit後だけ起床する。Release・段階取消・原本清掃では同一接続のtotal_changes差分で無変更commitを除外し、triggerの変更も数える。全ての通常Txに計測SQLを追加することは避け、受付・通常workerは従来の保守的な起床を維持する。期限保守のcursorだけのcommitは静かにし、実際にdeadへ変わった場合はcommit後に起床する。reconcileからの終端遷移も起床する。取消進捗の書き込みと新規Undo/枠解放の分類が複雑な箇所は起床を維持し、取りこぼしを避けた。1秒tickを維持し、待機管理は追加していない。先行配送待ちDelayの負荷は最終測定へ分離する。

### 6. 容量見積りの回復

失敗する再集計後に空き容量を拒否し続けるREDから、上限到達時の実数確認で受付を再開するGREENへ変更。既存capacity()と同じ実数SQLを共通化し、上限到達時だけ確認する。成功した実数と以後の受付加算を1秒間再利用し、実数取得失敗はエラーのまま拒否する。定期再集計は10秒間隔とし、失敗した試行の連発も避ける。rollback・完了による過少見積りは行わない。

再集計連続失敗後の空き受付、実際に満杯の拒否、満杯結果の短期再利用、1秒経過後の回復、集計context失敗時の拒否がGREEN。試験初回に、大量削除自体が1秒を超えてキャッシュが失効するfixture不備で失敗した。1行だけ解放するfixtureへ直し、結果再利用の期間を正しく検証した。

### 追加レビューと所有者承認

読み取り専用の独立レビューで、宛先予算の前にmembers全件を配列化していた点を指摘された。10万件の非稼働参加履歴で約28.65MBを確保するREDを再現し、既存部分索引から次recipientへseekする方式へ修正。最終形の確保量は14.4KB、宛先seekは部分索引SEARCH、memberは主キーSEARCH、一時ソートなし。旧FollowとRejectを排除する条件は追加していない。通常Tx全てで無変更起床を抑制する、という途中報告の過大記述もobserve対象だけへ訂正した。

制御優先のstable sortだけでは同じ宛先の4件を連続投入し、既存の2接続上限による2秒Delayを増やす経路がある。ID順へ戻しても性能の非退行を断定できなかったため、3回の調整後に停止し、所有者へ疑わしい前提を報告した。追加承認に従い、有界readyバッチを「制御優先→宛先の1件目→2件目…→ID順」で並べるよう修正。最初の16件で宛先が重複するREDから、16宛先重複なし・最大連続1件のGREENになった。新規queue・待機管理・設定は追加していない。既存HTTPが2枠を使用中なら制御も待つため、即時実行は保証しない。

さらにqueued retry 1万行の末尾にある新pendingを選べないREDを再現。所有者の追加承認を得て候補SQLのLIMIT前へpending条件を追加した。明示的なstate IN ('pending','queued')を残し、既存部分索引と順序を維持する。返却候補は有界だが、先行queued行の内部走査に生行数の固定上限は保証しない。宛先seekは混在索引のキーを辿り、両枠満杯の宛先は内容走査を避ける。pendingが全くないときは既存state索引のEXISTSで終了する。この契約を厳密な生行走査上限と取り違えない。

### 途中失敗・中断の扱い

初回の移行試験は編集中のソースを同時コンパイルして一時build失敗になった。期待するREDの証拠へ数えず、編集完了後に再実行した。容量試験では旧来の「見積りだけを満杯へ偽装すれば受付拒否」というfixtureが新契約と合わず失敗し、実際に満杯の台帳へ直した。これらと、上記の回帰を検出したREDを最終suiteの失敗件数へ混ぜない。

最初の混合測定は1時間のcircuit待機がRedisへ残るfixture不備で中断した。停止中に短いcircuit待機を継続し、復旧後に解けるfixtureへ修正した。また取消・GCの観測を復旧後にも継続するよう修正した。中間のコードによる性能値、途中中断したrace、誤って開始した10万件の追加E2Eは最終結果へ流用していない。成功・失敗・中断・明示skipを区別する。

最初の最終raceは644成功・失敗3（同じ移行試験の親とv18/v19子試験）・skip10だった。source取消自体は60～63msでcommitできていたが、member/actorの別診断にも同じ2秒contextを再利用したfixture不備だった。source取消の2秒条件は維持し、別診断をtest contextへ分離した。対象raceは25.52秒で成功し、続く全suiteも下記のとおり再実行した。これは本番の取消期限を緩めた変更ではない。

### 最終性能比較

Linux/WSL、Go 1.27.4、使い捨てRedis 8.0.2で測定した。比較元はb401f76。Go依存は同じで、通常1万配送のHTTP E2Eは前後各3回。署名付き受付と、リレーHTTP署名/Digestを同じ検証実装で確認するローカルTLS受信を使った。独立した他製品との相互接続・原本署名方式の独立検証・公開SLOの証拠ではない。

通常1万配送の中央値:

| 指標 | 修正前 | 修正後 |
| --- | ---: | ---: |
| 総時間 | 58.084秒 | 43.988秒 |
| 配送throughput | 172.166件/秒 | 227.333件/秒 |
| 受付p95 | 56.097ms | 50.624ms |
| 通常配送p95 | 44.155秒 | 35.199秒 |

受付p99は70.040→64.357ms、通常配送p99は48.263→37.515秒だった。一方、制御20件のp95中央値は460.374→698.384ms、Redis command中央値は400,526→420,765へ増加した。修正後3回の制御p95は2,103.517 / 698.384 / 213.379msであり、全指標の非退行を確認したとはしない。宛先交互順でも、既存HTTPが2接続枠を占有していると制御が待つ経路は残る。新たなHTTP枠予約・待機管理は承認範囲を超えるため追加していない。

混合滞留は停止16宛先、通常50,000配送行＋Undo20,000配送行を合成台帳へ投入し、Actor Deleteと一般解除を同時進行した。新規50件は署名付きHTTPで受け付けた。Actor Deleteと参加解除は保存層への信頼済みfixture入力で、独立した原本検証の証拠にはしない。停止を60秒維持した後に復旧し、取消・GCと排出の観測を続けた。配送行の複製を含む合成負荷であり、7万件の異なる原本Activityや遠隔側の編集・削除反映を実測したものではない。

| 指標 | 修正前 | 修正後 |
| --- | ---: | ---: |
| 受付p95 | 32.753ms | 32.274ms |
| 復旧前の健全宛先 | 60秒内0/50、p95算出不可 | 50/50、p95 1.948秒 |
| 最終的な健全配送p95 | 162.849秒 | 1.948秒 |
| 取消完了 / GC再開 | 182.268 / 182.286秒 | 163.361 / 163.425秒 |
| 復旧から未配送0まで | 152.267秒 | 127.412秒 |

前後とも最終未配送0、健全宛先50件、受信署名不正0。取消・GCの完了は復旧開始後であり、この混合測定で「停止を取消完了まで維持した」とは主張しない。停止10宛先・各1,100件超Undoの保存層回帰と、100,001件超Undoが通常容量を妨げない回帰は別の証拠である。

### 1秒Delayの測定

mkq単独の合成1万件を3秒保持し、1秒Delayを使用した。40,002 dispatch、30,000 Delay移動、attempts_made最大0、attempts_started最大4、排出3.620秒。健全/制御probeは597.830 / 597.149msで実行された。Redis command差分1,009,381、Redis CPU差分2.353秒、測定process CPU 6.28秒・RSS 35.0MB。Redis総使用量803.7MBは過去の試験namespaceを含み、この1万件だけの増分ではない。

この測定は実際の先行配送判定SQL・HTTPを含む全業務E2Eではなく、同じ1秒Delayによるqueue負荷の測定である。待機管理の新設やDelay方針の変更は行っていない。

### 最終一括検査（追加修正）

#### gofmt・tidy-diff・依存整合

成功。gofmt差分なし、go mod tidy -diff差分なし、go mod verify成功。go.mod/go.sumは基準から変更なし。

#### vet・govulncheck

go vet ./...成功。固定govulncheck v1.10.0をGo 1.27.5で再構築し、公式DBを使った解析は検出なし。既存binaryはGo 1.26製で解析失敗し、再構築後の初回sandbox DNS拒否も成功には数えていない。許可された環境で再実行して成功した。

#### 通常・race

実Redisを指定したLinux Go 1.27.4のgo test -count=1 ./...とgo test -race -count=1 ./...は各647成功・失敗0・skip10。JSONのTest付きpass/fail/skipだけを数え、packageイベントは加算していない。通常のevent観測区間32.427秒、race 583.065秒（保存層583.063秒）。race検出なし。

skip10は第7次任意性能1件、第8次任意性能5件、第9次E2E/混合/保守規模4件。今回別実行した通常1万件3回・混合前後・1秒Delayは、suite成功数へ重複加算していない。10万件E2E・長時間継続流入・全故障組合せは最終コードで未実施であり、skipの成功扱いもしない。

#### 実Redis

FEDISPAN_TEST_REDIS_ADDRとFEDISPAN_TEST_REDIS_SERVERを使い、queue登録/identity、stall/Drain、停止・再開・消失、クラッシュ、SQLite FULL/backup復元、held不明結果の回復を既存回帰とともに通常/raceで実行した。データ操作は使い捨てserverまたは試験namespaceに限定。本番Redis内部操作は追加していない。

#### Linux / FreeBSD build

Go 1.27.5、CGO_ENABLED=0、GOARCH=amd64、-trimpathで両方成功。build情報もGOOS/GOARCH/CGO無効を照合した。検証用の未署名binaryであり、実機起動・配布候補の承認・Releaseではない。

### 証拠の境界と最終判定

最終runtime入力のSHA-256は780dd7b14e7f1d4c8ce14f492593c2d2ff6d27fe87685547b1b2b956125a00c1。テストを含む245ファイルの入力はb2e7dda64a95d64fdea2ef415dfd598c032fa215794214876a13b7c6c9141fd4。対象はinternal、cmd、go.mod/go.sumで、改行をLFへ正規化し、ファイル名と内容を連結したもの。診断context修正はtestだけで、性能測定対象のruntimeは変えていない。

6項目の実装と上記ローカル検査は完了した。通常配送・受付・混合負荷の健全配送は改善したが、制御p95とRedis操作数まで含む全面的な非退行判定は保留する。R9-02、R9-03、R9-07、同期Undo段階化、実相互接続・実機・長時間故障・受信側反映の未達を解消済みにはしない。masterへの統合・push・Release・タグは行わない。

## 第9次・再修正（基準 5da9673、2026-12-12）

今回の対象は配送候補、容量rollback、GC停止/再開の試験。SQLiteはv20、mkq v1.7.0・公式AddBulk・EnqueueBatchを維持した。表・索引・本番設定の追加はない。P1/P2/GC試験をそれぞれ独立コミットへまとめた。push・Release・タグは行わない。以下は過去の追加修正とは別の証拠である。

### P1 配送候補の選択

宛先別enqueuePositionsを廃止した。通常は通常枠が空いている宛先だけを既存部分索引で先頭から(recipient_follow,rowid)順に検索し、通常種別・updated・next_at・held除外をSQLのLIMIT前に適用する。返却数は空き枠数とバッチ残数の小さい方。通常枠が満杯なら、その宛先の通常候補SQLを実行しない。

制御はmessages_enqueue_kindから独立して検索する。held集計を渡し、満杯hostとheld identityを除外し、host別row_numberと残枠をLIMIT前に適用する。宛先を巡回し、readyは従来どおり制御優先・宛先の1件目/2件目の順。1宛先の大きな制御滞留が他宛先の候補をLIMITから押し出さない。制御履歴検索は単調時計で1秒に1回まで。held不明結果の照合はこの制限を受けず、毎周期先に実施する。

旧Follow・未承認/退会済みメンバーへのRejectを候補段階で除外しない。予約前の最終枠照合と、worker側の配送認可は維持した。返却数と宛先数は有界だが、queued先行キー、通常種別の除外、制御履歴のSQL内部走査について生行数の固定上限は主張しない。

REDでは通常1万行の後ろのDeleteが初回に選ばれず、通常枠の1件解放後に5件目を飛ばして17件目が選ばれた。GREENでは初回にDeleteと通常先頭4件、解放後に5件目を選択した。片枠満杯の両方向、制御検索の抑制/再開、LIMIT前のhost別割当と旧Follow Reject、既存のready巡回・held復旧・queued先行行の回帰も成功した。

### P2 容量見積りのrollback

取消100件→同じTxで実数確認→101件分の要求でErrCapacity→rollbackを再現した。REDでは次の1件を受け付け、実際の10万件上限を超える見積りになった。失敗Txで下がった実数を無効化し、次回にそのTx自身の実数確認を必須にしてGREEN。接続返却後の後処理との競合を避けるため、Tx開始からCommit結果・低値無効化までをプロセス内gateで直列化する。rollback時は無効化してから接続を返し、Commit失敗時も後続Txが先行しない。失敗加算による過大見積りは従来どおり安全側に残す。

追加検証で、単純なmutexは他writer待ち中のcontext取消を遅らせるREDを検出した。context対応gateへ置き換え、取消済みTxが他writerの完了を待たずに戻るGREENを確認した。容量満杯結果の短期再利用・実数取得失敗時の拒否・再集計回復の既存試験も維持した。

### GC停止と再開の試験

CleanupOriginalsBatchの成功だけを再開証拠にする旧assertionを置き換えた。保持期限を過ぎた終端配送と専用messageを用意し、取消指示が未完了の間にCleanupして配送1件が残ること、取消完了後のCleanupで配送と孤立messageが0件になることを確認する。

REDは試験の検出力確認として、Cleanupを何もしない一時変異を注入し「terminal row survived resumed GC」で失敗させた。変異を完全に復元してGREEN。GCの製品実装を変更したものではない。

### 独立レビュー

差分と追加のcontext対応gateを読み取り専用でレビューし、追加P1/P2欠陥なし。候補のhost別割当、held照合、最終枠確認、Txからの容量呼出経路、GC実削除を照合した。重い試験はレビュー担当には実行させていない。任意指摘だったRedis INFO/解析失敗の0扱いは、比較ハーネスで明示的エラーへ変更した。

### 性能比較の条件

Linux/WSL・Go 1.27.5・使い捨てRedis 8.12.2。修正前5da9673と今回のruntimeを同じ環境で前後各2試行、試行を直列に実行する。共有開発環境のローカル測定であり、専用ホストのbenchmarkや本番SLOではない。比較用tools/review9_fix2_compare.pyは入力を変更せず一時コピーを作り、計測callbackをそのコピーだけへ挿入する。製品binaryへのhook・設定追加はない。

通常は署名付きAnnounce受付500件から健全20宛先へ計1万配送。最初の5投稿の健全配送完了後、その5件のUndoを署名付きで受け付け、各試行/条件で制御100配送を測る。100配送は5要求×20宛先であり、100個の独立要求ではない。混合はこれに停止16宛先と通常5万/Undo2万の合成滞留を追加する。停止宛先は試験終了までcircuit待機を維持し、復旧操作を行わず、停止先POST=0をassertする。通常1万件/制御100件の健全側完了を要求する。Actor Delete・一般解除との同時進行や取消完了時間を測る試験ではない。

受付起点は署名付きPOST開始。予約はSQLite commit後のPrepareEnqueue復帰直後、dispatchはmkq callback開始、接続枠はApp.acquire成功直後、HTTP完了は応答body読取り完了。受付→予約には認証/受付Txを含み、202応答後からの時間ではない。接続枠→HTTP完了には署名・BeginAttempt・TLS/HTTPを含み、SQLite終端commitの時間は含まない。各区間のp95を足して全体p95にはしない。TLS受信側で署名/Digestを検証するが、独立した他製品との相互接続や原本署名の独立検証には読み替えない。

### 今回変更しないP3と公開ゲート

期限保守のpending/queued処理を別Txへ分離すること、および再試行時の起床整理をP3残課題として記録する。既存の独立cursor/予算、backoff、OutboxContextと1秒tickの方針は今回変更しない。R9-02、R9-03、R9-07、同期Undo段階化も対象外のまま。相互接続、外部proxyの実IP秘匿、FreeBSD実機、長時間継続流入と全故障組合せは未実施であり、今回のローカル成功で公開ゲートを閉じない。

### 候補選択の周期測定

通常枠を毎周期排出するSQLite選択probeでは、通常1万行の後ろのDeleteは修正前626周期目、修正後1周期目に選ばれた。候補の終端化は合成入力であり、HTTP E2E時間とは別である。先頭順序のRED/GREENと合わせ、候補カーソルで未選択行を通過済みにする問題を確認した。

通常5万行が滞留し、通常枠だけ満杯の条件。各値は20周期の平均msで、列内は試行1 / 2。

| 停止宛先数 | 修正前 | 修正後 |
| --- | ---: | ---: |
| 16 | 11.630 / 10.918 | 0.537 / 0.883 |
| 128 | 52.426 / 56.829 | 3.637 / 5.541 |

終端済み制御履歴10万行では、修正後の検索を強制的にdueへ戻した10周期平均が63.845 / 88.446ms、1秒制限内の10周期平均が0.149 / 0.220ms。旧方式のように制御を直接検索しなければこの全履歴検索は安いが、後ろのDeleteを初回に選べないため、その値を同じ検索の高速化と比較しない。今回は指定どおり検索頻度を抑制し、履歴量に比例する走査自体の解消は主張しない。

### 通常1万件と非復旧混合のE2E結果

全条件・全試行で健全通常10,000件と制御100件が完了し、停止先POST=0。表の配送p95はPOST開始→HTTP応答body読取り完了。制御の内訳は次表に示す。

| 条件 | 入力 | 試行 | 完了秒 | 通常配送/秒 | 受付p95 ms | 通常配送p95 秒 | Redis command |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 通常 | 修正前 | 1 | 79.483 | 125.813 | 133.896 | 61.095 | 422651 |
| 通常 | 修正前 | 2 | 81.099 | 123.305 | 126.719 | 64.151 | 423454 |
| 通常 | 修正後 | 1 | 64.824 | 154.265 | 83.102 | 41.185 | 424183 |
| 通常 | 修正後 | 2 | 68.656 | 145.655 | 74.651 | 44.921 | 424186 |
| 混合 | 修正前 | 1 | 131.858 | 75.839 | 89.369 | 112.351 | 749644 |
| 混合 | 修正前 | 2 | 98.091 | 101.946 | 111.081 | 80.966 | 748381 |
| 混合 | 修正後 | 1 | 113.978 | 87.736 | 92.245 | 83.164 | 780472 |
| 混合 | 修正後 | 2 | 100.604 | 99.399 | 97.034 | 72.008 | 761759 |

### 制御配送p95の段階別内訳

各行n=100。単位ms。接続枠はアプリの宛先2枠であり、net/http内部の接続poolとは区別する。

| 条件 | 入力/試行 | 受付→予約 | 予約→dispatch | dispatch→接続枠 | 接続枠→HTTP完了 | 全体 |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| 通常 | 前1 | 22072.820 | 205.879 | 116.877 | 32.589 | 22231.393 |
| 通常 | 前2 | 36785.175 | 200.766 | 114.758 | 43.730 | 36891.115 |
| 通常 | 後1 | 3054.507 | 192.116 | 55.755 | 52.885 | 3150.957 |
| 通常 | 後2 | 3889.595 | 195.717 | 41.170 | 51.416 | 3956.758 |
| 混合 | 前1 | 56468.213 | 233.672 | 135.739 | 38.513 | 56567.673 |
| 混合 | 前2 | 41135.206 | 218.698 | 142.249 | 48.787 | 41237.285 |
| 混合 | 後1 | 2575.600 | 229.695 | 68.751 | 74.124 | 2797.388 |
| 混合 | 後2 | 3265.975 | 227.379 | 64.790 | 52.175 | 3394.748 |

制御の主な改善は受付→予約にある。通常条件の通常配送/受付も両試行で改善した。一方、混合の通常throughputには試行差があり、接続枠→HTTP完了のp95とRedis操作数が増える条件もある。全指標の非退行・未測定規模での性能保証とはしない。正常先の1万件が完了しても、停止先の滞留排出や遠隔側の編集/削除反映を完了したことにはならない。

### 途中失敗・skip・中断の区別

Windowsでの最初の任意性能起動は環境変数の引用不備でskipとなり、測定成功へ加算しない。最初のLinux候補測定2回は、複数SQL文の無名パラメータ再利用でrecipientとInboxのhostがずれるfixture不備で失敗した。番号付きパラメータへ直し、修正前後の最終2試行を実行した。

その修正が共通fixtureにも及び、Delete周期probe初回の通常件数が9,999件となったことを625周期という結果から検出した。件数を正してSQL実数assertionを追加し、1万件で626→1周期を再測定した。通常条件E2Eの500受付×20健全宛先にはこのfixtureを使っておらず、8条件の完了1万件/制御100件は変更されない。制御履歴10万件と通常滞留5万件の件数も別SQLで生成しており変更されない。

一括検査の初回通常は655成功・失敗0・skip12だったが、同じfixture修正へ揃えるため途中のraceを意図的に中断し、一括検査を最初から再実行した。中断runをrace成功や製品不具合の失敗へ数えない。期待するRED、計測fixture失敗、明示skip、意図的中断、最終検証の結果を分けて扱う。

追加Python検査はWindowsで6成功・skip3（Linux専用process-group試験）だった。Linux展開先での初回は6成功・失敗3。既存measure_cancellationがGit revisionを必要とするため、Git管理情報のないarchive展開先では計測子プロセスへ到達しなかった。実checkoutで再実行して9成功・失敗0・skip0。製品や試験の処理を変更して解消したものではない。

### 最終検証の入力

Go runtime入力は89ファイル、SHA-256は67db91ed66cdc40f332e493e8c067c05ff3c9317404ce015e47cd4d619d51eb5。試験を含むGo入力は228ファイル、SHA-256は55d9bb8ce602dcae3b2983740a32daa12c8af6045e68a9e73e09040b4b9542f1。cmd/internalのGoファイルとgo.mod/go.sumを相対名でsortし、各相対名・NUL・LF正規化内容・NULを連結したhashである。Go検証先と作業ツリーの両方で一致した。性能比較の一時callbackを挿入する前のruntimeを指し、署名なしbuildを公開配布した意味ではない。

件数修正後のrace一括runは、保存層で既定10分のpackage timeoutに達して失敗した。出力は「test timed out after 10m0s」、その時点の実行中はTestReview9FixUndoTenStoppedDestinations（53秒）だった。時間上限による未完走を成功扱いせず、同じruntime/試験入力・assertionのまま-timeout=30mで全suiteを再実行した。これは製品設定や試験の件数/期限assertionを緩めた変更ではない。

### 最終一括検査（再修正）

#### gofmt・tidy-diff・依存整合

成功。gofmt -l差分なし、go mod tidy -diff差分なし、go mod verify成功。go.mod/go.sumとv20移行処理は基準から変更なし。

#### vet

go vet ./...成功。

#### 通常

実Redis付きgo test -json -count=1 ./...は655成功・失敗0・skip12、command wall 74秒。Test付きpass/fail/skipイベントだけを数え、packageイベントは加算しない。

#### race

実Redis付きgo test -race -json -count=1 -timeout=30m ./...は655成功・失敗0・skip12、command wall 752秒。race検出なし。既定600秒で失敗した先行runは別記の未完走証拠であり、この成功へ混ぜない。runtime・assertion・入力件数は変更していない。

skip12は従来の任意性能10件と、追加した候補周期測定/一時コピー用段階E2Eの2件。今回別に測った前後各2試行とDelete周期probeを、通常/raceの成功数へ二重加算しない。

#### govulncheck

Go 1.27.5で固定v1.10.0を構築し、govulncheck ./...成功。「No vulnerabilities found.」を確認した。

#### 実Redis

通常/raceの全suiteへ専用の使い捨てRedisとfault用server binaryを指定した。adapter単独再実行は40成功・失敗0・skip2、34秒。skip2は既存の任意性能試験。重複ID、stall/Drain、停止・再起動・消失、クラッシュ、held不明結果、SQLite障害/復元の既存回帰を維持し、本番RedisやRedis内部操作を製品に追加していない。専用serverは保存先identityを照合して停止した。

#### Linux / FreeBSD build

Go 1.27.5、-trimpath、CGO_ENABLED=0、GOARCH=amd64で両方成功。実binaryのbuild情報からGo版・GOOS・GOARCH・CGO無効を照合した。未署名の検証用buildであり、FreeBSD実機起動・配布候補の承認・Releaseではない。

#### Python・報告内容

既存Python9件はLinux実checkoutで成功（途中失敗/Windows skipは上記）。比較utilityのsyntax検査も成功。性能表8条件の制御各100件と72個の転記値を測定ログへ照合し一致。変更10ファイルと報告追記の機密値/実環境パス検査は候補なし、差分空白検査も成功した。

要求3項目と指定ローカル検査を完了した。スキーマv20、通常/制御枠、ready順、旧Follow、最終認可、mkqの公式APIを維持した。今回も公開ゲートは据え置き、master統合・push・Release・タグは行っていない。
