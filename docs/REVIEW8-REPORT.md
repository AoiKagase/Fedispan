# 第8次コードレビュー・mkq精査報告

基準は`b52f4e00644031e84cb72f5981bf179caf9ddb78`、作業ブランチは`codex/review8`。最新取得のmaster/origin/masterは基準と一致した。指定[Actions run 48706962315](https://github.com/AoiKagase/Fedispan/actions/runs/48706962315)はcompleted/success。これは基準のCIであり、本差分のremote CIではない。

現行SQLiteはv18、mkq v1.7.0を維持する。製品MITは決定済み。**ソフトウェア正式公開と公開リレー運用は、それぞれ保留。** 正式Release・タグ・本番展開・上流投稿は行っていない。第7次の通常/race各549成功・skip1は過去の実測として保全した。

## 実装結果

| ID | 原因分類 | 変更・判断 | 残る境界 |
| --- | --- | --- | --- |
| R8-01 | B | 新規Actor Delete候補は凍結task snapshotだけに保持し、永続結果へのunexpanded重複INSERTを廃止。歴史的audienceが確定したtupleは同Txのrecord/triggerで保存 | 既存not_targeted/unknownの削除・推測集約は行わない。旧DB全体の容量は未解消 |
| R8-02 | A/B | SampleQueue失敗でも別contextのCleanupを実行。原本清掃は1000件/Tx、最大8反復・250msの開始予算で継続。消去済み行を再走査しないpositive-body部分索引を明示。滞留件数・最古期限と固定名保守counter/時間を監視 | 1秒は起動周期で完了SLAではない。SQLite共有、retention最大10秒、過負荷時の滞留上限は未保証 |
| R8-03 | B | Redis投入/照合ループからActor取消を外し、Actor・一般解除・期限清掃を専用goroutineで進める。各部は独立2秒context | 単一SQLite接続は維持。DB競合・FULLは進行を遅らせうる。通信停止を成功と表示しない |
| R8-04 | B | 所有者の明示承認によりv18。大規模HTTP410/Undo Follow/Suspend/参加Actor Blockは即時state/旧Follow禁止/event/taskをcommit。配送128行、message1件・Undo宛先128件、source128行で再開 | 小規模は同期経路。GCは未完了task中の安全な全体pin。pin範囲縮小と継続過負荷は未達 |
| R8-05 | A | atomic公開された不変sampleをTryLock競合時にも参照。in_progress/available/success/staleを区別 | raw集計SQLの全高速化、公開HTTP長時間負荷は未達。cacheを認可に使わない |
| R8-06 | D/F | Counts/Metrics/Tracer/GetMetricsを調査。Countsの取得コストを測定、DB非依存の固定名保守監視を追加 | mkq全状態・stalled/finalise等の本番監視接続は未完了。任意属性をそのままlabel化しない |

v18の取消eventは処理途中を未確定と表示し、遅延worker/期限処理が先にcancelした対象行も同Tx triggerで会計する。旧Followと上限rowidに拘束し、1回のpending/queued→cancelledだけを数える。主因を一意に推測するcounterではない。新Followの行は取消しない。独自Undoは過去recipient/Follow/Inboxと現在資格の完全一致に限定する。

失敗taskはgenericな再試行時刻とtouchedを確定して他taskへ譲る。message/recipient cursorとUndo行、会計は同Tx。旧未完了taskのある間のGC pinを維持し、原本期限消去は別途進める。既に失われた通知結果を補完しない。HTTP410のPOST identity・現世代・Inbox・approved照合と、GET/CONNECTの非解除は維持する。

## mkq・Redisの切り分け

| ID | 分類 | 確認と対応 |
| --- | --- | --- |
| MKQ-01 | D | AddBulk返却Dataは入力。新規/同一payload/異なるpayload/完了/失敗ID、部分失敗、応答消失の独立実Redisprobeを追加。既存の不明結果Inspectとworker identity拒否を維持し、全件Getを追加しない |
| MKQ-02 | D/E/F | 人工的なHASHのみ残存を再現。Getは取得でき、再Addも所属を復元しない。IDのみの不在と健全sibling継続を確認。自然発生経路・全ての部分喪失組合せは未証明 |
| MKQ-03 | A/D | JSON構文/型エラーはerrors.As、必須identity欠落はsentinelで判定し隔離。明示0と欠落を区別。通信/context/不在と混同せず、文字列部分一致を使わない |
| MKQ-04 | B/D | 1万/10万件のmkq単独Delay圧力を測定。通常試行数0を維持し、attemptsStarted・再dispatch・Redisコマンド増大を観測。宛先の永続投入窓は設計候補として保持 |
| MKQ-05 | D/F | moveToDelayed後Marker追加失敗を実注入。再dispatch約30秒は公開仕様内。最初の20秒期限の誤判定を修正。全てのprefetch/heartbeat/強制終了境界は合格としない |
| MKQ-06 | D/F | 1/16/64/128、単一/複数Worker、共有有無の16条件を測定。保持接続数の明確な総合改善と全障害matrixの証拠不足で未導入 |
| MKQ-07 | D | release/develop/CHANGELOGと指定6 Issueを照合。指定Issueはclosed。現open #189/#190/#191へ追加証拠を添える案に整理し、重複Issueを投稿しない |

今回、**C（mkq固有の確認済み契約違反）は新たに断定していない**。HASH所属・AddBulkの識別・型付きエラーは公開APIの証拠不足であり、FediSpan側の安全な隔離/世代/CASを削除する理由にはしない。go-redis/Redis自体の自然発生バグとも断定しない。[独立精査](MKQ-REVIEW.md)、[互換性](MKQ-COMPATIBILITY.md)、[既存上流Issueへの追加案](MKQ-UPSTREAM-ISSUE-PROPOSALS.md)を参照。

## 試験と性能の読み方

全件数と初回失敗は[試験JSON](REVIEW8-TEST-RESULTS.json)、規模別とmkq単独の測定は[性能JSON](REVIEW8-PERFORMANCE.json)を正本とする。実Redisは専用processであり、共有/本番Redisの停止・消去は行わない。キーの直接操作は独立fault probeだけに限定した。

新規回帰ではsample消失、必須Job field欠落、候補の永久重複、同期大規模解除をREDで確認。snapshot復元、遅延worker会計、新Follow、v17移行、261宛先の128件ずつ展開、poison task譲歩、監視障害後清掃、Redis待機中の進行を確認する。旧DB fixtureの3失敗は、v18 triggerを残して古い参照先をDROPしたためで、fixtureを対象時点のtrigger集合へ修正した。

最初の500ms保守予算はraceで不足し、従来の2秒上限へ戻した。初回のMarker20秒期限は上流の最大30秒仕様を見落とした試験側の誤り。単一messageへ配送を集中させた最初の100万件fixtureは、実台帳形状との違いを明記して停止し、複数messageへ分散した測定と区別する。ハーネスを実行中に編集した初回wrapperの終了失敗も、個別検査の成功と混同しない。

複数messageの100万件でも最初の段階解除は10分timeoutとなった。production SQLのEXPLAINでstate index全体を各rowid窓で再走査する計画をRED確認し、`UPDATE deliveries NOT INDEXED`で選択済みrowid範囲へ限定した。最終測定の100万件は受付1.567ms、後続整理32816.419ms、7815 Tx、残存0件。旧同期HTTP410の18681.597msより後続整理の総時間が短いと主張せず、受付応答から分離して他処理へ譲る改善として読む。

本文清掃もproduction EXPLAINで全original期限索引を選んでおり、消去済みprefixの再走査を確認した。positive-body部分索引を指定して回帰を固定し、本文だけと期限切れ配送を伴う清掃を別々に測定する。これらの実行計画修正前のsuite成功を修正後の証拠として流用しない。

| 最終の単発合成測定 | 1万件 | 10万件 | 100万件 |
| --- | --- | --- | --- |
| 本文だけの期限清掃 ms | 31.673 | 329.554 | 3524.896 |
| 期限切れ配送と本文 ms | 325.231 | 4168.310 | 47348.656 |
| HTTP410受付 ms | 1.330 | 2.017 | 1.567 |
| HTTP410後続整理 ms | 383.552 | 3962.873 | 32816.419 |

全規模で対象残存0。100万件の本文だけの修正前測定110832.165msと、修正後3524.896msを記録する。単発・競合環境の比較であり改善率のSLOではない。mkq単独10万待機Jobでは約3.23百万Redisコマンド、133069 dispatch、33067 Delay、通常試行最大0、attemptsStarted最大2を観測し、control相当Jobは約7.56秒待った。SQLite/HTTPや実proxyを含む数値ではない。

合成SQL/API、短時間idle、mkq payloadのcontrol相当Jobは、実際のDelete/Undo・独立proxy・全HTTP混在のE2Eを代替しない。競合する検証processがある環境の単発測定で、p95/p99や本番SLOを主張しない。[独立レビュー](REVIEW8-INDEPENDENT-REVIEW.md)はソース精査と親の実測を分離した。

## 未達と公開判定

最終ソースのLinux実Redis通常/raceは各571成功・失敗0・skip6。skipは明示起動する性能試験のみで、別実行の性能測定へ分離した。vet、govulncheck（検出0）、tidy、tidy-diff、module verify、gofmt、Linux/FreeBSD amd64 CGO無効ビルド、diff空白検査は成功。PythonはLinux9成功、Windows6成功/Unix専用3skip。新規9成果物のJSON構文とローカルリンク、追加内容の機密パターン検査も成功した。

実装コミット`969e9ad908ed4fd318b355bb293c8a1328ce2f87`のclean状態から未署名候補を生成し、両OSの同一環境二重ビルド一致、8件SHA-256、MIT/LICENSE同一バイト、公式CycloneDX 1.6 schema、バイナリ/SBOM依存一致（Linux21、FreeBSD23）を確認した。schema配布サイトの403は公式GitHubの1.6 tagを読み取り利用して解消。正式公開や第三者配布条件の完了を意味しない。証拠追記のみの最終コミットでも候補を再生成し、最終SHAと全source fingerprintはソース外のmanifestを正本とする。

一般解除段階化は実装したが、継続流入・長時間の公平性、GC pin縮小、旧not_targetedの安全な集約、監視SQL高速化は残る。認証前枠、鍵取得重複抑止/cache/rotation/失効、承認付き旧所有権修復CLI、長期安全性台帳の集約は今回実装していない。

六実装相互接続、上流生成の独立署名fixture、独立proxyの送信元IP秘匿、FreeBSD実機、Valkey、長時間HTTP E2E、正式モジュール/配布条件/署名鍵は未達。単体成功・クロスビルド・未署名候補で置換しない。正式公開と公開リレー運用は独立して保留し、[公開ゲート](RELEASE-GATES.md)と[状態JSON](REVIEW8-GATES.json)を維持する。
