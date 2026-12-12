<p align="center">
  <img src="logo.png" alt="FediSpan logo" width="210">
</p>

# FediSpan

**Bridging the Fediverse.**

Go製の招待制ActivityPubリレーです。

**開発中ソースは公開済みです。限定招待運用はP0修正とステージング受入合格が条件で、不特定多数の公開リレー運用は不可です。** [公開ゲート](docs/RELEASE-GATES.md)を確認してください。

現行DBはSQLite v21、mkq v1.8.0、Go 1.27.5以上です。第10次の修正・検証と未達は[検証報告](docs/REVIEW10-REPORT.md)、除外CLIと停止/受入手順は[運用準備](docs/REVIEW10-OPERATIONS.md)を参照してください。

## 必要環境

Go 1.27.5以上、Redis 7以上、HTTPSリバースプロキシ、SQLite用のローカルディスクが必要です。対象OSはLinux / FreeBSDです。

**招待設定の変更**　誤記による参加終了を防ぐため、設定変更の前後に停止中の `check-invitations` で確認します。起動時は招待外の参加者を検出すると停止します。除外は `exclude-uninvited <host> ...` で全対象を明示したときに確定します。中断時は [再開手順](docs/REVIEW10-OPERATIONS.md) を確認してください。

## ビルドと起動

リポジトリのルートで実行します。

```sh
go mod download
CGO_ENABLED=0 go build -trimpath -o fedispan ./cmd/fedispan
cp config.example.json config.json
```

`config.json`の`base_url`、`allowed_hosts`、`redis_addr`、`data_dir`を設定します。`allowed_hosts`は初期状態で全拒否、参加承認は手動です。データ領域は所有者だけがアクセスできるようにしてください。本番用の設定・データはソース管理の対象外へ配置します。

```sh
./fedispan -config config.json init
./fedispan -config config.json serve
```

HTTPSリバースプロキシでHost・リクエストURIを保持してください。サービス設定例は[Nginx](deploy/nginx/fedispan.conf)、[systemd](deploy/systemd/fedispan.service)、[FreeBSD rc.d](deploy/freebsd/fedispan)を参照してください。

## 認証と参加承認

Redis認証は`FEDISPAN_REDIS_PASSWORD`で供給します。複数インスタンスでは`redis_prefix`を一意にしてください。

管理画面`/admin`は`FEDISPAN_ADMIN_PASSWORD_HASH`を設定すると有効になります。秘密管理手段から`FEDISPAN_ADMIN_PASSWORD`を供給して`./fedispan hash-password`を実行し、生成したハッシュを同じ手段で保管・注入してください。秘密値をソース・コマンド引数・履歴・ログへ保存しないでください。

参加元へ案内するハンドルは`handler@<PUBLIC_HOST>`です。方式別の接続先は[参加方法](docs/ACTIVITYPUB-COMPATIBILITY.md)を参照し、許可した参加元を管理画面で承認してください。

CLIで管理する場合はサービスを停止してから実行します。

```sh
./fedispan -config config.json members
./fedispan -config config.json approve https://remote.example/actor
```

## 更新とバックアップ

更新前にサービスを停止し、DB・Actor鍵・設定を一組で保全します。

```sh
./fedispan -config config.json backup <BACKUP_DIR_OUTSIDE_REPOSITORY>
```

復元は`data_dir`を新しい領域にした設定で行い、空の専用Redis / prefixを使います。

```sh
./fedispan -config <RESTORE_CONFIG_OUTSIDE_REPOSITORY> restore <BACKUP_DIR_OUTSIDE_REPOSITORY>
```

`base_url`とActor鍵を維持してください。更新後のDBを旧バイナリで開かず、旧版へ戻す場合は更新前のバックアップから復元します。

## 詳しい設定

運用段階は0: 隔離ステージング、1: 招待2〜5ホスト、2: 招待10〜100ホスト、3: 公開リレー不可です。段階1はP0修正と実サーバーの受入試験合格を条件とし、ソース公開の可否とは分けます。

緊急停止は「OSでegress遮断→リバースプロキシの連合受付を503→サービス停止→停止確認→リポジトリ外へ保全→明示的な再開」の順です。`allowed_hosts: []`やRedis FLUSHALLで代替しません。[OS別手順・招待除外CLI・機能15/障害9項目の受入試験](docs/REVIEW10-OPERATIONS.md)を参照してください。

[設定例](config.example.json)・[外部通信プロキシ](docs/OUTBOUND-PROXY.md)・[保持と容量](docs/RETENTION.md)・[文書一覧](docs/README.md)

ライセンス: [MIT](LICENSE)
