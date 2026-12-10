# 第4次レビュー：公開前品質改善

2026-12-10。基点 `477bc77221c86766e5c59afeadd9e565cd8a54a4`。
作業ブランチ `codex/review4-quality`。**全依頼の完了・正式公開可能とは判定しない。**
公開阻害条件は[RELEASE-GATES.md](RELEASE-GATES.md)を参照。
作業開始時にmaster・別開発worktreeの基点一致とクリーン状態を確認し、
別worktreeを変更していない。固定依存の一括更新や連合identityの変更はない。

## 1. 前回からの残課題

| 項目 | 今回の状態 |
| --- | --- |
| mkq v1.7.0公式AddBulk | 維持。worker/Inspectorへ実保存identity照合を追加 |
| HTTP 410 v11契約 | 維持。新世代台帳・投入バックオフ変更後に回帰を再実行 |
| Linux race・実Redis | 隔離環境で実行。最終ソースの集計はテスト結果JSON |
| 六実装相互接続・FreeBSD実機 | 未検証 |
| 長時間負荷・リリース成果物 | 未完了 |

## 2. 指摘の再現と対応

| 指摘 | 根拠・変更 | 状態 |
| --- | --- | --- |
| 未知Updateによる他著者の所有権先取り | 著者別tentative_objectsへ分離。未知Updateのreceipt/source/bodyを増やさない | 新規受信を修正・単体試験済み |
| 初回Createによる同一ホスト内の先取り | Inbox試験で偽Createの202を再現。正規HTTPS Objectの著者を照合 | 修正・Inbox試験済み |
| Follow ID再利用 | receipts清掃後の再送で復活する問題。独立したfollow_historyを永続化 | 修正・410/通常退会/再参加の回帰済み |
| atomUri先取り | 発行元の名前空間と正規Objectの対応を確認。verified_aliasesだけを予約として扱う | 修正・単体/Inbox原本経路を検証 |
| Updateのalias補完 | Update分岐が保存前にreturnする問題を修正 | 修正・単体試験済み |
| private Updateの不正alias/時刻 | 不要な付随メタデータで本人の非公開化が拒否される経路を分離 | 修正・Inbox試験済み |
| 新版Announce後の旧Create | Announce試行の観測版障壁を原本試行/HTTP成功から分離 | 両転送方式・旧DB移行を検証 |
| 同版Update回復 | 内容指紋が一致し、HTTP試行証拠のないdead配送を回復。宛先世代・同版の機会は最大3回 | 修正・単体試験済み |
| 埋め込みNote Undo | 記録済みAnnounce/Actor/Objectを照合。本文を再取得せず局所取消 | 修正・Inbox試験済み |
| URI Undo Follow/Block | 任意外部取得をせずFollow台帳/現opt-outから解決 | 修正・Inbox試験済み |
| Redis保存payload不一致 | 上流の返却Job.Dataを実保存証拠と扱わず、worker/Get境界で隔離 | 修正・実Redis試験済み |
| Outbox先頭滞留 | 永続投入バックオフ・不明結果のInspector確認・制御通知優先・隔離後の継続走査 | 修正・再起動/部分成功回帰済み |
| DB容量 | DB/WAL/空き容量、閾値、通常受付抑止を追加 | 修正・閾値/FULL/回復試験済み |
| 旧DBで既に確定した誤所有権 | 正規著者が判明しても旧authorが拒否条件として残る | **未対応・公開阻害S** |

暫定情報の有効期間は7日、上限は全体10,000 Object/申告著者組。
期限延長を繰り返すだけで無制限に保持せず、同じ組の版だけを更新する。
期限切れ後でも正規取得で観測した新版は永続Object版へ反映し、旧Createを抑止する。
不正な元署名を参照方式に降格せず、原本のバイト列を書き換えない。

## 3. 新たに発見した問題

独立レビューで移行時のwithdrawn Object消失、旧Announce障壁の移行不足、
原本Announceの障壁漏れ、正規取得版の未使用、FreeBSDの負のBavail変換を確認。
修正と回帰を追加し、再レビューで追加の重大問題は指摘されなかった。
旧誤所有権の自動修復は別問題として残す。

## 4. 設計上の判断

Follow IDの永続台帳を選び、プロトコルIDと既存の配送世代契約を維持した。
移行ではmembers/receipts/配送・版・参加履歴の残存参照を予約する。
著者が競合する旧IDは空authorで予約し、所有者を推測しない。
完全に消失した過去IDを台帳から再構成できるとは保証しない。

未確認aliasは旧ヒントとして保全するが、他Objectを妨害する予約に使わない。
別ホストaliasの所有委任は未対応。aliasは独立した削除権限ではない。
非公開Updateのalias/本文を新規保存しない。

同版Updateの内容指紋は署名・context/proofラッパーを除いたNote JSONの
保守的な比較用SHA-256であり、RDF意味同値や署名を証明しない。
数値表記や時刻表記の差も一致と推定しない。旧原本の指紋が不明なdead、
BeginAttempt後の4xx/タイムアウト等は自動回復させない。
4xxでも相手側が未処理だったとは保証しない。

## 5. 追加回帰試験

`internal/store/review4*_test.go`、`enqueue_test.go`、`storage_test.go`、
`internal/relay/review4_inbox_test.go`、`outbox_contract_test.go`、
`internal/mkqadapter/identity*_test.go`を追加・拡張。
既存の原本転送fixtureは正規Object取得を明示的に返すよう更新。
旧版fixtureの索引DROPはv12移行後にも成立するようIF EXISTSとした。
失敗テストを先行した項目と、レビュー後に追加した検証テストを混同しない。

## 6. 独立レビュー

所有権/aliasとmkq公開APIの読み取り監査、および変更全体の別担当レビューを実施。
実装担当とは別の読み取り担当が指摘し、実装担当が修正した。
再レビューは静的確認で、テスト実行の代替ではない。
旧誤所有権を単純に再割当てすると、旧Delete/Undoや著者を区別しない宛先履歴が
新所有者へ混入するため、自動上書きは採用しなかった。

## 7. SQLite v12

追加表はfollow_history、tentative_objects、verified_objects、verified_aliases、
legacy_alias_claims、enqueue_retries、reference_versions、activity_fingerprints。
既存alias値は保全し、旧全体一意索引を検証済みalias表の一意制約へ置換。
新版を取得させ得るAnnounceの非cancelled旧配送を保守的な障壁に移行し、
HTTP成功や実際の遠隔取得を推定しない。判別不能な旧版障壁は弱めない。
移行は単一トランザクション。Actor/鍵/base_url、遮断、opt-out、履歴、
Tombstone、Delete/Undo原本、終端配送を維持する。

## 8. mkq / AddBulk

v1.7.0キャッシュのAddBulk/addedJob/Getおよび公開上流実装を確認。
WithJobIDの既存ジョブは通常nilエラーでも返り、返却Dataは入力から作られる。
返却timestampを新規ジョブの証拠にはできない。
通常の投入すべてにGETを追加せず、ackはdispatch応答と位置付ける。
workerはIDと再構築ID・非空参照・非負世代を照合し、不一致はhandlerを呼ばない。
Inspectorは実保存Job.ID/Dataを照合する。不一致のSQLite行はdeadへ隔離し、
Redisキーを自動削除しない。修復後の手動Retryは新しい配送世代を用いる。
不明結果はバックオフ後に公開Inspectorで確認する。別配送へ転用しない。

## 9. HTTP 410

POST送信snapshot、現在Actor/Inbox/Follow/ジョブ世代、approved、共通資格を
SQLite内で照合する契約を維持。後着AddBulk ack、残存旧ジョブ、再参加、
各終端状態・クラッシュの既存回帰を再実行する。
HTTP受信とSQLite確定の間に失われた410は復元したと主張しない。

## 10. 性能比較

[AddBulk/逐次Addの計測](REVIEW4-BENCHMARK.txt)は同じLinux Go 1.27.5・
専用Redis 8.0.2、同じ実行環境で各50回。1/16/64/256/1000件。
サイズ1では逐次側が速く、1000件ではAddBulk約32,519 jobs/s、
逐次約5,459 jobs/sだった。p50/p95/p99と割当量は生の数値記録を参照。
短時間・各50標本であり、長時間分位点やFediSpan全体の配送速度ではない。
Redis往復/CPU/最大RSS/接続数/E2Eは未測定。SharedWaiterは導入していない。

## 11. SQLite負荷と長時間試験

1万/10万件の公開合成台帳でBatch/Eligible/BeginAttemptを各10回計測。
[改善前](REVIEW4-LEDGER-BASELINE.txt)の10万件Batchは約103ms。
制御/通常を別々に制限し索引を使う選択へ変更し、
[改善後](REVIEW4-LEDGER-BENCHMARK.txt)は約0.34ms。索引追加だけでは
約109msで改善せず、制御枝の結合順を固定して全件走査を回避した。
EXPLAIN QUERY PLANの索引利用も回帰試験で確認。
100万件、最悪source大量解除、長時間負荷、WAL増加/ロック応答への影響は未検証。
根拠不足のため段階的な取消ジョブを追加していない。

## 12. セキュリティ監査の範囲

新しい所有権・alias・世代・Undo・SQLite CAS・queue identity・容量境界を
中心に監査。既存のHTTP/原本署名、Digest、SSRF/DNS rebinding、context固定、
4 blank-node等の予算、管理認証/CSRFを緩和していない。
全体回帰とgovulncheckは実施するが、全攻撃面の侵入試験や正規化DoS耐性の
包括的証明ではない。独立上流署名ベクトルとRSS/CPU負荷は残る。

## 13. GitHub Actions

接続GitHub APIで基点HEADのworkflow runsを確認したが0件だった。
今回の未コミット変更に対するCI成功は存在せず、成功と報告しない。
既存workflowのRedis/race/vet/vuln/build定義とread-only権限は維持。
Actions参照の完全SHA固定、更新方針、最終コミットの全job成功は未完了。

## 14. ActivityPub対応

| Activity/機能 | 実装・ローカル試験 | 実相互接続 |
| --- | --- | --- |
| Follow/Accept/Reject、埋め込み/URI Undo Follow | 実装済み | 未検証 |
| 公開Create/Note、Update、Delete | 制限付き原本/参照方式。新規所有権を強化 | 未検証 |
| Announce、URI/埋め込みNote Undo | 一般Actorを対象、両配送方式の版障壁 | 未検証 |
| Block/Undo Block、opt-out、非公開化、410 | 世代・本人・履歴照合 | 未検証 |
| Question、Article/Page、Bot Announce、双方向Follow | 今回未拡張 | 未検証 |

## 15. ソフトウェア別互換性

| 実装 | 現行上流/fixtureの根拠 | 実通信 |
| --- | --- | --- |
| Mastodon | 現行NoteSerializerのQuestion/atomUriと、Deleteのaccount限定atomUri検索を再確認 | 未検証 |
| Misskey | 既存serializer形状fixture。今回新規実生成物なし | 未検証 |
| Iceshrimp.NET | 既存fixture/調査を維持 | 未検証 |
| Elythia | 既存fixture/調査を維持 | 未検証 |
| Pleroma / Akkoma | 双方向Follow等は未拡張。別実装として検証が必要 | 両方未検証 |

参照：[Mastodon NoteSerializer](https://github.com/mastodon/mastodon/blob/main/app/serializers/activitypub/note_serializer.rb)、
[Delete](https://github.com/mastodon/mastodon/blob/main/app/lib/activitypub/activity/delete.rb)。
HTTP 202や自前生成署名の検証だけを相互接続成功に数えない。

## 16. FreeBSD

CGO無効クロスビルドを実施。実機のrc.d/daemon PID、非root、TLS、WAL、
排他、Drain、復元、ロールバックは未検証。既存手順を実機で実行する必要がある。
FreeBSD特有の負の空き容量は新実装でゼロに丸める。

## 17. 未対応・未検証

旧誤所有権の修復、完全消失Follow履歴、最悪大量解除、長時間/100万件負荷、
全障害注入組合せ、独立署名vectors、複数添付、Question/Bot/追加署名、
Actor置換UI/CLI、実サーバー反映、FreeBSD実機、SBOM/公開CIが残る。
ローカル互換Redis製品はRDB保存失敗のMISCONFで投入不能だった。
設定変更や全削除をせず、専用Redisで検証を継続した。

## 18. 検証結果

最終結果と対象ソースのハッシュは[REVIEW4-TEST-RESULTS.json](REVIEW4-TEST-RESULTS.json)。
[通常テスト集計](REVIEW4-UNIT-RESULTS.json)、[品質ゲート集計](REVIEW4-GATES.json)
も保存する。fmt/tidy/tidy-diff/verify/vet、固定v1.10.0 govulncheck、
Linux/FreeBSD amd64 CGO無効ビルドを実行。
Windows raceはCコンパイラの64bit非対応で失敗し、Linuxで代替検証した。
既存govulncheckバイナリのGo不整合は、現行Goで固定版を実行して解消した。
FuzzParseとFuzzOriginalContextPolicyを各10秒・並列2で実行し成功。
長時間正規化DoS試験ではない。
本文、秘密値、実行環境のユーザー名や絶対パスを結果ファイルへ含めない。
既存AGENTS.md冒頭のローカル指示参照には環境固有パスがあるため、
既存値を再掲・削除せず、今回追加分の検査とは区別した。

## 19. 正式公開まで

まず旧誤所有権の隔離・修復を解決する。その後、最終コミットのCI、
実サーバーの反映試験、FreeBSD実機、継続負荷、ライセンス/窓口/成果物を完了する。
この報告は残課題を解決済みと置き換えず、過去の検証結果も削除しない。
