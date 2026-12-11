# 第7次レビュー修正・公開前品質報告

開始点はcleanなmaster/origin/master `0076047b4ae30e576e56bca9fc759725976e8a72`、依頼の基準は`33b6b36`。専用ブランチは`codex/review7`。現行SQLiteはv17、mkq v1.7.0公式AddBulk/EnqueueBatchを維持する。

**ソフトウェア正式公開：保留。公開リレー運用：保留。** 製品ライセンスは所有者指定のMITとした。正式Release・タグ・本番展開・repository設定変更は行っていない。公開ゲートの正本は[RELEASE-GATES](RELEASE-GATES.md)。

## R7の対応

| 指摘 | 状態・変更 | 試験と残る境界 |
| --- | --- | --- |
| R7-01 監視障害分離 | 部分対応。DB失敗中も軽量metricsとプロキシ観測を取得。集計成功、試行/最終成功時刻、age/staleを分離。最後の正常値を保持し、初回失敗を0件表示しない。overviewも部分表示。取得は要求キャンセルと分離しTryLockで待機を積まない | closed DB・正常値保持・取消・64同時scrape回帰。timeout/FULL/Redis/proxy停止を重ねた全組合せは未検証。生SQL高速化は別ゲート |
| R7-02 Actor Delete GC | 修正済み。Actor URIをObjectと誤認するGC条件を修正。恒久Actor台帳と同Actor/対象のDelete sourceを照合。未完了指示pin、復活/ID再利用防止、宛先証拠を保持 | object_refを改変しないstaged終端状態別GCとsmall同期GC。v15/v16移行・v17 snapshot復元・GC後結果保持。sentは遠隔削除成功ではない |
| R7-03 清掃ホットパス | 修正済み。FinishとforwardTxは当該messageだけを清掃。期限保守はpending/queued原本だけの予定表とpositive-body期限索引を使用。取消/本文各1000件・2秒context。予定表は同Txのtriggerで終端/Retry/期限変更と同期 | 無関係な本文更新を拒否する回帰でRED→GREEN。規模別Finish/保守測定。継続大量流入下の期限切れ本文滞留上限は未保証。期限切れ送信判定は維持 |
| R7-04 世代別通知結果 | 修正済み。v17独立結果台帳に通知/対象Actor・凍結recipient/Follow/Inbox・配送identity/世代・結果/時刻。候補と確認済みaudienceを分離。GC後保持、triggerによる同Tx更新 | small/staged、期限切れ、移行/復元、旧checkedのunknown保存を回帰。既に消失した旧結果を補完しない。再通知機能は導入しない |
| R7-05 曖昧CONNECT待機 | 部分対応。宛先別指数待機、30秒開始・Jitter・10分上限・単一probe lease。正常他宛先を止めず、通常試行を消費しない。応答待ちEOF/reset/timeoutを共有障害から分離 | 旧要求/旧成功・probe・上限・正常他宛先の回帰。共有認証/DNS/TCP/TLSはfail-closed。実proxy混在・half-open公平性・既存トンネルと新規接続成功の分離は未達 |
| R7-06 公開集計負荷 | 部分対応。失敗も10秒cache、TryLockで待機を積まず、履歴取得を要求キャンセルと分離。cache hitでも小さい公開メンバー一覧を再検査し、同意/参加変更を除外 | 同意取り消しと失敗再実行抑止回帰。公開同意ありの履歴SQLを規模別測定。公開HTTPの長時間/攻撃混在時の配送影響は未検証 |
| R7-07 性能 | 部分対応。1万/10万/100万の実安全性台帳で複数API、旧全体清掃SQL、待機、DB/WAL/SHM、query plan、command全体CPU/RSSを測定 | [性能JSON](REVIEW7-PERFORMANCE.json)。少数試行の尾部分位をSLOにしない。容量超過時のIngest/Publish/Retryは明示的な拒否測定。大参照Undo・trigger単体・HTTP E2E・長時間負荷は未達 |
| R7-08 配布整合性 | 部分対応。MIT/LICENSE同梱とmanifest hash。基準/開始master CIを取得。最終cleanコミットの未署名候補・SBOM・checksumは外部出力で検証する | 旧dirty候補は履歴のまま。未pushの修正に旧CI成功を流用しない。正式配布・独立環境再現性・署名鍵は未達 |

## 第6次以前の残課題

Actor Deleteは期限優先turnとtouched順turnを交互に使い、retry_afterを保持する。単一/複数指示・失敗譲歩の回帰を維持し、期限優先と通常整理の交互進行を追加試験した。継続過負荷の期限内完了、残作業量の正確な予測、広いGC pinの縮小は未達。参照Undoに必要な証拠とcursorを失うpin削除は行わない。

一般解除はHTTP410のdead・残存cancel・元世代source取消・件数を同Txで確定する契約を維持する。100万件の同期解除は依然長く、段階化には所有者承認が必要。[設計](REVIEW7-DESIGN.md)と[第6次案](REVIEW6-DESIGN.md)に差分を保持し、他の修正は中断しなかった。

認証前8枠の低速本文占有、認証済み制御の予約、鍵の重複取得抑止/失効、証拠付き旧所有権修復CLIは未実装。現行の毎回fresh取得・予算・所有権隔離を維持する。鍵取得の共有処理は待機者キャンセル/取得期限と失効の独立回帰が必要で、単純TTL/stale fallbackを追加していない。所有権修復は正規証拠・dry-run・明示承認・CAS/監査・停止backupが揃うまで自動化しない。

長期台帳の無条件TTL削除はしない。合成測定のDB/WAL/SHMを物理容量の部分証拠とし、停止backup、復元先、移行作業域、保留通知を別に確保する。安全な集約・長期増加予測は未達。過去R6-01～16と第5次以前のゲートは[対応JSON](REVIEW7-GATES.json)と正本へ引き継ぐ。

## 回帰・独立レビュー

新規の監視503/正常値消失、実形状Actor Delete GC、Finishの他原本更新、結果台帳欠落、公開同意cache、期限優先、旧checked audience欠落をRED→GREENで確認した。初回Linux全体試験の旧DB fixture2件失敗は、v17 triggerを残したまま参照先をDROPしたためで、fixtureを修正した。本番migrationや安全性条件を緩和していない。

[独立レビュー](REVIEW7-INDEPENDENT-REVIEW.md)は仕様/品質と試験結果を分離した。Importantのprobe lease競合と期限清掃の全走査を修正し再レビューした。追加差分に未解決Critical/Importantは未確認であり、脆弱性不存在や実機合格を意味しない。

検査対象・件数・初回失敗・環境差は[試験JSON](REVIEW7-TEST-RESULTS.json)。通常/raceは使い捨てRedisと実プロセスのクラッシュ・復元回帰を含む。性能試験だけは明示起動とし通常suiteではskipする。WindowsのPythonは6成功/3 Unix専用skip、Linuxは9成功。監視の全複合障害、六実装との実通信、独立署名fixture、独立proxyのIP秘匿、FreeBSD実機、長時間E2Eは未検証。

## CIと配布

依頼基準の[run 48696239936](https://github.com/AoiKagase/Fedispan/actions/runs/48696239936)は4job成功。ログ内の全体通常/race JSON結果は合計1072成功・失敗0・skip0（同じcaseの反復を重複除外しない）。別のverbose重点試験をこの件数へ加算していない。開始masterの[run 48697426677](https://github.com/AoiKagase/Fedispan/actions/runs/48697426677)も成功。CIとローカルはGo1.27.5、CGO無効のLinux/FreeBSD候補はtrimpath/buildvcs=falseで照合する。今回ブランチのremote CIは未実行。

最終候補はcleanコミットSHA・全source fingerprint・MIT hash・SBOM・SHA-256で旧dirty候補から区別する。第三者の全文/表示/ソース提供義務、正式モジュール名、脆弱性報告窓口、配布署名鍵と公開承認は未決。未検証環境の具体的操作と期待結果は[第6次運用](REVIEW6-OPERATIONS.md)、[互換性](ACTIVITYPUB-COMPATIBILITY.md)、[プロキシ](OUTBOUND-PROXY.md)を継承する。

## 規模別測定の読み方

| 台帳件数 | Finish p95 ms（31回） | 旧本文全体清掃SQL p95 ms（3回） | 公開混在履歴 p95 ms（3回） | HTTP410 ms（1回） |
| --- | --- | --- | --- | --- |
| 10000 | 2.124 | 10.266 | 4.989 | 154.372 |
| 100000 | 2.155 | 117.735 | 43.915 | 1767.054 |
| 1000000 | 2.378 | 1307.985 | 476.981 | 18681.597 |

旧比較は本文清掃SQL単体であり旧Finish全体ではない。少数標本のp95/p99は安定した尾部推定ではない。100万件の期限保守p95は約0.57msだが、測定時は期限内原本が主体で、継続大量期限切れ時の消去能力を証明しない。公開混在履歴は半数をsentへ変更した後のSQL測定であり、HTTP負荷ではない。

最終Linux実Redisの通常/raceは各549成功・失敗0・skip1。skipは明示起動の性能試験のみ。runtime fingerprintは相対入力名とLF正規化テキストによる比較用で、配布manifestは別途raw全source fingerprintとcleanコミットSHAを記録する。

## clean候補の実測結果

実装コミット`0f8051293b40d506e5e3828f98b61fb1cbe13df0`のclean状態から、Linux/FreeBSD amd64・CGO無効の候補を生成した。両OSで同一環境の二重ビルドが一致。公式CycloneDX 1.6 schema、バイナリとSBOMの依存一致（Linux21/FreeBSD23）、8件SHA-256、LICENSEの同一バイト/manifest hash/SBOM root MITを個別照合した。stdlibのNOASSERTION各1件と第三者条件の最終確認は残る。

候補は未署名・未公開で、source_dirty=falseとコミットSHA/raw全source fingerprintをmanifestへ保存した。詳細は試験JSON。証拠追記後の最終コミットでも同じ生成・検証を行い、最終manifestはソースツリー外の成果物として保存する。runtimeを変えない証拠コミットと、過去dirty候補/未push CIを区別する。
