# 第12次　隔離試験の記録

2026-12-12。新規v22、一時鍵、合成Actorで試験した。常用のRedisに障害を注入しない。通常試験の結果と、試験を追加した後の個別再実行を合算しない。

## 実行結果

| 実行範囲 | 成功 | 失敗 | skip |
|---|---:|---:|---:|
| Windows・使い捨てMemurai・通常全体 | 683 | 0 | 19 |
| Linux・使い捨てRedis・通常全体 | 690 | 0 | 12 |
| Linux・全体race（追加試験の一部を入れる前） | 681 | 0 | 12 |
| Linux・第12次と探索・410の対象race（全体通常と同じ版） | 43 | 0 | 0 |
| 最後に追加したInbox書込競合・Windows通常 | 1 | 0 | 0 |
| 同じInbox試験・Linux通常とraceを各3回 | 各3 | 0 | 0 |

Windows raceはGCCのDLL再配置でビルド失敗。Linuxの結果と分離した。go vet、go mod verify、go mod tidy -diff、govulncheck v1.10.0、CGO無効のLinux/FreeBSD amd64ビルドを実施した。依存関係は変更していない。スキップ項目を成功に算入しない。

## 通信制御

| 試験 | 実測内容 |
|---|---|
| TestReview12Discovery | HTTPサーバーで符号化acct、未知resource、自己リンク、Actor鍵、HEAD、405と空Collectionを検査。入口プロキシを含まない |
| TestPublicDiscoveryBeforeInvitations | 招待前は外部取得0、PersonのActor宛Followは422、同一keyIdの旧鍵401・新鍵202、Public対象のAcceptを検算。503から202で新着だけ配送 |
| TestReview12SignedRequest | 固定時刻で±300秒と±301秒、別順序の署名、パス・クエリ・メソッド・ヘッダーの差異。送信側の署名組み立て関数を使わず検算 |
| TestReview12ApprovalRollback・ConcurrentAdmission | PublicとActor対象で、Accept配送行の書き込み失敗時に承認を戻す。4件同時承認で1配送、4件同世代Retryで1成功、8件同時受信で1配送 |
| TestReview12ChangedInbox・WithdrawalOrder | Inbox不一致をEligibleとBeginAttemptで拒否。承認と退会の両順序で旧配送なし |
| TestInboxGoneWorker | 200/201/202/204はsent、301/302/307/308は追従なし、400/401/403/404/409/413/415/422はdead。408/429/500/502/503/504とタイムアウトは再試行。410だけ該当参加世代を解除 |
| TestReview12SlowPeer | 低速先の応答を保留し、別宛先の正常完了後に429を返す。60秒の再試行指定を確認し、再呼出しで双方sent。キューによる実時間待ちは含まない |
| TestReview12InboxCommit | 256KiBの不正JSONと超過を区別。自己Announceは403、不一致ownerは503。別SQLite接続で書込を保持し、503・参加行0・receipt 0を確認。解除後は同じFollowが202で1件。連続12件の再送で取得予算超過時は429 |
| TestReview12RetryAfter | 旧実装で符号、小数、単位、複合値の先頭数字が待ち時間になり、巨大整数は無視された。修正後は不正値を無効にし、正の巨大整数は8時間に制限 |

Redis再起動・消失、AddBulk部分成功・結果不明、HTTP成功後の停止、復元は既存の専用テストを含む全体実行で検証。送信後の応答喪失による重複は残る。

## 規模試験

LinuxでTestReview7HotPathsを明示的に有効化。下表は合成SQLiteのEligible呼出し各7回で、時刻はミリ秒。少数標本のため上位2列は同じ観測値になる。

| 配送履歴 | p50 | p95 | p99 |
|---:|---:|---:|---:|
| 10,000 | 0.519 | 0.710 | 0.710 |
| 100,000 | 0.655 | 0.727 | 0.727 |
| 1,000,000 | 0.566 | 0.734 | 0.734 |

TestReview12Fanoutは2・5・10・25・50・100ホストで送信元を除く各宛先に1件ずつ配送。100ホストの60秒試験は97周、通常POST 9,603件。1投稿から99宛先への逐次完了はp50 516.61、p95 1,115.96、p99 1,293.81ミリ秒。署名とDigestを検算する模擬Transportを使った。Redis、実TLS、定期Outboxの待ち時間を除外し、別の試験が並走していた。公開性能の保証値には使わない。

## 再現と残作業

```sh
go test -count=1 -run 'TestReview12|TestPublicDiscoveryBeforeInvitations|TestInboxGoneWorker$' ./internal/...
FEDISPAN_REVIEW7_PERF=1 go test -v -count=1 -timeout=45m -run '^TestReview7HotPaths$' ./internal/store
FEDISPAN_REVIEW12_DURATION=60s go test -v -count=1 -timeout=5m -run '^TestReview12Fanout$/^100$' ./internal/relay
```

30分・2時間・24時間は未実施。長時間実行は専用領域を確保し、上記の期間とテスト期限をそれぞれ30m/45m、2h/3h、24h/25hに変更する。履歴を蓄積するため空き容量を監視する。別途、[既存の段階試験](REVIEW10-OPERATIONS.md)で実HTTP、Redis、通常Outboxを併用し、CPU・RSS、最古待機、429率、取消進捗、停止後の回復を採取する。疑似Transportの連続実行だけでこの条件を満たさない。
