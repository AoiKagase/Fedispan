# 正式公開ゲート

## 現行判定（2026-12-12・SQLite v21・mkq v1.8.0）

**開発中ソースの公開は所有者承認済みで、リポジトリは公開済みです。段階1の限定招待運用は第10次P0修正とステージング受入合格が条件、不特定多数が参加する公開リレー運用は不可です。** 正式な配布Releaseの未達は別に保持します。招待制・最大100許可ホスト・管理者承認必須を維持します。

運用段階は0: 隔離ステージング、1: 招待2〜5ホスト、2: 招待10〜100ホスト、3: 公開リレー不可です。緊急停止は「egress遮断→リバースプロキシで連合受付503→サービス停止→停止確認→保全→明示的な再開」。`allowed_hosts: []`やRedis FLUSHALLで代替しません。[OS別手順と機能15/障害9項目](REVIEW10-OPERATIONS.md)を参照してください。定量値は暫定の観測目安で、製品契約ではありません。

第10次Aは、設定差戻し経路のREDを追加承認により修正し、検出時の永続取消とCLI整理必須化を実装しました。最新ローカル通常/raceは各673成功・失敗0・skip12。GitHub Actionsはpush禁止により未実施です。[第10次報告](REVIEW10-REPORT.md)で対照RED/GREENと分けています。ステージング受入を含む残存ゲートの合格前に招待運用を開始しません。

第9次の実装・追加修正・検証は[REVIEW9-REPORT](REVIEW9-REPORT.md)へ集約します。v20の予約trigger差替え、空き宛先選択、Undo直接展開と旧台帳排出、期限保守・起床・容量回復によって、既存の実環境ゲートや同期Undo経路の未達を解消済みとは扱いません。

第9次の通常配送と受付のp95は改善しましたが、制御p95中央値とRedis操作数は増加し、全指標の非退行は保留です。候補SQLの返却件数は有界でも、queued先行行の内部生行走査上限は追加承認どおり保証しません。具体的な値と測定範囲は同報告を参照してください。第10次の最新ローカル件数とGitHub Actionsの状態は[第10次報告](REVIEW10-REPORT.md)で分けて記録します。過去の647成功/skip10を現行結果として扱いません。

実装状況は[IMPLEMENTATION](IMPLEMENTATION.md)、第6次の対応範囲は[報告](REVIEW6-REPORT.md)と[設計](REVIEW6-DESIGN.md)、対象別の証拠は[VALIDATION](VALIDATION.md)を参照してください。以下は残っている条件です。以前のレビューで完了した実装を新規TODOとして再掲しません。

## 実装・設計の未達

| 条件 | 現状と必要な作業 |
| --- | --- |
| 旧Object誤所有権と消失したFollow履歴 | 隔離・読み取り専用`audit-ownership`は実装済み。証拠付き修復・明示承認・履歴分離・rollbackは未実装。完全消失した過去Followを推測で補わない |
| Actor Deleteの期限・公平性 | 段階受付、v17世代別結果、期限優先と通常整理の交互処理を実装。大量継続流入時の期限内完了、GC pin範囲限定・残作業推定は未達 |
| 一般参加解除の大量取消 | 第8次の所有者承認によりv18で実装。即時の参加禁止と取消指示、後続の有界取消/件数確定を分離。長時間公平性・GC pin縮小・全障害matrixは未達 |
| 認証前の資源占有 | 第10次で全取得経路にホスト別2 req/s・burst 4、合算8 req/s・burst 16、最大100ホスト状態を追加。既存2並列/8秒・全体枠・認証後枠は維持。低速本文・複数許可ホストの全8枠占有と同期正規化CPUの中断は残る。未認証種別への優先枠は追加しない。[鍵取得予算](KEY-FETCH-BUDGET.md) |
| 鍵取得・失効 | 毎回fresh取得。削除後の鍵取得不能は認証成功にしない。安全なcache、rotation/失効、replayと削除後認証は未対応 |
| 長期安全性台帳・容量 | 保持と清掃は実装済み。安全な集約・長期容量予測は未達。[RETENTION](RETENTION.md) |
| 大規模監視SQL | 5秒共有cache・500ms予算と軽量監視の障害分離を実装。DB集計の失敗・staleを明示し軽量metricsを継続する。raw SQLの負荷改善、複合障害と配送への影響は未達。認可へcacheを使わない |

旧所有権を自動変更・自動公開せず、旧制御通知や宛先履歴を転用しません。停止バックアップを保全し、本文・署名値を出さずに調査します。隔離解除CLIはありません。

## 実環境・性能の未達

| 条件 | 必要な証拠 |
| --- | --- |
| 六実装との相互接続 | Mastodon / Misskey / Elythia / Iceshrimp.NET / Pleroma / Akkomaで購読・投稿・編集・削除・公開範囲変更・退会を実測する。上流ソース調査と区別する |
| 独立署名ベクトル・複数添付 | Python RFC8785/Ed25519の合成Question fixtureは検証済み。上流生成物、RDF/複数添付と安全な正規化予算内の互換範囲は未完了 |
| 外部通信プロキシ | ローカルトンネル回帰は実施済み。独立した外部proxyでのIP秘匿、Squid、IPv6経路、OS egress設定と障害復旧を実測する |
| FreeBSD実機・サービス運用 | rc.d / daemon / PID / lock / SIGTERM / Drain、Redis/proxy障害・容量不足・バックアップ復元を実機で確認する。CGO無効クロスビルドで代替しない |
| 長時間・全HTTP・大量参照Undo | E2E p50/p95/p99、通常Outbox周期、CPU/RSS、複合障害・継続大量流入下の公平性と容量を測定する。100万件合成SQL/APIの単発測定を公開SLOとしない |

手順・制限は[互換性](ACTIVITYPUB-COMPATIBILITY.md)、[プロキシ](OUTBOUND-PROXY.md)、[運用](REVIEW6-OPERATIONS.md)、[取消性能](CANCELLATION-PERFORMANCE.md)、[段階処理](ACTOR-DELETE-STAGING.md)に保持します。

## 完了した実装と検証の境界

公式AddBulk、Actor Delete、旧所有権隔離、限定Question、Tombstone検査、Outbox確定/通常配送枠、容量抑止、管理画面・監視、停止バックアップ/復元は実装済みです。Actor Deleteの段階処理も実装済みで、一般解除の段階化とは区別します。

Linux/FreeBSD候補・二重ビルド・SBOM・ライセンス検出・checksum生成は実施済みです。製品MITの採用は決定済みです。署名・公開、第三者条件確認、独立環境の再現性は完了していません。Questionの合成独立署名fixtureも実施済みですが、実通信と上流生成fixtureは別ゲートです。

fmt・tidy・verify・通常/race・実Redis・vet・govulncheck・クロスビルド・CIは、[検証記録](VALIDATION.md)の対象ソースごとに判定します。第5次、v15、外部通信プロキシの成功件数・CIを第6次や後続コードへ流用しません。

## 追加機能と所有者判断

Service/Application/Bot Announce、Article/Page、双方向Follow、別ホストInbox、追加HTTP/原本署名、Actor置換、Valkey/共有waiterは未対応または未検証です。対応する場合は委任・所有関係・ループ防御・旧世代隔離と試験を併せて設計し、既存の拒否条件を単純に解除しません。

製品ライセンスは所有者指定のMITです。正式モジュール名、脆弱性報告窓口、署名鍵、上流表示/全文/ソース提供義務の最終確認は所有者判断待ちです。手順は[公開準備](RELEASE-PREPARATION.md)。正式Release・タグ・外部配布・本番展開には所有者の明示指示が必要です。

更新前に停止バックアップを取得し、v18 DBを旧バイナリで開きません。rollbackは停止時の旧バックアップを新しい領域へ復元し、整合性を検査します。v15以前に失われた通知欠落・GC済み結果を推測で復元しません。


## 第7次時点の更新（v17・履歴）

[第7次報告](REVIEW7-REPORT.md)・[状態JSON](REVIEW7-GATES.json)・[試験](REVIEW7-TEST-RESULTS.json)・[性能](REVIEW7-PERFORMANCE.json)を現在の証拠とする。上記第6次の残課題を削除せず、次の差分だけを更新する。

| 条件 | 現行の状態 |
| --- | --- |
| 監視・公開集計 | 軽量metricsはDB失敗中も継続。成功/試行/最終正常時刻・staleを明示。公開失敗cache、同時待機抑止、同意再確認を追加。raw集計、複合障害matrix、全配送との負荷競合は未達 |
| Actor Delete | 実形状GC、凍結世代別結果、移行/復元/GC後保持を実装。期限優先と通常整理を交互化。広いGC pin縮小・継続流入下の期限内完了・正確な残作業予測は未達 |
| 原本保守 | Finish/受信の局所清掃と予定表/期限索引の有界清掃を実装。大規模Finish測定を追加。期限切れ本文の長時間滞留上限とHTTP E2E合格は未保証 |
| プロキシ | 曖昧障害の宛先別待機・Jitter・単一probe leaseを実装。共有half-openの実環境公平性、新規/既存トンネル成功の分離、独立送信元IP観測は未達 |
| 配布 | MIT採用、LICENSE/SBOM/manifestへ反映。基準CIと開始master CIは成功。現在ブランチremote CI、署名鍵、第三者条件、正式公開承認は未達 |

100万件の同期HTTP410解除は依然長い。段階化は即時物理取消/件数確定の契約変更を伴い、所有者承認前には行わない。旧unknown/消失結果を成功や欠落先へ推測変換しない。認証前資源分離、安全な鍵共有取得、承認付き旧所有権修復、長期安全性台帳集約、実相互接続・実proxy・FreeBSD実機・長時間負荷は引き続き残る。

## 第8次の現行更新（v18）

[報告](REVIEW8-REPORT.md)・[試験](REVIEW8-TEST-RESULTS.json)・[性能](REVIEW8-PERFORMANCE.json)・[状態](REVIEW8-GATES.json)を参照する。上記第7次の「一般参加解除段階化は未実装/承認前」は過去状態。所有者承認によりv18の即時禁止・後続取消/件数確定を実装した。対象世代・POST identity・Inbox・approved照合、制御原本と他著者保護は維持する。

| 条件 | 現在の判定 |
| --- | --- |
| ローカル保守と監視 | Redisから独立したrunner、sample失敗後の必須清掃、positive-body索引、有界連続清掃、busy時の最後の正常sample、固定名保守metricsを実装。長時間競合と滞留上限は未保証 |
| 一般参加解除 | v18のcursor/recipient分割/会計/再試行/未確定表示を実装。100万件の受付と後続整理を分離測定。広いGC pinと継続大量流入は残る |
| Actor Delete容量 | 新規候補の永続結果への重複保持を抑止。旧not_targeted/unknownの自動消去・推測修復は行わない |
| mkq | 型付き破損隔離、実Redis独立probe、Delay/SharedWaiter測定。所属API等は既存上流Issueへの追加案。自然発生原因、全crash境界、全監視接続は未完了 |
| 公開と実環境 | MIT決定を維持。ソフトウェア正式公開/公開リレー運用とも保留。六実装・独立署名fixture・実IP秘匿・FreeBSD実機・Valkey・長時間HTTP/正式配布条件は継承 |
