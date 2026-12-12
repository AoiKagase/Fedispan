# FediSpan 開発指示

## フォワードプロキシ契約

`outbound_proxy`は省略/無効時に従来の直接接続。有効時は既定`all`、
`delivery`は配送POSTだけ。config認証と環境変数の完全ペア優先を維持する。
URL内認証・部分指定は拒否。HTTP/HTTPS CONNECTとSOCKS5は全DNS回答を検証し、
検証済み数値IPへだけトンネルを開く。元URL/Host/SNI/署名/本文を変えない。
環境プロキシ変数による迂回、障害時の直接フォールバック、本番SSRF緩和は禁止。
プロキシ障害は配送先障害から分離し、CONNECTの410で参加解除しない。
認証情報・接続先詳細を管理画面/メトリクス/ログ/配送台帳へ保存・露出しない。
詳細はdocs/OUTBOUND-PROXY.md。実IP秘匿と実機の未検証を単体試験で置き換えない。

## 目的
Go製ActivityPubリレーを段階的に完成させる。mkqを標準ジョブキューとして採用し、FreeBSD / Linuxでネイティブ稼働する構成を維持する。日本語でユーザーに報告。実装内の識別子・ログは英語を基本にする。

## 固定方針
- 正式名称は FediSpan、実行名は `fedispan`。キャッチコピーは「Bridging the Fediverse.」。モジュール名は所有者確定まで `example.com/fedispan`。バージョンは `internal/version/version.go` を正本とし、初期値は `0.1.0-dev`。
- 連合上の正規ハンドルは `handler@<PUBLIC_HOST>`。旧 `fedispan` / `relay` はWebFingerの互換エイリアス。Actor ID・base_url・署名鍵はハンドル変更で再生成しない。
- Go / net/http / mkq / Redis / SQLite。mkqは `github.com/elythia-network/mkq` のv1.6.0を起点とし、更新時はAPI・リリースノートを確認する。
- mkqを直接呼ぶ箇所は `internal/mkqadapter` だけ。アプリ側の投入は **EnqueueBatch** を維持する。現在の逐次Addを将来の公式AddBulkに差し替えられるようにする。未公開APIを仮定・捏造しない。
- SQLiteの配送台帳を正本とし、HTTP 202は受信記録と配送行のトランザクションがコミットされた後だけ返す。Redisだけに未配送の正本を持たせない。
- 一括投入は部分成功・不明結果を前提とし、配送ID+世代番号による決定的なジョブIDを維持。mkq内部のRedisキーやLuaを直接操作しない。失敗時に全件を成功扱いしない。
- 投稿本文の複製を避け、mkqジョブは配送ID・世代だけを格納する。SQLite上の送信済み/失敗/キャンセルを上書きしないCAS、宛先・送信元の参加状態を配送直前に再検証。
- セキュリティ緩和策を勝手に削除しない。HTTPS、署名・Digest、Actorとの鍵所有関係、SSRF/DNS rebinding、サイズ制限、明示的公開範囲を維持。テスト目的のローカル接続バイパスを本番に入れない。

## 最初のタスク
1. `docs/VALIDATION.md`を読み、Go 1.27.4以上で `go mod tidy`。生成したgo.sumを確認・コミット。`go test ./...`、`go test -race ./...`、`go vet ./...`、`govulncheck ./...`、Linux/FreeBSD amd64 CGO無効ビルドを行い、失敗を修正する。依存関係を根拠なく更新しない。
2. 使い捨てRedisに対して `FEDISPAN_TEST_REDIS_ADDR=... go test ./internal/mkqadapter -v`。重複ID、stall、Drain、Redis停止・再起動・データ消失、キュー登録後のクラッシュ、HTTP成功後のクラッシュ、失敗の再投入をテストする。SQLite/Redisの同時障害はバックアップ復旧手順も検証。
3. Mastodon / Misskey / Elythia / Iceshrimp.NET / Pleroma(Akkoma)を順に検証。Follow/Accept/Undo、最新MastodonのWebFinger/購読方式、署名方式、公開投稿・編集・削除・公開範囲変更・Block/opt-outを実装してから公開する。Relay自身のAnnounceを再リレーしない。厳格ポリシーの互換性改善は脅威モデルとテストをセットで行う。
4. `docs/DESIGN.md` に従ってキューのAddBulk対応と計測基盤を整備する。上流Issue #151が解決したときのみ公式APIへ切り替える。
5. 管理画面（Go templates + embed）、監視、メンバー管理、ドメイン別サーキットブレーカー、バックプレッシャー、保持期間・SQLiteの移行/バックアップを実装。認証を必須にする。FreeBSD rc.d設定例の実動作を確認。

## 完了条件

HTTP 410自動参加解除はSQLite v11。worker POSTの現在の配送ID・ジョブ世代・recipient Actor・登録Inbox完全一致・Follow世代・approved・共通配送資格をトランザクション内で照合する。対象参加世代だけをleftとし、対象配送dead・残存配送cancelled・元参加世代の公開source取消・履歴/取消件数を原子的に確定。GETの410、任意の本文/ヘッダー、パス、Actor型、ドメイン一致では解除しない。communication_blocks/optouts/allowed_hostsを変更せず、再参加は新Followと管理者承認（auto_approveでも必須）。第三者Object・他source・Delete/Undo原本・版障壁・Tombstoneを維持。Redis残存ジョブはSQLiteで無効化する。HTTP受信とSQLite確定間の410復元は保証しない。管理履歴・固定名累積counterは認証必須。詳細はdocs/LIFECYCLE.mdとdocs/VALIDATION.md。

現行SQLiteはv11。Objectの著者とActivityごとの配送元参加世代を分離する。新Activityを過去CreateのFollow世代へ束縛しない。v8のCreate受理記録だけを配送済みの根拠にせず、抑止されたCreateは認証済み再送でのみ回復する。判別不能な旧suspended状態は通信遮断として保守的に移行する。

管理者unblockは通信遮断だけを解除する。承認、リモートBlock/opt-out、取消済み配送を戻さず、新Followと承認を必須とする。観測Object版・受理Create/Update版・配送投入・宛先試行・HTTP成功を区別し、BeginAttemptのSQLite確定前にHTTP送信しない。旧版Retryと遅延workerを同じ永続版障壁で拒否する。旧版の不明なHTTP結果を送信成功として補完しない。同版Updateの重複排除は現宛先Follow世代で判定する。

atomUriは既知Object/著者との対応を検証し、別Objectへの既知alias重複を認めない。不明・不一致のDelete原本は改変/転送せず、本人のローカル取消と非公開化を妨げない。正規Note取得の一時障害では503/Retry-Afterを返しreceiptを確定しない。公開GETにも配送と共通の遮断・opt-out・参加世代ポリシーを適用する。現行の詳細・証拠はdocs/REVIEW3-REPORT.md。

Delete/Undo原本を公開投稿本文の取消SQLで消さない。opt-out/退会後の取消は本人の過去履歴へ限定し、管理者の通信遮断を維持する。通信遮断対象の著者が別の参加者を経由しても受理・配送・retryを認めない。ただしFediSpan自身の過去Announceを取り消す自前Undoは、通信可能な過去の宛先へ送る。

署名方式にかかわらず既知の固定JSON-LD定義だけを許可する。原本を検証前に書き換えない。4 blank-node等の正規化上限を互換性だけの理由で緩和しない。Updateの先行配送待ちはSQLiteから復元し、mkqのDelayで試行を消費しない。原本消去は論理的な消去であり、WAL・バックアップ・SSDの完全な物理消去を主張しない。詳細と残存検証はdocs/REVIEW-FIXES.md。

Activityライフサイクルの現行契約は `docs/LIFECYCLE.md`。原本転送は独立検証済みの公開Activityだけとし、不正・未対応原本署名を署名なし参照方式へ降格しない。非公開Update原文を保存・転送しない。Delete/Undo tombstoneはActor単位で管理し、著者とBoost実行者の権限を混同しない。原本はSQLiteに共有保存、Redisは配送ID・世代だけ。保持時間は `original_retention_hours`。Tombstone・著者・recipient履歴を本文の清掃と一緒に消さない。HTTP 2xxと相手側の編集・削除反映を区別する。

変更にはテストを追加。コードフォーマット・エラー処理・コンテキストによるキャンセル・秘密情報を含まないログを徹底。署名検証や実サーバー互換を「確認済み」とするのは実測時のみ。未解決事項・設計変更・検証結果は `docs/VALIDATION.md` とREADMEへ追記。独立した本番用ジョブキューを追加しない。将来のバックエンド抽象化よりmkqの正しさと性能を優先。


## 第4次レビュー後の現行指示（v12）

現行SQLiteはv12。mkq v1.7.0・公式AddBulk・EnqueueBatchを維持する。
Follow永続台帳、暫定Object/検証済み所有権とalias、Announce観測版障壁、
同版Updateの内容証拠、投入バックオフ、保存ジョブidentity、容量抑止を維持する。
旧DBの誤所有権を自動再割当てしない。REVIEW4-REPORT/RELEASE-GATESの
未対応事項を解決済みと推定しない。上のv11/v1.6.0現在表記は履歴として扱う。

## 第5次レビュー後の現行指示（v14）

現行SQLiteはv14。Actor削除台帳・旧未検証所有権の隔離・通常配送枠・
期限切れ後の投入結果確定・未知制御の容量制限を維持する。
削除Actor URIを自動復活させず、旧所有権を自動修復・再割当てしない。
`audit-ownership`は移行しない読み取り専用集計。隔離解除CLIは未実装。
REVIEW5-REPORT/RELEASE-GATESを参照し、相互接続・実機・長時間負荷の
未検証をテスト成功で置き換えない。従来のv12現在表記は履歴として扱う。

## 承認済みActor Delete契約（v15）

現行SQLiteはv15。Actor Deleteに限り、receipt・恒久Actor遮断・対象世代/通知候補を拘束したSQLite取消指示のcommit後に202を返す。個別Undo配送行の後続展開を認める。通常Activityの202条件とHTTP410の原子的な確定は変更しない。詳細はdocs/ACTOR-DELETE-STAGING.md。v14以前の現在表記は履歴。検証・レビューと未達ゲートの確認を省略しない。

## 第6次レビューの現行指示（v16）

現行SQLiteはv16。段階Actor Deleteの期限切れ未展開recipientと配送状態別の永続会計を維持する。完了は通知候補確認/ローカル整理であり、遠隔削除成功ではない。旧版で失われた欠落やGC済み結果を推測しない。原因不明のCONNECT応答は共有プロキシ障害や宛先HTTPへ変換せず、他宛先を継続する。監視cacheを配送認可へ流用しない。第6次の対応状態と未達はdocs/REVIEW6-REPORT.mdとdocs/RELEASE-GATES.mdを参照。v15以前の現在表記は履歴。

## 第7次レビューの現行指示（v17）

現行SQLiteはv17。世代別Actor Delete通知結果と候補/確認済みaudienceの区別、旧結果unknown、未完了原本の清掃予定表、局所終端清掃と有界期限保守を維持する。予定表・監視cacheを配送認可へ流用しない。MITを製品ライセンスとし、第三者条件を免除しない。第7次以前の未達と実環境ゲートはRELEASE-GATES.mdを参照する。v16以前の現在表記は履歴。

## 第8次レビューの承認済み契約（v18）

現行SQLiteはv18。所有者承認により、大規模なHTTP410/Undo(Follow)/Suspend/参加Actor Blockは即時の参加状態・旧Follow配送禁止・取消指示・監査eventをcommitし、物理取消・参照Undo・最終件数を後続の有界処理で確定する。HTTP410のPOST/配送identity/Inbox/Follow/approved照合を維持し、GET/CONNECTの410を解除へ使わない。途中件数を確定値と表示しない。旧Followと新Followを混同せず、Delete/Undo原本・他著者・版障壁を維持する。詳細と未達はREVIEW8-REPORT/RELEASE-GATESを参照。v17以前の現在表記は履歴。

## 第9次追加修正の承認済み契約（v20）

現行SQLiteはv20。v19移行を保持し、source予約triggerだけを差し替える。新しい表・索引・設定を追加しない。投入は宛先/制御区分の空き枠、held不明結果の再照合、backoff、既存EnqueueBatchと公式AddBulkを維持する。新規Undoは有界Txで直接pending配送へ展開し、Undo件数上限と新規未展開台帳を廃止する。既存deferred_undosとundo_waitは排出完了まで残す。期限保守はpending/queuedの独立cursorと予算を持つ。容量見積り上限では実数を確認し、集計失敗を受付許可へ変えない。検証と未達はdocs/REVIEW9-REPORT.mdを参照。R9-02、R9-03、R9-07、同期Undo経路の段階化は今回の対象外。v19以前の現在表記は履歴。

追加承認により、readyバッチは制御優先で宛先の1件目、2件目の順に並べる。待機管理は新設しない。候補SQLは既存部分索引の条件を維持したままpendingへ絞る。返却候補件数は有界だが、queued先行行のSQL内部走査に生行数の固定上限は保証しない。この区別を検証・報告で隠さない。

## 第10次追加修正1の現行契約（v21）

SQLite v21、mkq v1.8.0、Go 1.27.5以上。v20以前の現在表記は履歴。
招待制・手動承認を維持。serveの招待検査は参加状態を変更しない。
停止中のcheck-invitationsは移行・鍵登録なしで確認する。
exclude-uninvitedは招待外のapproved/pendingの全ホストを明示し、対象世代を再照合して単一Txでleft・監査・取消指示を確定する。
確定前の設定差戻しは旧承認を維持し、確定後は新Followと承認を必須とする。
未完了中は起動・新規除外を拒否し、--resumeで確定済みの招待除外だけを進める。
取得予算・停止予算と既存配送契約を維持。現行手順はdocs/REVIEW10-OPERATIONS.mdを参照する。

## 第11次の現行契約（v22）

SQLite v22専用。v21以前の現在表記と移行・旧Undo待機排出の指示は履歴。新規DBは埋め込みschema.sqlから直接生成する。旧DB・署名鍵を自動削除せず、旧版の移行・履歴補完は行わない。第10次の招待・鍵取得予算・停止条件は維持する。
通常配送先には現在のActor・Follow・Inboxに一致するAcceptのsent確定を必須とし、その後の新着だけを配送する。過去分を蓄積しない。受信と制御配送は既存の資格条件を維持する。現行承認のAcceptを清掃から保護する。healthzは1秒のSQLite Pingのみ。双方向Followは未対応。詳細はdocs/REVIEW11-REPORT.mdを参照する。

## 第16次の現行契約（v23）

新規SQLite v23専用。v22以前の現在表記は履歴。相互購読はmutual_peersで明示した1ホスト1Actorに限定し、個人への許可をホスト代表権限に拡張しない。通常配送は現在のAccept.sentと逆Followへの認証済みAccept成立後の新着だけ。初回試行から24時間の応答期限、解除用Undoの予約、世代照合、片方向の既存動作を維持する。discoveryでは相互設定を禁止する。実接続の合否はdocs/REVIEW16-REPORT.mdとdocs/RELEASE-GATES.mdを参照。

第16次追加修正1。応答IDのfragmentは識別子の一部として保持し、取得URLには認めない。容量満杯時の逆Undo再試行は現契約のclosingと配送世代の完全一致を要求し、容量に加算する。招待外のclosingは起動・通常除外を拒否する。停止中の明示的な強制打切りだけを例外とし、遠隔未確認と世代を記録する。同一参加解除の取消指示を再発行しない。詳細はdocs/REVIEW16-FIX1-DESIGN.md。
