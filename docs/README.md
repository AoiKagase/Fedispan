# ドキュメント案内

現行はSQLite v22・mkq v1.8.0（公式AddBulk）です。文書ごとの役割を以下に示します。レビュー報告・計画・実験結果は対象時点の記録であり、現行TODOや公開許可を意味しません。[第11次レビュー](REVIEW11-REPORT.md)、[第10次レビュー](REVIEW10-REPORT.md)と[mkq精査](MKQ-REVIEW.md)を参照してください。

## 現行仕様と運用

| 読みたい内容 | 文書 |
| --- | --- |
| 起動・参加・管理の入口 | [README](../README.md) |
| 構成・永続性・キュー・通信の設計 | [DESIGN](DESIGN.md) |
| 実装済みと残作業 | [IMPLEMENTATION](IMPLEMENTATION.md) |
| Activityの認可・配送・取消・移行 | [LIFECYCLE](LIFECYCLE.md) |
| Actor Deleteの202例外・通知会計 | [ACTOR-DELETE-STAGING](ACTOR-DELETE-STAGING.md) |
| 公開Questionの限定対応 | [QUESTION-DESIGN](QUESTION-DESIGN.md) |
| 外部通信プロキシ | [OUTBOUND-PROXY](OUTBOUND-PROXY.md) |
| 保持期間・安全性台帳・容量 | [RETENTION](RETENTION.md) |
| 鍵取得の予算と制限 | [KEY-FETCH-BUDGET](KEY-FETCH-BUDGET.md) |
| 公開画面と管理UI | [UI-DESIGN](UI-DESIGN.md) |

## 公開判断と検証

| 用途 | 文書 |
| --- | --- |
| 未達条件と所有者判断 | [RELEASE-GATES](RELEASE-GATES.md) |
| 第10次の承認済み設計と追加判断 | [REVIEW10-PLAN](REVIEW10-PLAN.md) |
| 第10次のローカル結果・CI未実施・残存RED | [REVIEW10-REPORT](REVIEW10-REPORT.md) |
| 運用段階・OS緊急停止・機能15/障害9の受入 | [REVIEW10-OPERATIONS](REVIEW10-OPERATIONS.md) |
| 証拠の対象・実行方法・過去記録 | [VALIDATION](VALIDATION.md) |
| 上流調査と実通信手順 | [ACTIVITYPUB-COMPATIBILITY](ACTIVITYPUB-COMPATIBILITY.md) |
| 第6次の設計差と実環境手順 | [REVIEW6-DESIGN](REVIEW6-DESIGN.md)、[REVIEW6-OPERATIONS](REVIEW6-OPERATIONS.md) |
| 候補・SBOM・ライセンス検出・署名前の確認 | [RELEASE-PREPARATION](RELEASE-PREPARATION.md) |

## レビュー・測定の履歴

| 対象 | 記録 |
| --- | --- |
| 第6次・SQLite v16 | [報告](REVIEW6-REPORT.md)、[独立レビュー](REVIEW6-INDEPENDENT-REVIEW.md)、[通知会計](REVIEW6-STAGING-NOTES.md)、[上流取得](REVIEW6-UPSTREAM.md) |
| Actor Delete段階処理・v15 | [レビュー](ACTOR-DELETE-STAGING-REVIEW.md)、[承認済み提案](ACTOR-DELETE-STAGING-PROPOSAL.md) |
| 第5次・v14 | [報告](REVIEW5-REPORT.md)、[追加ローカル検証](LOCAL-GATE-VALIDATION.md) |
| 第4次・v12 | [報告](REVIEW4-REPORT.md) |
| 第3次以前・v10以前 | [第3次](REVIEW3-REPORT.md)、[レビュー修正](REVIEW-FIXES.md)、[検証原記録](history/VALIDATION-HISTORY.md) |

[取消性能](CANCELLATION-PERFORMANCE.md)、[不採用の集合走査実験](ACTOR-DELETE-SELECTION.md)、`experiments/`のpatch/JSONは合成条件・採否の証拠です。`superpowers/`と`REVIEW*-PLAN.md`は作業時点の計画で、完了済みの作業を新たなTODOとして扱いません。測定JSON・ログは改変せず保持します。
