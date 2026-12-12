# 第16次詳細設計　双方向FollowとMitraの個人購読

> 2026-12-12 追加修正1の実装は [R16-01〜04 詳細設計](REVIEW16-FIX1-DESIGN.md) を参照。以下の許可除外時に closing を自動終了する記述と試験条件 D は変更前の履歴として残す。現行は通常除外を拒否し、停止中の明示操作 `exclude-uninvited --force-abandon-reverse HOST FOLLOW_ID REVERSE_ID UNDO_DELIVERY_ID UNDO_GENERATION` のみで招待外の対象1契約を強制終了する。

> 本文は実装前の設計記録。採用結果、変更点、現行v23の操作と試験結果は[第16次報告](REVIEW16-REPORT.md)を参照。


2026-12-12　設計案。現行実装はSQLite v22。[025〜036](REVIEW12-CHECKLIST.md)は全件未対応のまま。案内専用プロセスにはInboxもキューも追加しない。下記は限定接続用の次期仕様であり、公開許可を与えない。

## 1　招待単位と承認境界（025〜027、036）

[7実装の調査記録](REVIEW12-COMPATIBILITY.md)を起点に、対象版・設定・実際のFollow対象・署名方式を協力先ごとに照合する。Mastodon、Misskey、Elythia、Iceshrimp.NETは現行方式から検証。Pleroma、AkkomaはActor宛の相互購読の要否を別々に確認。Mitraは専用アカウントによる購読を別枠で試す。製品名やNodeInfoから自動選択しない。

|モード|受信FollowのActorとobject|通常受信の範囲|通常送信開始|
|---|---|---|---|
|既存 one_way|Service/Application、Publicまたは自Actor|現行の承認ホスト|現行Accept.sent|
|mutual_server|管理者が別途サーバー代表と確認したService/Application、指定したPublicまたは自Actorの一方|現行の承認ホスト|現行Accept.sentかつ逆方向accepted|
|mutual_account|明示指定のPersonまたは自動化Service、自Actor限定|署名者＝Activity.actor＝指定本人。Createと公開Updateは本人著作のみ|現行Accept.sentかつ逆方向accepted|

設定案は allowed_hosts 内のホストごとに最大1件の mutual_peers 配列要素（actor、mode、incoming_target）。HTTPSの完全なActor URI、同一ホストの検証済み個別Inboxを使用。逆Followのobjectは常にこのActor、toも同一Actor。Publicや別Actorへの逆Followは対象外。署名鍵所有・同一オリジン・DNS全回答・プロキシ・原本署名検証を維持する。未知値、重複ホスト、自Actor、account＋Public、許可外ホストは起動拒否。Discoveryでは配列を空に限定する。

指定ホストの全Followを専用経路に固定し、別Actor・別target・別型を既存経路へ戻さない。既存の members.host UNIQUE を維持し、同一ホストの個人とサーバー参加の併存・Actor置換は不可。新設定の追加・変更・削除とDBの現役pending/approved契約が不一致ならserveを停止。旧設定で解除し終端確認後に再設定する。個人モードの解除後も同じActorのホスト代表への自動昇格は禁止。過去に相互設定したホストは履歴で固定し、設定消失時の新Followも拒否。auto_approveは相互モードでは無効。管理UIの認証・CSRF付きPOSTでActor、Inbox、target、mode、受信Follow IDを再照合し、授権範囲を表示して個別承認する。

## 2　SQLiteとトランザクション（029〜031、034）

実装案は新規専用v23。v22の上書き・移行や鍵再生成は行わない。採用時にschema.sql、カタログ、init、監査、backup/restore、discovery、バージョン拒否試験を同時更新。検証DBは独立したキューと組にする。

|関係|主キー・制約と保持|
|---|---|
|members|modeをNOT NULL、既定one_way、上記3値のCHECK。現行follow_idが参加世代F。既存Accept配送IDは変更しない|
|peer_contracts|FをPK、follow_history.idを参照。host、actor、inbox、mode、targetを受信Followと同じTxで固定。host索引。過去契約も保持|
|reverse_follows|逆Follow URI RをPK、FをUNIQUE FK。phase、follow_delivery_id UNIQUE、undo_delivery_id UNIQUE NULL可、first_attempt_at、deadline、response_id、closed_reason、updated。phaseはwaiting_accept / ready / awaiting / accepted / closing / closedに制限。期限索引(phase,deadline,R)。FあたりRは1件、再契約は新F必須|
|reverse_responses|応答Activity IDをPK、R、actor、kind、正規化した参照先を固定。Rとkindに一意制約。受理したAcceptとRejectを最大各1件保持し、同じR・同じkindの別IDは409で拒否し、対応付けを増やさない。既存receiptsと同じTxで衝突検査|

F、R、mkq再投入世代Gは別物。RとUndo IDは自Actor配下に用途別の名前空間を設け、長さ付きのActor・F・用途のSHA-256から決定する。配送IDは既存の決定的生成関数を使う。messagesの内部kindをReverseFollow / ReverseUndo、本文typeをFollow / Undoと分ける。Undo.objectは送信Followのid、type、actor、objectを含む。Redisの内容は配送IDとGのみ。現役Rの配送と本文、解除中のUndoを清掃から除外。終端後は通常GC、識別子と決定記録は残す。

1. Subscribeで同一F・同一契約を冪等処理。異なる現役Fは競合扱い。承認Txで従来のAccept、逆Follow、ReverseUndoのpending行を各1件作り、phase=waiting_acceptとする。3件の制御容量を一括検査し、不足なら承認全体を戻す。ReverseUndoはclosingまで送信禁止。全候補・予約・回復処理で除外し、待機中は配送寿命の清掃・期限判定からも除外する。closingへの遷移時だけ当該未試行行のcreatedとupdatedを現在時刻にし、ここから通常の配送寿命を適用。Undo不要の全終端で予約行も取消する。
2. 逆Followは既存Acceptのsent確定Txでready。候補抽出・予約・再構築でwaiting_acceptを除外。Acceptのdeadは既存の世代指定Retryを許可。両配送は作成から既存の7日上限を適用し、逆Followが初回試行前に期限切れなら契約を終了、Acceptも再送しない。解除時は両方を無効化。相手が先に逆Followを要求しAcceptのHTTP応答を保留する方式は対象外とする。
3. BeginAttemptでF・R・G・Inbox・契約・許可・遮断を再照合し、初回試行時刻と固定期限（提案24時間）を確定してからPOST。phase=awaiting。2xxは配送sentのみ。認証済みAcceptがHTTP結果より先でも初回試行後ならacceptedにできる。HTTP結果から相手の意思を補完しない。
4. 応答Txは現在Fのawaitingかつ期限前のみAcceptで開通。accepted以後は再POST・Retryを禁止。未確定のpending/queuedはcancelledへ収束し、既確定sent/deadは保持。遅延workerはCASで開通状態を巻き戻さない。Rejectはawaiting/acceptedから閉じる。競合は閉鎖優先。
5. 429・5xx・通信失敗は期限内だけ既存backoff。deadでも期限内のawaitingならG指定Retry可。sent後の応答待ちは再送しない。期限判定は応答Txと送信直前に行い、保守は期限索引から1回最大100件で閉じる。再試行で期限を延長しない。

## 3　受信認可と配送（028、032、036）

internal/relay/inbox_lifecycle.go の許可型と制御分岐にAccept/Rejectを追加。署名検証・予算取得・原本検査を通し、transportの鍵所有Actor＝外側actor＝契約Actor、検証Inbox＝固定Inbox、応答IDは相手オリジン。objectはRの文字列または完全一致の埋込Follow（id=R、actor=自Actor、object=契約Actor、type=Follow）。配列、欠落、別人の参照は拒否。未知URIを取得しない。toがあれば自Actorを含むこと。保存済みIDの内容不一致および同種の別IDは旧世代でも先に409、既知の同一応答と認証済み旧世代は変更なし202、不正形422、権限外403、認証失敗401、一時障害503。受付成功はcommit後のみ。応答から新しいFollowやAcceptを生成しない。

通常受信に逆方向成立を要求しない。inboxのApprovedHostを署名者・Activity実行者・参加世代を含む事前判定へ変更し、store.goの旧投稿入口、lifecycle_forward.goの転送Tx、optout.go、公開GET、workerのsource照合まで同一契約で検査。accountは検証済み本人のAnnounceのみ現行のActor型・第三者Object検証・ループ防止を通す。ServiceのAnnounce拒否を緩和しない。第三者著者のCreate/Update権限を付与しない。取消は本人の既知履歴と所有権に限定し、他者の正当な取消を妨げない。公開参加一覧・サーバーメタデータ収集からaccountを除く。

accept.goのreadyRecipientSQLに「one_way または F・Actor・Inbox・mode一致の現役accepted」をANDする。Create・Announce・Update・Question、参照と原本の両方で容量算出・履歴作成前に適用。判定時点はSQLiteの受理Txの順序。開通前の投稿を後追い生成しない。store.goのdeliveryPolicySQLで通常種別を明示列挙し、Eligible、BeginAttempt、RetryGenerationで再利用。Accept・Reject・Delete・Undoの条件を保つ。ReverseFollowは上記専用条件、ReverseUndoは下記の解除条件のみ。両者を制御枠として分類し、候補SQL・会計trigger・予約・再投入・有界取消・監視を同時更新する。

## 4　終了と再参加（033〜035）

|事象|同じTxでの処置|後続|
|---|---|---|
|相手のUndo(Follow F)、管理者の相互契約終了、期限切れ|現在Fをleft、Rをclosing、既存の世代別取消指示と監査を確定。初回試行済みなら承認時確保済みのReverseUndoを解禁|未試行ならclosedにして予約行をcancelled。解除時の空き容量に依存しない|
|相手のReject(R)、本人によるUndo(Accept) |署名者と保存済み応答ID・元Rを照合しFとRを終了。先行AcceptなしのUndoは拒否|逆購読の拒否・撤回として扱い、追加Undoなし|
|Block、通信遮断、Actor Delete、送信先410|既存の遮断・削除・世代照合条件を優先。現役Rを閉じ未送信を停止|逆Undoなし。GET・CONNECTの410で解除しない|
|既存のSuspend、許可撤回|遮断優先。設定不一致の起動中止時は送信なし|解除後も自動再開しない|

ReverseUndoは保存した元契約と現在のleftのF、R、Inbox、配送ID、Gが一致し、通信可能でclosingの間のみ許可。一般のleft配送を許可しない。既存参加解除の一括取消から当該行だけを除外する。invitation.goの監査・exclude-uninvitedはleftでもclosingを対象に含める。許可除外の確定、遮断、Actor削除時は同一Txでclosingもclosedとし、Undoの未終端行を無効化、deadのRetryも禁止する。通常起動時はclosingも設定一致を要求し、不一致ならオフライン除外処理を案内する。単一プロセスのDBロック下で、既存のholdAttempt / EndAttemptを用い、Rの配送IDについて全Gの進行中試行がなくなるまでUndoを候補から除外し、BeginAttemptでも再検査する。closing確定後は旧POSTを開始できない。プロセス停止後はDBロック再取得後にclosingから再開する。HTTP中断時の相手側処理順は保証できない。2xxでclosed、deadならclosingを保持し管理者Retryまたは遠隔状態確認後の監査付き打切り。closing中は再参加拒否。旧結果・遅延応答で新Fを操作しない。ReverseUndoの410は当該解除の終端のみ。遠隔成立・解除は相手の表示で別途確認する。

## 5　実装分割と合格条件

|順|変更と先行失敗試験|通過条件|
|---|---|---|
|A　025〜027・036|config、store/schema、監査・CLI、relayの受信認可。未設定・別人・別Inbox・設定削除・再起動・同一ホストの別ユーザーを試験|既存片方向の動作不変。accountから代表への昇格、他人の投稿・公開GET・Retry権限の取得が0件|
|B　029〜030・032|Subscribe、Approve、SQLite outbox、worker。二重承認・並行Follow各32件、Accept失敗と再試行、応答前の4種投稿を両転送方式で投入|同一FにAcceptと逆Follow各1件。待機中の通常配送・履歴・容量増分0。既存受信と取消は成功|
|C　028・031・034|federationの応答解析、relay、store。文字列と埋込、ID再利用、先行応答、HTTP成功後クラッシュ、Redis消失、旧G、期限境界、AcceptとRejectの両順|初回試行前・期限以後・旧世代からの開通0。成立後の新着だけ1回登録。応答による新Follow発生0|
|D　033・035|membership取消、410、GC、管理UI。双方の解除、送信中の解除、時刻制御、再起動、再参加、Undo失敗、遮断を組み合わせる|制御容量満杯でも解除確定。closing中の許可除外で残存Undo試行0。解除後の新規通常試行0。逆Undoは最大1配送ID。再参加後の旧世代による状態変化0。非認証画面・ログに個別状態を追加しない|
|E　公開判定|既存全試験、Linux race、独立Redis障害、vet、依存検査、両OSビルド、別担当の差分レビュー|机上判定と実機結果を別記。対象ごとの購読、双方向の投稿、編集、非公開化、削除、解除、再参加の相手側確認まで対象方式の招待を保留|

管理画面にはモード、現行Accept配送、逆Follow配送、応答待ち期限、相互成立、解除処理中、終了理由を認証下で表示。変更操作はCLIと管理UIの両方でF・R・対象GをTx内照合する（生成前のIDは不要）。cmd/fedispan/main.goとwebuiの操作に共通のStore APIを設け、旧Approve(actor)、世代なしRetry、Actor単独の拒否・解除は相互契約ではStore側でも拒否する。緊急通信遮断は世代に依存させない。本文・鍵・接続先詳細をログや公開メトリクスへ追加しない。実装前に新規v23採用、相互成立まで通常送信を保留する方針、24時間で双方を終了する方針を確定する。実装途中の機能は有効化しない。

## 6　独立レビュー記録

2026-12-12　初回の重要指摘5点（世代なし操作、試行中の保護、解除枠不足、closingの許可除外、別IDの応答）を修正。再レビューで5点の設計上の解消を確認。追加の重大指摘なし。第5節末尾の3方針の確定を条件に実装着手可。コード差分と試験結果のレビューは未実施。
