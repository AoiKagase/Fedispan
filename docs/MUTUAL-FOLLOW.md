# 相互購読の設定と解除

逆Followの初回試行から応答期限は24時間です。相手側での購読成立を確認してから運用してください。

## 初期化と設定

1. 旧データと署名鍵を保全し、未使用のデータ領域と専用キューで開始する。既存のActorを継続するときは鍵を先に安全に配置する。v22以前のDBやバックアップを開く移行処理はない。
2. 案内公開は `discovery` を使い、allowed_hosts と mutual_peers をともに空にし、auto_approve を無効にする。外部HTTPS、許可経路、外向き遮断を実環境で確認する。
3. 隔離試験の合意後に限り、通常の設定へ以下の断片を組み込む。例は専用アカウント1件。設定を省略すると従来の片方向方式を使う。

```json
{
  "allowed_hosts": ["peer.example"],
  "auto_approve": false,
  "mutual_peers": [
    {
      "actor": "https://peer.example/users/relay-test",
      "mode": "mutual_account",
      "incoming_target": "actor"
    }
  ]
}
```

|設定|権限と制約|
|---|---|
|mutual_account|PersonまたはServiceの本人に限定。本人の公開投稿と許可済み種別の再投稿だけ。サーバー代表として掲載しない。Mitra試験の候補だが、相手の署名・Actor型・再投稿形式次第で拒否する|
|mutual_server|サーバー代表と個別確認したServiceまたはApplicationのみ。受信対象はactorまたはpublicから1つ指定。承認はホスト単位の権限を伴う|

同一ホストで複数人や方式の併用は不可。過去の相互契約ホストを片方向に戻したり、別Actor・別モードに変更したりする運用は提供しない。現役契約と設定が不一致なら起動を拒否する。除外には[招待除外手順](OPERATIONS.md)を使う。既存の署名、原本検証、同一ホストInbox、通信遮断、プロキシ制限は維持する。

## 操作と障害時の判断

認証済み管理画面で対象Actor、Inbox、Follow対象、モード、受信Follow IDを照合し承認する。自動承認は適用されない。管理POSTの既存サイズ制限を超える場合はサービスを停止し、データロックを取得できる状態でCLIを使う。以下は引数の並びを示す。値は管理記録から取得し、公開ログに貼らない。

```text
fedispan -config <CONFIG> mutual status
fedispan -config <CONFIG> mutual approve <ACTOR> <INBOX> <TARGET> <MODE> <FOLLOW_ID>
fedispan -config <CONFIG> mutual reject <ACTOR> <INBOX> <TARGET> <MODE> <FOLLOW_ID>
fedispan -config <CONFIG> mutual end <ACTOR> <INBOX> <TARGET> <MODE> <FOLLOW_ID> <REVERSE_ID>
fedispan -config <CONFIG> mutual retry <DELIVERY_ID> <GENERATION> <FOLLOW_ID> <REVERSE_ID>
fedispan -config <CONFIG> mutual abandon <ACTOR> <INBOX> <TARGET> <MODE> <FOLLOW_ID> <REVERSE_ID> <UNDO_GENERATION>
```

|状態|処置|
|---|---|
|waiting_accept / ready|承認時にAccept・逆Follow・解除用Undoの3枠を確保。AcceptのHTTP成功後に逆Followを送る。初回試行までの上限は作成から7日。Retryで延長しない|
|awaiting|逆Followの初回試行から24時間。HTTP 2xxだけでは開通しない。deadは期限内に現世代でRetry。逆ID未発行のReject再試行だけは末尾に `-` を指定|
|accepted|認証済み応答を記録。通常配送は以後の新着だけ。受信は管理承認後の既存条件で継続。相手側の購読・表示は別途確認|
|closing|再参加を止め、進行中の旧送信終了後に逆Undoを送る。失敗時はRetry。相手側の解除を個別確認した場合だけ現行UndoGenerationでabandon。打切りは遠隔成功を表さない|
|closed|拒否、解除完了、遮断、削除など。再参加は新Followと承認が必要。遮断やActor削除を上書きしない|



解除時は[相互購読の終了手順](OPERATIONS.md#相互購読先を招待から外す場合)に従ってください。逆Undoの再試行には解除中の契約と同じ配送世代を指定します。
