# 第6次レビュー：独立再確認

確認日：2026-12-11。コード実装担当と別のレビュアーが読み取り確認した。
コードの編集は行わず、この文書だけを作成した。
初回はR6-01/R6-10を確認し、その後R6-02/R6-05の固定済み差分を追加確認した。
初回のImportant候補1件と軽微な品質指摘1件は修正され、下記の最終再確認で解消と判定した。
最終の読み取り範囲で、新規Critical/Importantの未解決指摘は確認できなかった。
公開ゲートの達成、全体試験結果、実環境での安全性をこの判定だけで保証しない。

## 仕様適合の確認

| 対象 | 確認したコード上の事実 | 判定・限界 |
| --- | --- | --- |
| R6-01 HTTP CONNECT | `proxyTransport.httpConnect`は407を認証障害、それ以外の非2xxを`connect_response`に分類。`RoundTrip`はこの分類を共有breaker失敗に数えず、固定名`AmbiguousFailures`へ加算 | 原因不明を宛先HTTP応答と偽らず、410をHTTP受信成功として返さない。後述の複数IP回帰候補あり |
| R6-01 SOCKS5 | REP 3〜6の既存宛先到達不能分類を維持し、その他の拒否を`connect_response`へ変更 | ポリシー拒否で全体breakerを開かない。認証・形式不正経路は共有障害のまま |
| R6-01 Half-Open | `failureEpoch`比較、probeフラグの終了時解放、キャンセルを成功と扱わない経路を維持 | 曖昧なprobe応答だけで復旧成功にしない。今回追加テストの全遷移網羅は未確認 |
| R6-10 管理集計 | overview/metricsが`ledgerSnapshot`を共有。mutex内で5秒TTLと500msの合計SQL予算。成功と失敗の両方をキャッシュ | 繰り返しscrapeごとの再集計を抑止。診断cacheは配送認可に使われない。実100万件E2E影響の証拠とは別 |
| 機密情報 | 新規metricは固定名・数値のみ。cacheは既存集計値だけを保持し、接続先・認証値ラベルを追加しない | 今回差分に新規の秘密値露出は未確認。既存の設定addressログ等は別途改善候補 |

## IR6-01：複数の検証済み宛先IPでのフェイルオーバー退行候補

重要度：Important。分類：コード上の確定経路、独立した実行再現は未実施。

対象：`internal/federation/proxy.go`の`proxyTransport.dialDestination`、
`httpConnect`、`internal/federation/proxy_socks.go`の`socksConnect`。

`dialDestination`は宛先DNSの全回答を検証した後、各数値IPを順に試す。
既存のループ終了判定は`ProxyError.Category != "connect"`であり、
今回HTTP非407応答とSOCKSの一部拒否を`connect_response`へ変更したことで、
先頭IPへの502等でループを打ち切る。後続の検証済みIPが正常でも試行しなくなる。
変更前の同じ応答は`connect`のため、後続IPを試していた。

回帰条件：正規DNSが公開IPを2つ返す。第1IPへのCONNECTは502、
第2IPへのCONNECTと内側TLS/HTTPは成功する。期待結果は第2IPへの配送成功、
共有breakerはclosed、宛先HTTP410への誤変換なし。
SOCKSの曖昧な拒否も同じループに到達する。

修正候補：共有breakerの分類は維持したまま、数値IP試行ループでは
`connect_response`も次の検証済みIPへ進める。
認証、プロキシTLS、形式不正、キャンセルの打切りは維持する。
実装担当へ回帰テスト追加と再確認を依頼した。

再確認結果：解消。`dialDestination`が`connect_response`を次の検証済み数値IPへの
再試行対象に追加したこと、`TestCONNECTTriesNextValidatedAddress`が第1IPの502後に
第2IPでTLS/HTTP 202へ到達し共有breakerをclosedに保つことを確認した。
実装担当からREDで第2IP未試行、修正後の対象回帰PASSが報告された。
独立レビューではコードとテストの対応を読み、同じ試験を重複実行していない。

## IR6-02：ベンチマークのエラー判定

重要度：Minor。分類：コード上の確定した検査漏れ。

対象：`internal/store/review6_benchmark_test.go`の`BenchmarkReview6ProxyLedger`。

bounded queryの直後に`cancel()`し、その後で`limited.Err() == nil`を確認している。
`cancel()`後はcontextエラーが必ず設定されるため、timeout以外のSQLエラーでも
この判定による`b.Fatal`へ到達しない。
deadline前のcontext状態を保存するか、返却エラーを明示的に分類して、
予算による中断と予期しないSQLエラーを区別する必要がある。
これは本番配送の不具合ではなく、測定結果の検証強度の問題である。

再確認結果：解消。`cancel()`前に`deadlineErr := limited.Err()`を保存し、
予期しないqueryエラーの判定に使う修正を確認した。

## 確認方法とテスト根拠

追跡済み差分と、新規`proxy_isolation_test.go`、`ledger_cache.go`、
`ledger_cache_test.go`、`review6_benchmark_test.go`を読んだ。
`TestCONNECTResponseDoesNotStopHealthyDelivery`は403/404/410/429/502/503/504時に
正常な別宛先配送が継続することを、`TestSOCKSPolicyReplyDoesNotOpenSharedBreaker`は
REP 1/2/7/8のbreaker分離を対象にしている。
`TestAdministrationLedgerSampleIsSharedAndBounded`はDB close後の成功cache再利用、
TTL切れ後の失敗、失敗cacheを検査する。
今回の独立レビューでは、実装担当の対象試験を重複実行していない。
cacheの並行呼出し・500ms実時間上限・複数IPフェイルオーバーは、この新規テストの直接検査外。

本レビュー前の独立重点回帰11試験はWindows Go 1.27.5で成功・失敗0。
認証/CSRF、SSRF、不正原本署名、RDF/context上限、case-fold権限フィールド、
鍵取得キャンセル、所有権監査/隔離、遮断著者、削除Actor鍵取得失敗を確認した。
この先行結果を、新規差分の最終回帰やLinux race・実Redisの証拠に転用しない。

## 最終再確認：v16通知会計と既存証拠保持

### 仕様適合

`migrateActorNotificationCounts`は単一SQLiteトランザクション内で列追加、
残存通知配送行からのbackfill、通知message用部分index、insert/state trigger、
`user_version=16`を確定する。途中失敗時に列だけ進める経路はない。
既存の全マイグレーション経路の後にv16が呼ばれる。
v15以前の清掃済み結果や未記録欠落を推測して埋めないことを管理画面にも明示した。

`expandActorAudienceRow`の判定単位は凍結済みtask/recipient tuple。
履歴上の宛先だけを取得し、`notification_checked=0`のCASで重複する
lifecycle/activity履歴を一度だけ分類する。
現在のActor・Follow ID・Inbox・approvedが一致しない候補は、期限切れ数にも
新参加世代への配送にも振り替えない。現世代が一致し、原本を利用できず、
同じmessage/recipient/Follow/Inboxの配送行がない場合だけ未展開期限切れを加算する。
これは全ネットワーク到達性や相手側削除反映の件数ではない。

marker、会計、cursorは同じ段階処理トランザクションに含まれる。
`TestActorDeleteExpiryAccountingRollback`は会計更新のABORT時にmarkerが残らず、
再試行で欠落を一度だけ記録する条件を検査する。
`TestActorDeleteExpiredNotificationKeepsFrozenEnrollment`はFollow/Inbox/left変更を、
`TestActorDeleteExpiredNotificationIsDurable`は重複・期限切れ・再起動・清掃後の保持を対象にする。

insert/state triggerは通知messageを持つtaskの展開数と配送状態を更新し、
終端配送のGCでは減算しない。Retryのdead→pending等は同じstate triggerで
状態別会計を移す。`TestActorDeleteNotificationDeliveryStatesSurviveGC`と
`TestActorDeleteNotificationV15Migration`が終端清掃後の保持とbackfill後の更新を検査する。
これらは指示単位の集計であり、清掃済み各配送を復元できる台帳ではない。

管理表示は「ローカル整理完了」「通知候補の確認完了」「期限切れ・未展開」
「展開済み」と配送状態を分け、ローカル処理完了を遠隔削除成功と表示しない。
認証必須の既存routeと固定名metricsを維持する。
`TestActorCancellationProgressRequiresAuthentication`に新しい表示と数値の検査がある。

### コード品質と残る設計リスク

新規Critical/Importantの未解決指摘は確認できなかった。
通知会計のSQLは通知message部分indexを使用できる条件を持ち、任意の
宛先名や秘密値をmetric labelへ追加していない。
500ms集計予算・5秒cacheは診断専用であり、配送のSQLite再検証を置換しない。

未完了指示がある間のmessage/delivery GC全体抑止は今回も維持される。
rowid境界と過去audience証拠を保全するための既存制約で、長期停滞・容量増加は
解決していない。touched順・失敗backoffを維持したが、期限優先や継続大量流入下の
最大待ち時間保証は追加されていない。
疎なrowidの途中cursorからSnapshot経由で再開する追加回帰はあるが、
任意外部SQLのrowid変更、手動VACUUMや証拠削除の安全性を意味しない。
これらの既知未達は[REVIEW6-DESIGN.md](REVIEW6-DESIGN.md)、
[REVIEW6-STAGING-NOTES.md](REVIEW6-STAGING-NOTES.md)、公開ゲートに残す。

最終差分の全体unit/race/実Redisは主担当がLinuxで実行するため、独立側では重複実行していない。
その成功件数・失敗・skipは主担当の最終テスト結果JSONを正本とする。
実機、外部プロキシIP秘匿、六実装相互接続、長時間E2Eは本独立レビューでも未検証。

## 追加再確認：旧バックアップfixture

Linuxで判明した`TestRestoreSupportedOlderBackup`の失敗と、その後の
`cmd/fedispan/backup_test.go`差分を読み取り再確認した。
`buildV1BackupFixture`は新規の2つの通知会計triggerを先にDROPしてから
参照先の`actor_cancellations`を除去する。旧DBへのスキーマ変換helperを
既存のUnix復元試験とplatform共通の`TestLegacyBackupFixtureSchema`で共有するため、
Windowsでskipされる権限経路の内側に同種のfixture破損が隠れる問題を軽減する。
共通試験はsnapshot検査・再Open・段階処理API呼出しまで確認する。
本番migration、復元認可、DB検証、ファイル権限の緩和は行っていない。
この差分に新規Critical/Importantは確認できなかった。

主担当からWindowsの対象RED→GREEN、Linux最終unit成功536・失敗0・skip0が
報告された。独立側では同じ試験を再実行していない。
race結果はこの追加確認時点で実行中のため、最終結果JSONに従う。

軽微な表現上の注意として、fixture変換後にも`follow_history`、
`verified_objects`、Question系などの後代の空テーブルが残る。
したがって、fixtureは旧版の主要テーブル構造とmigration経路を検査するが、
歴史上のv1 DBの全スキーマを完全再現した証拠とは区別する。
これは今回追加された本番不具合ではなく、既存コメントの
「actual v1」「every newer schema object」の厳密性と試験範囲の注意である。

[REVIEW6-REPORT.md](REVIEW6-REPORT.md)と
[REVIEW6-OPERATIONS.md](REVIEW6-OPERATIONS.md)も確認した。
公開と公開リレー運用を保留し、ソース調査と実相互接続、クロスビルドと実機、
SQL単体とE2E、過去CIと未push差分を区別している。
firewall断片は未実機の設計例と明示し、既存rulesetの置換・flushを要求していない。
重大な仕様誤記は確認できなかった。
