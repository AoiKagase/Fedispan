<p align="center">
  <img src="logo.png" alt="FediSpan logo" width="210">
</p>

# FediSpan

**Bridging the Fediverse.**

Go製の招待制ActivityPubリレーです。mkqとRedisを配送キューに使い、SQLiteの配送台帳を正本として受信・配送・取消を管理します。Linux / FreeBSDでのネイティブ稼働を目指しています。

**開発中：正式公開・公開リレー運用は保留です。** 現行スキーマはSQLite v19、mkqはv1.7.0（公式`AddBulk`）、アプリ側の投入契約は`EnqueueBatch`です。実サーバー相互接続・外部プロキシのIP秘匿・FreeBSD実機・長時間負荷は未検証です。残る条件は[公開ゲート](docs/RELEASE-GATES.md)を参照してください。

[第8次レビュー](docs/REVIEW8-REPORT.md)では、監視障害とRedisから独立したローカル保守、保存Job破損の隔離、Actor Delete候補の重複保持抑止、承認済みの大規模参加解除の段階処理を追加しました。解除直後から旧Followの配送を禁止し、物理取消と最終件数は後続で確定します。

[第9次レビュー対応](docs/REVIEW9-REPORT.md)では同版Updateの旧送信元世代を分離し、宛先ごとの投入予約と未展開Undo台帳を追加しました。投入窓と7日配送期限のSQLite保守は一体で運用します。同期Undo経路の容量制限迂回など、報告のみの課題と検証中の項目は同報告を参照してください。

バージョンは`0.1.0-dev`。正本は`internal/version/version.go`、モジュール名は所有者確定まで`example.com/fedispan`です。

## 主な機能

- Service Actor、WebFinger、NodeInfo、Inbox / Outbox、ヘルスチェック。招待先のFollow、管理者承認、Accept/Reject、Undo Follow、Block/opt-out。
- 明示PublicのNote・限定Question、一般ユーザーのAnnounce、本人のUpdate/Delete・Undo Announce。独立検証済み公開原本の共有保存とバイト不変転送、原本署名なしの限定的な参照配送。
- Legacy / 限定RFC 9421 HTTP署名、RsaSignature2017 / eddsa-jcs-2022の限定原本検証。HTTPS、SSRF/DNS固定、Digest、サイズ・正規化上限を維持。
- SQLite Transactional Outbox、世代付き再投入、ドメイン別サーキットブレーカー、Drain、バックアップ／復元。HTTP 410の参加世代照合とActor Deleteの永続段階処理。
- 認証付き管理画面・metrics、同意制の公開ステータス、HTTP/HTTPS CONNECT・SOCKS5の外部通信プロキシ。

対応範囲・取消権限・署名の制限は[ライフサイクル](docs/LIFECYCLE.md)、実装の一覧は[実装状況](docs/IMPLEMENTATION.md)を参照してください。HTTP 2xxは相手側の編集・削除反映を保証しません。配送はat-least-onceです。

## 必要環境

Go 1.27.4以上、Redis 7以上、HTTPSリバースプロキシ、SQLite用ローカルディスクが必要です。SQLiteにはCGO不要の`modernc.org/sqlite`を使用します。Linux / FreeBSD amd64のクロスビルドと、実機での運用確認は区別します。Valkey・Windowsネイティブ運用は未検証です。

## 開発環境で起動する

```sh
cp config.example.json config.json
# base_urlとallowed_hostsを編集し、専用Redisを用意する
go mod download
go test ./...
go vet ./...
CGO_ENABLED=0 go build -trimpath -o fedispan ./cmd/fedispan
./fedispan -config config.json init
./fedispan -config config.json serve
```

`allowed_hosts`の初期値は空（全拒否）、`auto_approve`はfalseです。意図したテスト先だけを許可してください。データディレクトリはUnixでは所有者だけがアクセスできる権限にします。SSRF対策を無効化せず、実相互接続と運用検証が済むまでは外部公開しないでください。

Redisの認証は`FEDISPAN_REDIS_PASSWORD`で供給します。`redis_prefix`の既定値は`fedispan`で、複数インスタンスでは一意にしてください。設定例は[Redis](deploy/redis.conf.example)、[Nginx](deploy/nginx/fedispan.conf)、[systemd](deploy/systemd/fedispan.service)、[FreeBSD rc.d](deploy/freebsd/fedispan)を参照してください。リバースプロキシでHost・リクエストURIを書き換えないでください。

## 参加と管理

正規ハンドルは`handler@<PUBLIC_HOST>`です。旧`fedispan` / `relay`もWebFingerエイリアスとして受理します。Actor ID・base_url・署名鍵はハンドル変更で再生成しません。

| 参加元の方式 | 入力先の例 |
| --- | --- |
| Mastodon 5.0以降 | `handler@fedispan.example.org` |
| 旧Mastodon / Misskey | `https://fedispan.example.org/inbox` |
| Pleroma / Akkoma | `https://fedispan.example.org/actor` |

上表は記録済みの資料・ソース調査に基づく入力案内です。実接続の成功を示すものではありません。[互換性と実機検証手順](docs/ACTIVITYPUB-COMPATIBILITY.md)を参照してください。

`/admin`は`FEDISPAN_ADMIN_PASSWORD_HASH`にArgon2idハッシュを渡した場合のみ有効です。秘密管理手段から`FEDISPAN_ADMIN_PASSWORD`を供給し、`fedispan hash-password`の出力を同じ手段で保管・注入します。値をソース・引数・履歴・ログへ保存しないでください。管理操作は同一OriginとCSRFトークンが必須です。セッションは最大8時間・無操作1時間で失効します。

CLIは排他ロックを取るため、サービス停止中に使います。稼働中の操作は認証付き管理画面で行います。

```sh
./fedispan -config config.json members
./fedispan -config config.json approve https://remote.example/actor
./fedispan -config config.json deliveries dead
./fedispan -config config.json retry DELIVERY_ID
./fedispan -config config.json suspend https://remote.example/actor
./fedispan -config config.json unblock https://remote.example/actor
```

`unblock`は管理者の通信遮断だけを解除します。承認・opt-out・リモートBlock・取消済み配送は戻さず、新しいFollowと管理者承認が必要です。HTTP 410後の再参加も同様です。

## 外部通信プロキシ

`outbound_proxy`省略時は直接接続、有効時の既定範囲は`all`です。`delivery`は配送POSTだけを対象とし、取得通信では送信元IPが露出し得ます。configの`username` / `password`または`FEDISPAN_PROXY_USERNAME` / `FEDISPAN_PROXY_PASSWORD`を完全なペアで指定し、環境変数を優先します。部分指定・空の環境変数・URL内認証は拒否します。

障害時の直接接続への切替は行いません。原因不明のCONNECT応答は共有障害や宛先HTTPへ読み替えず、CONNECT 410で参加解除しません。設定・障害分類・実環境の制限は[外部通信プロキシ](docs/OUTBOUND-PROXY.md)を参照してください。

## バックアップと更新

更新前にサービスを停止し、DB・Actor鍵・base_url・manifestを一組で保全します。

```sh
fedispan -config config.json backup <BACKUP_DIRECTORY>
# 復元用設定のdata_dirを新しい領域へ変更する
fedispan -config restore.json restore <BACKUP_DIRECTORY>
```

復元は新規ディレクトリへ行い、空の専用Redis / prefixでSQLiteからの再投入を確認します。base_urlと鍵は維持し、バックアップ原本を上書きしません。v19 DBを旧バイナリで開かず、rollbackは停止時の旧バックアップから復元してください。

`audit-ownership`は旧DBも移行しない読み取り専用集計です。未検証の旧所有権は隔離し、自動修復・再割当て・隔離解除は行いません。削除Actor URIの自動復活も未対応です。

公開原本の保持は`original_retention_hours`（既定24、1〜168時間）、終端配送は`terminal_retention_days`（既定30日）、receiptは`receipt_retention_days`（既定90日）です。安全性台帳は本文と一緒に消しません。保持設定はディスク容量の絶対上限ではなく、消去はWAL・バックアップ・SSDの物理消去を保証しません。詳細は[保持と容量](docs/RETENTION.md)、[移行手順](docs/LIFECYCLE.md#migration-and-rollback)を参照してください。

## 検証

```sh
go test ./...
go test -race ./...
go vet ./...
govulncheck ./...
# 本番と分離した、使い捨てRedis専用
FEDISPAN_TEST_REDIS_ADDR=127.0.0.1:6379 go test ./internal/mkqadapter -v
FEDISPAN_TEST_REDIS_SERVER=redis-server go test ./internal/mkqadapter -run TestRedisRestartRecovery -v
make linux
make freebsd
```

実行環境・対象ソース・skipを含む結果は[検証記録](docs/VALIDATION.md)を参照してください。過去のテスト・CI成功を後続ソースや実機の成功へ読み替えません。

## ドキュメント

[文書一覧](docs/README.md)から、現行仕様・運用手順・未達ゲート・過去レビューを参照できます。設計は[DESIGN](docs/DESIGN.md)、Activityの契約は[LIFECYCLE](docs/LIFECYCLE.md)、公開判定は[RELEASE-GATES](docs/RELEASE-GATES.md)を正本とします。

| ディレクトリ | 役割 |
| --- | --- |
| `cmd/fedispan` | CLI・設定・起動終了・バックアップ |
| `internal/federation` / `internal/relay` | ActivityPub・署名・通信保護・受信配送 |
| `internal/store` | SQLite台帳・参加世代・Transactional Outbox |
| `internal/jobqueue` / `internal/mkqadapter` | バッチ契約・mkq公式APIとの接続 |
| `internal/webui` / `internal/telemetry` | 認証付き管理・公開表示・計測 |

製品ライセンスは[MIT](LICENSE)です。正式モジュール名・脆弱性報告窓口は所有者判断待ちです。依存ライブラリの条件と配布前の確認範囲は[公開準備](docs/RELEASE-PREPARATION.md)に記録しています。

## 第7次レビュー

現行SQLiteはv17です。軽量監視の継続、台帳集計の失敗・鮮度表示、Actor Deleteの実形状GCと世代別通知結果、配送確定時の局所清掃、原本期限保守、宛先別の曖昧CONNECT待機、公開同意の再確認を実装しました。
[報告](docs/REVIEW7-REPORT.md)と[公開ゲート](docs/RELEASE-GATES.md)を参照してください。ソフトウェア正式公開・公開リレー運用は引き続き保留です。相互接続・外部プロキシIP秘匿・FreeBSD実機・長時間負荷を単体試験で代替しません。
