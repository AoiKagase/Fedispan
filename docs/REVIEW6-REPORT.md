# 第6次レビュー修正・正式公開前品質報告

対象基準：`f3aeb9724145a4d444235045041cf3e8adb4c45b`。2026-12-11。
開始時とfetch後のmaster/origin/masterは基準SHAと一致。開始時作業ツリーはクリーン。
修正は`codex/review6`で整理した。正式Release、タグ、外部配布、本番展開、repository設定変更は行っていない。
現行SQLiteはv16。公開ゲートの正本は[RELEASE-GATES](RELEASE-GATES.md)。

**ソフトウェア正式公開：保留。不特定多数が参加する公開リレー運用：保留。**
今回の修正成功は、第5次以前の未達・所有者判断・実環境不足を解消した意味ではない。

## 修正と再現証拠

| 指摘 | 優先度・状態 | 対象と修正前の問題 | 再現・修正・回帰 | 仕様影響・残課題 |
| --- | --- | --- | --- | --- |
| R6-01 | P1・修正済み・実環境未検証 | federation/proxy.go `RoundTrip/httpConnect/dialDestination`、proxy_socks.go。原因不明CONNECT拒否が全宛先の共有breakerを開く | `TestCONNECTResponseDoesNotStopHealthyDelivery`の7応答caseでRED→GREEN。非407を`connect_response`へ分離、SOCKS不明/政策応答も分離。固定counterと管理表示。既存stale success/half-open/cancel回帰を維持 | 407/共有TCP/DNS/外側TLS/不正交渉は共有遮断。原因不明は当該通信だけDelay。直接fallbackなし。交渉8枠の共有は継続、独立proxyは未検証 |
| R6-02 | P1・部分対応 | store/actor_delete_staging.go `expandActorAudienceRow`。期限切れ時に通知欠落を記録せずcursor/完了だけ進む | `TestActorDeleteExpiredNotificationIsDurable`で0件誤計数をRED→GREEN。v16でrecipient単位欠落と状態別会計、tuple CAS、GC後保持。移行/復元/容量/rollback/旧世代回帰と管理表示 | 原本延長/加工/降格なし。期限優先と大量流入下の期限内完了は未実装。通知候補確認完了とHTTP成功/相手側削除を分離。詳細はSTAGING-NOTES |
| R6-03 | P1・調査の結果、修正不要（保守的版障壁） | relay.go `Deliver`、delivery_versions.go `BeginAttempt`、question_delivery.go。接続前失敗でも試行障壁が残る | write-ahead commitと外部送信を原子化できず、過去の不明結果を消すrollbackは不可。ProxyDelay前判定・失敗Delay・旧版/Question/手動Retry回帰を確認 | 未送信でも新版が旧版を抑止し得る可用性制限をDESIGNに明記。段階別送信証拠の新台帳は未実装。通常試行/原本期限は維持 |
| R6-04 | P1・部分対応（設計のみ） | storeのHandleInboxGone/Unfollow/Suspend/Blockと参照Undo。大量同期取消が残る | 世代固定の解除意図commit＋即時共通障壁＋bounded整理の設計差を記録。既存410/取消回帰を実行 | 物理cancel/件数が遅れる案は現HTTP410原子性と異なる。承認前に実装せず、現契約を維持。大規模遅延は未解消 |
| R6-05 | P1・部分対応 | staging/GC/Outbox。失敗指示の広いpinと大量処理の占有 | touched順・5秒backoff・128単位Tx・bounded Outboxを確認。疎rowid→snapshot復元、GC証拠保持、他指示への譲歩回帰を維持 | 期限優先、pin範囲縮小、継続大量流入時の公平性/残作業推定は未実装。指示削除による回避禁止、運用手順を追加 |
| R6-06 | P1・部分対応（調査/設計） | relay.inbox/authenticateTransport、JSON-LD正規化。低速本文/複数許可hostが全8枠を占有 | 既存ReadTimeout15秒/本文上限/host2枠8秒/認証後枠/取消時解放を確認。独立重点回帰で枠取消・署名上限を実行 | 認証前/後キュー分離、制御予約、同期CPU中断は未実装。未認証typeの優先は導入しない |
| R6-07 | P1・部分対応（先行設計） | federationのActor/key取得。毎回取得、削除後取得不能 | URI/key/owner一致・正規HTTPS・毎回freshを確認。正常/negative上限・TTL候補・singleflight・rotation/失効・replayの設計を記録 | cacheは未実装。期限内失効の意味差、安全性未証明の削除後鍵/stale fallbackは許可しない |
| R6-08 | P1・部分対応（先行設計） | store AuditOwnershipFile/object_quarantine。安全な修復CLIなし | 読取専用監査と隔離を確認。証拠付きdry-run/明示承認/停止backup/CAS/修復履歴/rollbackの案を記録 | 自動所有者付替え・自動公開・旧配送復活なし。履歴完全消失の補完や隔離解除CLIは未実装 |
| R6-09 | P2・部分対応 | RETENTION、安全性台帳/物理容量 | 台帳別の所有権/版/試行/取消/replay証拠を分類。DB/WAL/SHM/backup/復元作業域を分離する運用評価を追加 | 安全な台帳集約、長期容量予測は未実装。TTL削除なし。今回の合成サイズを長期運用証拠にしない |
| R6-10 | P2・部分対応 | store/proxy.go CountEligibleOutstanding、webui/server.goのoverview/metrics。反復scrapeで高価なSQLを繰返す | 共通5秒cache、合計500ms取得予算、失敗cache、sample timestamp。cache再利用・失敗/期限・取消回帰。規模別EXPLAIN/単体計測 | 認可にcache不使用、失敗は503。raw SQLの高速化/全配送への影響/並行CPU/RSSは別ゲート。値は最大5秒古く複数SQLの近接観測 |
| R6-11 | P1・環境不足による未検証 | HTTP/HTTPS CONNECT、SOCKS5、OS egress | ローカルトンネル回帰を実行。独立capture・停止/再開・DNS/410対比とnftables/pf/ipfwの検討手順をOPERATIONSに記載 | 外部proxyのIP秘匿、実Squid、IPv6外部経路未検証。firewall例は未実機、web照合も通信失敗。既存rulesetを変更していない |
| R6-12 | P1・部分対応 | 六実装の正規上流 | 5実装のbranch/release/tag計10 SHAを再取得し署名/relay経路を限定確認。Pleromaも再試行し失敗を保存 | 版/SHA/リンクはUPSTREAM。六実装の実通信・上流生成独立fixture・実際の編集/削除反映は未検証 |
| R6-13 | P2・部分対応（評価） | 追加Actor/type/署名、循環/ID増幅、Valkey/mkq | 実装価値と必要な委任/認可/loop証拠をDESIGNへ記録。既存Actor型拒否・原本ID保持・公式AddBulkを維持 | Service/Application/Bot Announce、Article/Page、別host Inbox、追加署名、双方向Follow、Actor置換、Valkey/SharedWaiterは未対応/未検証 |
| R6-14 | P1・部分対応 | review6_benchmark_test.go、全HTTP負荷 | 1万/10万/100万の実eligibility SQLとEXPLAINを測定する。全体試験の実Redis/プロセス障害と区別 | E2E p50/p95/p99、長時間運転、障害組合せ下の公平性未測定。SQL単体で公開SLO合格としない |
| R6-15 | P1・環境不足による未検証 | deploy/freebsd/fedispan、サービス運用 | CGO無効クロスビルドとrc.d/PID/lock/SIGTERM/Drain/Redis/proxy/full/復元の実機手順を分離 | FreeBSD実機がなく、rc.d/daemon/PIDと実稼働は未検証 |
| R6-16 | P1・部分対応／所有者判断待ち | README/CHANGELOG/tools/CI/配布 | 固定ツールの候補/SBOM/license evidence/checksum/二重ビルドを検証。基準SHAのActions結果を別確認 | 未pushの今回差分にリモートCI成功を流用しない。製品LICENSE/module/報告窓口/署名鍵/最終配布義務は未決、正式公開等は未実施 |

## 独立レビューと追加修正

[独立レビュー記録](REVIEW6-INDEPENDENT-REVIEW.md)に仕様適合と品質の判定を分離した。
IR6-01（Important）は分類変更後に第2検証済みIPを試さない退行。新規回帰でREDを確認し、
IP再試行条件を修正してGREEN。IR6-02（Minor）はbenchmarkがcancel後のctxを検査してSQLエラーを
見逃す問題。cancel前の状態保存へ修正した。最終再レビューで新規Critical/Importantの未解決指摘は未確認。
網羅的な脆弱性不存在や実機合格の主張ではない。

全コードの読み取りでは、HTTP/原本署名の所有関係、SSRF/DNS/IP固定、redirect禁止、
削除Actor/隔離Object/参加世代/版障壁、管理認証/Origin/CSRF/CSP、CI SHA固定・contents:readを確認した。
独立重点回帰11件成功。低速本文、同期RDF CPU、GC pin、長期台帳、監視SQLは設計リスクとして残す。
既存`cmd/fedispan/main.go`のlisten address生ログは機密方針との衝突候補。値を再掲せず、今回無断削除していない。

Linux初回全体試験で`TestRestoreSupportedOlderBackup`が失敗した。旧DB fixtureがv16通知triggerを
残して台帳をDROPしていたことが原因。platform共通fixture回帰を追加して同じ失敗を再現し、
両triggerを先にDROPするテストfixture修正を行った。本番migrationの緩和はしていない。

## 今回の試験と過去の証拠

| 最終検証 | 成功 / 失敗 / skip・結果 |
| --- | --- |
| Linux通常・実Redis | 536 / 0 / 0、16.825秒 |
| Linux race・実Redis | 536 / 0 / 0、228.474秒 |
| Linux Python tools | 9 / 0 / 0、7.546秒 |
| fmt / tidy / tidy-diff / verify / vet | 全て成功、依存ファイル変更なし |
| govulncheck v1.10.0 | 脆弱性検出なし |
| CGO無効Linux/FreeBSD | 両ビルド成功 |
| 未署名候補/SBOM/checksum | 両OS二重ビルド一致、公式schema成功、実行時依存21/23件一致、7checksum一致 |

最終実行中のruntime入力は不変。指紋はJSONに保存した。100万件の監視SQLは13.156秒で、
500ms contextの中断は566ms実測。1万/10万/100万の各1試行であり、E2Eや長期性能の合格ではない。
管理表示はHTTP回帰だけで確認し、ブラウザ実画面は未検証。

機械可読の今回結果は[REVIEW6-TEST-RESULTS.json](REVIEW6-TEST-RESULTS.json)、部分性能は
[REVIEW6-PERFORMANCE.json](REVIEW6-PERFORMANCE.json)。試験入力fingerprintと成功/失敗/skipを保存する。
WindowsはGo1.27.5、Linuxは既存のGo1.27.4とRedis8.0.2を使用。ともにgo.mod最低版を満たす。
WindowsのraceはコンパイラーDLL relocationエラーで実行前失敗。Linuxのraceを別実測として記録する。
WindowsのPython9件は成功6/skip3（Unixプロセス試験）。Linuxの実行と混同しない。

基準コミットのValidation run `48683333975`はsecurity/linux/build-linux/build-freebsdの4job成功。
今回作業中のコードはこのrunの対象ではない。前回の505件/CI/artifact/100万件取消値は過去記録のまま維持する。
最新のPleroma/実サーバー/実proxy/FreeBSD/長時間/E2Eと法的配布条件を過去の成功で代替しない。

## 成果物と次のゲート

[作業計画](REVIEW6-PLAN.md)、[先行設計と未実装](REVIEW6-DESIGN.md)、
[通知修正詳細](REVIEW6-STAGING-NOTES.md)、[上流取得](REVIEW6-UPSTREAM.md)、
[実環境手順](REVIEW6-OPERATIONS.md)を新規保存し、指定の関連文書を追記した。
旧所有権修復・期限優先・一般取消段階化・GC/受信資源・実環境/長時間試験は残り、
正式公開の最終決定と配布条件は所有者が行う。
