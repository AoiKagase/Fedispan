# FediSpan

## 現行：第6次レビュー（SQLite v16）

原因不明のCONNECT拒否で全宛先が止まる問題を修正し、検証済み複数IPへの再試行を維持しました。
段階Actor Deleteは期限切れ未展開・展開済み・配送状態を永続記録し、管理画面で区別します。
管理概要とmetricsは5秒共有cache・500ms取得予算を使い、失敗時は503を返します。
過去の未記録通知結果を復元したとは主張しません。更新前の停止バックアップが必要です。
[第6次報告](docs/REVIEW6-REPORT.md)、[設計と未実装項目](docs/REVIEW6-DESIGN.md)、
[公開ゲート](docs/RELEASE-GATES.md)を参照してください。正式公開・公開リレー運用は保留です。
今回のLinux通常/raceは実Redis込みで各536成功・失敗0・skip0。FreeBSDクロスビルド成功と実機未検証を区別します。

## 外部通信プロキシ

`outbound_proxy`でHTTP/HTTPS CONNECT・SOCKS5に対応。省略時は従来の直接接続、
有効時の既定範囲は`all`。configの`username`/`password`、または
`FEDISPAN_PROXY_USERNAME`/`FEDISPAN_PROXY_PASSWORD`の完全な組を指定する。
環境変数を優先し、片方だけ・空値の環境変数・URL内認証は起動時に拒否する。
プロキシ障害で直接接続へ切り替えない。`delivery`では取得通信からIPが露出し得る。
設定・制限・運用手順は[OUTBOUND-PROXY](docs/OUTBOUND-PROXY.md)。
コード`827562d`はローカル/CIの実Redis込み通常・race各505項目成功、CI全4ジョブ成功。
候補/SBOM・検証範囲は[検証記録](docs/VALIDATION.md)を参照。
外部プロキシでの実IP確認と実機検証は未検証であり、既存の公開ゲートは維持する。

## 履歴：第5次レビュー修正＋Actor Delete段階処理（SQLite v15）

Actor自身のDelete、未検証の旧Object所有権の隔離、Tombstoneの検査順序、
非公開化Updateの最小認可解析を追加・修正しました。Outboxは期限切れ後の
結果確定と制限付き連続バッチ、通常配送枠、個別Reconcile障害後の継続、
不要な投入再試行情報の清掃を実装しています。
認証後のホスト/Actor枠、暫定Objectと未知制御メタデータの上限も設けました。
実装・再現・検証の範囲は[第5次報告](docs/REVIEW5-REPORT.md)、
未対応・環境不足・所有者判断待ちは[公開ゲート](docs/RELEASE-GATES.md)を参照してください。
**正式公開の判定は引き続き保留です。**

未署名候補の二重ビルド・対象OS別SBOM・依存ライセンス検出一覧・SHA-256は
[公開準備の検証](docs/RELEASE-PREPARATION.md)を参照してください。
独立実装で署名したQuestion fixtureと保存層の追加回帰は
[ローカル追加検証](docs/LOCAL-GATE-VALIDATION.md)を参照してください。
認証前の取得先別制限と未解決の全体枠占有は[鍵取得予算](docs/KEY-FETCH-BUDGET.md)に記録しています。

更新前に停止バックアップを取得してください。v14は未検証の旧所有権を
公開配送・Retry・公開GET・Update/Delete認可から隔離します。
旧著者を自動的に正当と認定せず、隔離解除・所有権再割当ては行いません。
`fedispan -config config.json audit-ownership`は旧DBも移行せず件数だけ監査します。
鍵の取得先が404/410の場合、Actor Deleteを認証済みとは扱いません。
削除済みActor URIの自動再有効化は未対応です。

## 履歴：公開前改善（SQLite v12）

新規受信のObject所有権・alias確認、Follow永続台帳、Announce観測版障壁、
Outbox投入バックオフ、保存ジョブidentity照合、容量抑止を追加しました。
実装・検証・未対応の区分は [第4次報告](docs/REVIEW4-REPORT.md)、
公開阻害条件は [公開ゲート](docs/RELEASE-GATES.md) を参照してください。
旧DBの誤所有権修復、六実装の実通信、FreeBSD実機、長時間負荷は残り、
正式公開可能とは判定しません。以下のv11/v10検証節は過去の記録です。


作業用ブランチはmkq v1.7.0とgo-redis v9.24.1を採用し、`EnqueueBatch`から公式`AddBulk`を呼び出します。重複・部分成功は要素ごとに判定し、結果不明・欠落・ID/世代不一致を成功扱いしません。SQLiteのCASとサイズ別メトリクスを維持します。仕様と検証の限界は [docs/DESIGN.md](docs/DESIGN.md) と [docs/VALIDATION.md](docs/VALIDATION.md) を参照してください。このworktreeではmasterの410対応（`62a605c`、SQLite v11）も内容統合しています。Git履歴の状態と今回の統合検証は検証記録を参照してください。

410対応前の確定コミット `6717382` を起点とする作業用worktreeで、通常テスト・vet・依存整合性・Linux/FreeBSDクロスビルドを再確認しました。今回のWindows raceはMinGWのDLLエラー、脆弱性検査はDBのDNS解決不可、Linux/実Redis検証はWSL起動拒否のため未完了です。詳細は [docs/VALIDATION.md](docs/VALIDATION.md) の作業用worktree検証節を参照してください。

GitHub Actionsの`Validation`はpush/PRに加えてActions画面から手動実行できます。Linuxで実Redis・410/クラッシュ回帰・全体/race試験、独立ジョブでgovulncheckとLinux/FreeBSD amd64のCGO無効ビルドを実行します。試験ログはartifactとして7日間保存します。定義の追加はリモートCIの成功を意味しません。

HTTP 410による自動参加解除を実装し、SQLiteはv11へ移行します。配送workerのPOST応答について、配送ID・ジョブ世代・recipient Actor・登録Inboxの完全一致・Follow世代・現在のapproved状態と配送資格をSQLiteトランザクション内で再照合し、一致した参加登録だけをleftへ変更します。対象配送はdead、同参加世代の残存配送はcancelledとし、URLパス・Actor型・ソフトウェア名・ドメイン一致から解除対象を推測しません。一般ユーザーのInbox/Actor/Note等の410で別の参加Actorを解除しません。

管理者遮断・Block/opt-out・allowed_hostsは変更しません。再参加は新しいFollow→管理者承認が必要で、`auto_approve`設定でもこの承認を省略しません。登録Inboxの自動再取得/書換えは行いません。認証済み管理画面の参加サーバー欄で理由・日時・参加世代・取消件数・直近100件の履歴を確認できます。累積監視値は`fedispan_lifecycle_inbox_gone_total`です。Redis残存ジョブはSQLite終端/資格確認で終了します。確定済み解除をRedis再起動で復活させませんが、HTTP受信からSQLite確定までのクラッシュでは410受信事実を復元できるとは保証しません。

アップグレード前に停止バックアップを取得してください。詳細は[ライフサイクル](docs/LIFECYCLE.md)と[今回の検証結果](docs/VALIDATION.md)。実サーバー相互接続、今回のrace/実Redis試験等は未検証で、正式公開判定は保留します。以下のv10検証記録は今回の変更前の履歴です。

第3次レビューの変更・再現・検証結果は [docs/REVIEW3-REPORT.md](docs/REVIEW3-REPORT.md)。SQLiteはv10へ移行します。管理者unblock、観測版と配送版の分離、旧版Retry防止、旧Publishの順序、一時取得障害、atomUri対応関係、公開GET認可を改善しました。最新ソースのLinux race・専用Redis障害復旧・govulncheck・Linux/FreeBSDクロスビルドを検証しています。実サーバー相互接続・FreeBSD実機・長時間負荷は未検証で、正式公開可能とは判定していません。

**Bridging the Fediverse.**

A lightweight, high-performance ActivityPub relay server written in Go, powered by mkq.

初期バージョンは `0.1.0-dev`。性能表現はプロジェクトの目標であり、ベンチマーク結果ではありません。
Goモジュール名は所有者確定まで `example.com/fedispan` を使用します。推奨チェックアウト名は `fedispan` です。
バージョンの正本は `internal/version/version.go`。CLI、NodeInfo、送信User-Agentが共有します。

```sh
fedispan version
# fedispan 0.1.0-dev
```

Go製の招待制ActivityPubリレーの初期実装。mkq v1.7.0 + Redisを標準配送キューとして採用し、SQLiteのTransactional Outboxで受信と配送の状態を永続化します。Codexでの継続開発を前提としたソース一式です。**実運用・公開リレー用の完成品ではありません。**

## 現在の機能

- Service Actor、WebFinger、NodeInfo、Inbox / Outbox、ヘルスチェック、Announce取得。
- 招待ドメインのService/ApplicationによるFollow、管理者承認、Accept/Reject、Undo Follow、Block/opt-out。自動承認は無効。
- 明示PublicのCreate/Note・一般ユーザーのAnnounce、本人のUpdate/Delete・Undo Announceを処理。検証済み原本はJSONを変更せず転送し、原本署名なしは参照Announce等の限定処理。不正・未対応署名からのフォールバックは拒否。
- Legacy/RFC 9421 HTTP署名、HTTPS/SSRF・Digest・重複JSON・サイズ制限を維持し、RsaSignature2017とFEP-8b32のeddsa-jcs-2022を限定プロファイルで検証。原本は公開ActivityだけSQLiteに共有保存し、既定24時間以内に消去。先行Delete/Undo、古いUpdate、個別Boost取消、非公開化、Block後の配送・再投入を制御。
- SQLite配送台帳、世代付き再投入、mkq `EnqueueBatch`、Retry-After、並列上限、ドメイン別サーキットブレーカー、Drain、バックアップ／復元、認証付き管理画面と公開ステータス。Redisジョブは配送IDと世代だけ。

## 必要環境

ライフサイクルの対応表・署名制限・SQLite v10移行手順は [docs/LIFECYCLE.md](docs/LIFECYCLE.md)、上流ソース調査と実サーバー試験手順は [docs/ACTIVITYPUB-COMPATIBILITY.md](docs/ACTIVITYPUB-COMPATIBILITY.md) を参照してください。`original_retention_hours` は既定24、範囲1〜168です。時刻なし公開Update／Create前Updateはメタデータ受理のみ、既知の固定定義と一致しないinline JSON-LD context・未知暗号スイート・DID鍵は未対応です。4 blank-node等の上限により複数添付を含む投稿が拒否される場合があります。非公開化では原本の今後の配送を止めますが、既に原本を受信した相手側からの削除を保証しません。実サーバー相互接続は未検証です。

Go 1.27.4以上（mkq v1.7.0 の go.mod）、Redis 7以上、HTTPSを提供するリバースプロキシ、SQLite用ローカルディスク。Linux/FreeBSD amd64を想定。SQLiteは `modernc.org/sqlite` のCGO不要ドライバ。Valkey、Windowsネイティブ実行、FreeBSDでの実ビルドは未確認です。

## 開発環境で起動する

```sh
cp config.example.json config.json
# base_url、allowed_hosts（参加するサーバーの実際のActorホスト名）を編集
# Redisは専用のローカルインスタンスを用意すること
# go.sum を含めて依存関係を検証すること。
go mod tidy
go test ./...
go vet ./...
CGO_ENABLED=0 go build -trimpath -o fedispan ./cmd/fedispan
./fedispan -config config.json init
./fedispan -config config.json serve
```

Redisにパスワードを設定した場合は `FEDISPAN_REDIS_PASSWORD` 環境変数を使用。`redis_prefix` の既定値は `fedispan`。複数インスタンスでは専用の一意な値にします。Redisは `appendonly yes`、`appendfsync everysec`、`maxmemory-policy noeviction` を推奨。例は `deploy/redis.conf.example`。使い捨て環境で停止・再起動・データ消失後の同一ID再投入と、元DBを使わないSQLite/Redis同時喪失想定のバックアップ復元を検証済みです。実機運用の復旧演習は未実施です。

HTTPSリバースプロキシは `deploy/nginx/fedispan.conf` を参考にし、Host・リクエストURIを書き換えないこと。送信元からアクセス可能な公開DNSと証明書が必要です。テスト用でもSSRF防御を無効化しないこと。実サーバーの署名付き通信で検証するまでは外部公開しないでください。

初期設定の `allowed_hosts` は空です（全拒否）。意図したテスト用ホストだけ追加し、再起動します。`auto_approve` はfalseを必須とします。CLIはデータディレクトリの排他ロックを取得するため、サービス停止中に使用してください。稼働中の承認・停止・再投入は認証付き管理画面から行います。

```sh
./fedispan -config config.json members
./fedispan -config config.json approve https://remote.example/actor
./fedispan -config config.json stats
./fedispan -config config.json deliveries dead
./fedispan -config config.json retry DELIVERY_ID
./fedispan -config config.json suspend https://remote.example/actor
./fedispan -config config.json unblock https://remote.example/actor
```

`suspend`は管理者による通信遮断です。`unblock`はその遮断だけを解除し、承認・opt-out・リモートBlock・取消済み配送を変更しません。解除後は相手から新しいFollowを受け、管理者が承認します。リモートBlockが残る場合は、相手のUndo Blockも必要です。管理画面は既存認証・CSRF・確認画面を経て同じ操作を提供します。

参加時の指定先は、Mastodon 5.0以降では `handler@fedispan.example.org`、Mastodon 5.0より前とMisskeyでは `https://fedispan.example.org/inbox`、Pleroma/Akkoma方式では `https://fedispan.example.org/actor` です。旧 `fedispan` / `relay` ハンドルもWebFingerエイリアスとして受理します。入力方式を公式資料・ソースで確認したことと、各ソフトウェアとの相互接続試験は区別します。実接続は未検証であり、Actorの型・署名形式・ドメイン構造の違いにより接続できない場合があります。

## ファイル構成

```
cmd/fedispan/             CLI、設定、起動・終了処理
internal/federation/  ActivityPub形式、署名、SSRF対策
internal/store/       SQLite・参加者・Transactional Outbox
internal/jobqueue/    キュー抽象化・バッチ契約
internal/mkqadapter/  mkq v1.7.0 adapter（公式AddBulk・個別結果の変換）
internal/relay/       HTTP API・配送処理・outbox pump
internal/webui/       公開ステータス・管理認証・embedテンプレート
internal/datalock/    プロセス所有のデータディレクトリ排他ロック
internal/telemetry/   固定ラベルの投入・配送ハンドラー計測
deploy/              FreeBSD / Linux / Nginx / Redis設定例
docs/                設計・検証記録・残課題
AGENTS.md            Codexへの開発指示
```

## テスト

```sh
go test ./...
go test -race ./...
go vet ./...
# 使い捨てのRedisインスタンスのみ。テスト用キーが残ります。
FEDISPAN_TEST_REDIS_ADDR=127.0.0.1:6379 go test ./internal/mkqadapter -v
# 停止・再起動・データ消失の試験は、別の使い捨てRedisを子プロセスとして起動する
FEDISPAN_TEST_REDIS_SERVER=redis-server go test ./internal/mkqadapter -run TestRedisRestartRecovery -v
# 実クラッシュ・SQLite/Redis同時喪失からの復元・世代付き再投入まで検証
FEDISPAN_TEST_REDIS_ADDR=127.0.0.1:6379 FEDISPAN_TEST_REDIS_SERVER=redis-server go test -race -count=1 ./...
# FreeBSDクロスビルド
make freebsd
```

検証結果は `docs/VALIDATION.md`。Go 1.27.4で依存解決、全単体テスト（SQLite実ドライバを含む）、Linux上のraceテスト、vet、govulncheck、Linux/FreeBSD amd64のCGO無効ビルドを実施。Redis 8.0.2の実統合試験も成功。実Fediverse相互接続・FreeBSD実機のrc.d動作は未検証です。

## 旧プロトタイプからの移行

既存の `relay.sqlite3` を検出すると起動・initを拒否します。サービスを停止し、SQLiteの整合したバックアップと元の `actor.pem`、設定を保全してください。WALを含むDBを単体ファイルだけで移動せず、SQLiteのバックアップ機能で `fedispan.sqlite3` を作り、整合性を確認してから旧ファイル一式をデータディレクトリ外へ保管します。`base_url` とActor鍵は維持します。旧DBがデータディレクトリに残る間は起動できません。

環境変数は `FEDISPAN_REDIS_PASSWORD` / `FEDISPAN_TEST_REDIS_ADDR`、配置例は `deploy/freebsd/fedispan`、`deploy/systemd/fedispan.service`、`deploy/nginx/fedispan.conf` に変更しました。Redis prefixを切り替える場合は旧ワーカーを停止し、SQLite台帳からの再投入を監視してください。自動移行は行いません。

## 制限事項（公開前に対応必須）

実サーバーとの相互接続、削除・非公開化の受信側反映、FreeBSD実機のrc.d、実負荷・ディスク容量は未検証です。完全なRFC 9421/JSON-LD、DID・別ホストのsharedInbox、分散ワーカー、鍵ローテーションは未対応です。一般AnnounceとRSA2017/eddsa-jcs-2022は上記の限定プロファイルを実装しています。単一RSA鍵・同一ホストという厳格な境界を維持しています。フォロワー一覧は空のCollectionを返します。同意済みのテスト投稿だけで使用し、実相互接続と運用検証が済むまでは公開しないでください。

取消と配送は同一オブジェクト・同一参加先でHTTP処理を直列化しますが、ネットワーク結果が不明な場合やプロセス停止をまたぐ場合の受信側順序・複製消去は保証できません。配送はat-least-onceです。過去の著者未記録データについては、推測でUpdate/Deleteの権限を与えません。

## 公開画面と管理

公開トップは全体グラフと、公開に同意した参加サーバーの一覧です。全体は配送・受信・滞留・平均遅延を切り替え、サーバー別は受信（そのサーバー→FediSpan）／配送（FediSpan→そのサーバー）の2系列を表示します。制御通知も集計に含め、その宛先への24時間内の終端失敗があれば「エラー」と表示します。ソフトウェア情報・登録受付状態はNodeInfoの自己申告で、取得できなければ不明です。アイコンはSSRF対策付きの同一ホスト取得、サイズ検査、PNG変換を経てローカル配信し、取得できなければ頭文字を表示します。

`/admin`は`FEDISPAN_ADMIN_PASSWORD_HASH`でArgon2idハッシュを渡した場合のみ有効です。パスワードはシークレット管理手段から`FEDISPAN_ADMIN_PASSWORD`へ供給し、`fedispan hash-password`の標準出力を同じ手段で保管・注入してください。値をソース・コマンド引数・履歴・ログへ保存しないでください。セッションは最大8時間、無操作1時間、再起動で失効します。管理操作には同一OriginとCSRFトークンが必要です。

管理画面で参加承認／拒否／停止、失敗配送の世代付き再投入、公開掲載の同意確認を行います。秘密鍵取得・復元はWebから提供しません。`/readyz`はSQLiteとRedis、`/admin/metrics`は認証後に配送状態と投入・配送ハンドラーのヒストグラムを返します。メトリクスを外部収集する場合も認証を維持してください。

## バックアップと保持期間

サービス停止後、アクセス制御された新しい保存先に`fedispan -config config.json backup <BACKUP_DIRECTORY>`を実行します。DB、Actor鍵、base_url、チェックサム、スキーマ情報を一組で保管します。復元用設定の`data_dir`を新しいパスに変更し、`fedispan -config restore.json restore <BACKUP_DIRECTORY>`を実行します。既存ディレクトリは上書きしません。バックアップ原本は読み取り専用で検査し、対応する旧スキーマは復元先だけで移行します。DBに鍵の指紋がない旧バックアップは自動復元できません。元の鍵の外部検証が必要です。

バックアップ時点より後の受信は復元できません。復元時は空の専用Redis／prefixを用意し、SQLiteからの未配送再投入を確認します。元のbase_urlと鍵を変えないでください。

`terminal_retention_days`は既定30日、`receipt_retention_days`は90日。毎分最大1000件ずつ清掃します。公開状態の投稿については将来の取消に必要なメッセージ・配送記録を残し、削除済みの最小限の取消記録は保持します。期間設定はディスク使用量の絶対上限ではありません。

`base_url` と秘密鍵は不変の連合アイデンティティです。データディレクトリを保護し、停止中にSQLite/鍵を整合した状態でバックアップしてください。1インスタンス1プロセス前提。詳細は `docs/DESIGN.md` と `AGENTS.md`。

Unixではデータディレクトリを所有者だけがアクセスできる権限にしてください。共有読み取り可能なディレクトリは、非公開の配送台帳を保護するため起動時に拒否します。

## 上流の参考資料

- mkq v1.7.0: https://github.com/Elythia-Network/mkq/tree/v1.7.0
- AddBulk: https://github.com/Elythia-Network/mkq/issues/151
- Redis接続数: https://github.com/Elythia-Network/mkq/issues/153
- ActivityPub: https://www.w3.org/TR/activitypub/
- Mastodon relay: https://docs.joinmastodon.org/admin/relays/
- 既存リレー互換性の参考: https://github.com/noellabo/pub-relay
- modernc.org/sqlite: https://pkg.go.dev/modernc.org/sqlite@v1.64.0

プロトタイプ自身のライセンスは所有者が決定してください（依存ライブラリのライセンスは各上流に従う）。既存リレーの実装ソースは転載していません。


## Questionの限定対応（SQLite v14）

公開QuestionのCreate/Update/Announceを、既存の所有権・公開範囲・署名検証と共通の取消ポリシーで扱います。同一のsource版では選択肢と内容が同じ場合の票数増加・終了だけを別revisionで管理します。票数減少・再開・内容変更には新しいsource版が必要です。個別投票や投票者情報、非空の埋め込みコレクションは拒否し、受信原本を書き換えません。Noteとの型変更は拒否します。署名正規化上限4は維持し、未対応署名を参照方式へ降格しません。実サーバー互換性は未検証です。詳細は QUESTION-DESIGN.md（docs内）を参照してください。

## Actor Deleteの段階処理（v15）

承認済みの契約により、Actor Deleteだけはreceipt・恒久遮断・対象世代と宛先を拘束したSQLite取消指示のcommit後に202を返す。個別Undo配送行は後続のbounded Txで展開する。通常Activityの202条件とHTTP410の原子性は維持する。詳細は[段階処理の契約と制限](docs/ACTOR-DELETE-STAGING.md)を参照。実測・レビューが完了するまでは公開前ゲートを達成済みとしない。

ローカル検証：Linux実Redisのunit/race各417成功・skip0、CI4件成功。100万件合成のSQLite受付は原本1.359ms/参照16.570ms、後続整理は保守API連続実行で694.074秒/913.446秒。各1回で全HTTP・通常OutboxのSLOではない。[公開前検証報告](docs/ACTOR-DELETE-STAGING-REVIEW.md)を参照。
