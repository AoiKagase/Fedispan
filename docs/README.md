# FediSpan ドキュメント

[プロジェクト概要・ビルド](../README.md) · [公開判定](RELEASE-GATES.md) · [検証記録](VALIDATION.md) · [非公開の脆弱性報告](../SECURITY.md)

現行構成は SQLite v23、mkq v1.8.0、Go 1.27.5 以上です。旧 DB の移行には対応していません。

## 公開前に読む順序

| 作業 | 使用する資料 |
| --- | --- |
| 1. 公開できる範囲を決める | [段階別の公開条件](RELEASE-GATES.md) · [178項目のチェックリスト](REVIEW12-CHECKLIST.md) |
| 2. 案内専用の入口を隔離環境で検証する | [起動と外部確認](REVIEW10-OPERATIONS.md#協力依頼のために案内だけを公開する手順案) · [discovery の検証範囲](REVIEW15-REPORT.md) |
| 3. 協力先と接続方式を決める | [7実装の比較と記録項目](REVIEW12-COMPATIBILITY.md) · [相互購読の設定](REVIEW16-REPORT.md) |
| 4. 招待運用の可否を確認する | [参加解除・緊急停止・機能15件と障害9件の受入手順](REVIEW10-OPERATIONS.md) · [通信試験](REVIEW12-TESTS.md) |
| 5. 配布物を準備する | [署名・SBOM・ライセンスの確認](RELEASE-PREPARATION.md) · [MIT ライセンス](../LICENSE) |

## 設計と運用

| 読みたい内容 | 文書 |
| --- | --- |
| 起動・参加・管理の入口 | [README](../README.md) |
| 構成・永続性・キュー・通信の設計 | [DESIGN](DESIGN.md) |
| 実装済みと残作業 | [IMPLEMENTATION](IMPLEMENTATION.md) |
| Activityの認可・配送・取消 | [LIFECYCLE](LIFECYCLE.md) |
| Actor Deleteの202例外・通知会計 | [ACTOR-DELETE-STAGING](ACTOR-DELETE-STAGING.md) |
| 公開Questionの限定対応 | [QUESTION-DESIGN](QUESTION-DESIGN.md) |
| 外部通信プロキシ | [OUTBOUND-PROXY](OUTBOUND-PROXY.md) |
| 保持期間・安全性台帳・容量 | [RETENTION](RETENTION.md) |
| 鍵取得の予算と制限 | [KEY-FETCH-BUDGET](KEY-FETCH-BUDGET.md) |
| 公開画面と管理UI | [UI-DESIGN](UI-DESIGN.md) |
| 相互購読の解除と逆Undoの再試行 | [追加修正1の設計](REVIEW16-FIX1-DESIGN.md) · [停止中の操作](REVIEW10-OPERATIONS.md#相互購読先を招待から外す場合第16次追加修正1) |
| 上流実装とキューの調査 | [ActivityPub](ACTIVITYPUB-COMPATIBILITY.md) · [mkq](MKQ-REVIEW.md) |

## レビュー・測定の履歴

各報告は記録時点の仕様と試験結果です。公開可否は[現行判定](RELEASE-GATES.md)で確認してください。旧版の判定経緯は[公開判断の履歴](history/RELEASE-GATES-HISTORY.md)にまとめています。

| 対象 | 記録 |
| --- | --- |
| 第16次・相互購読 | [設計](REVIEW16-DESIGN.md) · [報告](REVIEW16-REPORT.md) · [追加修正1](REVIEW16-FIX1-DESIGN.md) |
| 第15次・案内専用起動 | [設計](REVIEW15-DESIGN.md) · [報告](REVIEW15-REPORT.md) |
| 第14次・通常配送と案内用入口 | [計画](REVIEW14-PLAN.md) · [報告](REVIEW14-REPORT.md) |
| 第13次・通信制御 | [計画](REVIEW13-PLAN.md) · [報告](REVIEW13-REPORT.md) |
| 第12次・互換性 | [報告](REVIEW12-REPORT.md) · [試験範囲](REVIEW12-TESTS.md) |
| 第11次・新規DBとAccept | [報告](REVIEW11-REPORT.md) |
| 第10次・招待と停止 | [計画](REVIEW10-PLAN.md) · [報告](REVIEW10-REPORT.md) |
| 第7〜9次・配送と取消 | [第9次](REVIEW9-REPORT.md) · [第8次](REVIEW8-REPORT.md) · [第7次](REVIEW7-REPORT.md) |
| 第6次・SQLite v16 | [報告](REVIEW6-REPORT.md)、[設計](REVIEW6-DESIGN.md)、[運用](REVIEW6-OPERATIONS.md)、[独立レビュー](REVIEW6-INDEPENDENT-REVIEW.md)、[通知会計](REVIEW6-STAGING-NOTES.md)、[上流取得](REVIEW6-UPSTREAM.md) |
| Actor Delete段階処理・v15 | [レビュー](ACTOR-DELETE-STAGING-REVIEW.md)、[承認済み提案](ACTOR-DELETE-STAGING-PROPOSAL.md) |
| 第5次・v14 | [報告](REVIEW5-REPORT.md)、[追加ローカル検証](LOCAL-GATE-VALIDATION.md) |
| 第4次・v12 | [報告](REVIEW4-REPORT.md) |
| 第3次以前・v10以前 | [第3次](REVIEW3-REPORT.md)、[レビュー修正](REVIEW-FIXES.md)、[検証原記録](history/VALIDATION-HISTORY.md) |

[取消性能](CANCELLATION-PERFORMANCE.md)、[不採用の集合走査実験](ACTOR-DELETE-SELECTION.md)、`experiments/`のpatch/JSONは合成条件・採否の証拠です。`superpowers/`と`REVIEW*-PLAN.md`は作業時点の計画で、完了済みの作業を新たなTODOとして扱いません。測定JSON・ログは改変せず保持します。
