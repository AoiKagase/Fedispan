# 第16次　相互購読の実装・受入記録

2026-12-12　[詳細設計](REVIEW16-DESIGN.md)の新規SQLite v23、相互成立後の送信、24時間の応答期限を採用。現行の[公開判定](RELEASE-GATES.md)では案内公開、限定接続、一般公開を別に扱う。実サーバーの協力依頼・外部公開は未実施。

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

同一ホストで複数人や方式の併用は不可。過去の相互契約ホストを片方向に戻したり、別Actor・別モードに変更したりする運用は提供しない。現役契約と設定が不一致なら起動を拒否する。除外には[招待除外手順](REVIEW10-OPERATIONS.md)を使う。既存の署名、原本検証、同一ホストInbox、通信遮断、プロキシ制限は維持する。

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

## 検証と残課題

[Storeの世代・権限試験](../internal/store/mutual_test.go)、[キュー・容量](../internal/store/enqueue_mutual_test.go)、[署名付き受信](../internal/relay/mutual_test.go)を参照。独立レビューでは、本人以外の未知取消、Retryによる初回期限の延長、古い打切り確認画面を修正。再確認で判明した投稿歴ゼロの解除中本人削除も、既知の契約と通信遮断を照合して逆Undoを停止する。実配送中のHTTP処理順や相手側の反映は保証しない。

7実装ごとの必要モードと実際の購読成立、対象版での相互編集・削除、実プロキシ、FreeBSD実機、長時間負荷は未確認。案内公開の外部経路と遮断の証跡も未取得。相互購読を必須とする相手の運用招待は保留。

## 判定根拠

[178項目](REVIEW12-CHECKLIST.md)のうち140件がローカル合格、38件が実機確認待ち。026〜036は実装内の条件で合格。025は相手の版・設定で必要性を確認するため実機待ち。独立レビューで指摘された全項目の修正を再確認した。

Linuxの隔離Redisを使った全体試験は通常・raceともに各727件合格、失敗0、スキップ14。対象を絞ったraceも23件合格。さらに[Redis交換試験](../internal/mkqadapter/mutual_redis_test.go)を追加し、通常とraceで各1件合格。別の空のRedisと再オープンしたSQLiteでqueuedの逆Followを復旧し、模擬Inboxへの署名付きPOSTが同じIDで1回だけ行われ、202の後もawaitingを保つことを確認した。照合猶予は試験DBの時刻だけを変更して経過させた。全体試験と追加試験の合計は通常・race各728件合格。実際の障害時にHTTPの重複が起きないことを保証する試験ではない。

Linux・FreeBSD amd64のCGO無効ビルド、go vet、go mod tidy -diff、go mod verify、govulncheck、gofmtと空白検査は合格。FreeBSD上の実行、Windowsのraceは今回の検証に含めていない。

## 追加修正1　相互契約の終了と再試行

[詳細設計](REVIEW16-FIX1-DESIGN.md)を実装。署名付き応答のfragmentを保持する。逆Undoの満杯時Retryはclosingの当該世代だけに限定し、実数に加算する。予約行の取消を同期差分または段階処理トリガーで計上する。HTTP 410とActor Deleteも対象。既存DBの過去件数は再計算しない。

通常除外でclosingを自動終了する従来の扱いを廃止した。既存abandonの条件は維持し、再招待できない場合だけ別の[停止中の例外操作](REVIEW10-OPERATIONS.md)を用いる。独立レビューを受け、実数上限、同一世代の同時Retry、Reject確定、WALの有無の検査を追加。固定版Mastodonの応答ID形式を参照したローカル検証であり、実サーバーでの成立は未確認。
