# 第9次レビュー作業報告

基準: `a3541bd`。第8次の通常/race各571成功・失敗0・skip6は過去証拠として保全する。
本書は作業中。未実施・未検証を成功と扱わない。

## 実施条件と進捗

1. R9-01: 修正・保存層回帰成功。Note/Question、送信元再参加/別参加者転送の両経路を検証。
2. 遮断probe: 修正・relay回帰成功。leaseで取得/解放/結果を拘束。
3. R9-06/Undo: 実装・Windows通常全体回帰成功。投入窓はR9-04との統合検証まで有効化しない。
4. R9-04: 実装・Windows全体/Linux実Redis統合成功。R9-05/R9-08は未着手。
5. R9-02/R9-03/同期Undo迂回は報告のみ。R9-07と第8次以前の残課題は対象外。

最新の所有者条件を優先する。予約解放は初回BeginAttempt成功Tx、終端/取消/世代変更、または順序/lineage待ち。接続枠/遮断/proxy待ちは保持する。宛先通常4・制御2を初期値とし、全体窓・probe候補巡回は導入しない。全体11万件は監視値のみで拒否に使わない。
v19は予約表・Follow/Inboxを含む未展開Undo台帳・承認済み索引2本に限定する。台帳残件中は取消/通知完了と表示しない。追加スキーマ・契約変更が必要なら当該項目を停止して報告する。

## 検証記録

開始時のWindows通常 `go test -count=1 ./...` は成功。R9差分の証拠ではない。
専用ブランチ作成はsandbox内のGit参照書込拒否後、承認された権限で成功した。
R9-01の新規試験は20条件。未試行/機会数上限の8条件で新配送0件・期待1件のREDを確認した。試行後失敗・結果不明・sentの12条件は従来の抑止を維持した。修正後の対象試験は成功し、物理取消完了後の再転送で証拠が失われない検査も追加した。`go test -count=1 ./internal/store` は成功（31.688秒）。
未試行配送の同版判定/機会数だけに現在の送信元Follow・approved照合を追加し、試行/成功証拠は独立して維持した。Noteの過去source取消後も証拠を参照できるよう、source状態の条件を未試行側へ限定した。
実Redis、race、性能、配布候補、最終CI確認は未実施。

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
CLIの旧バックアップfixtureもv19構造を除外して修正し、Windows `go test -count=1 ./...` は全package成功（store 27.585秒、relay 12.393秒）。Linux実Redis検証は別に実行中であり、このWindows成功へ含めない。

R9-06のLinux実Redis対象回帰は成功（mkqadapter 32.354秒、store 10.055秒、relay 8.234秒）。専用Redis 8.0.2とLinux Go 1.27.5、既存govulncheck v1.10.0を確認した。環境の実パスや接続設定は本書へ保存しない。

## R9-04 配送最大寿命

BeginAttemptが7日超過を許可するREDを確認し、現在世代のcreatedをTx内で再検査する。新規HTTP開始は7日で禁止、保守によるdead化は7日+60秒以降とし、原本期限は延長しない。既存state/updated/id索引を最大1000行ずつ走査し、metadataの永続cursorで再開する。1分保守の最大8反復/250ms開始予算/2秒contextで実施し、年齢からRedis孤立や再投入を判断しない。

60秒猶予だけの実装で、HTTP進行中に保守時計を期限より先へ進めると成功証拠が0件になるREDを確認した。必要性が再現されたため、BeginAttemptのcommit前からHTTP結果確定まで世代別のプロセス内guardを保持する。期限保守だけがguardを参照し、配送認可へ流用しない。commit失敗・HTTP終了で解放する。プロセス喪失後の結果不明は成功として補完しない。

修正後のstore/relay通常試験は成功（24.062秒/11.652秒）。過去のReject資格fixtureがcreated=1だったため、期限ではなく資格を検証する現在時刻へ修正した。新規期限fixtureの複文バインド誤りも分割して修正。実Redis5状態試験はSQLite driverの試験側import不足で初回失敗し、明示import後に再実行中。

実Redisのwaiting/orphan HASH/paused/delayed/初回試行前activeの5状態は成功（0.187秒）。HASH再投入が所属を直さないことと、SQLite期限保守だけでdead・予約解放が確定すること、遅延workerが送信を始めないこと、明示Retryの新created/世代を許可することを確認した。猶予がHTTP開始期間を延ばさず、cursor確定失敗でdead化と予約解放がrollbackされる試験も成功した。

有効化前の統合で、旧v18のqueued行が予約0件になるRED、段階Actor Deleteのcommit後に予約1件が残るREDを追加確認した。v19の同じ予約表へ、実試行証拠のない旧queuedをlegacy_unknownとして保守的に引継ぐ。元から初期窓を超える旧バックログは消去せず、次の実試行または期限確定で減る。過去のunknownを実試行成功と推測しない。Actor Deleteのreceiptと予約解放を同じSQLite commitへ拘束する予約用triggerも追加した。HTTP成功やFinishの取消障壁は変更していない。

統合後のWindows通常全体は成功（store 25.435秒、relay 13.499秒）、Linux実Redis対象回帰は成功（mkqadapter 32.429秒、store 10.274秒、relay 8.639秒）。この結果を受け、serveのworker開始前に投入窓を有効化する。初回移行時の旧バックログを新しい窓内件数だったと報告しない。
