# 第7次独立レビュー

独立レビュアーは親実装者と別コンテキストで、変更を加えず差分と既存コードを読んだ。試験の実行・性能の合否・実機の検証を代理したものではない。

## 指摘と再レビュー

| ID | 重要度 | 問題と対応 | 再レビュー |
| --- | --- | --- | --- |
| IR7-01 | Important | 通常要求の遅いdefer終了が別要求のhalf-open probeを解放できる。App単調sequenceのleaseを返し、取得した同leaseだけ解放するよう修正。旧成功のepoch確認も維持 | 旧要求から新probeを解除できない回帰を追加。lease照合の解消を確認 |
| IR7-02 | Important | LIMITだけでは、該当なしの過去原本を無制限に走査する。本文のOR終端検索を除き、局所終端清掃と期限索引を分離。さらにpending/queued原本だけの予定表を導入し、期限範囲からCROSS JOINする | insert/state/Retry/expiry変更が同Txで同期し、過去空本文の恒久全走査を除去したことを確認。2秒contextと各1000件を確認 |

## その他の確認

Actor Delete専用GC条件は恒久削除Actorと同ActorのDelete sourceを照合する。結果台帳は配送/messageの寿命から独立し、triggerは配送ID・通知ID・recipient/Follow/Inbox・旧generationを照合する。候補unexpanded/audience0、歴史的audience確認、expired/ineligible、not_targetedの確定境界を確認した。旧checkedのunknownを既知のHTTP結果へ推測変換しない。

期限優先schedulerはretry_afterを保持し、偶数turnの期限順と奇数turnのtouched順を使う。成功/失敗でtouchedが進むことを確認した。継続流入下の期限内完了はコードレビューでは確定しない。

最終読み取りでは今回追加差分の未解決Critical/Importantは未確認。監視複合障害、実proxy、負荷中の公平性、旧DB/GC/復元の実測は別の証拠で判定する。旧checked audienceのmarker引継ぎは、その後に専用RED→GREENを追加し、結果自体はunknownのまま維持した。

## 成果物・文書の別独立レビュー

別の新規コンテキストでLICENSE同梱、SBOM root MIT、manifest hash、第三者evidence保全、報告/JSON/ゲートの完了主張と機密混入を確認した。新規Critical/Importantは未確認。候補検証を完了形で書いていた状態表1箇所を、実測前は準備済みへ修正した。既存Python単体試験は新しいMITフィールドの統合検査を代替しないため、候補生成後にLICENSEバイト・hash・SHA256SUMS・SBOM rootを個別照合する。

## 成果物の実測照合

成果物レビューで指定された個別照合をclean実装コミットの生成物に対して実行した。LICENSEバイト一致、manifest hash、SHA256SUMSへの同梱、SBOM root MIT、公式schema、バイナリ依存一致が成功した。未pushの修正を既存CI成功扱いにせず、正式公開承認と区別する。
