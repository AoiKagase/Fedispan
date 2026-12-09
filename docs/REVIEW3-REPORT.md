# 第3次コードレビュー修正・検証報告

2026-12-10。対象は`535663f`と、その上の今回の修正。**主要修正とローカル品質ゲートを検証した。正式リリースは保留**。実Fediverse相互接続、FreeBSD実機、長時間負荷は未検証である。

## 再現結果と変更後の挙動

| 指摘 | 最新の修正前コードでの確認 | 変更後 |
| --- | --- | --- |
| 管理者unblock | Storeの遮断後Followが受理されるRED、実Inboxは遮断で拒否。解除操作なし | Storeでも拒否。CLI/認証付きWebから遮断だけ解除し、新Followと承認で復帰。opt-out/リモートBlock・旧配送は維持 |
| Announce先行版 | 観測v2後のCreate v1が原本投入されるRED | 古いCreateを`stale`として抑止。署名本文は変更しない。観測v2と未投入Update v2を区別 |
| Update先行 | Update v2→Create v1でv1が投入されるRED | 著者とv2のメタデータだけ保持し、v1を抑止。先行Update原文のバッファ配送はしない |
| 同版Update | 未配送先があるのにObject全体の値で抑止するRED | 別Activity IDの同版は現宛先Follow世代の有効配送/証拠で重複排除。未試行で取り消された旧世代は妨げない |
| 古いRetry | Create v1 dead→Update v2 sent→v1 Retryが成功するRED | HTTP前の永続版障壁と共通資格判定で拒否。結果不明・遅延worker・Redis再構築でも維持 |
| 旧スキーマ順序 | 静的にactivity_sources必須を確認 | 記録済み著者とobject_idを持つ旧Publishを先行配送として扱う。v7バックアップ復元→Update待機→先行終端解除を試験 |
| Note一時取得 | 429/503/timeout/DNSが403になるRED | 503＋Retry-After:30。receipt未確定、同一Activity再送は成功、以降は重複排除 |
| atomUri | 同著者の別Object・別著者aliasを転送できるRED | Object対応の全体一意性を保存。不明/不一致Delete原本は転送せず、本人のローカル取消を維持 |
| 非公開化alias | 不一致aliasが本人の非公開化を拒むRED | 非公開Updateはaliasを保存/転送せず、認可済み取消を優先 |
| 埋め込みUndo | 静的に記録済みObjectとの不一致検査漏れを確認 | Announce ID/Actor/Objectを照合する回帰テストを追加 |
| 公開Activity GET | 別参加者経由の著者を遮断してもGETできるRED | worker/Retryと共通message policy、当事者遮断判定を適用 |
| JSON-LD | 4 blank-node上限は既存防御。緩和しない | 14合成形状、ノード数/時間/割当・並列基準、上限制約を具体化 |

「RED」は変更前にテストの失敗を実行確認した範囲。旧順序、埋め込みUndo、追加の移行・認証試験すべてをRED確認済みとは表記しない。独立した読み取りレビューで、旧版移行の障壁欠落、Update先行、同版未配送先、alias全体一意性、非公開化、再参加世代を指摘・修正し、最後の3点は修正箇所の再レビューも受けた。

## SQLite v10と設計判断

| 保存先 | 意味 |
| --- | --- |
| objects.version | 認証済みActivity/正規Noteから観測した最大版。配送済みではない |
| objects.create_version / update_version | 受理して配送投入へ進んだ著者Create/Updateの版。既知の旧メッセージがない値は補完しない |
| messages.activity_version / activity_author | 共有配送メッセージの版と著者。投入先・Follow世代はdeliveriesに保持 |
| delivery_versions | 配送ID/ジョブ世代、Object/著者、宛先/Follow、版、試行時刻、HTTP成功の永続証拠 |
| objects.atom_uri | Object/著者に付随する既知alias。空以外はObject全体で一意。旧DBは空のまま |

移行はトランザクション。identity/base_url/鍵・参加世代・tombstone・取消・履歴・原本期限を変更しない。v9の既知sentはHTTP成功として移行する。その他の非cancelled Create/Update配送は、試行が不明な保守的障壁（attempted=0、http_success=0）とする。未送信/不明を成功と捏造しない一方、不要に古いRetryを許可しない。

BeginAttemptはHTTP直前に現在の認可を再検査してSQLiteへ記録する。追加の耐久書込が必要になる。at-least-onceのため同じ版の重複HTTPは残り得るが、後続版の試行後に旧版を新たに送り直さない。HTTP要求の結果不明や受信側非同期処理の順序までは保証しない。正当なDelete/Undoは版障壁から除外し、別途の所有権・参加先・遮断・原本期限を守る。

先行Update原文を保持する案は今回は採用しない。署名期限、公開範囲変更、未確立recipient履歴との組合せを増やすため、本文なしの観測版で古いCreateの抑止を優先する。対応原文の到着や実受信側の編集反映を保証しない。同じActivity IDのreceipt重複を再投入の口には使わず、新しい認証済みActivity IDの同版だけ未配送先を再評価する。

版履歴・tombstoneは本文清掃と一緒に消さない。容量の絶対上限やWAL/バックアップ/SSDからの物理消去を主張しない。保持履歴の長期圧縮は別途設計が必要である。

## CLI・管理・監視

```sh
fedispan -config config.json unblock https://remote.example/actor
```

解除→相手の新Follow→管理者承認→新世代配送の順。リモートBlockが残るとFollowも拒否し、その発行者のUndo Blockを先に必要とする。サービス停止中はCLI、稼働中は認証/CSRF/確認画面付きWebを使う。Webでは管理者遮断とリモートBlockを別表示する。Retry拒否は本文やURIを含まない固定理由を返す。

管理概要に旧Create抑止、atomUri不一致、原本期限切れ、一時/恒久取得障害、正規化上限拒否を追加。既存の順序待ち・DB/WAL・Activity集計を維持する。取得/正規化カウンタはプロセスローカル、SQLiteの抑止/配送集計とは区別する。無制限のActor/Objectラベルは追加しない。ブラウザでの手動表示確認は未実施だが、実管理HTTPルートでログイン、未認証拒否、CSRF拒否、確認、解除、非自動承認を検証した。

## 最新ソースの品質ゲート

Go 1.27.5。Windows amd64と、既存WSL Linuxに公式SHA256を検証して一時配置したGo/Redis 8.0.2を使用。本番DB・Redis・鍵を使用していない。依存バージョンとgo.sumに差分なし。

| 検査 | 結果 |
| --- | --- |
| go fmt ./... / go mod tidy / go mod verify | PASS。all modules verified。依存更新なし |
| Windows go test -trimpath -count=1 -json ./... | 202成功・0失敗・8skip（subtestを含む）。トップレベル143成功・8skip |
| Linux go test -trimpath -race -count=1 -json ./... | 210成功・0失敗・0skip（subtestを含む）。トップレベル151成功 |
| Windows/Linux go vet ./... | PASS |
| govulncheck v1.10.0 | No vulnerabilities found。完全な脆弱性不在の証明ではない |
| CGO_ENABLED=0、Linux/FreeBSD amd64 build -trimpath | 両方PASS。FreeBSD実機ではない |
| FuzzOriginalContextPolicy、3秒・2ワーカー | 30,702実行、クラッシュなし。短時間の限定試験 |
| GitHub Actions | Ubuntu/Redis/race/vet/vulnerability/buildを定義。リモート実行は未実施 |

WindowsのskipはUnix権限/バックアップ/排他の4件と、Redis opt-inの4件。Linuxでは専用Redisの2環境変数を指定し、同じ試験をskipせず通した。JSON集計の件数は各test/subtestの終端イベントで、パッケージの「test filesなし」は数えない。

### 実Redis・障害復旧

重複ID、Drain、子プロセスのenqueue直後停止・worker異常終了/stall回収、HTTP成功後SQLite記録前の停止、Redis停止/再起動/消失、終端失敗の新世代retry、旧ジョブ排除、SQLite/Redis同時喪失から別データ領域へのバックアップ復元を既存の実プロセス試験で再実行した。復元元の鍵/DB/manifestを保全し、原本のチェックサムを変更しない。v7バックアップ、v8抑止Create再送、v9のsent/dead/queued/pending移行も検証した。

最初のLinux再実行は旧版fixtureがv10列を残し1件失敗した。fixtureを実際の旧構造へ修正した後、全件を再実行し上記の成功件数を確定した。過去コミットの成功を流用していない。

## 性能とJSON-LDの制約

Linux、各100反復の小規模基準値。実HTTP/暗号検証全体の容量、長時間負荷、CPU/RSS最大値、WAL/secure_deleteの持続I/O評価ではない。

| 計測 | 時間/操作 | 割当/操作 |
| --- | --- | --- |
| 小型Mastodon RDF profile | 0.811 ms | 400,339 B、4,849 alloc |
| 画像4件の合成RDF、並列 | 0.585 ms（全体スループット換算） | 697,230 B、6,021 alloc |
| SQLite Eligible読取 | 0.436 ms | 2,088 B、42 alloc |
| 同じpending配送のBeginAttempt再確認/commit | 0.502 ms | 3,903 B、67 alloc |

新規の各宛先に初めて耐久記録を追加するコストは上の再確認計測と異なる。変更前後比較ではなく、CPUやファンアウト限界を推定しない。SQLite単一接続の長時間ボトルネック、WAL増加、secure_delete書込量は残る公開ゲート。

別の1秒並列RDF試験は2,989操作・0.390 ms/op・634,679 B/op。Goテストプロセス全体のwall 2.95秒、user CPU 14.38秒、system 3.38秒、CPU 601%、最大RSS 57,112 KiBを測定した。CPU profileは2.15秒・12.59 CPU秒の標本を収録した。これは小型4-node合成文書とテスト起動を含む値であり、最大graphや攻撃入力のCPU/RSS上限でも長時間容量でもない。

EXPLAIN QUERY PLANでObject/著者/宛先/版検索がdelivery_versions_recipientのcovering indexを使うことを確認。既存のmessages_object_sequence/messages_sequence、主キーとtombstone索引を維持した。主要SQLすべての大規模台帳での計画・負荷評価は未完了。

14合成形状はtext/image/four-images/video/emoji/mention/hashtag/attachments-and-tags/interaction-policy/quote/edited/delete/announce/undo。小型例は3〜28 RDF quads、0〜5 blank-node。画像4件は4、画像4件＋匿名tagは5で拒否。4-node上限・2048ノード/32階層等の予算を緩和しない。上流が実生成・実署名した多添付fixtureや、完全に別のJSON-LD実装との相互検証は未実施。既存のW3C JCS既知値、RDF期待値、context/意味差・悪意あるグラフの回帰を併用する。

## セキュリティ確認

既存HTTPS・HTTP署名/Digest・原actor鍵所有関係・context許可・SSRF/DNS rebinding・サイズ・Public判定を維持。SSRF拒否は専用sentinelで恒久拒否と区別し、ネットワーク原因/署名値/本文をエラーへコピーしない。原本を改変したり、不正/未対応証明を参照方式へ降格しない。管理認証・CSRFと、遮断/opt-out/取消の共通認可を回帰試験した。これは独立コードレビューを伴う変更検証であり、網羅的な外部セキュリティ監査ではない。

404/410は対象不存在として拒否し、receiptと自動再試行を作らない。投稿直後の順序逆転を完全には回復せず、上流による後の再送が必要な場合がある。429/408/5xx/transportは503/30秒を返すが、攻撃的なoriginへ無制限のバックグラウンド取得を起動しない。

## ActivityPubとソフトウェア別の状態

| Activity/操作 | ローカル実装・試験 | 実受信側の状態確認 |
| --- | --- | --- |
| WebFinger/Actor/Follow/Accept/Undo Follow | 実装・ローカル試験あり | 未実施 |
| 公開Create/Announce/Update | 原本/参照、版・順序・retryを検証 | 未実施 |
| Delete/Undo Announce/非公開化 | 認可取消、原本保持、aliasを検証 | 未実施 |
| Block/Undo Block/Suspend/Unblock/再参加 | StoreとInbox、管理HTTPを検証 | 未実施 |
| 多添付・quote・interactionPolicy | 限定合成fixture。4 blank-node等の拒否条件あり | 未実施 |

| 実装 | 今回の根拠 | 実相互接続 |
| --- | --- | --- |
| Mastodon | Delete/Undo一次ソース再取得、既存RSA/JCS形状・alias回帰 | 未実施、導入版/通信形式/表示効果の記録なし |
| Misskey | 既存の固定context試験を再実行 | 未実施 |
| Iceshrimp.NET | 前回の調査履歴を維持。今回の現行版再調査なし | 未実施 |
| Elythia | 既存の固定送信語彙試験を再実行 | 未実施 |
| Pleroma | 現行版の一次ソース検証も未完了 | 未実施 |
| Akkoma | 前回調査を実測成功へ読み替えない | 未実施 |

実試験はACTIVITYPUB-COMPATIBILITY.mdの5段階を使い、直接連合なしのA→FediSpan→Bを構築し、導入commit・署名方式・受信形式・配送方式・HTTP・Bの表示/編集/削除/boost取消を別々に記録する。HTTP 202だけでは成功にしない。

## FreeBSD実機と正式リリースまでの残作業

FreeBSD実機はない。既存deploy/freebsd/fedispanとdeploy/nginx/fedispan.confをテスト専用ホストへ配置し、外部管理の設定/鍵、非rootデータディレクトリと権限を用意する。実測手順は以下。

1. `service fedispan start`でrc.d起動し、HTTPSのActor/WebFinger・readyz、SQLite/WAL、専用Redisを確認する。
2. 同じデータ領域の二重起動拒否、非rootでの鍵/DBアクセス、`service fedispan stop`のDrain/Graceful Shutdownを確認する。
3. 停止中に`fedispan -config <CONFIG_FILE> backup <BACKUP_DIRECTORY>`、別の空のデータ領域へ`restore <BACKUP_DIRECTORY>`を実行し、identityと未配送継続を確認する。
4. 六実装との独立経路のライフサイクルと再参加、多添付・署名・ループを実測する。
5. 長時間負荷、最大graph/並列DoS、CPU/RSS、SQLite単一接続、WAL・保持容量、バックアップ世代管理を評価してから正式公開を判断する。

Question/Article/Page、URI Undo Follow/Block、Service/Application boost、Ed25519 HTTP、追加proof suite、別ホストsharedInbox、Valkeyは今回実装していない。既存の次期候補表を維持する。mkq Issue #151は解決済みでv1.7.0に正式AddBulkがあるが、adapterの部分成功・不明結果の再検証を伴う別更新として扱い、今回はv1.6.0/EnqueueBatchを維持した。

## 変更ファイル

| 範囲 | ファイル |
| --- | --- |
| Store | store.go、lifecycle_forward.go、ordering.go、review3_migration.go、delivery_versions.go、admin_states.go、review3_test.go、review3_query_test.go、review_regression_test.go、lifecycle_forward_test.go（いずれもinternal/store配下） |
| Federation/relay/telemetry | internal/federationのactivity.go・resolve.go・transport.go・original.go・review3_fetch_test.go・review3_rdf_test.go、internal/relayのrelay.go・inbox_lifecycle.go・review3_inbox_test.go・original_delivery_test.go、internal/telemetryのlifecycle.go・metrics.go |
| CLI/Web | cmd/fedispan/main.go・backup_test.go、internal/webui/server.go・review3_test.go・assets/page.html・assets/lifecycle.html |
| CI/継続状態 | .github/workflows/validation.yml、docs/superpowers/plans/2026-12-10-review3.md、.agent-state/sessions/review3/STATE.md |
| 文書 | README.md、AGENTS.md、docs/DESIGN.md・LIFECYCLE.md・IMPLEMENTATION.md・VALIDATION.md・REVIEW-FIXES.md・ACTIVITYPUB-COMPATIBILITY.md・本報告 |

一時ツール・バイナリ・生JSONログはソースへ追加しない。新しいgo.sumコミットは不要（既存追跡済みで変更なし）。
