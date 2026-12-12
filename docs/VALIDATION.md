# FediSpan 検証記録

## 2026-12-12　追加修正1

基準 `0f21c6e`、SQLite v23。独立設計レビューと差分レビューを実施した。[詳細設計](REVIEW16-FIX1-DESIGN.md)と[運用手順](REVIEW10-OPERATIONS.md)を参照。

|対象|修正前に再現した現象|修正後の確認|
|---|---|---|
|R16-01|署名付きfragment応答のAccept・Rejectが403|202で受理。Rejectで閉じ、Undoの埋込みと文字列参照、再送、別ID衝突、異なるオリジンの拒否を確認|
|R16-02|満杯の見積りで逆UndoのRetryが容量エラー|実数10万件で同一世代の同時Retryが1件だけ成功。見積りと再集計はともに100001。target不一致と旧世代を拒否|
|R16-03|未試行終了で0件対実数1件、Rejectで1件対実数2件|通常終了・招待除外・410・Actor Deleteを小規模と段階処理の条件で検査。取消行数とイベントの一致を確認|
|R16-04|closingを通常除外で打切り。追加試験で読取時の空WAL生成も検出|通常除外拒否、DB・WALの有無とハッシュ、強制終了の世代照合、途中失敗の原子性、再参加後の遅延応答を確認|

Linux amd64、Go 1.27.5、使い捨てRedisで実行。件数はサブテストを含み、各行は重複するため合算しない。

|対象|合格|失敗|スキップ|
|---|---:|---:|---:|
|通常全体、WAL修正・追加試験前|731|0|14|
|race全体、WAL修正・追加試験前|731|0|14|
|通常全体、WAL修正後|745|0|14|
|race、招待・相互購読・逆配送・容量上限・所有権・discoveryの対象群、WAL修正後|63|0|0|
|最終の試験強化後、招待CLI通常|2|0|0|
|最終の試験強化後、招待CLI race|2|0|0|

データロック下の招待検査ではWALとロールバックジャーナルが両方ない場合だけimmutableを使う。最終のCLI試験ではWALだけに配送世代2を記録し、検査結果が本体の世代0に戻らないことを確認した。試験強化による製品コード変更はない。

gofmt、go mod tidy -diff、go mod verify、go vet、差分検査、Linux / FreeBSD amd64のCGO無効ビルドとgovulncheckは成功。Windowsの対象試験も実行したが、Unix鍵権限を使うCLI試験はLinuxで評価した。Windows raceは未実施。実サーバー、実プロキシ、FreeBSD実機、長時間負荷は引き続き未判定。

## 第16次初回の記録

第16次のLinux全体試験は通常・raceともに727件合格、失敗0、スキップ14。Redis交換試験も別に各1件合格。独立レビューの指摘は修正し再確認した。

[第16次の相互購読と操作手順](REVIEW16-REPORT.md)　SQLite v23専用。相互購読は明示した参加先だけに適用する。178項目中140件がローカル合格、38件が実機確認待ち。Mitraを含む実サーバーとの互換性は未確認。

[第15次の案内専用起動](REVIEW15-REPORT.md)では `discovery` で案内・探索だけを提供する。通常の `serve` とは別に起動方法を選ぶ。実入口・外向き遮断の確認まで案内公開は保留。[運用手順](REVIEW10-OPERATIONS.md)を参照。

[第14次の判定](REVIEW14-REPORT.md)　通常配送の待ちを改善し、案内専用入口をローカルで検証。178項目中129件がローカル合格、12件未対応、37件実機待ち。案内公開は[実環境での受入](REVIEW10-OPERATIONS.md)まで保留。

[第12次の検証記録](REVIEW12-TESTS.md)と[178項目](REVIEW12-CHECKLIST.md)を参照。Mitraを含む7実装の上流比較は実通信の結果と区別する。

## 現行の読み方

現行仕様はSQLite v23・mkq v1.8.0・Go 1.27.5以上です。公開・招待運用の判定は[RELEASE-GATES](RELEASE-GATES.md)に集約します。この文書は検証の入口です。第10次のローカル検証・対照RED/GREEN・初回失敗・GitHub Actions未実施は[REVIEW10-REPORT](REVIEW10-REPORT.md)で分けます。成功は記録されたソースと環境に限り、別コミット・実相互接続・FreeBSD実機・遠隔削除反映へ流用しません。

## 第11次

Linuxの通常・raceは各659成功、失敗0、スキップ12。Windowsの一時Memuraiによる通常試験は652成功、失敗0、スキップ19。Windows raceはコンパイラのDLL再配置エラーで未実行。実機連携と公開は保留。[現行スキーマ、Accept配送条件、試験結果と残課題](REVIEW11-REPORT.md)を参照する。以下は過去版の検証記録。

## 第10次追加修正1

起動時の自動除外を廃止した。確定前に設定だけ戻した場合は旧承認を維持し、明示確定後は設定を戻しても旧世代を復活させない。[対照試験と結果](REVIEW10-REPORT.md)および[停止・再開手順](REVIEW10-OPERATIONS.md)を参照する。

```sh
go test -count=1 -run 'TestInvitation|TestServeRejectsExcluded|TestReview10Unapproved' ./cmd/fedispan ./internal/store ./internal/relay
```

通常起動の招待検査は参加状態の不変を確認する。停止中の読み取り専用検査はDB・WALのハッシュ、schema、鍵metadataも確認する。複数対象の最終行で失敗した場合は全件未確定、確定後の停止では既存指示だけを再開できることを条件とする。

追加修正1のLinux通常・raceは各676成功・失敗0・skip15。最終のCLI表示変更後にLinuxの変更パッケージを再検証し、通常・raceとも12成功・失敗0・skip1。Windows通常は649成功・失敗0・skip33、Windows raceはビルド時に停止した。旧結果と集計範囲は[検証報告](REVIEW10-REPORT.md)を参照する。

## 第10次Aの旧判断（履歴）

第10次Aの「起動拒否後に設定だけを差し戻すと旧approvedが有効になる」REDは、起動検査の永続取消を所有者が追加承認し修正しました。検出後の設定差戻し・CLI途中停止/復元・backoff・他reasonの非干渉を通常suiteで検証します。ローカル成功を段階1の受入合格と混同しません。

## 第10次の確定結果（2026-12-12）

Go 1.27.5・Linux・使い捨てRedis 8.0.2で、通常/raceは各673成功・失敗0・skip12（subtest込みのpassイベント。トップレベル416成功）。既存性能測定のskip条件は増やしていません。最終契約のfocused raceは5パッケージ18試験成功。独立したmkqadapter実Redis -vは40成功イベント・失敗0・性能測定skip2でした。

gofmt、go mod tidy後のtidy -diff差分なし・verify、vet、govulncheck v1.10.0、Linux/FreeBSD amd64のCGO無効trimpathビルド、Python9件が成功しました。最終raceのstoreは701.538秒で30分以内です。失敗していた旧10分timeoutのままでは足りず、CIはrace専用45分jobとGoの30分timeoutへ分離しました。

push禁止に従いGitHub Actionsは未実施です。過去CIの結果を今回へ流用していません。実機・相互接続・独立proxy・長時間負荷と段階1受入は未達。[第10次報告](REVIEW10-REPORT.md)と[運用・受入項目](REVIEW10-OPERATIONS.md)を参照してください。

第9次の結果・RED/GREEN・残存事項は[REVIEW9-REPORT](REVIEW9-REPORT.md)へ集約します。投入窓と配送期限保守を一体で検証し、Linux実Redisの通常/race各627成功・失敗0・skip9、未署名のLinux/FreeBSD候補・SBOM/checksum検証を記録しました。第8次の571成功・失敗0・skip6は過去証拠として保全します。

627件の記録はv19時点です。v20追加修正の結果・追加承認・途中失敗と最終検証は、同報告の「第9次追加修正」節を参照してください。過去の実行を現行コードの成功へ加算しません。

第8次の[報告](REVIEW8-REPORT.md)、[試験JSON](REVIEW8-TEST-RESULTS.json)、[性能JSON](REVIEW8-PERFORMANCE.json)、[状態JSON](REVIEW8-GATES.json)、[独立レビュー](REVIEW8-INDEPENDENT-REVIEW.md)を追加しました。第7次の通常/race各549成功・skip1は過去証拠として変更しません。新規のmkq単独fault probeとFediSpan統合/SQLite試験を区別します。APIの所属制約、Marker失敗時の公開仕様内30秒待機を上流バグと断定しません。

任意の規模別試験は`FEDISPAN_REVIEW8_PERFORMANCE=1`で明示起動し、`TestReview8ExpiryBurstPerformance`、`TestReview8MembershipScale`、`TestReview8SharedWaiterMeasurements`、`TestReview8DelayPressureMeasurements`を対象とします。通常suiteのskipへ成功件数を足しません。使い捨てRedis以外でfault probeを実行しません。

## 証拠一覧

| 対象 | 証拠と適用範囲 |
| --- | --- |
| 第6次・SQLite v16 | [報告](REVIEW6-REPORT.md)、[試験結果](REVIEW6-TEST-RESULTS.json)、[性能](REVIEW6-PERFORMANCE.json)、[対応状態](REVIEW6-GATES.json)。記録対象のLinux実Redis通常/race各536成功・skip0。先行CIを今回差分へ流用しない |
| 外部通信プロキシ・v15時点 | [ローカル結果](OUTBOUND-PROXY-RESULTS.json)、[CI結果](OUTBOUND-PROXY-CI-RESULTS.json)。コード`827562d`の実Redis込み通常/race各505成功・skip0。独立した外部proxyのIP秘匿・実機は未検証 |
| Actor Delete段階処理・v15 | [レビュー](ACTOR-DELETE-STAGING-REVIEW.md)、[合成100万件](ACTOR-DELETE-STAGING-RESULTS.json)、[候補](ACTOR-DELETE-RELEASE-CANDIDATES.json)。通常/race各417成功・skip0。SQLite/API測定を全HTTP SLOとしない |
| 第5次・v14 | [報告](REVIEW5-REPORT.md)、[通常試験](REVIEW5-TEST-RESULTS.json)、[Linux試験](REVIEW5-LINUX-RESULTS.json) |
| 第4次以前 | [第4次報告](REVIEW4-REPORT.md)、[第3次報告](REVIEW3-REPORT.md)、[初期修正](REVIEW-FIXES.md)、[検証原記録](history/VALIDATION-HISTORY.md) |

第6次の結果は`source_dirty=true`と入力fingerprint付きの記録です。初回失敗・修正後の再実行・Windows raceの実行前失敗もJSONに保持しています。今回の文書整備でこれらの試験を再実行したものではありません。旧記録のDNS障害・Windows race失敗・Git書込制限は当時の実行結果です。後続の成功と矛盾する現行TODOとして扱いません。

独立Python Question fixtureと保存層回帰は[LOCAL-GATE-VALIDATION](LOCAL-GATE-VALIDATION.md)、未署名候補・SBOM・checksumは[RELEASE-PREPARATION](RELEASE-PREPARATION.md)に記録しています。

## 再実行する検査

Go 1.27.5以上を使用し、依存バージョンは根拠なく更新しません。mkq v1.8.0のGo最低要件・公式API差分を確認して更新しました。

```sh
gofmt -l .
go mod tidy -diff
go mod verify
go test -count=1 ./...
go test -race -count=1 ./...
go vet ./...
govulncheck ./...
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath ./cmd/fedispan
CGO_ENABLED=0 GOOS=freebsd GOARCH=amd64 go build -trimpath ./cmd/fedispan
```

使い捨ての専用Redisに限り、以下を追加します。テスト用キーが残るため、本番Redisを指定しません。

```sh
FEDISPAN_TEST_REDIS_ADDR=127.0.0.1:6379 go test ./internal/mkqadapter -v -count=1
FEDISPAN_TEST_REDIS_ADDR=127.0.0.1:6379 FEDISPAN_TEST_REDIS_SERVER=redis-server go test -race -count=1 ./...
```

重複ID・stall・Drain・Redis停止/再起動/消失、投入後/HTTP成功後のクラッシュ、失敗再投入、SQLite/Redis同時喪失とバックアップ復元を区別して記録します。skipを成功件数へ加えません。

## 実環境の未達

- Mastodon / Misskey / Elythia / Iceshrimp.NET / Pleroma / Akkomaの実通信と編集・削除・非公開化の受信側反映。
- 独立プロキシの実IP秘匿・Squid・IPv6経路と停止/再開時の確認。
- FreeBSD実機のrc.d・Drain・排他・復元。
- 長時間障害E2E、継続大量流入下の期限/公平性、容量・CPU/RSS・p50/p95/p99。

手順は[互換性](ACTIVITYPUB-COMPATIBILITY.md)と[第6次運用](REVIEW6-OPERATIONS.md)を参照してください。単体試験・ローカルトンネル・クロスビルドで代替しません。

## 文書整備（2026-12-11）

READMEに既存`logo.svg`を使用し、実装済み一覧・現行ゲート・過去証拠を整理しました。以前の検証本文は[履歴](history/VALIDATION-HISTORY.md)に保持しています。文書・画像のローカル参照226件と見出しアンカー4件を検査し、リンク切れなし。`git diff --check`は成功。Markdown/JSONの機密値パターン検査で新たな候補なし、保存した第6次JSONは元の証拠とbyte一致を確認しました。文書統合時のGo通常試験を除き、Redis障害・race・実機試験は再実行していません。公開判断は変更しません。

文書は第6次実装（SQLite v16）と照合し、その実装を含む最新の基準へ統合しています。文書整備による実行コード・依存関係の変更はありません。統合前に`go test ./...`が成功しました。この文書検査を実機・実相互接続の証拠として扱いません。

## 第7次検証

[報告](REVIEW7-REPORT.md)、[試験結果](REVIEW7-TEST-RESULTS.json)、[性能](REVIEW7-PERFORMANCE.json)、[独立レビュー](REVIEW7-INDEPENDENT-REVIEW.md)を参照してください。各検査の対象・成功/失敗/skipを分け、旧DB fixtureの初回失敗も保存します。
性能試験は`FEDISPAN_REVIEW7_PERF=1 go test ./internal/store -run '^TestReview7HotPaths$' -count=1 -timeout=30m -v`で明示起動します。通常/raceでは意図的にskipします。合成台帳の分位値をHTTP E2Eや長時間運用の合格に読み替えません。

## 第7次の確定結果

最終runtime入力のLinux実Redis通常/raceは各549成功・失敗0・明示起動性能試験skip1。fmt/tidy/tidy-diff/verify/vet、固定govulncheck v1.10.0は成功。Linux Python9件成功。1万/10万/100万の合成測定と独立再レビューは第7次JSON/報告に保存した。clean実装コミットのLinux/FreeBSD二重ビルド、公式SBOM、依存一致、8checksum、MIT同梱/hash/rootを実測した。実機・実通信・長時間E2Eや一般解除契約の公開ゲートは保留のまま。

## 第13次 通信制御

直結時はDNSと全接続候補で5秒を共有する。[全178項目のチェックリスト](REVIEW12-CHECKLIST.md)と[測定条件・残作業](REVIEW13-REPORT.md)を参照。Mitraを含む実接続と双方向Followの相手側の反映は未確認のため、一般公開の判定は保留する。

Linuxの専用Redisで通常試験706件成功・失敗0件・12件スキップ。変更箇所のraceは18件成功。後から追加した12宛先410のworker試験は通常・raceとも各3回成功。全件raceは今回未実施。

再現時は使い捨てRedisの接続先とサーバー実行ファイルをそれぞれ `FEDISPAN_TEST_REDIS_ADDR` と `FEDISPAN_TEST_REDIS_SERVER` に指定する。既存運用キューは使わない。Linuxで次を実行する。

```sh
FEDISPAN_REVIEW13_TRANSPORT=1 FEDISPAN_REVIEW13_RETRY=1 go test -count=1 -timeout=35m ./...
FEDISPAN_REVIEW8_PERFORMANCE=1 go test -v -count=1 -timeout=35m -run 'TestReview8MembershipScale/undo' ./internal/store
```
