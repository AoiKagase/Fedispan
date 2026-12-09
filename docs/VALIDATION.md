# FediSpan 検証記録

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
