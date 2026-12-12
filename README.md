<p align="center">
  <img src="logo.png" alt="FediSpan logo" width="210">
</p>

# FediSpan

**Bridging the Fediverse.**

Go製の招待制ActivityPubリレーです。

**開発中のため、正式公開・公開リレー運用は保留です。** [公開ゲート](docs/RELEASE-GATES.md)を確認してください。

現行DBはSQLite v20です。第9次追加修正の実測結果・未達は[検証報告](docs/REVIEW9-REPORT.md)を参照してください。

## 必要環境

Go 1.27.4以上、Redis 7以上、HTTPSリバースプロキシ、SQLite用のローカルディスクが必要です。対象OSはLinux / FreeBSDです。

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

[設定例](config.example.json)・[外部通信プロキシ](docs/OUTBOUND-PROXY.md)・[保持と容量](docs/RETENTION.md)・[文書一覧](docs/README.md)

ライセンス: [MIT](LICENSE)
