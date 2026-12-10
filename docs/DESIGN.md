# FediSpan 設計ノート

## HTTP 410と参加世代（SQLite v11）

HTTP transportの410判定は`relay.App.Deliver`のPOST結果だけに置く。`Store.HandleInboxGone(ctx, Delivery)`は送信に使ったsnapshotを受け、SQLiteの配送ID/ジョブ世代/未終端、recipient Actor/Inbox/Follow完全一致、現approved、共通資格（版障壁・送信元・遮断等）を再評価する。登録Inboxを明示的に共有する場合も判定は配送のrecipient一つのみ。型・パス・ソフトウェア名・ドメイン一致へ一般化しない。対応が確定しなければ配送だけを恒久エラーとする。GETエラー経路は参加解除を呼ばない。

単一トランザクションでdead→参加世代left→同世代宛先/公開source取消→`membership_events`を記録する。参加状態は自前Undo宛先選択より先にleftへ変更し、消失Inboxへの制御配送を生成しない。既存のsource取消・Undo生成処理を再利用し、v10以前のlegacy referenceもObjectをwithdrawnにせずその参加世代のreferenceだけ取り消す。原本Delete/Undo・他source・版障壁・Tombstoneは維持する。管理者/リモート解除も同じ履歴表へ理由を分けて記録するが、旧状態の理由を推測して埋めない。

`membership_events`のactor/follow部分unique indexと未終端CASで410の重複を抑止。取消件数は同一トランザクション内のcancelled行数の増分で、当該dead一件を含まず、宛先取消と公開source取消の重複も数えない。履歴は清掃せず、管理画面のみ直近100件、counterは全履歴から集計する。高カーディナリティラベルを作らない。410歴のあるActorは新Follow受理時の自動承認を省略し、明示的な管理者承認を必要とする。

SQLiteだけを正本とし、EnqueueBatch/mkq v1.6.0/Redis payloadは変更しない。台帳確定後に残るRedisジョブは終端チェックで終了。HTTPとSQLite間はat-least-onceであり、失われた未確定410を捏造しない。詳細・復旧範囲は[LIFECYCLE.md](LIFECYCLE.md)、今回の実施/未実施は[VALIDATION.md](VALIDATION.md)。以下のv10節は従来契約として併存する。

## 第3次レビューの現行契約（SQLite v10）

この節とLIFECYCLE.mdのv10節が旧説明に優先する。詳細と検証は[REVIEW3-REPORT.md](REVIEW3-REPORT.md)。SQLiteの正本、mkq v1.6.0、EnqueueBatch、連合identityを維持する。

1. 管理者SuspendとリモートBlock/opt-outは別の記録。Unblockはcommunication_blocksだけを削除し、再申請・承認・新Follow世代が必要。旧配送は復活させない。
2. objects.versionは観測した最大版。create_version/update_versionは受理・投入した著者Activityの版、messages.activity_version/authorは配送単位の不変メタデータ。宛先・Follow世代別の投入はdeliveries、試行・HTTP成功はdelivery_versionsから判定する。観測は配送成功を意味しない。
3. 古いCreateは原本を書き換えず抑止する。未知Objectの公開Updateは版・著者だけを保存し、原文を先行配送用に保持しない。同版Updateは別Activity IDの認証済み再送について、現宛先世代の有効配送・版証拠で重複を判定する。旧世代の未試行取消は再参加先への新配送を妨げない。
4. BeginAttemptはHTTPの直前に資格を再確認し、SQLiteへ試行記録をコミットする。結果不明でも旧版の再投入を許さない。v9配送の不明結果はattempted=0/http_success=0の保守的な障壁として移行し、送信済みと捏造しない。正当なDelete/Undoは版の逆行防止から除外する。
5. 著者が記録された旧Publishのobject_id/object_refだけを旧Create相当の順序依存として認める。一般Announceや不明著者へ権限を補完しない。公開GET・worker・Retryは共通message policyと当事者遮断判定を使う。

atomUriはObject ID・著者に付随する検証済みメタデータで、独立した取消権限ではない。既知aliasは全Objectで一意。Deleteのaliasが不明/不一致なら署名原本を転送せず、本人のObject IDによるローカル取消は維持する。非公開Updateのalias不一致もローカル取消を妨げない。

正規Note取得の429/408/5xx・ネットワーク一時障害は503/Retry-After:30で返し、receiptを残さない。SSRF拒否・不正/非公開Noteと404/410は恒久拒否する。自動取得再試行は行わず、同一Activityが後で再送された場合は再評価する。JSON-LDの4 blank-node上限は維持する。

## 前回レビュー時点の契約（SQLite v9・履歴）

この節とLIFECYCLE.mdが、後続の旧v7/v8・参照方式限定の説明に優先する。構成・Actor/鍵/base_url・mkq v1.6.0・EnqueueBatchは維持する。

- `objects.create_seen`でAnnounce発見とCreate処理済みを区別する。Objectのauthorは取得済み正規Noteまたは本人Createから記録し、boosterやHTTP転送者を著者にしない。配送元の参加Actor/Followはactivity_sourcesとmessagesごとに保存する。HTTP署名者は受信時に別に認証し、そのIDと著者が異なる場合は検証済み原本証明を必須とする。
- Announce先行後の最初のCreateを処理する。参照Announceと原本CreateのActivity IDは異なるため、同じObjectを再認識する受信側の動作は実相互接続で確認する。時刻は正規Noteから保存する。authorのDelete/非公開化はObject全体、booster/参加配送元の解除はそのActivity由来の取消に分ける。
- 現在の参加資格で新Activityを認可する。過去のFollow変更は旧ジョブの拒否条件であり、新Updateの拒否条件にしない。参加解除/著者opt-out後は、記録済み本人のObject/Announceと過去の宛先に限り制御通知を認める。管理者Suspendは別表communication_blocksに記録し、鍵・Actor・Note取得より前、Ingest、配送、Retryで適用する。
- messages.sequenceはSQLite採番で、Updateは同じObject/著者/宛先の先行Create/Updateを待つ。異なるboosterを依存対象にしない。先行終端失敗/取消/期限切れ後は後続を試行する。古いUpdateは新Updateで取り消す。待機はmkq Delay、正本はSQLite。HTTPの結果不明・停止をまたぐ遠隔受信順序は保証しない。
- 原本の取消消去対象はCreate/Announce/Updateに限定し、Delete/Undoを保持する。自前Undoは遮断した著者の既存参照コピーを他の許可宛先から撤回するためにも送る。制御通知の入場とretryは通常の投稿容量制限で妨げない。
- 既知インライン定義をIRI/型/コンテナまで照合し、重要用語の再定義・未知context・JSON-LD alias・非正規なフィールド大小文字を拒否する。JCS/LDS・署名なし受信でも同じコンパクトAP意味ポリシーを適用し、外部context取得をしない。埋め込みAnnounceは正規Noteと本文/添付等の全フィールドを保守的に比較する。並びや文字列表現だけが違うaudienceは正規化するが、不一致で参照方式へ降格しない。

PRAGMA secure_delete=1を各接続で設定し、毎分の清掃後はPASSIVE checkpointを行う。FULL同期とWALを維持する。物理消去・バックアップ・VACUUMの運用と未計測性能はREVIEW-FIXES.mdを参照。

## ソフトウェア識別

正式名称 FediSpan / 実行名 fedispan。モジュール名は所有者未確定のため `example.com/fedispan`。
`internal/version` をCLI version・NodeInfo・送信User-Agentで共有し、初期バージョンは `0.1.0-dev`。
Redis prefixの既定値は `fedispan`。旧prefixやDBファイル名を使っていた環境は停止・バックアップ後に明示的に移行する。
DB名は `fedispan.sqlite3`。旧DBファイル名やActor秘密鍵の自動移動・削除・再生成はしない。現DBのスキーマは、更新前のバックアップを前提にバージョン管理して移行する。既存base_urlの一致をスキーマ変更より先に検証する。
Actor ID・base_url・署名鍵は名称変更と別の永続アイデンティティであり、再生成しない。
preferredUsernameとWebFingerの正規ハンドルは `handler`。ソフトウェア名・バイナリ名とは独立させ、旧 `fedispan` / `relay` ハンドルも発見用エイリアスとして維持する。Actor ID・署名鍵は変更しない。
mkqはv1.6.0を維持し、EnqueueBatchの部分成功契約とAddBulk移行点は変更しない。

## データフローと永続性

```
HTTPS Inbox
  -> 参加ホスト/公開範囲/Legacyまたは限定RFC 9421署名検証
  -> SQLite tx: receipts + messages + deliveries(pending)
  -> commit -> HTTP 202
  -> outbox pump: pendingを設定件数取得
  -> jobqueue.Producer.EnqueueBatch(jobs)
  -> mkqadapter: 現行は順次Add
  -> 成功結果単位で pending -> queued (CAS)
  -> mkq Worker: SQLiteから配送情報を取得 -> 参加条件再検証
  -> HTTPS POST + リレー署名
  -> sent / dead / cancelled をSQLiteに記録後、mkq handler終了
```

`receipts.id`はActivity ID、`messages.object_id`はCreateのNote IDの重複防止用。一つのAnnounceメッセージを全配送先が共有する。配送IDはメッセージID・参加Actor・Follow世代の長さ付きハッシュ。mkqのIDは配送ID + `-` + 世代番号。Redisでの重複制御だけに依存しない。

`pending`は投入結果が不明な場合も維持する。`queued`はRedis上のジョブが見つからなければ`pending`へ戻す。終端失敗は`dead`とする。Redisが到達不能なら状態を変更しない。既存のSQLite終端状態に対し遅れて到着したジョブはno-op。手動retryは`dead`から新世代の`pending`への遷移。旧世代は処理対象外。再試行期間の初期値は12 attempts/指数バックオフ、HTTP 429/408/5xxは再試行、Retry-After上限8時間。送信先並列枠が埋まっていたら試行を消費しないDelay。配送行の有効期間7日。実HTTP配信はat-least-onceであり、HTTP成功とSQLite書込みの間で停止した場合の重複送信は避けられない。AnnounceのIDは同一なので受信側の重複排除を期待する。厳密なexactly-onceを主張しない。

## AddBulkへの移行契約（重要）

`internal/jobqueue/queue.go` の `Producer.EnqueueBatch(ctx, []Job) []Result` は、入力と同じ長さ・同じ順序・同じJob参照を返す。成功（既存の同じIDを含む）だけ `Err=nil`。送信済みか不明、未実行、失敗は `Err!=nil`。原子性は要求しない。現在 `Sequential` がこの契約を実現している。

公式AddBulk公開後の変更箇所は `internal/mkqadapter/adapter.go` の `EnqueueBatch`。実際のAddBulkの引数・戻り値・重複挙動を上流で確認し、`options(j)` のID、試行回数、バックオフ、保持期間を維持する。Bulkが一括エラーしか返さない場合は不明結果を個別エラーにマップして同一IDで再投入するか、Inspectorで確認してから再投入する。部分成功を一括ロールバックしたと仮定しない。旧逐次方式は互換性試験用に維持してよい。設定 `batch_size`（初期64、上限1000）でチャンク化済み。bulk APIを実装するまで「本物の一括Redis通信」と称しない。

追加テスト:
- N件投入→N件の一意な配送IDが処理される。
- 途中のネットワーク切断、応答消失、重複ID、順序の不整合、結果不足、コンテキスト取消。
- キュー成功直後にクラッシュしSQLiteがpending、Redisジョブ消失時は同じIDで復元。
- 早いワーカーがsentにしてからproducer ackを受信してもsentを維持。
- サイズ1/64/256/1000で逐次Add/BulkのRedis往復数・投入p50/p95/p99・CPU・メモリを比較。

## 互換性の境界

以下の参照方式限定の説明は従来の境界です。現行実装は [LIFECYCLE.md](LIFECYCLE.md) のハイブリッド配送・署名限定プロファイル・schema v8を適用します。既存のHTTP署名・SSRF・公開範囲・mkq契約は維持し、検証済み公開原本だけを一時共有保存します。一般ユーザーAnnounce、Undo Announce、著者別Tombstone、元Activityと自前Announceの対応、時刻順Updateを追加しました。未対応原本署名は拒否し、署名なし処理へ降格しません。

新規公開投稿は本人署名・同一Actorホストの鍵/inbox・明示PublicのCreate/Noteに限定する。フォロワー限定・未収載・bto/bccを新規中継しない。FollowはPublicまたはrelay actor宛てのService/Applicationのみ、招待と管理者承認を必須とする。一般Announceの受信と投稿本文の再送は行わない。

Updateは既存オブジェクトの記録済み著者と参加世代を照合する。公開の編集は新しい参照Announce、Delete/非公開化は非終端配送の取消と元AnnounceのUndoを同一トランザクションで作る。Undoは元Announceの公開範囲を維持し、共有本文を全配送先へ送る。取消済みオブジェクトは遅延Createや手動retryで復活させない。取り消したAnnounceは公開GETにも返さない。旧データに著者記録がない場合、同一ホストという理由だけで編集・削除権限を推測しない。

オブジェクト・参加先Actorの組でAnnounceとUndoのHTTP処理を直列化し、取得後に配送状態・世代・公開状態を再確認する。通常配送は元Follow世代を必須とするが、過去に配送したActorが新しいFollowで再参加している場合、取消は現在の承認済みInbox・Followへ配送する。直列化の鍵は再参加で分断しない。進行中のHTTP自体は取り消せず、結果不明やプロセス停止をまたぐ受信側の順序は保証できない。削除要求は通常投稿の容量上限を理由に拒否せず、既存配送に由来する取消を優先する。その間、新規公開の投入をバックプレッシャーで抑える。

利用者のBlockは著者別opt-outとして記録し、既存公開物を取り消し、新規中継を拒否する。対応するUndo Blockだけが解除できる。参加サーバーのBlock/Undo Blockは停止・退会として扱い、自動で承認状態へ戻さない。再参加は新しいFollowと管理者承認が必要。

受信署名はLegacyとRFC 9421をヘッダーから明確に分け、失敗時に別方式へフォールバックしない。RFC 9421は単一署名、RSA PKCS#1 SHA-256 / RSA-PSS SHA-512、createdの鮮度、任意expires、完全な対象URI、POSTの署名対象Content-Digest SHA-256を扱う限定プロファイル。コンポーネントパラメーター、複数署名、Ed25519などは拒否する。送信は`signature_format`のlegacy（既定）またはrfc9421を明示選択し、rfc9421ではPKCS#1 SHA-256を使う。別ホストの鍵・sharedInbox・委任・完全なJSON-LDには拡張していない。実サーバーの確認前に互換性を保証しない。

## 運用と残存リスク

- SQLiteはWAL/FULL・接続1本。接続再生成時もDSNのPRAGMAを適用する。user_versionを順次移行し、将来版を拒否する。OSのadvisory lockで同一データディレクトリを排他利用し、プロセス停止時はOSが解放する。分散実行は非対応。
- 招待ドメイン上限100、通常の未完了配送10万件、ボディ256KiB、受信同時8、ワーカー16（既定）、1ホスト並列2。これらは測定済み容量ではない。終端・受信IDの保持は既定30/90日、毎分最大1000件で清掃する。公開物の将来の取消に必要な配送・メッセージと最小限の取消記録は保持するため、ディスク使用量の絶対上限にはならない。
- 配送台帳再確認の走査は60秒経過後、5秒おきにbatch_size件。大量バックログ時は遅れる。mkqの失敗理由の反映は概略のみ。対象キューは専用Redis prefix。Redis接続プールの必要数に注意。現行のAddBulk未実装および接続数については上流 #151, #153。
- DNSの結果すべてをチェックし、チェックしたIPへ直接接続、TLSでは本来のホスト名を検証する。リダイレクト・環境プロキシ・非443・IPリテラル禁止。パブリックIPで運用される内部資産等はネットワークACL/egress firewallでも防御する。Actorは都度フェッチ、キャッシュなし。アプリのチェックのみを完全なSSRF防御と見なさない。
- 一部のHTTP署名ヘッダー、時刻ズレ、Actor型、JSON表現は未対応。JSON-LDコンテキストは展開せずリモートロードもしない。曖昧なJSON/署名パラメータ処理をファジングと相互接続テストで改善する。
- CLIはOSのアクセス制御と排他ロックに依存する。稼働中の操作は認証付き管理画面へ集約する。healthzはSQLiteのみ、readyzはSQLiteとRedisを確認する。管理セッション必須のmetricsは固定ラベルの台帳集計と投入・配送ハンドラーのヒストグラムを返し、投稿本文・ホスト別識別情報・認証情報を含めない。
- 購読解除の瞬間に送信中のHTTPを取り消すことはできない。送信元ホストの許可リスト削除時は再起動が必要。1つのホストに1つの参加Actorのみ。メンバー再登録時は新しいFollow IDを必要とする。
- SQLiteと鍵を停止中に一組でバックアップし、整合性・base_url・チェックサム・鍵指紋を検査する。対応する旧版は復元先の新規ディレクトリでのみ移行し、原本を変更しない。指紋未記録の旧バックアップの真正性を自動で保証しない。鍵ローテーション、実機TLS/Redis ACL、実負荷・障害時容量は引き続き検証が必要。

## WebUIと公開情報

`/`は公開ステータス、`/admin`は認証付き管理。Argon2idハッシュは環境変数から供給し、CookieはSecure/HttpOnly/SameSite Strict、セッション上限8時間・無操作1時間、操作はCSRFと同一Originを必須とする。ログインは全体10回/分・同時検証1件・セッション最大64件。管理操作のログは操作種別と成否だけにする。

公開一覧は承認済み・現Follow世代で公開同意がある参加先に限定する。ソフトウェア・登録受付・アイコンはオプションの自己申告情報であり、配送権限に使わない。NodeInfoとActorアイコンは同一HTTPSホスト、既存SSRF防御、メタデータ256KiB、画像256KiB/最大512x512で取得する。PNG/JPEG/GIFだけをデコードしてPNGに再符号化する。ブラウザから参加先へ直接画像を取得しない。未知・取得失敗は不明または頭文字とする。

全体グラフは配送・受信・滞留・平均遅延を切り替える。配送は終端遷移時にトリガーで残す配送ID/世代単位の履歴を正本とし、retryで過去の失敗が消えない。受信はコミット済みのActivity受理記録で、購読・取消などの制御通知も含む。滞留は毎分計測した各時間枠の最終値、平均遅延は世代開始から完了記録までの時間。未計測を0とせず空白にする。公開APIは最大10秒キャッシュし、観測時刻を付ける。各サーバーの受信は「そのサーバー→FediSpan」、配送は「FediSpan→そのサーバー」。24時間欄のエラーはその宛先への終端失敗に紐付け、送信元へ誤帰属させない。一覧は固定高さで内部スクロールする。掲載同意には公開メタデータと直近24時間集計の公開を含める。
