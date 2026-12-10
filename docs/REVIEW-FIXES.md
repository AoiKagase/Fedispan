# 外部レビュー修正報告

## 第5次の現行状況

Actor Delete・旧所有権隔離・Tombstone順序・非公開化解析・Outbox確定期限・
配送公平性・制御メタデータ制限を追加修正した。
今回の証拠は[REVIEW5-REPORT.md](REVIEW5-REPORT.md)、残課題の正本は
[RELEASE-GATES.md](RELEASE-GATES.md)。以下の過去の制約・未実施項目を
無条件に解決済みとは扱わない。長期履歴の保持判断は[RETENTION.md](RETENTION.md)。

## 第4次レビュー（SQLite v12）

最新の修正・試験・独立レビューと未対応事項は
[REVIEW4-REPORT.md](REVIEW4-REPORT.md)。
正式公開の達成状況は [RELEASE-GATES.md](RELEASE-GATES.md)。
以下の第3次以前の結果は履歴であり、今回の検証結果とは分ける。


## 第3次レビュー（2026-12-10）

コミット`535663f`に対する今回の再現・変更・テスト・性能・リリース残作業は[REVIEW3-REPORT.md](REVIEW3-REPORT.md)。SQLite v10の現行契約をDESIGN.md/LIFECYCLE.mdへ追記した。以下は前回の履歴として保持する。

今回のRED再現は、遮断Follow、古いCreate/Retry、Update先行、同版未配送先、一時取得403、遮断著者GET、alias不一致・重複、非公開化alias、再参加世代を含む。独立読み取りレビューの移行履歴・同版宛先・aliasの指摘にも回帰テストを追加した。旧バックアップfixtureのv10列残存をLinux検証で発見・修正し、最新race/Redis復旧を再実行した。署名原本のDelete/Undo保持・SSRF・context境界は既存テストも継続する。

実サーバー原本の取得・署名相互検証、実受信先での反映、FreeBSD rc.d実動作、長時間容量は未検証。合成fixtureやHTTP 2xxをその代わりには扱わない。

対象は添付されたActivityPub互換性・ライフサイクル改善指示。既存アーキテクチャを維持して修正した。**実装・ローカル試験と実サーバー互換性を区別し、正式公開可能とは判定しない。** 最新の実行結果はVALIDATION.md。

## 指摘ごとの再現と変更

| 指摘 | 修正前の確認 | 変更と試験 |
| --- | --- | --- |
| 4.1 inline JSON-LD | 既知Mastodon定義を拒否するREDを確認 | 固定IRI/型/コンテナ照合。MastodonとMisskeyの既知語彙、Elythiaの送信定義差を有限個の許可定義として扱う。重要用語・prefix改変・alias・未知外部context・不正ネストを拒否。原本を書き換えない |
| 4.2 atomUri | 正常Tombstone拒否とformerType等の任意オブジェクト受理をREDで確認 | 文字列/2048 byte上限/HTTPSまたはtag URI/時刻/型を検査。所有権はObject IDと記録済み著者で判定。Mastodonの#deleteも識別子として受理し、取得URLのfragment禁止は維持 |
| 4.3 Announce先行 | Createが配送されず、booster停止で著者ObjectがwithdrawnになるREDを確認 | create_seenとActivityごとの配送元参加世代を分離。正規Noteの著者・版を記録。元投稿、booster、転送者の権限を混同しない。最初の正当Createを処理 |
| 4.4 制御原本消去 | 後続Deleteが待機中Delete/Undoのbodyを空にするREDを確認 | 公開投稿の取消消去をCreate/Announce/Updateに限定。制御原本は既存の終端/期限清掃へ委ねる |
| 4.5 解除後の取消 | Block後の本人Delete/Undoが拒否されるREDを確認 | 本人の記録済み履歴と過去宛先に限って受理。Ingest/Eligible/Retryを整合させ、管理者通信遮断は別に維持。新規公開処理は拒否 |
| 5.1 埋め込みNote | boosterが偽本文を埋め込めるREDを確認 | 正規HTTPS Noteと保守的に全フィールド比較。文字列/配列の著者・audienceと集合順序は揃える。本文・添付等の差異は拒否し、弱い方式へ降格しない |
| 5.2 JCS/LDS | 暗号学的に正しいJCSが危険contextを受理するREDを確認 | 共通のコンパクトAP意味ポリシー。Parseと正規Noteにも適用。大小文字衝突・Unicodeの既存検査を維持。既存W3C JCSベクトル、手計算N-Quads期待値、別の正規化入口から署名したRSA形式fixtureを試験 |
| 5.3 順序 | workerがCreate前にUpdateをHTTP送信するREDを確認 | SQLite sequenceとObject/著者/宛先の先行依存、mkq Delay、既存in-flight lineageロックを併用。先行終端失敗後は後続を試行し、古いUpdateは取り消す |

署名・context検証の補助試験には以前から通る防御の確認も含む。新規回帰のすべてを修正前に失敗したと表記しない。RSA形式fixtureは実サーバーが生成した原本ではなく、同じjson-goldの別入口で正規化しているため、完全に独立したJSON-LD実装との相互検証ではない。既存W3C JCSベクトルは独立した期待値として維持する。

## 独立レビューで追加した修正

読み取り専用レビューとscratch overlayの独立再現を実施。v8の抑止Create誤認、旧Publish＋新Update混在時の退会取消漏れ、hardblock後のActor GET、sequence採番の全件走査、旧suspendedの曖昧な移行を是正した。

さらに、別参加先を経由した著者原本へのhardblockを配送・retryにも適用し、その強化で生じた自前Undoの配送不能をREDで再現・修正した。自前Undoの例外はsource_activity/source_actorが空の生成通知だけで、宛先遮断と著者原本の遮断は維持する。新Updateを旧CreateのFollowへ束縛する検査も、現在の認証済みActivity単位の参加世代へ是正した。

独立再現4件（v8移行、旧Publish混在取消、遮断後GET、自前Undo）は修正後に全PASS。網羅的な外部セキュリティ監査や、脆弱性不在の証明ではない。

## SQLite v9と移行判断

- objects.create_seen、activity_sources.source_actor/source_follow、messages.sequenceと索引・採番trigger、communication_blocksを追加。既存の著者・Tombstone・宛先・Actor ID/鍵指紋/base_urlは維持する。
- migration全体をトランザクション化。Createの受理履歴だけで処理済みにしない。v8の抑止済みCreateは、同じID/著者/対象/モードの認証済み再送、public Object、active履歴、Create未処理・messageなしの場合だけ回復する。未保存本文を推測して自動生成しない。二度目の再送は重複配送しない。
- 旧withdrawnの理由を推測して復活させない。著者不明の旧行へ権限を付与しない。過去に消された原本は復元できない。
- v8のsuspendedは管理者Suspendとinstance Blockの併存を判別できないため、全件を通信遮断として保守的に移行する。必要な通信復旧は運用者が確認し、新Followと管理者承認を行う。
- 旧バックアップの復元fixtureを実際の旧構造に合わせて更新した。ただしUnix鍵権限を必要とするバックアップ試験は今回Windows上でskip。Linux/FreeBSDでの最終再実行が必要。
- 更新前に停止中バックアップを作成・復元演習し、元のidentityを保持する。rollbackは旧バイナリと対応する更新前バックアップを別ディレクトリへ復元する。user_versionだけを下げない。

## Activity対応と保証範囲

| Activity | 検証済み公開原本 | 原本署名なし |
| --- | --- | --- |
| Create/Note | 共有原本のバイト保持転送。Announce先行後も最初のCreateを処理 | 参照Announce |
| 一般Announce | 正規Note確認。埋め込みなら内容照合後に原本転送 | 正規Note確認後に固有参照Announce |
| 公開Update/Note | 新しい版を過去宛先へ。先行Create/Updateを待つ | 限定再Announce。編集反映は保証しない |
| Delete | 安全な公開URI/Tombstone原本を過去宛先へ。待機中投稿を取消 | ローカル取消とFediSpan自身のAnnounceのUndo |
| Undo Announce | 本人の対象boostと過去宛先だけへ | 対象boost由来の自前Announceだけ取消 |
| 非公開化Update | 本文を保存/転送せず取消メタデータのみ | 同左 |

正規原本を既に受信した遠隔サーバーから、FediSpanが著者の代わりに削除できるとは主張しない。送信はat-least-once。先行配送がdead/cancelled/expiredなら後続試行を許可するが、相手が適用できることまでは保証しない。ネットワーク結果不明・停止・再送をまたぐ遠隔受信順序とexactly-onceも保証しない。

Announce発見時の参照と後着Createは異なるActivity IDを持ち、同じObjectの再認識に対する受信実装の挙動は未実測。埋め込み内容と正規取得の間に著者が編集した場合も保守的に拒否する。Service/Application Announce、Question/Article/Pageは未対応。4 blank-node制限で複数添付などを拒否する場合がある。

## 保存・消去・監視

原本はSQLite共有messageだけ、Redisは配送IDと世代だけ。original_retention_hoursは既定24、最大168、署名期限が早ければそちらを適用する。無効原本を参照方式に降格しない。Delete/Undoの制御保持と公開本文の取消消去を分け、Tombstone/著者/recipient履歴は本文清掃と一緒に消さない。

各接続でsecure_delete=1、WAL/FULL、wal_autocheckpoint=1000を適用。毎分清掃後にPASSIVE checkpointを要求し、reader待ちの強制停止・hot pathでのTRUNCATE/VACUUMは行わない。本文消去SQLは状況によって多くの行を変更し得るため、大量取消のI/O・ロック時間は負荷試験が必要。毎分清掃の件数制限を、すべての原本取消が一定時間で完了する保証へ読み替えない。

WAL・バックアップ・ファイルシステムsnapshot・SSD再配置には旧値が残り得る。バックアップは原本と私的な台帳を含むため、暗号化/アクセス制御と外部での保持期間管理を必須とする。例えば直近7日などの明示的な世代管理を運用で定める（自動削除機能は今回追加していない）。停止・バックアップ確認後に必要ならcheckpoint(TRUNCATE)とVACUUMで容量回収する。これらは完全な物理消去を保証しない。Unixデータディレクトリ/鍵の既存権限保護は維持する。

認証済み管理画面・metricsにAnnounce先行Object数、配送順序待ち、Delete/Undo待ち、原本byte、DB/WAL byteと期限切れ配送を追加した。既存の方式/Activity別終端数・署名検証総数は維持する。方式別検証失敗や「解除後受理」の独立累積counterは未追加。本文・署名値・鍵・新しい高カーディナリティlabelは露出しない。ブラウザでの追加集計の実画面検証は未実施。

## 試験・性能・残作業

今回の正確な成功/失敗/skip件数、race/Redis/govulncheckの実行不能理由はVALIDATION.md。Go依存の追加・更新はなく、go.mod/go.sumに差分なし。mkqadapter/EnqueueBatchは変更していない。

小型Mastodon RDF profileのWindowsマイクロベンチは約0.985〜2.191 ms/op、約396〜405 KB/op、約4.8千alloc/op（3反復、他の検証と並行）。署名鍵取得、HTTP、SQLite、mkq、最大graph・最大ファンアウトを含まない。処理の基準値であり、性能回帰なしや運用容量の証明ではない。Redisが利用できずEnqueueBatchの今回の再計測は未実施。sequenceに単独索引を設け、毎回のmax採番全件走査を避けた。新しい意味検査・認可・順序問い合わせのコストは実負荷で測る必要がある。

正式公開前の残作業は、LinuxのraceとUnix権限/バックアップ、使い捨てRedisの全障害試験、到達可能な脆弱性DBでのgovulncheck、6実装の実ライフサイクル相互接続、FreeBSD rc.d実行、長時間負荷/容量/正規化DoS評価。Iceshrimp.NET等の未取得現行ソース、Elythia/Misskey送信形式の実通信、複数添付、独立JSON-LD実装/上流生成原本のfixture追加も残る。未対応拡張の重要度・依存・脅威評価はACTIVITYPUB-COMPATIBILITY.md。既存の再現手順は今回の退会後制御・Announce先行・再参加・別署名者も含めて実施する。

## 変更ファイル

| 区分 | ファイル |
| --- | --- |
| 署名・意味検査 | internal/federation/activity.go, json.go, original.go, resolve.go, context_policy.go, embedded.go |
| Inbox・worker | internal/relay/inbox_lifecycle.go, relay.go |
| SQLite・清掃・認可・順序 | internal/store/lifecycle.go, lifecycle_forward.go, lifecycle_migration.go, ordering.go, store.go, public.go |
| 管理表示 | internal/webui/assets/lifecycle.html |
| 新規試験 | internal/federation/context_policy_test.go, mastodon_profile_test.go; internal/relay/control_safety_test.go, embedded_announce_test.go, review_order_test.go; internal/store/review_regression_test.go |
| 既存試験更新 | cmd/fedispan/backup_test.go; internal/relay/original_delivery_test.go; internal/store/lifecycle_forward_test.go, migration_test.go |
| 文書 | AGENTS.md, README.md, docs/DESIGN.md, LIFECYCLE.md, IMPLEMENTATION.md, VALIDATION.md, ACTIVITYPUB-COMPATIBILITY.md, REVIEW-FIXES.md |
