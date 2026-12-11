# 正式公開ゲート

## 第6次の現行判定（2026-12-11）

現行SQLiteはv16。**ソフトウェアの正式公開と、不特定多数が参加する公開リレー運用は、ともに保留。**
[第6次報告](REVIEW6-REPORT.md)、[対応状態JSON](REVIEW6-GATES.json)、
[今回の試験](REVIEW6-TEST-RESULTS.json)、[部分性能測定](REVIEW6-PERFORMANCE.json)を参照する。
下記の第5次以前の証拠と未達項目を保持し、今回の結果へ読み替えない。

CONNECTの共有停止と通知欠落の不可視性を修正したが、通知展開の期限優先/大量流入時の期限内完了、
一般参加解除の段階化、GC pinの範囲限定、低速本文/複数host占有、鍵cache/失効、旧所有権修復、
長期安全性台帳集約は未達。設計差と安全性条件は[REVIEW6-DESIGN](REVIEW6-DESIGN.md)。
raw監視SQLの大規模負荷は共有cacheで消滅せず、500ms内に集計できなければ503となる。
六実装の実通信、独立プロキシのIP秘匿、FreeBSD実機、長時間障害E2E、配布条件の所有者判断は引き続き必要。
v15以前の失われた通知欠落/清掃済み結果は再構築できない。v16を旧バイナリで開かず、rollbackは停止時の旧バックアップを新領域へ復元する。

## 追加ゲート：外部通信プロキシ

HTTP/HTTPS CONNECT・SOCKS5のローカルトンネル試験と、実プロキシでのIP秘匿は別の証拠。
コード`827562d`は実Redis込み通常/race各505項目成功・skip0、CI実行48588129317の
全4ジョブ成功。CIのclean候補/SBOM、二重ビルド、チェックサムと、同コミットの正規改行
ソースからのLinux/FreeBSD再ビルドとの一致を確認した。これを一般的な再現性保証とは扱わない。
外部ネットワークでの配送元IP確認、Squidとの実接続、FreeBSD実機、長時間障害復旧と
負荷試験は未検証。既存の未達事項を削除しない。設定と試験範囲は
[OUTBOUND-PROXY](OUTBOUND-PROXY.md)、実行結果は[VALIDATION](VALIDATION.md)。

判定日：2026-12-10。**未達。正式公開可能とは判定しない。**
現行SQLiteはv15。実装と検証結果は[REVIEW5-REPORT.md](REVIEW5-REPORT.md)、
ソース指紋と通常試験は[REVIEW5-TEST-RESULTS.json](REVIEW5-TEST-RESULTS.json)、
Linux race/実Redisは[REVIEW5-LINUX-RESULTS.json](REVIEW5-LINUX-RESULTS.json)。
第4次までの結果は履歴として保全する。
ソフトウェア公開と、不特定多数が参加するリレー運用は別の判断とする。
標準は招待制・最大100許可ホスト・管理者承認必須を維持する。

## 公開を阻害する既知事項

| 条件 | 状態 | 次の作業 |
| --- | --- | --- |
| v11以前の誤ったObject著者の安全な修復 | 隔離・読み取り専用監査は検証済み。修復は未対応・S | 所有権を自動変更せず、明示的修復と旧Delete/Undo・宛先履歴の分離を設計する |
| 過去Follow IDの記録が完全消失した旧DB | 保証不能 | 復旧した台帳の完全性を確認する。存在しない履歴を新規有効世代と推定しない運用が必要 |
| 六実装との実相互接続 | 未検証 | 独立した送信元/配送先で購読と実際の投稿反映を記録する |
| 独立した署名テストベクトル・複数添付 | Python RFC8785/Ed25519の合成Question fixtureはGoで検証済み。上流生成・RDF/複数添付は未完了 | LOCAL-GATE-VALIDATION.md参照。上流生成物と安全な正規化予算内の互換範囲を検証する |
| FreeBSD rc.d実機・長時間負荷 | 未検証 | 実機の停止/Drain/排他/バックアップ/復元と継続負荷を実施する |
| 削除後のActor鍵取得不能・鍵rotation/失効 | 互換性制限・追加方式は未対応 | 現在は取得不能を拒否する。期限/失効/リプレイ範囲を定義した独立試験が必要 |
| 認証前の低速鍵取得・制御予約枠 | 取得先ホスト2並列/8秒を実装。制御専用枠は未対応 | KEY-FETCH-BUDGET.md参照。低速本文・複数許可ホストによる全体8枠占有は残る |
| HTTP E2E・大量参照Undo・長期容量 | 未検証。100万件合成取消/RSSは計測済み | CANCELLATION-PERFORMANCE.md参照。実HTTPと長時間傾向を別途確認する |
| 大量Actor Deleteの受信予算 | 部分検証。v15の100万原本/参照のSQLite受付は1.359/16.570ms、後続整理694.074/913.446秒 | 承認済み段階処理と回復試験は実装済み。全HTTP・通常Outbox周期・p95/p99・長時間負荷は未測定。詳細は[段階処理](ACTOR-DELETE-STAGING.md) |

旧誤所有権の検出では、正規HTTPS取得の著者と旧DB著者の不一致を
修復候補とする。自動書換え・自動再配送・旧制御通知の転用は禁止する。
停止バックアップを保全し、本文や署名値を含めず対象を調査する。
`audit-ownership`は移行しない読み取り専用集計。正規取得による証明でも
修復でもない。現時点で自動修復・隔離解除CLIはない。

## 品質ゲート

| 項目 | 状態・証拠 |
| --- | --- |
| fmt / tidy / tidy-diff / verify / vet | 第5次の最終実行結果をREVIEW5-REPORTへ記録 |
| 通常テスト / Linux race / 実Redis | 第5次の2つの集計JSONを参照。skipと実測を区別 |
| govulncheck | 固定v1.10.0を現行Goで再構築して実行。REVIEW5-REPORTを参照 |
| Linux/FreeBSD CGO無効ビルド | クロスビルドと実機を区別。第5次の最終実行結果を参照 |
| GitHub Actions | `7ece4246a393`のValidation実行48515775530で全4ジョブ成功。実Redis込み通常/raceは各368件成功・skip0・失敗0。後続コミットは別途確認する |

## 残る機能・運用判断

| 項目 | 状態 |
| --- | --- |
| Question | 限定プロファイルを実装。実通信・独立署名fixtureは未検証。QUESTION-DESIGN.md参照 |
| Service/ApplicationのAnnounce、双方向Follow | 未対応。署名/ループ防御を単純に解除しない |
| Article/Page、追加HTTP/原本署名、別ホストInbox | 未対応。委任・所有関係と試験が必要 |
| 管理者によるActor置換 | 設計候補。新Follow・本人確認・明示承認・監査履歴と旧世代隔離が必要 |
| 大量source解除の再開可能な分割処理 | 未実装。集合SQLで1万/10万/100万件を計測。100万件で受信予算超過が判明。大量参照Undoは未検証 |
| Actor Delete・Tombstone・非公開化・Outbox確定 | 実装・回帰検証済み。実環境での取消反映と専用Actor Deleteクラッシュ競合は別ゲート |
| 暫定/制御metadata・清掃・通常配送枠 | 実装・回帰検証済み。安全性台帳の集約は未対応。RETENTION.md参照 |
| SBOM・依存ライセンス検出一覧 | 対象OS別生成と機密情報検査を実装。未検出はNOASSERTION。RELEASE-PREPARATION.md参照 |
| 未署名候補・チェックサム | Linux/FreeBSDの同一環境二重ビルドとSHA-256生成を実装。署名・公開・独立環境での再現性は未完了 |
| 配布条件・公開CI | 上流表示/全文/ソース提供義務の最終確認、製品LICENSEと公開工程は未完了。CI定義の追加だけでは成功扱いにしない |

## 所有者が決定する事項

ライセンス、正式モジュール名、脆弱性報告窓口は未確定。
この作業でライセンスや正式タグを勝手に選定しない。
正式Releaseと本番展開には所有者の明示指示が必要。
DB更新前は停止バックアップを取得する。v14 DBを旧バイナリへ直接戻さず、
旧版へ戻す場合は停止中に旧バックアップを別領域へ復元して検証する。

## v15のローカル追加検証

[レビュー報告](ACTOR-DELETE-STAGING-REVIEW.md)と[100万件実測](ACTOR-DELETE-STAGING-RESULTS.json)を参照。Linuxの使い捨てRedisを含むunit/race各417成功・skip0、コードコミットのCI4件成功。Linux/FreeBSD候補のCGO無効ビルド、再ビルドbyte一致、SBOM公式schema・実行時依存・7チェックサムを確認した。実サーバー連合、FreeBSD実機、配布の所有者/ライセンス、長期負荷、独立再現性をこの証拠で代替しない。
