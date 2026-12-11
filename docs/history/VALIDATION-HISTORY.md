# FediSpan 検証記録

## 2026-12-11：外部通信プロキシ

実装・設定・運用上の制限は[OUTBOUND-PROXY](../OUTBOUND-PROXY.md)。
最終ローカル集計とGoソース/依存/CI定義のSHA-256は
[OUTBOUND-PROXY-RESULTS.json](../OUTBOUND-PROXY-RESULTS.json)。
過去レビューの結果と今回の結果を混同しない。SQLite v15・mkq v1.7.0を維持し、
go.mod/go.sumに変更はない。実際の外部プロキシによるIP秘匿成功は主張しない。

### 通常テスト

WindowsとLinuxの`go test ./... -count=1`を実行。最終の使い捨てRedis込みLinux試験の
pass/fail/skip件数は集計JSONを参照。専用HTTP/HTTPS CONNECT・SOCKS5とTLS配送先、
IPv4/IPv6宛先指定、認証、TLS両層、HTTP/2、Keep-Alive、環境変数迂回禁止、
SSRF/DNS固定、巨大/不正応答、全取得経路、署名/原本バイト不変を検証する。

### raceテスト

Linuxで`go test -race ./... -count=1 -json`を使い捨てRedisと共に実行。
Windowsネイティブraceは既存CコンパイラのDLL再配置エラーで実行不能。
Linuxの成功をWindowsネイティブ成功とは扱わない。

### vet・format・依存整合性

`gofmt -l .`の差分なし、`go vet ./...`、`go mod tidy -diff`、
`go mod verify`を実行。SBOM/容量計測ツールのPython回帰も実行する。

### 脆弱性検査

既存Windowsのgovulncheckは旧Goで構築されていたため現行ソースを読めず、
Windows再構築はモジュール取得先のDNS障害で失敗した。LinuxのGo 1.27.5で
固定v1.10.0を再構築し、`govulncheck ./...`相当の到達可能性検査を実行する。
今回の最終判定は集計JSONの結果に限定する。

### 実Redis・410・Actor Delete・AddBulk

一時ディレクトリでRedis 8.12.2の本体を構築し、loopbackの動的ポートへ永続化なしで
起動。起動したPIDを照合してから接続し、試験終了時にそのプロセスだけを停止する。
追加モジュールの構築は失敗したが、本体の実行と試験を別途確認した。
`go test ./internal/mkqadapter -v -count=1`と全通常/raceで、既存の重複ID・stall・Drain・
クラッシュ・Redis再起動/消失・AddBulk・Actor Delete/Cancel等を再実行する。
テスト専用Redisを本番依存へ追加したものではない。

実SQLite・worker・内側TLSを結合した追加試験では、CONNECT 410はpending/approvedを
維持し、実Inbox POST 410はdead/leftへ移ることをLegacy/RFC9421署名検証付きで確認。
通常の全410/Actor Delete/取消/世代回帰も全パッケージ試験に含む。

### レビュー修正と取消試験

独立レビュー後、SOCKS5の宛先到達不能/拒否を全体breakerから分離した。
`client.Do`の取消がnet/httpのdial取消分離を越えて交渉へ伝わること、HTTPS二重TLSで
内側ClientHello後にproxyが停止してもraw TCPを即時中断することをRED→GREENで確認。
実並行通信で古い成功によるbreaker誤閉鎖、half-open複数化、復帰も検証した。
独立再レビューで重大な追加問題なし。ソース読取レビューと実行結果は別の証拠とする。

### CGO無効ビルド・配布候補・SBOM・CI

Linux/FreeBSD amd64のCGO無効trimpathクロスビルドは成功。
コード`827562d`のGitHub Actions実行48588129317は全4ジョブ成功。
CI原本の通常/race集計も各505成功・失敗0・skip0。
証拠は[OUTBOUND-PROXY-CI-RESULTS.json](../OUTBOUND-PROXY-CI-RESULTS.json)。
CIのclean checkout由来の両候補で、再ビルド一致・各4チェックサム・SBOM機密情報検査を確認。
ローカルの作業コピーには既存のCRLF/LF差が3ファイルあり、そのままの候補はCIと不一致だった。
元ファイルを変更せず、コミットの必要ソースを`git archive`で一時展開した再ビルドでは
Linux/FreeBSDともCIのSHA-256と一致した。確認した2環境での比較であり、一般的な
再現性認証や全環境の保証ではない。配布候補は`dist/outbound-proxy-ci-artifacts/`に保存。
実機実行・署名・正式Release・独立環境での再現性は別ゲート。

### 性能と未検証

ローカルWindowsで同じTLS配送先への接続再利用POSTを1秒ずつ計測した。
直接0.125ms/85 allocs、HTTP CONNECT 0.175ms/108 allocs、
HTTPS CONNECT 0.214ms/109 allocs（1リクエスト平均）。
DNS・接続/TLS交渉を毎回行う外部通信、実際のネットワーク遅延やthroughputの測定ではない。
外部proxyの配送元IP確認、実Squid、FreeBSD実機、長時間負荷・長期間障害復旧は未検証。
既存の相互接続・所有権修復・公開可否等の未達ゲートも維持する。

認証前の鍵取得先ごとの並列数・期限・再試行応答と、その残存制限は
[KEY-FETCH-BUDGET.md](../KEY-FETCH-BUDGET.md)。取得先の資源予算をActor権限へ流用しない。

100万件の合成取消・子プロセスRSS・中断後始末の実測と制限は
[CANCELLATION-PERFORMANCE.md](../CANCELLATION-PERFORMANCE.md)。
Actor Deleteの25秒受信予算超過を未達として保持し、完走だけを性能合格とは扱わない。

## 第5次レビュー（SQLite v14、2026-12-10）

再現・修正・独立レビュー・実行結果は[REVIEW5-REPORT.md](../REVIEW5-REPORT.md)。
今回の通常試験は[REVIEW5-TEST-RESULTS.json](../REVIEW5-TEST-RESULTS.json)、
Linux race/使い捨てRedis試験は[REVIEW5-LINUX-RESULTS.json](../REVIEW5-LINUX-RESULTS.json)。
集計にはGoソース・依存定義・validation workflowのSHA256を含め、過去の
成功件数を流用しない。skipは成功件数へ含めない。
長時間負荷・六実装の実相互接続・FreeBSD実機は未検証。クロスビルドと区別する。
v14更新前に停止バックアップを取得し、旧版へ戻す場合は旧バックアップを
別領域へ復元する。隔離された旧Objectの自動修復・再配送は行わない。

## 2026-12-10：第4次公開前品質改善（v12）

今回の実装、独立レビュー、実Redis/race、移行、FULL、性能計測、環境制約は
[REVIEW4-REPORT.md](../REVIEW4-REPORT.md) に記録。
[テスト集計](../REVIEW4-TEST-RESULTS.json) のsource_digestが検証対象を示す。
過去の成功を今回へ流用せず、未対応・未検証は [公開ゲート](../RELEASE-GATES.md)
に残す。旧DB誤所有権、相互接続、FreeBSD実機、長時間負荷が残り、公開判定は保留。
下のv11以前の記録を削除・変更しない。


## 2026-12-10：HTTP 410（v11）とAddBulkの内容統合

masterの `62a605cc3dba07221571622e2fcd32ae3766524c` を、mkq v1.7.0採用作業中のworktreeへ内容統合した。Git mergeはworktree側ORIG_HEAD.lockの作成拒否で開始できなかったため、統合前の変更・未追跡ファイルを一時ZIP/patchへ退避し、6717382を共通祖先とする3者比較を実施。ソース、v11移行、旧DB fixture、管理画面、CI、開発指示を取り込んだ。競合はREADME/DESIGN/IMPLEMENTATION/VALIDATIONの冒頭追加だけで、両側の内容を残して解消した。

410コミットが変更した文書4件以外の全ファイルは、Gitオブジェクトの62a605c版とのバイト一致を確認。AddBulkのgo.mod/go.sum/adapter、Pump、計測・試験の変更も保持した。現在のStore.SchemaVersionは11。元のmasterチェックアウトに変更を加えていない。

統合用にTestInboxGoneBeforeBatchAcknowledgementを追加した。実SQLiteとworkerを使い、Producer成功応答の前にHTTP POST 410が確定する順序を作る。後から成功ackを受けても対象dead・残存cancelledがqueuedへ戻らず、古いジョブの再実行もHTTP送信せず、解除履歴が1件のままであることを確認する。Redis境界はテスト用Producer、HTTP境界はテスト用Transportであり、実Redis/外部サーバー試験とは区別する。

| 統合後の検査 | 結果 |
| --- | --- |
| `go test -count=1 ./...` | PASS。追加した遅延ackと410既存のStore/worker/管理/実子プロセスクラッシュ回帰を含む。9テストパッケージ成功、versionはテストなし。Redis/Unix opt-inのskipは別扱い |
| `go vet ./...` | PASS |
| `go mod tidy -diff` / `go mod verify` | PASS。依存追加なし、all modules verified |
| Linux/FreeBSD amd64 CGO無効trimpath build | 両方PASS、終了コード0。実機実行ではない |
| govulncheck v1.10.0 | 統合後に再試行したがvuln.go.devのDNS解決不可。前節の利用者による成功は統合前のv1.7.0構成であり、統合後成功へ流用しない |
| race / 実Redis / リモートCI | 今回は未実施。既存MinGW DLL障害と実Redis環境不足が残る。取り込んだworkflow_dispatch/Redis/race/artifact定義は保持したがリモートCIは実行していない |

内容の統合とGit履歴更新は別である。この記録作成時点で開発ブランチのHEAD/indexは6717382のまま。元masterは62a605cでクリーンだった。通常端末で、開発ブランチの作業ファイルを保持する `git reset --mixed 62a605cc3dba07221571622e2fcd32ae3766524c` により基点/indexを揃え、差分をコミットし、元masterで `git merge --ff-only codex/development` とする手順を利用者へ提示する。masterが先に進んだ場合はこの手順を停止し、新しい変更を先に取り込む。正式公開の判定は保留する。

## 2026-12-10：mkq v1.7.0・公式AddBulkの採用

作業用worktree `codex/development`（起点 `6717382`）で、mkq v1.7.0とその要求するgo-redis v9.24.1を採用。上流Issue #151のcompleted、v1.7.0のqueue.go/go.mod/CHANGELOGとリリース内容を確認し、利用者が通常端末で取得したキャッシュから依存を更新した。新APIのローカル置換・架空API・本番キューの追加はない。masterのHTTP 410/v11コミットはこのworktreeに未統合で、今回SQLite schemaは変更していない。

### 実装と依存差分

EnqueueBatchから公式Queue.AddBulkへ切替。BulkAddError.Errsを要素別に確認し、重複と実エラーが混在するバッチを一括成功にしない。成功/重複でも返却Jobの存在、ID、配送ID/世代payloadを照合する。個別証拠のない一括エラー、件数不一致は全要素未確認、個別エラー・欠落・ID不一致は該当要素を未確認として返す。Adapter内で通信結果不明の自動再送を追加しない。SQLiteの既存Pump/CASと決定的ジョブIDで回復する。

既存のattempts=12、指数backoff 1分/jitter 0.2、完了24時間/失敗7日保持、参照だけのpayloadを維持。開始前のcontext取消と空バッチはRedisを呼ばない。サイズ別の時間・投入結果メトリクスは維持し、既存ベンチマークは公式AddBulk経路を使う。速度向上の実測値は今回報告しない。

go.modはmkqとgo-redisの2直接依存だけを変更。go.sumは両者と上流要求のgo.yaml.in/yaml/v3 3.0.6の3組（各本体/go.mod）を置換。手動download allで一時的に増えた不要なsumはtidyで整理された。その他の直接依存は変更なし。初回のoffline更新で不足したOpenTelemetry 1.48.0群/auto sdk 1.2.2/yaml 3.0.6は利用者が追加取得し、その後tidy/verifyが成功した。

### 今回ソースの試験結果

Go 1.27.5 windows/amd64。最初に結果変換のテストを追加し、未実装の結果変換で入力identity喪失・混在エラーの誤成功・不正結果の誤受理をRED確認した後に実装した。成功、重複のみ、重複＋実エラーの部分成功、Jobが返っても結果不明の一括エラー、nil Job、Errs長不一致、返却不足/余剰/並べ替え/別ID/別payload、取消、空入力、64件一括呼出しと同一IDの入力位置保持を検証した。

| 検査 | 結果 |
| --- | --- |
| 変更Goファイルのgofmt / `git diff --check` | PASS |
| `go mod tidy` / `go mod tidy -diff` / `go mod verify` | PASS。最終tidy差分なし、all modules verified |
| `go test -count=1 ./...` | PASS。9テストパッケージ成功、versionはテストなし。Unix依存・Redis opt-inのskipは別扱い |
| `go vet ./...` | PASS |
| Linux/FreeBSD amd64、CGO無効・trimpath build | 両方PASS、終了コード0と生成物を確認。実機実行ではない |
| `go test -race -count=1 ./...` | 実行不能。runtime/cgoの既存MinGW GCCでIllegal System DLL Relocationが発生しbuild failed |
| 更新後のgovulncheck | 利用者が更新後worktreeでv1.10.0を通常PowerShellから実行し、No vulnerabilities foundと報告。この環境からの直接実行はvuln.go.devのDNS解決不可で停止したため、手動検証の結果として区別する |
| 実Redis・クラッシュ/復元・負荷 | 今回未実施。新しいopt-in試験もskip。v1.6.0時の成功記録はv1.7.0へ流用しない |

実Redis用の追加試験TestRedisBulkPayloadOptionsAndDuplicatesは1/64/256/1000件を二度投入し、公開Queue.Getだけで保存ID/payload/attempts/backoff/保持設定を照合する。既存の重複worker実行/Drain、stall、プロセスクラッシュ、HTTP成功後停止、Redis停止/再起動/消失、世代retry、同時喪失バックアップ復元の試験も残した。既存CIのRedis/race/full-testで実行対象となるが、今回リモートCIは実行していない。

利用者が最初に共有したNo vulnerabilities foundは更新前v1.6.0構成の結果。その後、今回のv1.7.0採用後に別途実行した成功報告を上記へ記録した。実Redisとworker変更の再検証、Linux race、v11への統合回帰、六実装との実相互接続、FreeBSD rc.d実機、長時間負荷を完了するまで正式リリース可能とは判定しない。

## 2026-12-10：バッチ投入結果の保全・サイズ別計測の実装

`codex/development`、起点 `6717382`。元チェックアウトのHTTP 410対応は取り込まず、SQLite v10・mkq v1.6.0・EnqueueBatch・配送ID/世代・署名/HTTPS/SSRF・管理認証を維持した。go.mod/go.sumに変更なし。

### 変更と回帰

Pumpは、入力のコピーをProducerへ渡し、SQLite由来の期待ID/世代を保持する。返却件数・順序・ID・世代をすべて検証してから個別の成功だけqueuedへCAS遷移する。不正応答の途中までackすることや、Producerによる入力変更を受け入れることを防ぐ。RED試験では並べ替え/重複/別世代で先頭行がqueuedになり、入力改変では不正結果そのものが受理されることを再現。修正後はすべてpendingを維持する。

追加試験は欠落/余剰も含めた6形状、非連続の部分成功、先にsent/dead/cancelledになった行の不変性を実SQLiteで確認。Redis境界だけテスト用Producerを使用した。サイズ別メトリクスは初期キャンセルによる未確認3件を実Adapterから検証し、0/1/2/64/65/256/257/1000/1001の区分・成功/不明件数・累積histogram・並行800観測をローカルで検証した。個別配送IDの非露出も確認する。

既存の使い捨てRedis用ベンチマークへ、最後の最大10,000呼出しのp50/p95/p99と標本数の出力を追加した。今回Redisは起動できないため、この新出力の実測値・高速化・Redis往復数は報告しない。サイズ別メトリクスとAPI確認内容はDESIGN.mdを参照。

### 最終ソースでの検査

| 検査 | 今回の結果 |
| --- | --- |
| 変更Goファイルのgofmt / `git diff --check` | PASS |
| `go test -count=1 ./...` | PASS。9テストパッケージ成功、versionはテストなし。OS依存/Redis opt-inのskipは実測成功に含めない |
| `go vet ./...` | PASS。検証中のbenchmark編集と競合した最初のvetはslices import解決に失敗したため、編集を止めて全体test→vetを再実行し成功を確認 |
| Linux/FreeBSD amd64 `CGO_ENABLED=0 go build -trimpath` | 両方PASS、終了コード0。module stat cache書込み拒否の警告あり。実機実行ではない |
| race / govulncheck / 実Redis・同時喪失復旧 | 今回変更後は未検証。下の基本検証で確認したMinGW DLLエラー、WSL起動拒否、脆弱性DBのDNS解決不可が残る。過去成功を今回コードへ流用しない |

### 開発指示に対する残作業

| 指示 | 今回の状態 |
| --- | --- |
| 基本品質ゲート | 通常test/vet/buildは再実行済み。raceと到達可能な脆弱性DBでの検査が未完了 |
| 実Redis・クラッシュ・復元 | 試験実装は既存。今回の環境では実行できず、再実測が必要 |
| 各ActivityPub実装との互換性 | 既存ライフサイクル実装を変更していない。六実装の実サーバー経路と相手側の反映確認は未完了 |
| AddBulkと計測 | 結果保全・サイズ別計測を実装。Issue #151完了とv1.7.0公開API/リリースノートをGitHubから取得確認。ただしproxy.golang.orgのDNS解決不可で依存取得できず、公式AddBulkの有効化・実Redisでの部分成功/不明応答/worker再検証は未完了 |
| 管理/運用/FreeBSD | 既存機能を維持。FreeBSD rc.d実機、ブラウザ手動確認、長時間負荷/容量は未完了 |

正式リリース可能とは判定しない。新しい本番キュー・架空の上流API・依存のローカル置換は追加していない。

## 2026-12-10：410対応前の作業用worktreeの基本検証

起点は `6717382`（第3次レビュー修正のマージ）、作業ブランチは `codex/development`。元チェックアウトで進行中のHTTP 410対応は取り込んでいない。以下はGo 1.27.5 windows/amd64で今回再実行した結果であり、過去のLinux/Redis成功記録とは区別する。

| 検査 | 今回の結果 |
| --- | --- |
| `go mod tidy` / `go mod verify` | PASS。go.mod/go.sum差分なし、all modules verified。依存更新なし |
| `go test -count=1 ./...` | PASS。テストのある9パッケージ成功、versionはテストなし。OS依存・Redis opt-in試験のskipは成功に含めない |
| `go vet ./...` | PASS |
| `go test -race ./...` | 実行不能。runtime/cgo構築時に既存MinGW GCCのIllegal System DLL Relocationで失敗 |
| `govulncheck ./...` | 判定不能。既存v1.6.0はGo 1.26製でソース読込に失敗。キャッシュ済みv1.9.0をGo 1.27.5で別途構築して再試行したが、vuln.go.devのDNS解決不可で停止 |
| Linux/FreeBSD amd64 `CGO_ENABLED=0 go build -trimpath` | 両方PASS。終了コード0と各バイナリ生成を確認。module stat cacheの書込み拒否警告あり。実機実行ではない |
| 実Redis・Linux race・Unixバックアップ復旧 | 今回は未実施。Windowsのredis-serverなし、WSLはWsl/E_ACCESSDENIEDで起動不可。既存のLinux用一時ツールをWindows用と誤認して使用しない |

実サーバー相互接続、FreeBSD rc.d実機、長時間負荷は今回も未実施。今回の検証で公開ゲートが完了したとは判定しない。本番データ・鍵・Redisは使用していない。

## 2026-12-10：通信設定変更後の脆弱性検査

ユーザーの設定変更後、エージェントの通常コマンドからvuln.go.devのindexへHTTP 200を確認。Go1.27.5で構築済みのgovulncheckを今回の作業ツリーに再実行し、終了コード0・`No vulnerabilities found.`を確認した。これにより下記の過去試行で未完了だった脆弱性検査は完了した。race・実Redis・リモートCIの未検証状態は変更しない。

同じセッションでgit addも再試行したが、`.git/index.lock`作成は引き続きPermission denied。ネットワーク許可とGitメタデータの書込許可は別であり、コミットは未完了。下記のDNS失敗記録は設定変更前の試行履歴として残す。

## 2026-12-10：GitHub Actionsによる外部環境検証の整備

既存`.github/workflows/validation.yml`へ手動起動（workflow_dispatch）を追加。Linuxの実Redis/410・クラッシュ回帰/全体/race試験、独立したgovulncheckジョブ、CGO無効Linux/FreeBSD amd64の並列クロスビルドを定義した。Go1.27.5と既存依存を維持。各ジョブにtimeoutを設け、試験ログを失敗時にも7日間artifactとして保存する。明示的なbash shellのpipefailでtee経由の試験失敗を正しく失敗扱いにする。

YAMLのローカル構文チェックとgit diff --checkを実施。リモートCIの成功は未確認。今回の通信エラーは通常PowerShellでHTTP200になることをユーザーが確認しており、エージェント実行環境の通信制限による取得失敗として扱う。ホスト側DNS障害を示すものではない。push/pull_requestまたはGitHubのActions画面から手動実行し、結果が出るまでrace/実Redis/govulncheckの未検証状態を維持する。

## 2026-12-10：410対応の再確認・再検証

ユーザーの再実行依頼により、作業ツリーに残るv11実装のActor/Inbox/Follow/配送世代照合、終端CAS、参加解除とsource/recipient取消、再参加時の明示承認、管理履歴を再確認した。今回の確認で本体コードの追加修正は行っていない。

Go 1.27.5 windows/amd64で`go fmt ./...`、`go mod tidy`、`go mod verify`、`go vet ./...`、`go test ./... -count=1 -json`を再実行。248成功・9skip・0失敗（subtest込み、トップレベル154成功）。依存差分なし、all modules verified、`git diff --check`もPASS。Linux/FreeBSD amd64のCGO無効・trimpathビルドも両方終了コード0で再成功した。module stat cache書込のAccess denied警告は引き続き発生するが、ビルドは成功している。

`go test -race -count=1 ./...`は再度runtime/cgoのMinGW DLL再配置障害でビルド失敗。Go1.27.5製govulncheckも再度vuln.go.devのDNS解決失敗で判定不能。専用Redis executableは見つからず、実Redisの5件およびWindows非対応の権限/CLI復元4件はskip。リモートCI・実サーバー相互接続も今回実施していない。前回の未検証項目を成功へ変更しない。

## 2026-12-10：HTTP 410による安全な自動参加解除（SQLite v11）

基準はmaster `6717382caaae98508fc75464986e420c9ec1c082`。作業開始時の差分なし。shellのfetchは`.git/FETCH_HEAD`書込拒否、ls-remoteはDNS不可だったが、GitHubの読み取り経路でmasterのSHAを取得し、ローカルと一致することを確認した。指定Mastodonコミットの4ファイルも同経路で取得し、個別Inboxの410と代表Actorの利用を確認した（ACTIVITYPUB-COMPATIBILITY.md）。ソース調査は実サーバー試験ではない。

### 実装・設計判断

- `internal/relay/relay.go`：配送worker POSTの410だけをStoreへ渡す。SQL失敗はretryable、対応を確定できない410は配送だけ恒久エラー。400/401/403/404は既存の恒久失敗、408/429/5xx/ネットワーク障害は既存retry、429のRetry-Afterも維持。
- `internal/store/inbox_gone.go`、`store.go`：v11移行、snapshotと現在のActor/登録Inbox/Follow/配送ID・世代/approved/共通資格の再照合、dead・left・同世代取消・イベントを単一トランザクションで確定。終端CAS/unique履歴で冪等。管理者遮断/opt-out/招待を変更せず、410歴のあるActorはauto_approveでも新Follow後に管理者承認が必要。
- `lifecycle.go`、`lifecycle_forward.go`：既存source取消/Undo生成を再利用。消失Inboxを自前Undoの宛先に含めず、第三者Objectはwithdrawnにしない。legacy referenceも参加世代のsourceだけを取消。正当なDelete/Undo原本、他source/boost、版障壁/Tombstoneを維持。
- `internal/webui/server.go`、`assets/page.html`、`assets/membership.html`：認証済み参加画面に理由・UTC日時・Follow世代・取消件数・再参加待ち、直近100件の履歴。履歴は再参加/本文清掃後も残る。認証済みmetricsへ固定名`fedispan_lifecycle_inbox_gone_total` counterを追加。公開一覧は既存approved/同意チェック（既存snapshot cacheの短時間遅延あり）。
- `README.md`、`AGENTS.md`、DESIGN/LIFECYCLE/IMPLEMENTATION/VALIDATION/ACTIVITYPUB-COMPATIBILITYを更新。mkq v1.6.0、EnqueueBatch、Redisの配送ID・世代だけのpayloadと依存関係を維持。自動Inbox再取得/書換えは追加しない。

取消件数は同じトランザクションのcancelled増分。対象dead一件は含めず、sourceとrecipientが重なる配送を二重計上しない。イベント全履歴から累積値を求めるためプロセス再起動でリセットしない。イベントは自動清掃しないが画面表示は100件まで。移行時に過去の解除理由を推測して補完しない。

### 追加回帰テスト

| ファイル | 観点 |
| --- | --- |
| internal/relay/inbox_gone_test.go | workerのHTTP状態表・ネットワークtimeout・Retry-After、queued取消、再参加承認、旧Retry拒否、異なる登録Inboxパス、Actor/Note GET410、再参加/Suspend/Block途中の遅延410、同時worker、SQL失敗時のworker retry |
| internal/relay/inbox_gone_crash_test.go | 実子プロセス停止：410応答受信後かつSQL前、SQL内変更後かつ確定前、SQL確定後かつキューハンドラー応答前。Redis実接続の残存ジョブ試験はopt-inで追加（今回はskip） |
| internal/store/inbox_gone_test.go | Actor/Inbox/Follow/ジョブ世代/現登録不一致、sent/dead/cancelled/旧版/管理遮断の不変性、SQL rollback、同時呼出し一度だけ、第三者Object/他source/制御原本/版障壁/Tombstone保全、v10移行、SQLite snapshot復元 |
| internal/webui/inbox_gone_test.go | 認証保護、解除理由/世代/日時表示、再参加後の履歴、固定名累積値とURI非露出、退会先の公開一覧除外 |
| cmd/fedispan/backup_test.go、internal/store/review3_test.go、review_regression_test.go | v1/v7/v8/v9 fixture作成時にv11テーブルも除去し、実際の旧schemaから移行する |

最初にworker410とStore契約の失敗を確認し、その後実装して成功。全体試験で旧schema fixtureにmembership_eventsが残る6ケースを検出し、fixture修正後に全体を再実行した。管理画面も履歴未表示を先に再現した。HTTPローカル接続・クラッシュ関数・SQLトリガーはテストfixtureだけで、本番HTTP/Storeへバイパスやテスト用フックを追加していない。

### 今回の検証結果と制限

Go 1.27.5 windows/amd64。`go fmt ./...`、`go mod tidy`、最終`go mod tidy -diff`/`go mod verify`を実施し、依存差分なし、all modules verified。最終`go test ./... -count=1 -json`は248成功・9skip・0失敗（subtest込み、トップレベル154成功・9skip）。`go vet ./...`と`git diff --check`はPASS。skipはWindows権限/CLIバックアップの4件と、実Redis opt-inの5件。JSON検証ログは一時領域に保存しソース管理には含めない。

| 検査 | 今回の結果 |
| --- | --- |
| 410応答後/SQL確定前/確定後の実子プロセス停止 | PASS。確定前はapproved/pending・履歴なしへrollback、確定後はleft/dead・履歴一件、旧ジョブ再実行でHTTPなし |
| SQLite snapshot作成・別pathからOpen/再実行、v10→v11移行、既存旧schema回帰 | PASS。DB snapshotの復元試験。鍵/manifestを含むCLI復元のWindows skipは別扱い |
| go test -race -count=1 ./... | 実行不能。runtime/cgoで既存MinGW GCCのIllegal System DLL Relocation。WSLもWsl/E_ACCESSDENIED。今回raceは未検証 |
| govulncheck ./... | 判定不能。既存PATH版はGo1.26製で読めず、Go1.27.5製の別バイナリでも再実行したがvuln.go.devのDNS解決に失敗。脆弱性なしとは記録しない |
| Linux/FreeBSD amd64、CGO_ENABLED=0 go build -trimpath | 両方PASS、出力生成・終了コード0。module stat cacheへのAccess denied警告は非致命的。実機実行ではない |
| 実Redis統合、停止/再起動/データ消失、SQLite/Redis同時喪失からCLI復元 | 未実施。利用可能な専用Redisがなく、WSL起動拒否。既存と新設opt-inはskip。本番Redisは使用していない |
| GitHub Actions | 既存workflowの全体/raceテストが新テストを含む。Redis専用環境変数も既存定義にあり、新残存ジョブ試験が実行対象。今回sourceをpushしておらずリモートCI未実施 |
| 実Mastodon/Misskey/Elythia/Iceshrimp.NET/Pleroma/Akkoma、FreeBSD rc.d、ブラウザ手動確認、長時間負荷 | 未実施 |

保証範囲はSQLite確定後の解除・履歴・配送無効化。HTTP受信から確定までに失われた410は復元できるとはしない。バックアップより後の解除は古いバックアップに存在しないため、過去時点の復元で保持できるとは主張しない。Redis再起動で確定済みSQL状態を戻さず、at-least-once/既存台帳復旧を維持する。新しい本番用キュー・mkq内部操作・署名/SSRF緩和はない。正式リリース判定は保留。

## 2026-12-10：第3次レビュー修正（SQLite v10）

この節は`535663f`に対する今回の変更へ実施した検査。過去の成功履歴とは分離する。詳細は[REVIEW3-REPORT.md](../REVIEW3-REPORT.md)。Go 1.27.5、mkq v1.6.0を維持し、tidy後のgo.mod/go.sum差分はない。

### 基本検査

| 検査 | 今回の結果 |
| --- | --- |
| go fmt ./... / go mod tidy / go mod tidy -diff / go mod verify | PASS。依存差分なし、all modules verified |
| Windows go test -trimpath -count=1 -json ./... | 202成功、0失敗、8skip（subtest込み）。トップレベル143成功・8skip |
| Linux go test -trimpath -race -count=1 -json ./... | 210成功、0失敗、0skip（subtest込み）。トップレベル151成功 |
| Windows/Linux go vet ./... | PASS |
| govulncheck v1.10.0 | No vulnerabilities found |
| Linux/FreeBSD amd64、CGO_ENABLED=0、build -trimpath | 両方PASS。FreeBSD実機ではない |
| FuzzOriginalContextPolicy | 3秒・2ワーカー、30,702実行、クラッシュなし |

WindowsのskipはUnix権限/バックアップ/排他の4件と、Redis opt-inの4件。Linuxでは公式配布物のSHA256を検証した一時Go/Redis 8.0.2を使い、専用loopback Redisと子プロセス用redis-serverの環境変数を指定してすべて実施。常設Redis・実データ・実鍵を使用していない。

### 実Redisと旧DB復旧

重複ID・Drain、enqueue後/worker稼働中/HTTP成功後SQLite記録前の実プロセス停止、stall回収、Redis停止・再起動・データ消失、終端再投入・旧世代、SQLite/Redis同時喪失から別領域への復元を今回ソースで再実行。原本Delete/Undo、先行待機、旧バックアップ復元を含む既存回帰もPASS。

追加でv7バックアップの旧Publish→Update順序と先行dead後の解除、v8抑止Create再送、v9 sent/dead/queued/pendingからの版障壁保全を試験した。最初のLinux実行は旧版fixtureにv10列が残ったため1件失敗。fixture修正後に全体を再実行して上記件数を確定した。

### 性能・互換性と残るゲート

100反復のLinux基準：小型RDF 0.811 ms/op・400,339 B/op、画像4件RDF並列0.585 ms/op・697,230 B/op、Eligible読取0.436 ms/op、同じpendingのBeginAttempt再確認0.502 ms/op。並列値は処理遅延ではなく全体スループット換算。大規模台帳・新規書込・WAL/secure_delete・CPU/RSS最大値や容量の保証ではない。EXPLAINで宛先版検索のcovering index利用を確認した。

14合成RDF形状を試験。画像4件は4 blank-nodeの小型例、画像4件＋匿名tagは5で拒否する。固定context、4-node上限、署名原本非改変、無効署名からの非降格を維持。独立読み取りレビューで移行・先行Update・同版宛先・alias・非公開化の指摘を修正し、追加回帰と最終再レビューを実施した。

六実装との実相互接続、上流自身が実生成/署名した多添付原本の独立検証、FreeBSD rc.d実機、ブラウザ手動確認、長時間負荷と最大graph評価は未実施。再現手順はACTIVITYPUB-COMPATIBILITY.mdとREVIEW3-REPORT.md。CI定義を追加したがリモートCIの成功は主張しない。正式リリースは保留する。

## 2026-12-09：外部レビュー指摘の修正（最新ソース）

詳細は[REVIEW-FIXES.md](../REVIEW-FIXES.md)。下記が今回の結果であり、後続の過去Linux/Redis/race成功記録を今回の変更へ流用しない。Go 1.27.5 windows/amd64。mkq v1.6.0、既存依存、EnqueueBatch、Redis payload、Actor identityを維持し、go.mod/go.sumは差分なし。

| 検査 | 結果 |
| --- | --- |
| `go fmt ./...` / `go mod tidy` / 最終`go mod tidy -diff` / `go mod verify` | PASS。最終tidy差分なし、all modules verified。既存の追跡済みgo.sumに変更なし |
| `go test ./... -json -count=1` | PASS。トップレベル119成功・8 skip・0失敗。サブテストを含む完了イベントは152成功・8 skip・0失敗。9 package成功、versionはテストなし |
| `go vet ./...` | PASS |
| `go test -race -count=1 ./...` | 実行不能。runtime/cgo構築時に既存MinGW GCCのIllegal System DLL Relocation。WSLもWsl/E_ACCESSDENIEDで利用不可。今回のrace検証は未完了 |
| `govulncheck ./...` | 判定不能。既存Windows版はGo 1.26製で1.27ソースを読めないため、キャッシュ済みv1.9.0をGo 1.27.5で別途構築。再実行はvuln.go.devのDNS解決不可で停止。No vulnerabilities foundとは記録しない |
| Linux/FreeBSD amd64 `CGO_ENABLED=0 go build -trimpath` | クロスビルドPASS。実機実行/rc.d確認ではない。Goの自身のmodule stat cache書込みに非致命的なAccess denied警告が出たが、両build終了コード0と出力生成を確認 |
| ファズ | Parse、Legacy署名パラメーター、URL、RFC 9421 preflight/input、共通context/RDFの6対象を各3秒・2 worker、合計188,273回でPASS。最後のElythia語彙追加後、context/RDFだけさらに2,889回PASS。短時間試験であり完全なDoS監査ではない |
| 実Redis・クラッシュ・同時喪失復元 | 今回は未実施。専用Redis executableなし、WSL起動不可。opt-inを設定せずskip。本番Redis/DB/鍵は使っていない |
| 6実装の実相互接続 / FreeBSD実機 | 未実施。再現手順と未対応範囲はACTIVITYPUB-COMPATIBILITY.md |

skipの内訳：WindowsのUnix権限非対応でTestBackupRestoreAndTamper、TestRestoreSupportedOlderBackup、TestRejectSharedDataDirectory、TestBackupRestoreAfterSQLiteAndRedisLossの4件。使い捨てRedisの環境変数未指定でTestRedisEnqueueBatch、TestProcessCrashRecovery、TestRedisRestartRecovery、TestRedisTerminalRetryGenerationの4件。HTTP成功後停止・stall・Redis再起動/消失・バックアップ復元が今回再検証済みであるとはしない。

### 再現・回帰・独立レビュー

最優先5項目をそれぞれREDで再現し、署名・Mastodon形式、Announce先行Create、booster退会、Delete/Undo原本保持、opt-out後の歴史的取消を修正。追加3項目では偽埋め込み本文、危険context付き正しいJCS署名、Update追越しをREDで再現した。unsafe unsigned/canonical context、大小文字衝突、Tombstoneの型/日時/巨大値、Mastodon #deleteも試験。

v8を再現したDBからの移行と抑止Createの認証済み再送、旧Publish＋新Updateの退会取消、現参加世代の新Updateと旧ジョブ拒否、転送者を介した著者hardblock、通信遮断時の鍵取得抑止、自前Undoの継続を追加。bodyのバイト一致、原本期限切れ拒否、Tombstone非復活、他人の削除拒否、歴史的宛先限定・通常の再投入/世代契約は既存試験も再実行した。

Mastodon v5.0.0/mainのContextHelper・Adapter・Note/Delete serializer、Misskey develop contexts、Elythia develop verifier/compact/renderer/typesを再取得して照合。架空のMastodon形式RSA Activity 5種と、JCS付きatomUri/#deleteのInbox→SQLite→workerを試験した。実サーバー生成原本ではない。RSA fixtureは同じjson-goldの別入口で署名し、手計算N-Quads期待値と既存W3C JCSベクトルを併用。独立したJSON-LD実装との完全な相互検証は未実施。複数添付は4 blank-node制限で拒否され得る。

独立した読み取り専用レビューではv8の抑止Create誤認、legacy混在取消漏れ、遮断後GET、曖昧suspended移行、採番走査を指摘。さらに別転送元経由の著者遮断と自前Undoの区別、新旧参加世代の是正を確認した。独立overlay再現4件は修正後全PASS、最後の有限なElythia定義追加も安全性差分レビューで重大問題なし。網羅的な脆弱性監査とは区別する。

### 性能・保存・残存制限

最終小型Mastodon RDF profileのWindows 3反復は0.985 / 1.748 / 2.191 ms/op、395,674 / 403,196 / 404,545 B/op、約4,848 alloc/op。短い反復を他の検証と並行しておりばらつきが大きい。RSA/HTTP/SQLite/Redisを含まず、変更前との性能回帰比較・CPU/RSS上限・最大graphの測定でもない。EnqueueBatch再計測はRedisなしのため未実施。sequence単独索引でmax採番の全件走査を避ける。

SQLite v9移行、接続再生成後secure_delete=1/auto checkpoint設定、PASSIVE checkpointと管理DB/WAL/順序/制御待ち集計を試験。論理消去後もWAL/バックアップ/SSD等の残存はあり得る。自動VACUUMやバックアップ世代削除は追加していない。本文・署名値・秘密鍵を管理集計へ含めない。ブラウザでの追加集計確認は未実施。

未完了の公開ゲートはLinux race/Unixバックアップ、今回の実Redis障害復旧、到達可能な脆弱性DBでのgovulncheck、実装別ライフサイクルの相互接続、FreeBSD rc.d、長時間負荷と容量。Iceshrimp.NETの現行inline定義など再取得できなかった上流は未確認のまま。厳密な遠隔順序・完全な削除反映・exactly-onceを主張しない。

## 2026-12-09：ActivityPubライフサイクル拡張

### 実装と単体・結合試験

Go 1.27.5で `go fmt ./...`、`go mod tidy`、`go mod verify`、`go test ./...`、`go vet ./...` を実施。Windows全体テストは110件成功（opt-in/OS依存試験のskipは別扱い）。mkqはv1.6.0を維持し、EnqueueBatch契約とRedisの配送ID/世代だけのジョブ構造を変更していない。

実Ed25519原本と外側RSA HTTP署名を使い、Create→Update→Delete、およびAnnounce→UndoをInbox・SQLite・配送workerまで通した。配送原文のバイト一致、片方の方式だけの配送、改変原本の拒否、一時鍵取得失敗の503と再受理を確認。一般Announceは第三者originの公開NoteをHTTPS確認し、URI Undoで特定boostだけ取り消す。

原本検証にはW3C既知JCSハッシュ/Ed25519署名ベクトル、実RSA2017署名、両署名併存・最早期限、改変・別owner・未知context・未対応suite・過大blank-nodeグラフ・期限切れ・null等を試験。これは全JSON-LD/RDF/cryptosuiteの適合試験ではない。公開署名profileの制約はLIFECYCLE.mdを参照。 署名済みU+FFFDをraw孤立サロゲート／不正UTF-8へ置換すると受理される問題もREDで再現し、デコード前UTF-8・raw JCS検査の追加で拒否を確認した。

台帳はschema v8への移行、identity保持、Delete-before-CreateのActor範囲、Undo-before-Announceと解決前後の同一Undo再受理、古いUpdate/時刻なしUpdate/先行private Update、複数boostの個別取消、原本期限切れretry拒否、本文消去後の終端保持、配送行清掃後の宛先履歴、再参加Actorへの制御配送、容量上限中のDeleteを確認。Block後のbooster配送漏れを独立レビューで発見し、reference/originalのRED→GREEN回帰で修正。更新時刻のUnixNanoオーバーフローも拒否する。

管理概要とmetricsの認証保護・本文/署名値非表示をHTTPテスト。集計の配送成功はHTTP 2xxであり、相手側の編集・削除反映を表さない。ブラウザによる新集計の実画面検証は未実施。

### race・Redis・クロスビルド

Windowsのraceは既存GCCの64bit非対応で失敗。clangでもWindows linkerとの形式不整合で失敗したため成功扱いしない。Linuxに公式SHA256検証済みGo 1.27.5を一時配置してraceを実行し、旧バックアップ試験fixtureがv8列を残してv1へversionだけを戻す問題を発見。fixtureを実際のv1構造に修正した。

Linuxで公式SHA256検証済みRedis 8.0.2をソースから構築し、永続化なし・loopback限定・一時ポートの専用プロセスで実施。終了時に試験用プロセスを停止した。元のRedis/本番データは使用していない。

| 検査 | 今回の結果 |
| --- | --- |
| `go test -race -count=1 ./...` | Linux Go 1.27.5で全パッケージPASS。Redisの両opt-in環境変数を指定し、旧版復元fixture修正後に再試験 |
| `go test ./internal/mkqadapter -count=1 -v` | 実RedisでTestRedisEnqueueBatch / TestProcessCrashRecovery / TestRedisRestartRecoveryの3件PASS |
| `go vet ./...` | Windows/LinuxでPASS |
| `govulncheck ./...` | v1.10.0、No vulnerabilities found |
| Linux/FreeBSD amd64 `CGO_ENABLED=0 go build -trimpath` | 両方PASS。FreeBSD実機実行ではない |

HTTP成功後クラッシュ・世代再投入・SQLite/Redis同時消失からのバックアップ復元は、既存のopt-in障害試験を新schema/コードで再実行した。原本の外部実サーバー配送や、遠隔ネットワークの順序保証まで検証したものではない。最後に追加した埋め込みAnnounce Undoの公開context/時刻互換性は、対象パッケージのLinux raceと両クロスビルドでも最終ソースを再確認し、すべてPASSした。

### 上流と残存制限

[ACTIVITYPUB-COMPATIBILITY.md](../ACTIVITYPUB-COMPATIBILITY.md) に8上流の固定ソースと確認範囲を記録。Pleromaの一次ソース取得は未完了。六実装の実サーバー参加・投稿・編集・削除・boost・取消・退会は未実測で、同文書に再現手順を収録した。FreeBSD実機/rc.d動作も未実測。

inline/未知JSON-LD context、DID、eddsa-jcs-2022以外のproof suiteは非対応。非公開化Updateの原文は保存/転送せず、既に送ったauthor原本をFediSpan自身が取り消したと主張しない。時刻なしpublic Update／Create前Updateはメタデータのみ。Tombstone/recipient/source metadataの長期保持により、本文保持期限はDB全体の容量上限ではない。実相互接続・負荷・網羅的署名DoS監査は公開ゲートとして残す。

## 2026-12-09：障害復旧・公開/管理WebUIの実装

mkq v1.6.0、go-redis v9.23.0、SQLite v1.64.0を維持。管理認証のArgon2idにgolang.org/x/crypto v0.60.0を追加し、その要求でx/sysはv0.50.0へ変更した。Goモジュールは`example.com/fedispan`、ソフトウェア名・バージョンはfedispan / 0.1.0-devのまま。正規の発見ハンドルはhandler、fedispan/relayは互換エイリアス。

### 単体テスト・静的検査

Go 1.27.4のWindows全パッケージテスト、Linux全パッケージraceテストを実施。レビュー修正後も実Redis込みで全パッケージPASS、vetとLinux/FreeBSD amd64 CGO無効・trimpathビルドもPASS。FreeBSD実機での実行とは区別する。追加した観点は以下。

- 将来スキーマ拒否、接続再生成後のPRAGMA、Unix排他ロックとディレクトリ権限、旧版バックアップの復元先のみの移行、鍵/DBの取り違え・改ざん拒否。
- 著者確認、削除・非公開化・Block/opt-out、取消後のretryと公開GETの拒否、複数宛先の共通Undo公開範囲、進行中HTTPをUndoが追い越さない制御。
- Legacyと限定RFC 9421プロファイル、本文・対象URI・鮮度の改ざん、署名ヘッダー重複、切れた辞書の拒否、重複JSONキー、更新公開範囲、画像SVG拒否と寸法制限。
- Argon2idログイン、Cookie属性、CSRF拒否/受理、ログアウト、認証未設定時の管理無効化、非掲載参加先の公開API非露出、依存障害時に正常を表示しないこと。
- retry後も消えない終端履歴、未計測と0を区別する滞留サンプル、固定ラベルの累積ヒストグラム。
- サーバー別の受信はそのサーバーからの受理件数、配送・エラーはそのサーバーを宛先とする終端結果であること。エラーを投稿元に誤帰属しないこと、再参加したActorへの公開編集・取消が現在の参加世代へ届くこと。

`go mod tidy -diff`は差分なし、`go mod verify`はall modules verified。govulncheck v1.10.0はNo vulnerabilities found。独立した読み取り専用レビューのImportant 4件を回帰テストで再現・修正した。追加の権限保護と、誤ったbase_urlで移行しないことも回帰テストを追加した。これは網羅的な外部セキュリティ監査ではない。

### Redis統合・障害復旧

Linuxの使い捨てRedis 8.0.2で、重複ID・Drain・停止/再起動・データ消失に加えて、実子プロセスの登録直後終了、実ワーカーの処理中終了とstall回収、終端失敗からのSQLite照合と新世代retryを検証した。HTTP成功後・SQLite記録前の子プロセス終了は、テスト専用HTTP transportで制御し、同じAnnounce本文の再送と終端CASを確認した。本番のSSRFクライアントは変更していない。

SQLiteとRedisの両方の元データに依存しない復元試験も追加。整合したDB/鍵/manifestを作成し、別の新規データディレクトリと永続化なしの再起動Redisから、queued→missing検出→pending→同一ID投入→sentまで確認する。送信済み行を再投入しない。バックアップ原本のチェックサムは旧スキーマ復元後も変わらない。鍵指紋が未記録の旧バックアップは、真正性を推測せず拒否する。

### ファズと投入基準値

JSON、Legacy署名パラメーター、URL、RFC 9421入力、署名前処理を各3秒・2ワーカーでファズ検証。合計253,753回でクラッシュなし。短時間の検証であり、完全な仕様適合や脆弱性不在を保証するものではない。

逐次EnqueueBatchの小さな基準計測（Linux amd64、専用Redis、各3反復、SQL台帳と実HTTP配送は含めない）：

| 入力件数 | 時間/バッチ | 件/秒 | 割り当て/バッチ |
| --- | --- | --- | --- |
| 1 | 0.183 ms | 5,468 | 7,274 B |
| 64 | 9.486 ms | 6,747 | 353,952 B |
| 256 | 42.089 ms | 6,082 | 1,417,173 B |
| 1000 | 165.884 ms | 6,028 | 5,528,621 B |

公式AddBulkは使用していない。少数反復の基準値であり、実運用容量・p50/p95/p99・CPU/RSS・最大ファンアウトの負荷試験の代替ではない。

### WebUIと残る公開ゲート

暗色の公開画面案で、全体グラフの切替、サーバーのメタデータ・アイコン、受信/配送の小型2系列、24時間欄のエラー、内部スクロール、ソフトウェア別の参加指定先を確認。プレビューは架空データであり、稼働中バックエンドの測定値ではない。実装はGo templates + embedで、公開APIは同意済み参加先に限定し、管理は認証/CSRF必須。画像は同一HTTPSホストから取得し、PNGへ再符号化してローカル配信する。

Mastodon 5.0以降のハンドル指定は公式管理資料、MisskeyのInbox指定とPleromaのActor指定は公式ソース、Akkoma方式は旧公開画面の案内でも照合した。入力先の確認と実相互接続は別であり、Mastodon / Misskey / Elythia / Iceshrimp.NET / Pleroma / Akkomaとの通信は未検証。Linux/FreeBSD amd64のCGO無効クロスビルドと、FreeBSD実機のrc.d動作も区別する。

公開前の未完了項目：各実装との投稿ライフサイクル相互接続、FreeBSD実機/サービス運用、実ネットワーク結果不明・停止をまたぐ配送順の評価、長時間負荷とディスク容量。取消済み情報が受信側から完全に消えることやexactly-onceは保証しない。検証開始時はGit管理外だったが、その後ユーザーの指示でGit初期化と初回コミットを実施した。

## 2026-12-09：名称変更時点の検証（履歴）

以下は名称変更直後の記録。上記で追加検証した障害ケースも、この時点では未完了だった。

Go 1.27.4、Windows amd64およびWSL Linux amd64。mkq v1.6.0、go-redis v9.23.0、SQLite v1.64.0の直接依存は変更なし。

| 項目 | 結果 |
| --- | --- |
| `go mod tidy` / `go mod verify` | PASS。go.sum生成、all modules verified |
| `go test ./...` | PASS。SQLite実ドライバ、名称・CLI・不正Content-Type・旧DB保護を含む |
| `go test -race ./...` | LinuxでPASS。Windowsは既存GCCのDLL障害、別のCコンパイラでも環境不整合のためLinuxで実施 |
| `go vet ./...` | PASS |
| `govulncheck ./...` | No vulnerabilities found。Go 1.27.4で構築した検証用govulncheck v1.10.0を使用 |
| Linux / FreeBSD amd64 CGO無効ビルド | PASS。FreeBSD実機での実行は未実施 |
| Redis統合 | WSL内の使い捨てRedis 8.0.2でPASS。重複ID、処理、Drain、登録後のクライアント再生成、停止時の投入エラー、再起動・データ消失、同一ID再投入 |

WindowsからWSL localhostへの接続が失敗したため、Redis統合テストはWSL内で実施した。テスト用ローカル接続を本番HTTPクライアントに追加していない。

名称をCLI・配置例・NodeInfo・共通User-Agentに反映。バージョンの正本は `internal/version/version.go`。
正規WebFingerハンドルをfedispanへ変更し、旧relayエイリアスを維持。自分自身とリモートのAnnounceを再中継しないことをHTTPルートの単体テストで確認。実サーバー互換試験の代替とはしない。
Content-Typeの前方一致をMIME解析へ変更し、偽のメディアタイプや壊れたパラメーターを415で拒否する回帰テストを追加。
旧DBが存在する状態でinitが別の台帳を新規作成する問題を再現し、初期化前の拒否で修正。
Redis/キューの回復テストは本文を格納せず、配送ID・世代番号、逐次EnqueueBatch、SQLite CASを維持している。

未完了：実ワーカーのstall、HTTP成功直後のプロセスクラッシュ、Redis終端失敗とSQLiteを通した再投入、SQLite/Redis同時喪失からのバックアップ復元、負荷試験。既存SQLiteテストでは終端CASと旧世代排除を確認しているが、実クラッシュ試験とは区別する。

実サーバーのMastodon / Misskey / Elythia / Iceshrimp.NET / Pleroma(Akkoma)相互接続は未実施。Update/Delete/公開範囲変更/Block/opt-out等の未実装範囲は継続課題。外部公開可能とは判定しない。
作業開始時にGit管理情報が存在せず、この検証時点ではgo.sumを含むコミットを作成できなかった。その後Git初期化を実施した。

## 過去の初期検証

### 初期プロトタイプの実行結果

環境: Linux amd64 / Go 1.23.2。外部モジュール取得先のDNS解決不可、Redisサーバーなし。完全なGo 1.27.4ビルド環境ではない。

| 項目 | 結果 |
| --- | --- |
| Goソースのgofmt | 実施済み |
| `internal/federation` 標準ライブラリのみの単体テスト | 3件 PASS |
| `internal/jobqueue` 標準ライブラリのみの単体テスト | 3件 PASS |
| `internal/store` / `internal/relay` 本体のコンパイル | 依存なしの一時Go 1.23モジュールで成功（テスト・SQLiteドライバは除外） |
| SQLite schema / 代表的なINSERT | Python標準sqlite3で成功（Goドライバ試験ではない） |
| mkq v1.6.0 のAPI確認 | 上流タグのソース（mkq.go, worker.go, options.go, worker_options.go, backoff.go, errors.go, job.go, queue.go）を確認 |
| フル `go test ./...` | ブロック: Go 1.27.4未導入 |
| go mod tidy / go.sum | ブロック: 外部取得不可 |
| 実SQLiteドライバのテスト | 未実施（テストソース付属） |
| mkq/Redis統合テスト | 未実施（テストソース付属、環境変数で有効化） |
| FreeBSD CGO無効ビルド / rc.d / systemd | 未実施 |
| Fediverse相互接続・障害・負荷・セキュリティ総合試験 | 未実施 |

実行ログ（標準ライブラリ部分。元のgo.modは変更せず、検証用一時モジュールを使用）:

```
?   	example.com/fedispan/internal/relay	[no test files]
?   	example.com/fedispan/internal/store	[no test files]
=== RUN   TestSignature
--- PASS: TestSignature (0.11s)
=== RUN   TestSSRF
--- PASS: TestSSRF (0.00s)
=== RUN   TestPublicOnly
--- PASS: TestPublicOnly (0.00s)
PASS
ok  	example.com/fedispan/internal/federation	0.114s
=== RUN   TestSequentialPartial
--- PASS: TestSequentialPartial (0.00s)
=== RUN   TestStableID
--- PASS: TestStableID (0.00s)
=== RUN   TestCancelledBatch
--- PASS: TestCancelledBatch (0.00s)
PASS
ok  	example.com/fedispan/internal/jobqueue	0.001s
```

完全テストの試行結果:

```
go: go.mod requires go >= 1.27.4 (running go 1.23.2; GOTOOLCHAIN=local)
```

上記は実際に実行した範囲の記録であり、配布可能な完成バイナリや実環境での互換性を保証しない。Codexは `AGENTS.md` の最初のタスクから着手すること。

## 公開準備の追加検証（2026-12-10）

Pythonの生成物検査回帰と、Linux/FreeBSD amd64の未署名候補・二重ビルド・OS別SBOM・ライセンスevidence一覧・SHA-256を検証する。手順・範囲・未達は [RELEASE-PREPARATION.md](../RELEASE-PREPARATION.md)。従来の通常/race集計は第5次修正時点の履歴として保持する。CIの最新成功はリモート実行で別途確認する。

独立Python RFC8785/Ed25519のQuestion署名fixtureと、再参加Follow・失敗機会上限・型変更・v13実列欠落移行の追加回帰は [LOCAL-GATE-VALIDATION.md](../LOCAL-GATE-VALIDATION.md)。上流生成・実通信・RDF互換性とは区別する。

## Actor Delete段階処理の検証（v15）

承認済みの契約により、Actor Deleteだけはreceipt・恒久遮断・対象世代と宛先を拘束したSQLite取消指示のcommit後に202を返す。個別Undo配送行は後続のbounded Txで展開する。通常Activityの202条件とHTTP410の原子性は維持する。詳細は[段階処理の契約と制限](../ACTOR-DELETE-STAGING.md)を参照。実測・レビューが完了するまでは公開前ゲートを達成済みとしない。

追加証拠：[v15レビュー報告](../ACTOR-DELETE-STAGING-REVIEW.md)、[100万件の受付/整理](../ACTOR-DELETE-STAGING-RESULTS.json)、[Linux/FreeBSD候補](../ACTOR-DELETE-RELEASE-CANDIDATES.json)。Linux全unit/race各417成功・skip0。性能値は保守APIの連続実行であり、全HTTP、通常Outbox周期、遠隔反映の実測ではない。

## 2026-12-11：第6次レビュー最終検証（SQLite v16）

今回のソース指紋と初回失敗を含む履歴は[REVIEW6-TEST-RESULTS.json](../REVIEW6-TEST-RESULTS.json)。過去の成功を今回へ流用しない。

| 検証 | 今回の結果 |
| --- | --- |
| gofmt / tidy / tidy-diff / verify / vet | 全て成功。go.mod/go.sum変更なし |
| Linux Go1.27.4 通常 / race、実Redis8.0.2 | 各536成功・失敗0・skip0。通常16.825秒、race228.474秒 |
| 実プロセス・SQLite・復元 | Redis停止/再起動/データ消失、mkq/FediSpanクラッシュ、HTTP commit/410、SQLite FULL、段階Actor Delete/期限切れ/移行、backup復元の回帰を含む |
| Python tools | Linux9成功・失敗0・skip0。Windows6成功・失敗0・skip3 |
| govulncheck v1.10.0 | Go1.27.5でNo vulnerabilities found。依存更新なし |
| Linux/FreeBSD amd64 CGO=0 | 両クロスビルド成功。FreeBSD実機ではない |
| 未署名RC / SBOM / checksum | Go1.27.5で両OS二重ビルド一致、公式CycloneDX1.6 schema、バイナリ依存21/23件一致、7checksum成功。source_dirty=true、正式公開未承認 |
| 独立レビュー | 11重点回帰成功。IR6-01/02修正再確認、新規Critical/Important未解決なし。既存fixtureコメントの完全v1表現は軽微な限界として記録 |
| Actions | 基準SHAのrun48683333975は全4job成功。今回未pushの差分のCI成功ではない |

初回Linux通常/raceは各534成功・1失敗・skip0。旧backup fixtureのv16 trigger残存を修正し、共通回帰を追加後に上記全体再実行。初回Python3件失敗は検証コピーのGit metadata欠落で、変更していないテストを実checkoutで再実行して9件成功。Windows raceはコンパイラーDLLエラーで実行前失敗、WSL/ネット接続の初回失敗もJSONへ残した。

監視SQL単体は1万/10万/100万で0.119/1.272/13.156秒（各1回）。合計56.919秒、CPU53.865秒はfixture/driver込み。RSS1587056KiBは先行race/buildも含むため常駐RSSではない。DB/WAL/SHMとEXPLAINは[性能JSON](../REVIEW6-PERFORMANCE.json)。500ms contextの中断は100万件で566ms実測。全HTTP・通常配送影響・長時間運転の合格には拡張しない。

管理表示はHTTP回帰で確認し、ブラウザ実画面は今回未検証。実proxy IP秘匿、六実装実通信/上流署名fixture、FreeBSD実機、長時間E2E、期限優先/一般取消段階化/鍵cache/所有権修復/容量集約は残る。正式公開と公開リレー運用はいずれも保留。[第6次報告](../REVIEW6-REPORT.md)を参照。
