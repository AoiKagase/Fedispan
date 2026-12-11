# 第6次レビュー：Actor Delete段階処理（R6-02 / R6-05）

## 事実と再現

`expandActorAudienceRow` は原本が期限切れになると配送行を作らず正常終了していた。その後cursorが進み、通知指示の完了だけが記録され、未展開の宛先が管理表示・固定集計から判別できなかった。

`TestActorDeleteExpiredNotificationIsDurable` を先に追加し、原本を期限切れにして清掃後に段階処理を完了したところ、期待する欠落1件に対して実測0件で失敗した（RED）。修正後は1件を永続記録し、配送行は0件、再起動と90日相当の清掃後も1件を保持する（GREEN）。相手側の削除反映はこの試験では確認していない。

## 修正と数え方

SQLite v16へ移行する。期限切れ未展開数の単位は、通知指示ごとの凍結済み `(recipient Actor, Follow ID, Inbox)` tupleである。同じ宛先が複数のObject/Activity履歴に現れても1回だけ判定する。履歴に現れない単なる承認済みメンバーは対象にしない。展開時に現在のapproved・Follow・Inboxが一致しないtupleは期限切れ欠落に計上せず、再参加先へ付け替えない。通信可否等の配送直前の共通ポリシー検査は別途維持する。

原本が利用不能で、当該tupleの配送行がまだ存在しない場合だけ欠落を加算する。原本期限を延長せず、本文を加工せず、参照方式へ降格しない。判定marker、欠落数、cursorを同一トランザクションで更新し、会計失敗時はすべてrollbackする。

通知指示の展開配送数とpending/queued/sent/dead/cancelled別件数をSQLite triggerで更新する。terminal配送行の清掃では減算せず、結果を指示台帳に保持する。固定集計8項目は1本のSQLで取得する。triggerは通知message用の部分indexを利用できる構造とし、通常配送ごとに全指示を走査しない。

認証済み管理画面で、ローカル整理完了、通知候補の確認完了、期限切れ未展開数、展開済み数、配送状態別件数を区別する。sentはHTTP成功を表し、リモートの編集・削除反映を保証しない。

v15移行では残存する配送行から展開・配送状態をbackfillする。v15以前の未記録欠落や清掃済みの配送結果は復元できない。管理表示にもこの制約を明示する。既存の通常Activityの202条件、Actor Deleteのcommit後202契約、HTTP410の原子的処理は変更しない。

## 検証

1. `go test ./internal/store ./internal/webui -count=1`：通常試験成功。最終index追加後の再実測はstore 14.998秒、webui 1.923秒。
2. 追加回帰：期限切れ重複排除・再起動・清掃後保持、Follow/Inbox/left変更時の非再対象化、5配送状態とterminal GC後保持、実v15構造からの移行・backfill・trigger、会計失敗rollbackを確認。
3. 疎なrowidでmessagesのcursorを進めた後にSnapshot（`VACUUM INTO`）し、復元して残る2件目のUndoまで展開する回帰が成功。既存のプロセス強制終了、snapshot復元、SQLite full、GC証拠pin、失敗指示backoffによる他指示への譲歩試験もstore全体で成功。
4. `go vet ./internal/store ./internal/webui`：成功。`git diff --check`：成功。
5. `go test -race ./internal/store ./internal/webui -run 'TestActorDelete|TestActorCancellationProgressRequiresAuthentication' -count=1`：コード実行前にホストのCコンパイラーがDLL relocationエラーで起動できずbuild失敗。race検証成功とは扱わない。

## 残課題と限界

指示選択のtouched順、公平性、固定5秒backoffを維持した。期限優先は追加していない。有限の待機指示に対する進行と失敗指示への譲歩は回帰で確認したが、継続的な大量流入に対する期限内展開・待ち時間上限は保証しない。

未完了指示がある間の配送行・message清掃停止は、rowid上限と過去audience証拠の保全のため維持した。永続的に失敗する指示は保持量を増やす。容量枯渇からの運用復旧、長時間負荷、公平な期限優先方式は引き続き公開ゲートである。任意の外部SQLによるrowid変更・証拠削除・VACUUMの安全性まで保証しない。今回確認したのはアプリのSnapshot経路である。

通知の永久台帳・集計は物理容量を増やす。台帳の安全な集約/保管期限の変更、旧完了指示の欠落推測、遠隔への通知成功の補完は行っていない。

## 追加：旧backup fixtureのv16追従

親のLinux全体試験で `TestRestoreSupportedOlderBackup` が失敗した。原因はv1 fixture化SQLがv16追加の通知triggerを残したまま参照先の `actor_cancellations` を削除し、後続ALTERのschema検証時に存在しないtable参照となったことである。本番の復元処理の障害ではなく、旧構造を作る試験fixtureの不整合だった。

`cmd/fedispan/backup_test.go` のfixture生成を共通helperにし、Unix鍵権限に依存しない `TestLegacyBackupFixtureSchema` を追加した。旧SQLでは `actor_notification_insert` が削除済みtableを参照して失敗することをWindowsでも再現した（RED）。fixture開始時に通知用trigger 2本を削除する最小修正後、fixture変換→読取専用snapshot検査→現行schemaへの移行が成功した（GREEN、cmd package 0.228秒）。本番コードは変更していない。

完全な `TestRestoreSupportedOlderBackup` はWindowsでは引き続きskipする。親のLinux全体再試験でUnix鍵権限を含む復元経路を確認する。
