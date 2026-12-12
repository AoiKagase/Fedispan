# 第10次・招待運用準備の結果

## 追加修正1　招待除外の明示確定

基準 `cda249d`、SQLite v21、mkq v1.8.0。設定の誤記だけで参加終了を確定する危険を避けるため、所有者の判断で第10次Aの起動時自動確定を廃止した。下記の初回判断と試験結果は履歴として残す。[現行の操作と再開手順](REVIEW10-OPERATIONS.md)を参照する。

- 起動検査は招待外の approved / pending と未完了の招待除外を検出して起動を拒否する。通常ログには件数と手順だけを出す。確定前に設定を戻すと旧承認を維持する。
- 停止中の確認はロック取得後、移行や鍵登録の前に読み取り専用で行う。v21・base_url・既存Actor鍵が一致した場合だけ確認結果を出力する。
- 新規除外は全ホストの明示と完全一致が必要。確定Tx内でもActor、ホスト、参加状態、Follow世代を照合し、全対象のleft・監査・取消指示を一括確定する。後続整理中に停止した場合は、旧版で確定済みの分を含めて `--resume` で再開する。
- 確定済みの除外を設定だけで戻さない。容量不足による停止時はバックアップを保全する。未完了の間は新しい除外と通常起動を拒否する。

### 追加修正1の対照試験

| 条件 | 修正前 | 修正後 |
| --- | --- | --- |
| 招待外の参加者を検出 | 起動検査の前後でSQLiteのtotal_changesが30から36へ増加 | 書き込みなし。設定復元後に旧配送の資格を維持 |
| 100ホスト目の取消指示で意図的に失敗 | 先行99件のleft・監査・取消指示が残存し、合計297件 | 全件rollback。3区分の残存合計0件 |
| 除外対象の通常ログ | 旧試験がホスト名の出力を要求し、匿名化後のLinux通常・raceで各1件失敗 | 件数・確認手順あり、ホスト名・Actorなしを検査 |

v20・v21・未対応版でDBと既存WALのハッシュ、user_version、鍵metadataの不変を確認した。CLIの終了値、ロック、確認結果、旧版残件と新規候補の併存、明示確定、再開をLinux上で検査した。起動検査の無変更は招待処理の範囲に限る。通常起動の移行・identity書き込みは維持する。

### 追加修正1の検証記録

Go 1.27.5。件数はGo JSONのTest付きイベントで、subtestを含む。LinuxはWSL上の使い捨てRedisを使用した。全体試験と対象別再試験は重複するため合算しない。

| 検証 | 結果 |
| --- | --- |
| Windows通常（8f2e1b5） | 649成功・失敗0・skip33。Unix鍵権限を前提とするCLI試験はLinuxで実行 |
| Linux通常・race（416ee27） | 各676成功・失敗0・skip15。性能測定と専用サーバー起動を伴う回復試験を含むスキップあり |
| Linux追加回復試験 | Redis実行ファイルを指定してプロセスクラッシュ、Redis再起動、SQLite/Redis同時喪失後の復元を実行。通常・race各3成功、失敗・skipなし |
| Linux CLIパッケージ（8f2e1b5） | 最後の変更は確認結果の対象件数とCLI試験。変更パッケージを再実行し通常・race各12成功・失敗0・skip1 |
| Windows race | GCCのDLL配置エラーでビルドできず、代替コンパイラでも試験を開始できなかった。Windowsでのrace合格は未確認 |
| 静的確認 | gofmt差分なし、go mod tidy -diff差分なし、go mod verify・go vet成功。既定のツールはGo 1.26用のため、govulncheck v1.10.0を一時ビルドして実行し、指摘なし |
| クロスビルド | Linux / FreeBSD amd64、CGO無効で成功。-trimpath付きでもELF64・amd64を確認 |

変更は確認CLI `8a373b1`、起動検査 `9fdb589`、明示確定 `1e6a296`、再開 `416ee27`、件数表示と旧版CLI試験 `8f2e1b5` に分割した。依存バージョン・DB構造・設定キーは変更していない。

確認と再開の対象はローカル台帳。遠隔Undo反映、実サーバー受入、独立proxyの実IP秘匿、FreeBSD実機、長時間負荷、GitHub Actionsは未確認。公開保留を継続する。公開ヘルスチェックの全件集計、R9-02・03・07、同期Undoの段階化、取得上限変更は今回の対象外。

## 第10次初回の記録（旧契約）

対象は開始master `4f628cc`。SQLite v21、mkq v1.8.0、Go 1.27.5。push・タグ・Release・本番展開は実施していない。

**段階1の運用開始は未承認。GitHub Actions全ジョブと実サーバー受入が残る。通常試験の成功をこれらの代わりにしない。**

## 承認と対応状態

最初に`REVIEW10-PLAN.md`を`3ef0e31`でcommitし、Aの既存audit reason拡張/v21移行とBの定数方式について所有者の承認を得た。新しい永続表・索引・設定キー・状態は追加していない。v21は既存auditのCHECKを拡張するため一時的に表を再構築し、既存reason・event ID・索引・関連triggerを維持する。

mkq更新の根拠は公式[v1.8.0 CHANGELOG](https://github.com/elythia-network/mkq/blob/v1.8.0/CHANGELOG.md)と取得した同tagの公開API。今回使用しないAddBulkWithStatus/GetJobStatus等の新APIを既存の投入/照合へ混ぜていない。

| 項目 | 実装と残存事項 |
| --- | --- |
| 1 OPS-01 | production fetch clientにホスト別2 req/s・burst 4、合算8 req/s・burst 16を追加。ホスト状態最大100。満杯時は完全補充済みentryだけを退去し、burst再獲得を防ぐ。429/Retry-Afterを鍵・原本・正規Objectの各層で維持。HTTP鍵/原本鍵/正規Object/metadataは共有clientを使用する。配送POST、既存並列・timeout、SSRF/全DNS検証、proxy契約、fresh鍵取得は維持 |
| 1 早期拒否・監視 | transport認証後、通常Create/Announce/公開Updateの取得前に参加元hostのapprovedを確認。Follow/Block/非公開化Update/取消とTx最終認可は維持。未承認Createの追加取得0件はtransport鍵のfresh取得後の意味。全GETを0件とは主張しない。固定名fetch requests/limited/failures counterを追加し、host/IP/URLラベルなし |
| 2 OPS-02/PUB-04 | 除外CLI、v21 audit、再参加時の新Follow/承認必須、招待外公開一覧/アイコン/参照GET抑止、招待外suspend/listing-hideを実装。公開参照の招待判定は参加元へ適用し、第三者著者を加入必須にしない。著者のblock/opt-outと世代認可は維持。追加承認で起動検出時の取消commitとCLI整理必須化も実装 |
| 3 G11 | HTTP 15秒・background 10秒・Drain 25秒・Stop 8秒、合計58秒の独立予算。各失敗を安全な段階名で記録し、終了値へ反映。FreeBSD daemonの子PIDとrc.subr procnameを整合。OS実機の停止/再起動試験は未実施 |
| 4 PUB-03 | raceを独立jobへ分離し、実Redis・Go timeout 30分・job timeout 45分を設定。通常試験もGo timeout 30分。YAML構造を検査。push禁止のためGitHub Actionsは実行・成功確認していない |
| 5 PUB-05 | 指定のignore 6件を追加し、バックアップ/復元例をリポジトリ外のplaceholderへ変更 |
| 6 PUB-08 | README/RELEASE-GATES/VALIDATIONを更新。運用段階0〜3、OS緊急停止、機能15/障害9項目をREVIEW10-OPERATIONSへ記録。定量値は暫定の観測目安であり契約ではない |
| 追加依頼 mkq | 公式v1.8.0のCHANGELOG・APIを確認し更新。Go最低値を1.27.5へ変更。公式AddBulkとEnqueueBatchを維持。新status APIには切り替えず、型付きErrJobDecodeを既存の保存identity隔離へ分類。Job ID規則の強化を確認し既存実Redis回帰を実施 |

## A: 設定差戻しのREDと追加承認後の修正

最終レビューで、読み取り専用の起動検査だけでは「除外検出で起動拒否→設定だけ元へ戻す」によって旧approvedが有効になることを確認した。CLIを先行させる運用手順は、この経路の永続保証ではない。初回設計と実装の不足として記録する。

補強案は、起動検出時に既存の段階取消指示・対象Followのleft・auditをcommitして停止し、このreasonの未完了取消がある間は設定差戻し後も起動拒否を続ける方式。起動時DB変更を所有者が追加承認した後に実装した。停止中exclude-uninvited CLIで既存runnerを使って対象だけを整理する。新表・索引・設定・状態は追加していない。通常の保守SQLは従来の選択順を保ち、CLIだけevent IDで既存行を選択する。

再現試験は承認待ちの間だけ専用tagでREDを確認し、補強後はtagを除いて通常suiteへ移した。

```sh
go test ./internal/store -run '^TestInvitation' -count=1
```

設定差戻し・CLI途中停止/再開・Snapshot復元・backoff・再参加・旧世代の非復活と、別reasonの取消をCLIが進めないことを確認した。CLIが容量/backoff等で進まなければ未完了エラーにし、起動拒否を維持する。整理完了はローカルの取消/通知行確定であり遠隔Undo成功ではない。容量で停止した場合の任意の自動復旧は追加しておらず、停止バックアップ保全後に所有者判断へ戻す。

## ローカル検証とGitHub Actions

Go 1.27.5・Linuxの使い捨てRedis 8.0.2で実施。既存の性能測定用opt-in試験を通常成功へ加算しない。テスト削除や既存skip条件の追加は行っていない。成功件数はGo JSONのTest付きpassイベント数で、subtestを含む。

| 検証 | 結果・範囲 |
| --- | --- |
| gofmt | 対象ソース整形、全体gofmt -lの出力なし |
| go mod tidy / tidy -diff / verify | mkq更新後の不要なv1.7.0 hashを除去。最終tidy -diffは差分なし、verify成功。その他依存は更新なし |
| go vet ./... | 成功 |
| go test -timeout=30m -count=1 -json ./... | A追加補強を含む最終runtimeで673成功・失敗0・skip12。トップレベル416成功・skip12 |
| go test -race -timeout=30m -count=1 -json ./... | A追加補強を含む最終runtimeで673成功・失敗0・skip12。トップレベル416成功・skip12。storeは701.538秒で、旧10分timeoutを超えるが30分以内 |
| 最終契約のfocused race | 5パッケージ18試験成功。無署名10要求の取得0件、偽署名burst制御、A追加補強を含む |
| 実Redisのmkqadapter -v -count=1 | 40成功イベント・失敗0・skip2。skipは明示起動の性能測定。重複ID、stall、Drain、停止/再起動/消失、投入後/HTTP後のcrash、再投入と復旧を既存試験で確認 |
| govulncheck v1.10.0 | reachable vulnerabilityなし |
| CGO_ENABLED=0・linux/freebsd・amd64 | 両方のtrimpathビルド成功。実機確認ではない |
| 既存Python回帰 | 9件成功 |
| CI workflow | YAML上のrace独立/45分/Redis/Go 30分を検査。GitHub Actionsは未実施。過去runの成功を流用しない |
| 内容検査 | git diff --check成功。変更/新規内容の機密値パターン検査で新たな候補なし。実ログ・環境パス・秘密値は報告書へ保存しない |

検証用Redisは専用PIDファイルと実プロセスの一致を確認して停止した。ローカル通常/raceとGitHub Actionsの結果を合算しない。通常/raceのskip12は既存の明示起動性能測定であり、今回新たなskip条件を追加していない。

## 対照RED・途中失敗と修正後GREEN

| 証拠 | 結果 |
| --- | --- |
| 取得制限を無効にしたoverlay対照 | ホストburstを超えても取得できるためTestFetchBudgetHostAndGlobalがRED。実装を有効にした同試験はGREEN |
| 早期拒否を無効にしたoverlay対照 | 未承認Createでtransport鍵に加えて原本鍵も取得され、取得2件・401となりRED。有効時はtransport鍵1件・403でGREEN。対照は実ソースを変更しないGo overlayで実行し、変更前ベースラインの実測とは区別 |
| v21移行の初回試験 | 関連triggerを残したまま表を再構築して参照エラー。関連triggerの退避/同一Tx内復元へ修正しGREEN |
| v21移行の旧reason | actor_deletedのCHECK保持漏れでActor Delete回帰が失敗。既存5reasonを維持してGREEN。第9次移行試験の固定v20期待をSchemaVersionへ更新 |
| 公開画面fixture | 空の招待mapで参加者を表示する旧fixtureが失敗。招待済みhostを明示し、別途招待外表示抑止を試験してGREEN |
| 正常Follow fixture | Personを返していたため既存契約のService/Application検査で422。正しいService fixtureへ修正してGREEN。製品の型制約は緩和なし |
| A設定差戻し | 初回は設定差戻しで旧approvedが有効になるRED。追加承認後に起動時の既存取消commitとCLI整理必須化を実装し、通常suiteでGREEN |

## コミットと残存ゲート

設計`3ef0e31`、秘密情報対策`db2f8af`、取得上限`a74675c`、除外/v21`246b66b`、停止`b8bcaaa`、CI`1b419af`、mkq`2ee852c`、安全な既定transport補強`936a60d`、A追加補強`485ca68`へ分割した。Git author/committerの名前は所有者指定値、メールは予約ドメインへ統一した。対象は今回の未公開コミットだけで、開始以前の履歴・ソース・作業ツリーを変えていない。

GitHub Actions・段階1の実サーバー受入、六実装との相互接続、独立外部proxyの実IP秘匿、systemd/FreeBSD実機、長時間負荷は未達。R9-02/R9-03と同期Undo経路の段階化、製品Paused/Emergency Stop、全履歴gitleaks、ライセンス追加判断、PVR、正式モジュール名は今回の対象外。MITを変更していない。

停止/緊急遮断・除外手順と受入項目は[REVIEW10-OPERATIONS](REVIEW10-OPERATIONS.md)、公開判断は[RELEASE-GATES](RELEASE-GATES.md)。202/410、CAS・版障壁、BeginAttempt、原本・第三者Object・Tombstone、proxy/SSRF、公式AddBulkの既存契約を単体試験の成功だけで実環境確認済みにしない。
