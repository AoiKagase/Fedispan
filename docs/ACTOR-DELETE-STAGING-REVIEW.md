# Actor Delete v15：公開前ローカル検証

対象コードは `f3bfcfe7b00b58a1146abbbab0c44c435ec94ff7`。Actor Delete限定の202契約変更は2026-12-10に承認済み。
通常Activityの202とHTTP410の原子性、既存の署名・SSRF・JSON-LD・所有権隔離ポリシーを維持した。

## 検証済み

| 項目 | 実測・確認結果 |
| --- | --- |
| Linux全unit / race | それぞれ417成功、失敗0、skip0。使い捨てRedis 8.0.2とRedis実プロセス試験を有効化 |
| 独立CI | コードコミットのrun 48557702583でlinux / security / Linux build / FreeBSD buildの4件成功。ログからunit/race各417成功・skip0を再集計 |
| 静的検査 | `go vet ./...`成功。Go 1.27.5でtidy差分なし。govulncheck v1.10.0は脆弱性なし |
| 障害回復 | SQLite容量不足の実障害、batch rollback、実プロセスkill、再起動、snapshot復元、疎なrowid、Redis停止中の保守進行を回帰試験 |
| 候補生成 | Linux/FreeBSD amd64 CGO=0。両targetの同一環境再ビルドがbyte一致。7チェックサム、公式CycloneDX1.6スキーマ、バイナリ内Go依存との一致を検証 |

候補の詳細は[候補検証データ](ACTOR-DELETE-RELEASE-CANDIDATES.json)。Linuxは22 components/実行時依存21、FreeBSDは24/23。
候補はローカル・未署名・公開未承認。同一環境の再ビルド一致を、独立再現性や配布上の法的承認とは扱わない。

## 独立レビューと修正の証拠

| 所見 | 修正・RED→GREENの回帰テスト |
| --- | --- |
| 削除確定後にRedis照合がdead等へ上書き | Finish/Transitionで同じTxの取消障壁を優先。`TestActorDeleteStagedTransitionBarrier`、`TestActorDeleteStagedLateFinish` |
| leftのRejectが削除済み宛先へ送信可能 | 共通配送条件で削除済みrecipientを拒否。`TestActorDeleteStagedRejectBlocked` |
| 取消エラーで通常outboxや別取消が停止 | 5秒backoffと失敗指示の順送り、通常pumpを継続。`TestActorCancellationFailureDoesNotStopOutbox`、`TestActorDeleteStagedFailedIntentYields` |
| 正当なcontrolの期限切れで完了済み履歴が増加 | 受付時上限・C/U/A source世代・recipient世代・未完了範囲で計数。`TestActorDeleteStagedHistoryDoesNotCountControlExpiry` |
| 受付・終端・参照展開が過去の全履歴/候補を走査 | state/Actor/recipient索引とEXISTS、完了済み指示を通常終端照合から除外、履歴配送先を先行して候補にjoin。候補tupleはboundedに解放。`TestActorDeleteStagedAdmissionUsesStateIndex`、`TestActorDeleteStagedReferenceSkipsUnrelatedCandidates`、`TestActorDeleteStagedFrozenMembersReleased` |

レビューで静的確認された事項は、同一Txのcursor確定、GC pin、原本TTL、原本Delete upgrade、所有権quarantine、通知先tupleの再照合。
読み取り専用レビュアーが判定しなかった負荷・Redis・疎なrowidは上記の実測/回帰試験で確認した。実サーバーとFreeBSD実機の判定は引き続き保留する。
Critical/Important所見を1回の修正passで処理し、全Linux unit/raceを再実行した。未処理minorはない。

## 実装中の判断と代償

| 判断 | 根拠 | 誤っていた場合・運用上の代償 |
| --- | --- | --- |
| schema・障壁・cursorを結合した実装単位で検証 | 相互参照する移行とworker契約を一緒に成立させるため | 初回のレビュー範囲が大きくなる |
| 計画専用台帳の補助をPythonで作成 | 利用可能なWSL bashがnative checkoutのパスを解決できなかったため | スキル補助自動化が減る。明示的な台帳とコマンド確認で補う |
| 制御配送の容量例外を維持 | 圧力下でUndoを黙って失わないため | ディスクとoutbox保持量が増える可能性 |
| 未完了指示の間はmessage/delivery GCを広くpin | 復旧時も未展開参照と宛先証拠を失わないため | 失敗指示が長く残ると通常保持量も増える |
| SBOM生成を同じコミットの通常checkoutで実行 | 固定版CycloneDXがworktreeのmain module版取得に失敗したため | checkoutのコミット一致を別途照合する必要。実際に一致・cleanを検証した |

署名済み正式配布、所有者/ライセンス、各実サーバーでの連合・Question署名相互運用、FreeBSD rc.d実機、長時間負荷とp95/p99、独立環境での再現性を達成済みとは扱わない。
性能は[100万件記録](ACTOR-DELETE-STAGING-RESULTS.json)で確認した。受付は原本1.359ms/参照16.570ms、保守API連続実行の整理は694.074秒/913.446秒。各1回の合成測定で、全HTTPや通常Outbox周期のSLOではない。
測定用一時データの削除を確認した。コードはmasterへ統合・通常push済み。結果文書の統合後に、作業用worktree/branchを除去して最終状態を確認する。
