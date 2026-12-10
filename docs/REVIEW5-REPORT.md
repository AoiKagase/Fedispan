# 第5次レビュー修正報告

対象：`40cb635`。記録日：2026-12-10。**正式公開の判定は保留。**
残課題の正本は[RELEASE-GATES.md](RELEASE-GATES.md)。以前の未対応事項を
今回の単体テストで解決済みとは扱わない。

## 修正と再現

| 指摘・独立レビュー所見 | 修正前の再現 | 実装と回帰証拠 |
| --- | --- | --- |
| Actor自身のDelete | 投稿2件がpublicのまま残る | actor_deletions、検証済み所有Objectと本人Boostの集合取消、後着公開Activity拒否。review5_test / review5_inbox_test |
| 埋め込みActor Delete | Person形式を拒否 | URI/Actor/Tombstoneを区別。埋め込みプロフィールはローカル取消のみ。原本バイト列を書換えない |
| 旧未検証所有権 | 移行後の旧配送がEligible=true | v13 object_quarantine。Ingest/ChangeObject/Publish、共通worker/BeginAttempt/Retry/公開GETで抑止 |
| Tombstone検査順序 | Delete後の古いCreateがpublic Objectを登録 | 暫定登録・古いCreateの早期returnより前にActor/対象/Undoの障壁を確認 |
| 非公開化の付随型 | atomUriオブジェクトでChangedNote失敗 | 最小認可・audienceを先に厳密デコード。公開時だけ完全Note解析。重要フィールドの不正型は拒否 |
| Redis期限切れ後の確定 | 部分成功のqueuedとunknownが保存されない | 結果確定はバッチ共通2秒のWithoutCancel期限。取消するproducerを用いた実SQLite試験 |
| Reconcile先頭障害 | 後続Missingがqueuedのまま | 個別失敗をローテーションし後続を走査。取消・世代CASを維持 |
| 制御通知による通常配送starvation | 4件枠が制御だけで埋まる | 通常配送へ最低1/4相当を予約。batch=1は4回に1回の通常優先 |
| 投入再試行情報 | 成功ack後も情報が残る | ackと同一Txで削除。旧世代・終端・孤立の清掃、現世代unknown保全 |
| 参加Actor自身のDelete | membership_events CHECKでrollback | v13でreasonにactor_deletedを追加。通常ユーザー削除は参加解除しない |
| 参加Actor Deleteと旧参照 | 第三者のlegacy Objectと他source Boostもwithdrawn | 対象参加Actorの現在FollowをTx内で読み、その世代だけ解除。HTTP転送元のFollowは使わない |
| 暫定情報の公平性 | 1 Actorが全体枠を消費 | Actor100・ホスト1000・全体10000、7日清掃。`:443`上限迂回も再現・修正 |
| 未知制御の増加 | 新規Delete/Undoに通常容量制限がない | 新規対象はActor1000・ホスト10000・全体100000の障壁枠と容量検査。既知取消は継続 |
| 既知対象への制御連打 | 別IDのDelete20件でsource20件 | 意味上取消済みの再登録・再配送を抑止。ローカル取消後の初回検証済み公開原本は許可 |
| 本文清掃後・原本期限切れの制御再送 | 清掃後の再転送、expired sourceの増加 | 永続sourceを転送証拠に使用。期限切れ制御は新規確定せず、Tx内で期限を越えた場合もrollback |
| SQLite FULL | 新規原本の格納を失敗させる | page_count制限でFULL注入、receiptのTx rollbackと制限解除後の再受理を検証 |

独立した読み取り専用レビューで、履歴CHECK、SQL引数数、`:443`上限迂回、
既知制御連打を指摘された。修正後の実行結果はテスト集計を参照する。
静的レビューを実通信・障害注入の成功とは扱わない。

## Actor Delete・鍵・旧所有権の判断

認証済みActivityのactorと対象Actor URIを完全一致で照合する。同じホストは
他ユーザーの削除権限を意味しない。検証済み著者の公開Object、本人の
Create/Update/Announceだけを撤回し、他著者のObject・他のBoost、既存の
Delete/Undo原本を保全する。自前参照には冪等なUndoを生成する。
原本Actor Deleteは独立検証済み・明示Public・安全なURI/最小Tombstone形式に
限り、過去の配送先へ転送する。未配送Actorについて無条件broadcastしない。
登録参加Actor自身の削除だけは現在の登録をleftにし、actor_deletedとして記録する。
参照方式の取消だけが先行した場合も、後から最初の検証済み原本を一度だけ
受理・転送できる。同じ意味の別ID再送で配送やmetadataを増やさない。
通信遮断・opt-out・allowed_hostsは書き換えない。

Actor/鍵は現行の所有関係を毎回取得・検証する。404/410を削除の真正性の
証拠にせず、取得不能では503として受信確定しない。無期限鍵キャッシュや
失効不明な鍵による削除専用fallbackは導入していない。HTTPと原本の検証は独立。
安全な鍵保持・失効・ローテーションと、削除後の鍵取得不能の互換性は残る。
削除Actor URIを自動復活させない。関与履歴のないActor Deleteは永続情報を作らない。

旧所有権はepochによる自動再割当てではなく、安全な隔離を選んだ。
objects・messages・activity_sources・宛先・版・Tombstone・aliasは保全する。
正規著者が旧著者と違っても自動で書換えず、旧Delete/Undoや宛先履歴を転用しない。
`audit-ownership`はmode=roで開き、移行せず件数のみを返す。本文・署名値・鍵・URIを
監査出力しない。監査は正規HTTPS取得による所有権証明ではない。
管理者による個別修復・隔離解除は未実装で、旧DBの利用可能性は制限される。

Mastodon上流を2026-12-10に取得して確認：
[DeleteActorSerializer](https://github.com/mastodon/mastodon/blob/main/app/serializers/activitypub/delete_actor_serializer.rb)、
[DeleteAccountService](https://github.com/mastodon/mastodon/blob/main/app/services/delete_account_service.rb)、
[Delete activity](https://github.com/mastodon/mastodon/blob/main/app/lib/activitypub/activity/delete.rb)。
URI形式、`#delete`、リレーInboxへの送信と自己URIによる削除分岐を確認した。
これはMastodon実環境での相互接続試験ではない。

## 配送・負荷・保持

mkq v1.7.0・公式AddBulk・EnqueueBatch・決定的ID/世代・個別結果照合は変更しない。
SQLiteのみが正本で、Redisには配送IDと世代だけを渡す。
Outbox/Reconcileは1サイクル最大8バッチ、250msを次のバッチを開始する予算とする。
進行中Redis操作は30秒/20秒期限、確定は短い独立期限で制限する。
250msで同期処理を必ず強制中断する設計ではない。失敗時は連続処理を止める。

認証後の高コスト処理はホスト2・Actor1を上限とする。未認証のactor申告を
個別枠のidentityには使わない。全体8枠と認証前鍵取得の低速占有問題は残る。
正規化の同期処理がContext取消で必ず停止するとは主張しない。blank-node上限4は維持。

初期のObject逐次取消は1万件で12.969秒。10万件は350秒経過時点で停止し、
成功結果には含めない。集合SQL化して再計測する。合成台帳・短時間計測であり、
実HTTP、参照Undo大量生成、最大RSS、長時間WAL増加、p50/p95/p99の評価とは異なる。
最終の計測値と品質コマンドの結果は検証節に記録する。
保持対象・清掃・物理容量の限界は[RETENTION.md](RETENTION.md)。

## 検証

通常試験：[REVIEW5-TEST-RESULTS.json](REVIEW5-TEST-RESULTS.json)。
Linux race・使い捨てRedis：[REVIEW5-LINUX-RESULTS.json](REVIEW5-LINUX-RESULTS.json)。
集計はGoソース・依存定義・validation workflowの指紋付き。skipは成功に含めない。
前回の成功件数を今回に流用しない。

既存の実Redis試験でAddBulk部分成功/不明結果、保存payload不一致、Redis残存ジョブ、
停止/再起動/消失、プロセスクラッシュ、SQLite/Redis同時喪失からのバックアップ復元を
対象とする。新しいActor Deleteと410の実プロセスクラッシュ競合の専用試験は未追加。
独立署名fixture、六実装の表示・編集・削除の実反映、FreeBSD実機は未検証。

## 全依頼と以前の残課題の引継ぎ

| 依頼項目 | 今回の状態 | 残る作業 |
| --- | --- | --- |
| 4 Actor Delete | 修正済み・単体/HTTP境界で検証 | 大量参照Undo・実サーバー・削除後鍵取得の互換性 |
| 5 旧所有権 | 隔離・読み取り専用監査は実装・検証済み | 明示的修復/隔離解除、旧履歴との安全な分離 |
| 6 Tombstone順序 | 修正・回帰検証済み | 実相互接続での取消反映 |
| 7 非公開化解析 | 修正・回帰検証済み | 実相互接続での非公開化反映 |
| 8 ID/版/制御再送 | 既存防御維持・既知取消の増幅抑止 | 長期receipt清掃を跨ぐ全制御ID予約の追加監査 |
| 9 結果確定期限 | 修正・回帰検証済み | SQLite長時間ロック/停止予算の継続負荷 |
| 10 連続Outbox/Reconcile | 実装・境界試験済み | SQLite+Redis実投入の10万件解消・HTTP E2E・公平性分位点 |
| 11 再試行清掃 | 実装・回帰検証済み | 長時間の容量傾向 |
| 12 受信公平性 | 認証後は実装・回帰検証済み | 認証前鍵取得、外部取得/正規化の独立した予算と制御通知予約枠 |
| 13 Actor/鍵キャッシュ | 未対応 | 失効・保持期限・rotation・汚染防止を定義してから実装 |
| 14 暫定Object | 上限/期限/定期清掃は実装・検証済み | 更新頻度の追加制限・長期実負荷 |
| 15 容量 | FULL/回復と未知制御制限を追加検証 | 実FS容量不足、VACUUM、バックアップ追加領域、FreeBSD実機 |
| 16 長期履歴 | 保持方針を明文化 | 恒久台帳の安全な集約・履歴不明世代の隔離 |
| 17 大量取消 | 1万/10万件の合成ベンチマークを追加 | 100万件・参照Undo大量生成・再開可能タスクの必要性評価 |
| 18 Question | 限定プロファイルを実装・合成回帰試験 | 独立署名fixture・四実装の実通信。詳細はQUESTION-DESIGN.md |
| 19 Bot Announce | 未対応・現制限維持 | リレー識別、循環/ID再生成による増幅の安全な判別 |
| 20 追加互換性 | 未対応 | 双方向Follow、別ホストInbox、Article/Page、追加署名、Valkey、SharedWaiter |
| 21 参加Actor置換 | 未対応 | 新Follow/承認/監査/旧世代隔離。所有権移譲なしの管理操作 |
| 22 独立JSON-LD原本 | 未検証 | 上流が実生成・署名した匿名化fixtureとCPU/RSS最悪条件 |
| 23 横断監査 | 独立静的レビュー・回帰修正を実施 | 全脅威領域の継続監査。govulncheckだけで安全とは判定しない |
| 24 六実装の実通信 | 環境不足による未検証 | 既存手順でA→FediSpan→Bの実反映を確認 |
| 25 FreeBSD実機 | 環境不足による未検証 | 既存手順でrc.d/daemon/PID/Drain/容量/復元を確認 |
| 26 長時間性能 | 未検証 | 実HTTP E2E、100万件、RSS/WAL/接続/p50/p95/p99 |
| 27 SQLite移行 | v14を実装・旧DB/バックアップ回帰試験 | 大規模旧DBでの運用復元演習 |
| 28 最終ゲート | 実行結果は検証節と集計 | 最新remote CIと実環境ゲートを別判定 |
| 29 公開準備 | 所有者判断待ち・一部未対応 | LICENSE/正式モジュール/報告窓口、SBOM/依存license一覧、配布/署名/公開CI |

正式タグ・Release作成・本番展開は行っていない。後続の公開判断は上記残課題を含む。


## Questionの限定対応（SQLite v14）

公開QuestionのCreate/Update/Announceを、既存の所有権・公開範囲・署名検証と共通の取消ポリシーで扱います。同一のsource版では選択肢と内容が同じ場合の票数増加・終了だけを別revisionで管理します。票数減少・再開・内容変更には新しいsource版が必要です。個別投票や投票者情報、非空の埋め込みコレクションは拒否し、受信原本を書き換えません。Noteとの型変更は拒否します。署名正規化上限4は維持し、未対応署名を参照方式へ降格しません。実サーバー互換性は未検証です。詳細は QUESTION-DESIGN.md（docs内）を参照してください。

今回のQuestion追加後の通常試験は353件成功・11件skip・失敗0。Linux race/実Redisの最新結果は集計JSONを参照。PERFORMANCE.jsonは記載したソース指紋時点の計測であり、Question追加後の性能保証ではありません。

コミット前の最終検証：通常353件成功・11件skip、Linux race/使い捨てRedis368件成功・skip0、失敗0。両者のソース指紋一致・実行中変更なし。go vet、diff check、追加内容の機密情報と文書リンク検査も通過。
