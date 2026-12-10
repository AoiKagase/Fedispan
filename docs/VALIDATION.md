# FediSpan 検証記録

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

この節は`535663f`に対する今回の変更へ実施した検査。過去の成功履歴とは分離する。詳細は[REVIEW3-REPORT.md](REVIEW3-REPORT.md)。Go 1.27.5、mkq v1.6.0を維持し、tidy後のgo.mod/go.sum差分はない。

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

詳細は[REVIEW-FIXES.md](REVIEW-FIXES.md)。下記が今回の結果であり、後続の過去Linux/Redis/race成功記録を今回の変更へ流用しない。Go 1.27.5 windows/amd64。mkq v1.6.0、既存依存、EnqueueBatch、Redis payload、Actor identityを維持し、go.mod/go.sumは差分なし。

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

[ACTIVITYPUB-COMPATIBILITY.md](ACTIVITYPUB-COMPATIBILITY.md) に8上流の固定ソースと確認範囲を記録。Pleromaの一次ソース取得は未完了。六実装の実サーバー参加・投稿・編集・削除・boost・取消・退会は未実測で、同文書に再現手順を収録した。FreeBSD実機/rc.d動作も未実測。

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
