# 第16次追加修正1　相互購読の応答・解除・監査

2026-12-12 実装反映。基準は master `0f21c6e`。試験欄は合格条件。実測結果は[検証記録](VALIDATION.md)、変更前の仕様は[第16次設計](REVIEW16-DESIGN.md)を参照。

## 1. 変更範囲

|順序|対象|解消する事象|完了条件|
|---|---|---|---|
|1 R16-01|応答ID|正しい署名でも fragment 付き応答が Store で拒否される|同一オリジンの識別子を原形のまま照合できる|
|2 R16-02|手動Retry|容量満杯で解除が進まない|現契約の逆Undoだけを再投入でき、容量見積りを過少にしない|
|3 R16-03|取消会計|予約した逆Undoが計測開始前に取り消される|同期の差分または段階処理のトリガーで当該イベントに1回計上する|
|4 R16-04|招待除外|遠隔未確認の自動打切りと同一世代の再取消|通常除外では停止し、例外操作は指定1契約に限定する|

F は相手の Follow ID、R はこちらの逆Follow Activity ID、D は逆Undoの配送ID、G は D のジョブ世代。D と逆Undoの Activity ID は別。SQLite v23、既存の表・索引・トリガー・状態・設定を維持する。変更が必要と判明した場合は実装を止めて再設計する。DB移行、既存件数の推測補正、鍵再生成はしない。

片方向、Accept.sent、逆Follow初回試行から24時間、初回未試行の7日、署名・Digest・鍵所有、HTTPS・取得URL・SSRF・プロキシ、通信遮断、個人権限、410の判定は維持する。Redisから契約を復元しない。

## 2. R16-01　受信から永続化まで

1. `internal/relay/inbox_lifecycle.go` の receiveControl まで従来どおり署名と Actor を確認する。Accept / Reject は ReverseReference、Undo は UndoReference と既知Acceptまたは埋込みAcceptの照合を通す。
2. `internal/store/mutual.go` の RespondMutual で `host := federation.ActivityHost(id)` を求め、空または `host != federation.Host(actor)` なら ErrForbidden。ref の空値、種別制限を維持する。Actorには取得用の厳格な Host を使う。
3. fragment を除くのはホスト比較時だけ。receipt、reverse_responses、Undo参照には入力ID全体を渡す。IDを分割して保存したり取得したりしない。同一ID・Actor・種別・参照の再送は既存の冪等処理、同一IDの異なる内容または同じR・種別への別IDは既存の衝突判定を維持する。
4. 正しいR・現役F・Inbox・期限を通過したときだけ状態を変える。期限後の新規応答、旧R、終了後の再送は従来の期限・世代処理を通し、現契約を成立させない。

固定版の [Accept](https://github.com/mastodon/mastodon/blob/a86e3ea2f8f4cdaf5c6bb648703fb8b4c7fc8c9d/app/serializers/activitypub/accept_follow_serializer.rb) と [Reject](https://github.com/mastodon/mastodon/blob/a86e3ea2f8f4cdaf5c6bb648703fb8b4c7fc8c9d/app/serializers/activitypub/reject_follow_serializer.rb) は fragment を使う。[埋込みFollow](https://github.com/mastodon/mastodon/blob/a86e3ea2f8f4cdaf5c6bb648703fb8b4c7fc8c9d/app/serializers/activitypub/follow_serializer.rb) が元のRを保持しないケースは一致と推定しない。実サーバー互換は未確認。

## 3. R16-02　容量上限での逆Undo再試行

変更先は `internal/store/store.go` の retry。手動操作は RetryMutual から受ける。通常Retryの引数省略を相互契約に使わせない。

1. 同一Txで既存のF・R照合、期限、当事者検査を行う。ReverseUndo では F・R が空、G が負なら拒否。Delete / Undo 以外の既存の版検査を保つ。
2. ReverseUndo の場合だけ通常の capacity(1) を保留し、既存の条件付き UPDATE を最終判定に使う。D・G、dead、recipient・F・Inbox、left、契約Actor・mode・target、R、closing、undo_delivery_id=D、通信可を要求する。既存の deliveryPolicySQL を外さず、不足条件をこの分岐に追加する。照合不成立なら更新0件で拒否し容量に触れない。
3. 1件だけ pending、G+1、時刻更新、エラー消去。成功時はTx内で noteControlCapacity(1) を1回実行する。コミット失敗時の過大見積りは既存の再集計で解消する。Redisの旧GはSQLite照合で失効させる。新しいDを作らない。
4. countCapacity の集計対象を維持する。満杯から1件復帰すると一時的に上限を1件超える。複数契約では成功した件数だけ増え、空きが戻るまで通常受付は抑止される。Accept / Reject / ReverseFollow の上限検査、Delete / Undo の既存例外は変更しない。

## 4. R16-03　計測境界

closeReverse が直接取り消すのは予約した逆Undo。逆Followは通常の参加取消側で扱う。実際に pending / queued から cancelled へ変化した行を対象にする。dead、sent、既取消、closingで送信を続けるD、410の原因行は対象外。

|経路|同一Txでの順序|件数の根拠|
|---|---|---|
|lifecycle.go 同期|段階要否判定 → before取得 → closeReverse → terminateEnrollmentTx → イベント|after − before|
|lifecycle.go 段階|状態変更と stageMembershipTx → closeReverse → commit → 既存の分割処理|membership_cancellation_count|
|invitation.go 通常除外|全対象を先に検査 → 各対象の stageMembershipTx → closeReverse(false) → 一括commit|同上。closingは第5節で先に拒否|
|inbox_gone.go 同期・段階|410原因行をdeadにする既存CASを維持。同期は現行順。段階はCAS成功後に stageMembershipTx → closeReverse(false)|同期差分または同上|
|actor_delete.go / actor_delete_staging.go|共通入口の早期closeを移動。同期はbefore取得後かつ参加取消前、段階は snapshotActorCancellation 完了直後にclose|同期差分または actor_cancellation_count|

段階処理で全件COUNTや手動加算を追加しない。スナップショットの上限に既存Dを含め、イベントと指示を作ってから取消する。close失敗は状態・監査・指示を含めてロールバック。通知が必要かつ初回試行済みの場合は同じTx内でclosingにして preserveClosingUndoSQL を効かせる。後続処理はcommit前に開始しない。

同一状態への再操作では新しい参加イベントを作らない。早期returnで遮断・Actor Deleteが必要とするcloseを飛ばさない。Actor未参加時はclose不要。既にleftのActor Deleteでも既存の削除処理を維持する。計数単位はイベント。同じFでも解除後の遮断など独立した未完了指示が重なる場合、各指示の範囲に属する行は各イベントに1回ずつ入る。複数イベントの合計を物理行数として使用しない。

## 5. R16-04　招待から外した契約

### 5.1 判定と表示

`internal/store/invitation_audit.go` の invitationReport で現行Fから reverse_follows とDを LEFT JOIN する。未登録のDをJOINで一覧から消さない。InvitationTarget に比較可能な値型で phase、逆Undo状態、G、F・R・Dの照合情報を持たせる。既存の一覧順・件数・result・終了値を維持する。

招待外のclosingだけに、管理CLIのJSONで `phase`、`undo_state`、`undo_generation`、`follow_id`、`reverse_id`、`undo_delivery_id` を表示する。G=0も省略しない。配送欠損時は状態を unknown、世代を null として操作不可。これらは表示専用。Inbox、本文、認証情報、内部エラーを出さない。識別子は保護した端末で扱い、ログ・公開画面・メトリクスに転記しない。

|状態|許す操作|禁止する操作|
|---|---|---|
|招待外にclosingあり|確認、既存指示だけの --resume、指定契約の強制終了|serve、通常除外の全件。混在する他ホストも部分確定しない|
|招待中のclosing|元の契約設定で配送を再開。deadなら既存Retryまたは遠隔解除確認後の mutual abandon|招待外専用の強制終了|
|招待外のapproved / pending、closingなし|未完了除外がなければ従来の全対象一致で確定|対象の部分指定、重複、古い確認結果|
|leftかつclosed|一覧から外れる。他の対象・未完了除外がなければ check-invitations が ready|同じホストを再指定した除外、取消指示の再発行|

通常除外はデータロック取得後、読み取り専用の inspectInvitations と ValidateTargets で拒否を確定し、store.Open / bindKey より先に戻る。書き込みTx内も現一覧を再取得し同じ検査とレビュー時の一致を要求する。--resume は確定済み allowed_hosts_removed のみを進め、新規除外を行わない。未完了除外がある場合は先に --resume を案内する。

### 5.2 強制終了CLI

```text
fedispan -config <CONFIG> exclude-uninvited --force-abandon-reverse HOST FOLLOW_ID REVERSE_ID UNDO_DELIVERY_ID UNDO_GENERATION
```

再招待が安全上できない場合の例外操作。通常のホスト列、--resume、複数契約との併用を拒否する。Dを明示して世代の取り違えを防ぐ。CLIのみで提供し、管理HTTPに追加しない。

1. `cmd/fedispan/main.go` で専用の引数分岐を通常のホスト検証より前に置く。既存のホスト検証、非空F・R・D、非負10進G、引数個数を検査する。データロック、読み取り専用のv23・identity・署名鍵照合を必須にする。未完了除外あり、招待中、一覧の対象不一致は書き込み前に拒否する。
2. 「相手側にFollowが残る可能性がある」と同義の英語警告を標準エラーに出す。出力失敗なら中止。管理者の明示操作以外から呼び出さない。
3. Store専用Txで招待外、現役の同一ホスト・Actor・F、left、保存契約のmode・target・Inbox、R・closing、D・G、recipient・recipient_follow・Inbox、種別ReverseUndoを再照合する。createReverse と同じ決定的ID生成を共通化し、R・UndoメッセージID・Dを検証する。強制操作コマンド内の読み取り検査時と状態が違えば再確認を要求する。別コマンドの check-invitations から同じGのまま変わった状態は比較できない。
4. pending / queued はD・G・確認時状態を条件に1行だけcancelledにする。deadは終端を維持。欠損・sent・cancelledは拒否。R・F・D・closingを条件に1行だけclosedへ更新し、closed_reason に `admin_force_abandon_unverified_generation_<G>_cancelled_<N>`、updated に時刻を記録する。Nは新規取消なら1、dead維持なら0。どちらの更新も期待件数不一致なら全体を戻す。通常のcloseReverseの冪等な早期成功を流用しない。
5. この終了理由・時刻・F・R・Dを監査記録とする。membership_events.reason はCHECK制約がある。既にleftなので参加イベントも取消指示も増やさない。既存の未完了指示に該当する取消はトリガーだけで計上し、完了済み件数は書き換えない。強制操作単体の新規取消数は終了理由の末尾に `_cancelled_0` または `_cancelled_1` を付けて残す。commit後だけ成功を返し、他ホストの除外や再開処理を連動させない。

再実行はclosing不一致で拒否する。遅延したジョブ・応答は旧D・Gと旧F・Rで現契約を操作できない。送信済みのHTTPを取り消せたとは扱わない。再参加には新Fと管理者承認が必要。

### 5.3 運用の分岐

通常は元の allowed_hosts と mutual_peers の一致する設定を戻し、全体の起動検査を通してから配送を再開する。2xxまたは対象逆Undoの410でclosedを確認し、停止して設定を外す。dead時は世代指定Retry、遠隔解除確認済みなら既存の abandon を使う。再招待できない場合だけ上記CLIを使う。いずれも最後に check-invitations をやり直し、残りの対象だけを通常除外する。ready はローカル起動条件の一つであり、遠隔解除の証明には使わない。

## 6. 回帰試験と判定

各修正は先に旧実装で不具合を再現し、修正後に同じ試験を再実行する。既存の正常系は修正前から成功する対照試験として分ける。

|試験群|入力・障害|観測する結果|
|---|---|---|
|01 署名付きInbox|Accept、Reject、Undo(Accept) の文字列・埋込み、外側と内側のfragment、同一再送、別ID、異なるオリジン、不正署名|HTTP結果とDBの両方。成功時の原形ID、衝突時ErrConflict、拒否時に契約不変、ID取得0回|
|02 容量|実数を上限にして再集計、deadのDを同じGで同時Retry。F/R/D/G、Inbox、状態、遮断を一つずつ変更|成功1件、G+1、再集計値と見積り一致。旧worker無効。通常・Accept・Reject・逆Followは満杯で拒否|
|03 会計|第4節の全経路、逆Follow未試行・試行後、予約D、既終端行、410原因行。段階処理の中断再開、再実行|処理前後の配送ID集合差と対象イベントを比較。途中件数と完了を区別。解除継続中のDは0件、取消済みのDは1件|
|04 通常除外|複数ホストにclosing混在、既存の未完了除外、設定復帰後2xx、410、dead、abandon|拒否時のDB・WAL存在とハッシュ、user_version不変。復帰後の一覧、ready、同一Fの指示数不増|
|04 強制終了|各引数違い、招待中、ロック競合、欠損、pending / queued / dead、更新途中の試験用SQLエラー、再実行|対象だけ原子的に終了。監査のG・件数、他契約不変、失敗時全体rollback、再参加後の旧応答・旧worker無効|

DB・WAL比較は停止した使い捨てDBでCLIの前後に実施する。WALあり・なしを分け、比較中に別接続でチェックポイントを起こさない。試験用障害注入を本番経路に入れない。

最終検証は gofmt、git diff --check、go mod tidy -diff、go mod verify、go vet、通常・raceの全試験、専用Redisでのmkqadapter試験、govulncheck、Linux / FreeBSD amd64 のCGO無効ビルド。通常とraceの成功・失敗・skip、OS、未実施理由を別記する。

実装後に AGENTS.md、README、REVIEW10-OPERATIONS、REVIEW16-DESIGN、REVIEW16-REPORT、RELEASE-GATES、VALIDATION を同期する。公開判定には7実装の実接続、実プロキシ、FreeBSD実機、長時間負荷の証跡が別途必要。今回の設計だけで公開可にしない。
