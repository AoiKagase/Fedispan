# 第6次レビュー作業計画

対象基準：`f3aeb9724145a4d444235045041cf3e8adb4c45b`。開始時のmasterとHEADは一致、作業ツリーはクリーン。残課題の正本はRELEASE-GATES.md。過去の結果と今回の実測を分離する。

## 契約と進め方

SQLite正本、mkq v1.7.0公式AddBulk/EnqueueBatch、参加世代・版障壁・署名・SSRF/TLS・プロキシfail-closedを維持する。Actor Delete以外の202条件とHTTP410の原子的確定を変更しない。依存更新、旧所有権自動修復、正式タグ・Release・配布・設定変更は行わない。機密情報を成果物へ記録しない。

1. [x] 全16項目を既存コード・過去レビュー・公開ゲートに照合する。独立レビュアーが認証・認可・資源制限・CIを読み取り専用で確認する。
2. [x] R6-01/03：`internal/federation/proxy*.go`、`internal/relay/relay.go`の失敗分類・half-open・キャンセル・版障壁を調査。CONNECT応答で正常宛先まで遮断される再現テストを先に実行し、確実な全体障害と原因不明の交渉失敗を分離する。固定分類のmetricsを追加する。
3. [x] R6-02/05：`internal/store/actor_delete_staging.go`と管理画面で、原本期限切れ通知欠落・指示公平性・GC証拠保持を調査。期限切れを永続計数し、展開完了とHTTP結果を区別する回帰を先に実行する。必要なschema更新は既存移行・復元試験を伴う。
4. [x] R6-04/06～10/13：大規模同期取消の契約差、受信予算、キャッシュ、隔離修復、恒久台帳、監視SQLを評価する。安全性の証明できない変更は実装せず、具体的設計と未達ゲートを残す。監視の反復集計負荷を回帰・実測で確認する。
5. [x] R6-11/12/14～16：実行可能な通常/race/実Redis/クラッシュ/容量/バックアップ/脆弱性/ビルド/候補・SBOM・checksumを実行する。正規上流の版/SHA取得を試す。外部環境・FreeBSD実機・長時間E2Eの不足は未検証と記録する。独立差分レビューの重大指摘を修正し全体回帰後、報告・JSON・関連文書を整合させる。

## 対応表

| ID | 調査・対応の焦点 | 主な対象 | 合格または残課題の証拠 |
| --- | --- | --- | --- |
| R6-01 | CONNECT分類、正常A/異常B、古い成功、probe取消 | federation/proxy、relay | 回帰と固定分類metrics |
| R6-02 | 期限内優先・期限切れ通知の永続計数 | store/actor_delete_staging、webui | 期限切れ/再起動/旧世代回帰 |
| R6-03 | BeginAttempt後の不明結果と保守的障壁 | relay、delivery_versions、question_delivery | 送信段階別契約と回帰 |
| R6-04 | 同期取消の安全な段階化設計 | store/membership・取消 | 既存410原子性を維持した設計差分 |
| R6-05 | 公平性、失敗backoff、GC、rowid | staging、retention | 再開回帰と容量限界 |
| R6-06 | 低速本文・鍵取得・CPU予算 | relay/inbox | 枠解放と残る飢餓条件 |
| R6-07 | 鍵の所有・TTL・rotation・失効 | federation/fetch | 先行設計、安全に扱えないケース |
| R6-08 | 読取監査・承認付き修復 | store/ownership | 自動修復禁止とdry-run設計 |
| R6-09 | 安全性台帳・物理容量 | retention | 保持/集約可否・容量手順 |
| R6-10 | 集計SQLの反復負荷 | store/proxy、webui | 集計制限と規模別測定 |
| R6-11 | 独立プロキシ・IP秘匿 | outbound-proxy資料 | 実測と環境不足を分離 |
| R6-12 | 六実装の上流と実通信 | compatibility資料 | 版/SHA、実反映は独立ゲート |
| R6-13 | 追加互換・循環配送 | relay、mkqadapter | 採否と安全性条件 |
| R6-14 | 1万/10万/100万、障害E2E | benchmarks、tools | 部分測定をE2Eへ読み替えない |
| R6-15 | FreeBSD実機 | deployment資料 | 未実機なら手順・期待結果 |
| R6-16 | RC・SBOM・CI・配布判断 | tools、workflows、README | 所有者判断を保留 |

## レビュー重点

原因不明CONNECTを全体障害と誤認しないこと、期限切れをリモート削除成功と扱わないこと、再参加旧世代が復活しないこと、GCが取消証拠を失わないこと、監視取得がSQLiteを連続占有しないことを優先する。新規不具合はRED→GREENを記録し、通常・raceの成功/失敗/skip件数をJSONへ保存する。

全16項目の調査・対応判定、実装可能な修正、最終全体回帰、独立再レビュー、結果保存を実施した。未実装/環境不足/所有者判断はREVIEW6-GATES.jsonとRELEASE-GATES.mdに残し、公開合格とは扱わない。
