# Friendica 互換 Actor（試験運用）

通常の `/actor` と専用の `/friendica/actor` は別の署名主体です。既存参加者の設定変更、再承認、DB移行は不要です。新規参加によって投稿の共有先とキューの負荷は増えます。実サーバーとの購読成立や表示は未確認です。

## 停止中の導入

1. サービスを止め、現行の `backup` でSQLiteと鍵を退避します。更新後はまず機能無効で既存の登録・配送を確認します。
2. 再度停止して既存JSON設定に以下の項目を追加します。例示のホストは既存の `allowed_hosts` に追加し、既存招待を残します。相手のシステムActorの正規IDは運営者に確認してください。個人アカウント、既存の通常参加先、`mutual_peers` のホストは指定できません。
3. `fedispan -config config.json init-friendica` を実行します。初回はデータディレクトリに専用鍵を生成し、SQLite v23の既存metadataに公開鍵の指紋を登録します。再実行は登録済みの鍵を照合します。初期化前には専用鍵の同名ファイルを置かないでください。
4. 専用鍵を含む新しいバックアップを作成し、`check-invitations` を実行してから `serve` を開始します。`discovery` では利用できません。
5. HTTPSで専用Actorを取得できることを確認し、相手管理者に登録URLを伝えます。Follow到着後、相手ActorとInboxを確認して手動承認します。

```json
{
  "friendica_relay": {
    "enabled": true,
    "peers": [
      {"host": "friend.example", "actor": "https://friend.example/friendica"}
    ]
  }
}
```

相手管理者が実行する登録例です。

```sh
bin/console relay add https://relay.example/friendica/actor
```

## 互換性と認可

- 専用のServiceはfollowers・followingを省略し、discoverableをfalseにします。既存ActorとWebFinger互換別名は維持します。専用ハンドルは `friendica-relay@relay.example` です。
- リバースプロキシでは `/friendica/actor`、`/friendica/outbox`、`/friendica/activities/{id}` のGETと `/friendica/inbox` のGET・POSTを同じHost・パスで転送します。Inboxには既存と同じサイズ・頻度制限を適用します。
- 参加操作は招待済みの指定ActorによるHTTP署名を要求します。Followは専用Actor宛のServiceまたはApplicationだけを受け付けます。Public宛Follow、個人による参加操作、通常Inboxとの混用は拒否します。
- 承認後は同じホストのPersonが本人の鍵で署名した投稿も既存の著者・公開範囲・原本検証に通します。個人の署名で別の著者を代行できません。退会後の取消は本人の過去履歴に対する既存の認可を適用します。
- 片方向のFollow契約です。逆Followを自動生成しません。送信先になるのは現在のAcceptがsentになった後の新着からです。受信は従来の参加資格と原本検証に従います。Friendica側の投稿送信と表示は別途実測します。
- 署名対象のContent-Lengthは実測した本文長と一致させます。Friendicaの固定JSON-LD定義だけを追加し、任意の再定義、署名不一致、非公開投稿を許可しません。第三者原本は変更しません。専用の自前Announce・Undoは専用IDで生成します。

## 停止・復旧

相手の解除と登録停止を先に依頼します。必要に応じて管理者が参加を停止します。専用参加がpendingまたはapprovedの間と、専用宛のpending・queued配送が残る間は設定から外せません。取消と配送の処理を完了させてから停止し、設定を無効にします。通常Actorへの参加先の自動変更はありません。

無効化後も専用鍵と履歴を保持し、バックアップと復元は対応版で行います。鍵の紛失・不一致時は対応するDBと鍵を一緒に復元します。旧バイナリは専用署名を選べないため、専用配送の再試行が可能なDBに対して使用しないでください。導入前のバックアップへの巻き戻しはその後の履歴を失うため、自動実行しません。
