# 初期設定

任意の `friendica_relay` は既定で無効です。`manual_approval` では `friendica_relay.enabled` を有効にして専用鍵を初期化すると、招待や `peers` の事前登録なしで申請を受け付けます。`invite_only` では両方の登録が必要です。[設定例と鍵の初期化手順](FRIENDICA.md)を参照してください。

[設定例](../config.example.json)をコピーし、運用値はリポジトリ外で管理します。設定ファイルは起動時に `-config` で指定します。

| 設定 | 確認すること |
| --- | --- |
| `base_url` | 外部から使う正規HTTPS URL。Actor IDと署名鍵を継続して使用します。 |
| `listen` | リバースプロキシからだけ到達できる待受。案内専用では数値ループバックを指定します。 |
| `data_dir` | サービス所有者だけがアクセスできるローカル領域。新規SQLite v23を使用します。 |
| `redis_addr` / `redis_prefix` | serve用のRedis接続先と専用名前空間。認証には `FEDISPAN_REDIS_PASSWORD` を使います。 |
| `participation_policy` | 既定の `invite_only` は事前招待制です。`manual_approval` は未登録ホストの片方向 Follow も管理者の承認待ちにします。[切替手順](OPERATIONS.md#事前招待なしで参加申請を受ける) |
| `allowed_hosts` / `mutual_peers` | 相互購読は両モードでホストと対象 Actor の明示設定が必要です。案内専用では `invite_only` で両方を空配列にします。`auto_approve` は常に false です。 |

[管理者認証](../README.md#管理画面と参加承認)を設定し、管理と監視は公開経路から分離してください。外向き通信を中継する場合は[プロキシの適用範囲と障害時の動作](OUTBOUND-PROXY.md)を確認します。

[案内公開と限定接続](OPERATIONS.md)では設定を分けます。参加先を設定から外す前に、相互購読の解除が完了しているか確認してください。
