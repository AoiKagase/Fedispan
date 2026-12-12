# 実装状況

## 現行構成

SQLite v23・mkq v1.8.0・go-redis v9.24.1、Go 1.27.5以上。バージョンの正本は`internal/version/version.go`です。この一覧は実装済みの範囲を示し、実環境の検証合格を意味しません。[公開ゲート](RELEASE-GATES.md)と[検証記録](VALIDATION.md)を併読してください。

v19では宛先別の投入予約、段階取消の未展開Undo台帳、配送寿命の有界保守、対象pending/queuedに限定した取消走査を追加しました。制御配送は通常配送と別の投入枠を使います。契約の境界・実測・未達は[第9次報告](REVIEW9-REPORT.md)を参照してください。

v20では予約triggerを差し替え、空き宛先の候補選択、宛先を交互にした投入、Undo直接展開、独立期限cursor、起床削減、容量見積り回復へ修正しました。[第11次](REVIEW11-REPORT.md)では旧台帳と移行経路を廃止し、通常配送の宛先に現行FollowのAccept成功を必須としました。pending限定SQLは返却候補数を制限しますが、queued先行行の内部走査数は固定上限としません。

| 領域 | 実装済み | 現行仕様 |
| --- | --- | --- |
| 受信・永続性 | 通常Activityはreceipt・配送行のcommit後に202。SQLite正本・Redisは配送IDと世代だけ | [設計](DESIGN.md) |
| キュー | `EnqueueBatch`から公式`AddBulk`。入力順・個別結果・保存identity・CAS・不明結果照合・投入バックオフ | [バッチ契約](DESIGN.md#バッチ投入と計測) |
| 案内専用起動 | 参加受付前に案内と探索だけを提供 | [discovery](REVIEW15-REPORT.md) |
| 相互購読 | 明示したActorとの双方向Follow、応答期限、逆Undo、停止中の例外操作 | [設定](REVIEW16-REPORT.md)・[解除](REVIEW16-FIX1-DESIGN.md) |
| 参加と認可 | Follow永続台帳、管理者承認、Block/opt-out、通信遮断、再参加世代、HTTP 410の完全一致照合 | [ライフサイクル](LIFECYCLE.md) |
| Activity | 公開Note・限定Question、一般Announce、本人のUpdate/Delete・Undo、観測/受理/投入/試行/HTTP成功の版分離 | [ライフサイクル](LIFECYCLE.md)、[Question](QUESTION-DESIGN.md) |
| Actor Delete | 恒久Actor遮断と世代固定取消指示のcommit後に202。bounded整理と通知展開、期限切れ未展開recipient・配送状態別の永続会計 | [段階処理](ACTOR-DELETE-STAGING.md) |
| 所有権 | 暫定Objectと検証済み所有権/aliasを分離。隔離条件を維持。v23専用の読み取り専用`audit-ownership` | [第5次報告](REVIEW5-REPORT.md) |
| 通信保護 | HTTPS・署名/Digest・公開範囲・SSRF/DNS固定・context/正規化/サイズ上限 | [署名プロファイル](LIFECYCLE.md#original-signature-profile) |
| プロキシ | HTTP/HTTPS CONNECT・SOCKS5、認証ペア、`all`/`delivery`、直接fallback禁止、不明CONNECTと共有障害の分離 | [プロキシ](OUTBOUND-PROXY.md) |
| 運用 | Drain、排他ロック、停止バックアップ/復元、保持清掃、通常配送枠、bounded Outbox、認証付き管理・metrics | [設計](DESIGN.md)、[保持](RETENTION.md) |
| 監視 | overview/metrics共通5秒cache・合計500ms取得予算、失敗時503。配送認可にはcacheを使わない | [第6次報告](REVIEW6-REPORT.md) |

## 完了した移行

mkq v1.6.0から公式AddBulkへの切替、管理画面・監視、再投入とクラッシュ復旧の回帰、Actor Deleteの段階処理は実装済みです。旧文書の「AddBulk待ち」「管理画面を新設」「Actor Deleteの段階処理を実装」は現在の実装TODOとして扱いません。

HTTP 410はSQLite内で対象参加世代の解除・対象配送dead・取消指示・監査を原子的に確定します。所有者承認済みv18では大規模な残存配送取消・source整理・最終件数を後続の有界処理とし、旧Followの送信は禁止したままです。通常Activityの202条件は変更しません。Actor Deleteの通知候補確認完了も一般解除の整理完了も遠隔削除成功ではありません。

## 残る作業

- Mitraを含む7実装との実通信・相手側の編集/削除反映、独立プロキシのIP秘匿、FreeBSD実機・長時間障害/負荷E2E。
- 通知展開と一般参加解除の継続大量流入下の公平性、GC pinの範囲限定。一般参加解除の永続段階処理自体はv18で実装済み。
- 認証前の低速本文/複数ホスト占有対策、鍵cache・rotation/失効。
- 長期安全性台帳の集約・容量評価、監視raw SQLの大規模負荷改善。
- 正式モジュール名・配布条件の所有者判断。脆弱性は[非公開で報告](../SECURITY.md)してください。

具体的な安全性条件は[第6次設計](REVIEW6-DESIGN.md)、未達の判定は[公開ゲート](RELEASE-GATES.md)に集約します。追加Actor型・Article/Page・別ホストInbox・追加署名は未対応です。

## 過去の実装記録

[第6次](REVIEW6-REPORT.md)、[第5次](REVIEW5-REPORT.md)、[第4次](REVIEW4-REPORT.md)、[第3次](REVIEW3-REPORT.md)、[初期レビュー修正](REVIEW-FIXES.md)に根拠と当時の制約を保持しています。過去のスキーマ・依存・環境障害は現行構成の説明へ流用しません。

## 第7次の追加実装

軽量監視の障害分離、古いDB集計の明示、公開集計の失敗抑止/非待機取得/同意再確認、Actor Delete GC、凍結通知結果台帳、原本清掃予定表、局所清掃、曖昧CONNECTの宛先別指数バックオフ・Jitter・probe lease、期限優先と整理の交互進行を追加しました。
状態と検証範囲は[第7次報告](REVIEW7-REPORT.md)。旧残課題は公開ゲートに保持し、実装済みを実通信・遠隔反映・性能SLO合格と読み替えません。
