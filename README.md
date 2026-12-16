<p align="center">
  <img src="logo.png" alt="FediSpan" width="360">
</p>

# FediSpan

**Bridging the Fediverse.**

FediSpan は Go 製の手動承認制 ActivityPub リレーです。許可したサーバー間で公開投稿を中継します。配送状況は SQLite に記録し、Redis と mkq で配送を処理します。

**開発中・一般運用は未承認です。** ソースは公開済みです。案内公開後、合意した協力先ごとに[ActivityPubの接続・配送・取消](docs/OPERATIONS.md#限定接続試験)を確認します。性能試験は継続課題です。

[既知の制限](docs/LIMITATIONS.md) · [運用手順](docs/OPERATIONS.md) · [構成とデータフロー](docs/ARCHITECTURE.md) · [文書一覧](docs/README.md)

## 動作環境

| 項目 | 要件 |
| --- | --- |
| OS・ビルド | Linux / FreeBSD、Go 1.27.5 以上 |
| データ | SQLite v23 用のローカルディスク、Redis 7 以上、専用のキュー名前空間 |
| 通信 | HTTPS リバースプロキシ。元の Host とリクエスト URI を保持 |

## 隔離環境で試す

リポジトリのルートでビルドします。

```sh
go mod download
CGO_ENABLED=0 go build -trimpath -o fedispan ./cmd/fedispan
cp config.example.json config.json
```

[設定例](config.example.json)をもとに `base_url`、`listen`、`data_dir`、`redis_addr`、`redis_prefix` を環境に合わせます。データ領域は所有者だけがアクセスできるようにします。設定と秘密情報はソース管理から除外してください。

初回は新規 DB を使います。旧版 DB の移行と旧版バックアップの復元には対応していません。既存の Actor を引き継ぐ場合は、初期化前に元の署名鍵を保全し、同じ `base_url` と鍵を使ってください。

```sh
./fedispan -config config.json init
./fedispan -config config.json check-invitations
```

### 起動方法を選ぶ

| 目的 | 起動コマンド | 動作 |
| --- | --- | --- |
| 案内・探索の確認 | `./fedispan -config config.json discovery` | 案内と探索用の GET / HEAD のみ。Inbox、管理画面、Redis、配送処理は起動しません。 |
| 招待制の連合試験 | `./fedispan -config config.json serve` | 指定した参加先との受信・配送を処理します。 |

案内用には数値ループバックで待ち受け、`allowed_hosts` と `mutual_peers` を空、`auto_approve` を無効にします。[案内専用の入口](deploy/nginx/discovery-only.inc)と[通常用の入口](deploy/nginx/fedispan.conf)は分けてください。通常用の例は管理経路も転送します。限定接続では管理・監視を外部から遮断し、切り替える前に稼働中のプロセスを停止します。

サービス設定例は [systemd](deploy/systemd/fedispan.service) と [FreeBSD rc.d](deploy/freebsd/fedispan) を参照してください。

## 参加と配送

参加先に案内するハンドルは `handler@<PUBLIC_HOST>` です。接続方式は[7実装の比較](docs/ACTIVITYPUB-COMPATIBILITY.md)と[相互購読の設定](docs/MUTUAL-FOLLOW.md)で確認してください。Mitra を含む実サーバーとの互換性は未確認です。

既定の `participation_policy` は `invite_only` です。事前登録なしで参加申請を受け、管理画面で個別に承認・却下するには [手動承認の設定](docs/OPERATIONS.md#事前招待なしで参加申請を受ける) に従って `manual_approval` に切り替えます。どちらも自動承認はできません。

- **片方向**　管理者の承認後、登録 Inbox への Accept の HTTP 成功を記録してから、新着投稿を配送します。
- **相互購読**　`mutual_peers` で指定した相手には、逆 Follow に対する署名付き Accept も必要です。
- **招待の解除**　相互購読先は `mutual end` で解除を開始し、逆 Undo の完了を確認してから設定を外します。招待外に `closing` が残ると起動と通常除外を拒否します。

配送開始前の投稿は後から送りません。HTTP 成功後も、相手側での購読成立や投稿の反映は別途確認してください。

## 管理画面と参加承認

Redis 認証には `FEDISPAN_REDIS_PASSWORD` を使います。複数のインスタンスで Redis を共有する場合は、インスタンスごとに異なる `redis_prefix` を指定してください。

公開画面・管理画面の日時とグラフは日本標準時（JST、UTC+09:00）で表示します。アプリケーションログにも `+09:00` が付きます。サーバーのタイムゾーン設定は不要です。[時刻表示の検証](docs/VALIDATION.md)

管理画面`/admin`は`FEDISPAN_ADMIN_PASSWORD_HASH`を設定すると有効になります。秘密管理手段から`FEDISPAN_ADMIN_PASSWORD`を供給して`./fedispan hash-password`を実行し、生成したハッシュを同じ手段で保管・注入してください。秘密値をソース・コマンド引数・履歴・ログへ保存しないでください。

片方向の参加を CLI で承認する場合はサービスを停止してから実行します。

```sh
./fedispan -config config.json members
./fedispan -config config.json approve https://remote.example/actor
```

### 参加サーバーのアイコン

公開一覧では NodeInfo の `metadata.iconUrl`、未指定なら Mastodon の `/api/v2/instance` または Misskey の `/api/meta` から画像を探します。取得できない場合は参加 Actor の画像を試し、最後まで画像がなければホスト名の頭文字を表示します。

Friendica、Iceshrimp.NET、Misskey では通常の取得で画像が得られない場合、トップページの先頭 256 KiB 以内で指定された同一ホストのタッチ用アイコンかサイトアイコンを1枚だけ試します。タッチ用アイコンは通常画像と絵柄が異なることがあります。

参加サーバーが指定した画像は、CDN など別ホストの HTTPS URL でも取得できます。リレーが通常の取得経路で接続先を検査し、Cookie を送らず、リダイレクトを追わずに取得します。閲覧者には自サイトから再エンコードした PNG を配信します。入力はPNG・JPEG・GIF、256 KiB 以下、縦横各 512 px 以下に制限します。画像がない場合は1時間後、取得済みなら24時間後から更新対象になります。起動10秒後から各回最大4件を処理し、処理終了の5分後に次の確認を行います。

招待用の nginx 設定例を導入済みの場合は `deploy/nginx/invitation-only.inc` の画像・CSS・JavaScript の許可パスも反映してください。ログの `server icon unavailable` の `reason` で取得失敗の種類を確認できます。実サーバーでの表示は未検証です。

## 更新とバックアップ

更新前にサービスを停止し、DB・Actor 鍵・設定を一組で保全します。以下の `BACKUP_DIR` と `RESTORE_CONFIG` にはリポジトリ外のバックアップ先と復元用設定ファイルのパスを指定してください。

```sh
./fedispan -config config.json backup "${BACKUP_DIR:?}"
```

復元は`data_dir`を新しい領域にした設定で行い、空の専用Redis / prefixを使います。

```sh
./fedispan -config "${RESTORE_CONFIG:?}" restore "${BACKUP_DIR:?}"
```

`base_url`とActor鍵を維持してください。更新後のDBを旧バイナリで開かず、旧版へ戻す場合は旧バイナリと対応する更新前のバックアップを別領域で使用します。

## 運用資料

[Friendica 互換 Actor](docs/FRIENDICA.md) は既定で無効です。有効にすると `manual_approval` では事前登録なしで参加申請を受け付け、`invite_only` では指定した招待先だけを受け付けます。いずれも手動承認が必要です。既存の購読・鍵・SQLite v23を維持します。実サーバーでの購読と投稿反映は未確認です。検証範囲は[検証記録](docs/VALIDATION.md)を参照してください。

Friendica 2026.05 と 2026.08-rc の固定JSON-LD定義に対応しています。従来は各形式のFollowが署名検証前にHTTP 400となることをローカルで再現しました。更新後は鍵を再生成せず、未登録の場合のみ参加申請を再送してください。再発時は専用Inboxの[診断ログ](docs/VALIDATION.md#friendica-202608-rc)を確認してください。

- [招待の変更・緊急停止・障害復旧](docs/OPERATIONS.md)
- [外部通信プロキシ](docs/OUTBOUND-PROXY.md)と[データの保持・容量](docs/RETENTION.md)
- [対応範囲と未検証事項](docs/LIMITATIONS.md)・[トラブルシューティング](docs/TROUBLESHOOTING.md)

脆弱性は公開 Issue に書かず、[非公開の報告手順](SECURITY.md)に従ってください。

[MIT ライセンス](LICENSE)


## 管理画面の構成と確認手順

認証後の `/admin` では配送失敗と承認待ちから該当一覧を開けます。「参加サーバー」で参加状態を絞り込み、詳細で通常配送の可否、公開掲載、相互購読の状態を確認できます。操作の確定前に対象と影響を確認してください。復旧画面は停止後に端末で実行する手順を案内します。

## 公開ステータスの見方

先頭にリレーの状態と最終観測時刻を表示します。過去24時間の推移は「配送」「受信」「滞留」「平均配送時間」で切り替えられます。未計測の時間帯は「時間別の集計を見る」で確認できます。

参加サーバーの「アカウント登録」は各サーバーでの新規登録の可否です。リレーへの参加条件と設定値は、ページ上部の「参加方法」から確認できます。
