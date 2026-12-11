# Actor Deleteの永続的な段階処理

## 第6次の現行追加（v16）

通知候補ごとに現参加tupleを照合し、期限切れで未展開となったrecipientを重複排除して永続記録する。
展開配送数とpending/queued/sent/dead/cancelledも配送行GC後まで保持する。候補確認完了はHTTP成功でも
相手側削除成功でもない。v15以前の未記録欠落・GC済み結果は復元不能。原本期限延長や参照への降格はしない。
期限優先は未実装で、touched順/5秒backoffと広いGC pinを維持する。詳細は
[第6次staging報告](REVIEW6-STAGING-NOTES.md)。以下のv15記録と計測値は履歴として保持する。

SQLite v15。2026-12-10に承認されたActor Delete限定の202例外を実装する。
受理Txでreceipt・恒久Actor遮断・削除対象の実際のFollow世代・後続取消指示・通知候補のActor/Follow/Inboxを確定する。
通常Activityのreceiptと配送行を同時commitする条件、worker POSTのHTTP410の原子的な参加解除は変更しない。

## 受付と対象固定

小さいDBでは従来の同期処理を使う。同期処理が読む8テーブルを各LIMIT 65で調べ、すべて64行以下の場合だけ選ぶ。
それ以外では、受付時のmessage/delivery/source/object/tentative/historyのrowid上限を保存し、ID全件を列挙しない。
承認済み通知候補を最大1024件保存する。1025件目があれば全Txをrollbackし容量エラーを返す。候補の保存だけで通知権限は与えない。
対象URIの恒久障壁により、そのActor/著者の新しい公開データを追加できない。所有権は検証済みのauthor一致とquarantine除外で毎batch再照合する。
転送元参加世代による取消は、その時点のsource_actor/source_followが一致する行だけに適用する。
抑止Createの同一ID再送でsourceが変わった場合、新sourceを旧世代の取消対象へ引き継がない。既存messageのsource tupleは不変。

## 後続整理

既存Outbox周期でSQLite保守処理をRedis呼出しより先に行う。1Txの上限は128単位、1周期は最大8Tx・開始予算250ms・SQLite context 2秒。
message処理では各行または通知候補1件を1単位とし、参照Undoの生成を分割する。参照ごとに全候補を走査せず、索引付きの過去配送先から凍結候補へ照合する。その他のphaseもrowid範囲から最大128行を読む。
受付時の候補tupleを現在の承認済みActor/Follow/Inboxと照合し、対象messageの過去配送証拠がある場合だけ決定的IDのUndo/配送行を作る。
新しいFollow/Inboxへ後続処理で宛先を付け替えない。後続の配送自体も通常workerの共通ポリシーを通る。

配送のpending/queuedだけを取消し、C/U/A原本の論理消去・source取消・検証済み所有Objectの撤回・暫定metadata整理を分割する。
各batchの変更とcursorは同じTxでcommitする。失敗時は両方rollbackし、再開時は同じ位置から進む。
最終更新順にタスクを選び、複数Actorの整理を交互に進める。失敗した指示はcursorを進めず5秒の再試行待ちへ回し、他の指示・通常の投入や照合を継続する。容量不足・Redis停止時に完了を先取りしない。
物理pending/queuedは既存容量に数え続ける。Undo制御配送には従来と同じ制御配送の容量例外を適用するため、ディスク容量・監視が必要。

## 公開原本Deleteと保持

最初の公開原本Deleteへの認証済みupgradeでは、別の通知指示とその受付時の候補・履歴上限を保存する。
原本は共有messageへ1回保存し、後続の歴史的宛先走査で配送行を生成する。過去履歴に含まれない候補には送らない。
原本の通常期限を延長せず、期限切れを参照方式へ降格しない。期限切れなら未展開宛先への生成を止め、既存expiry処理で本文を消去する。
後続cleanupはDelete/Undo原本、第三者Object、別source、alias、版障壁、Tombstone、過去宛先の権限を消さない。

未完了指示がある間は通常GCによるmessage/delivery削除を保守的に停止し、未展開参照本文と宛先証拠をpinする。
原本TTLは停止しない。pinは広いため、長い取消待ちはディスク保持量を増やす。全指示の整理完了後に通常GCが再開する。不要な通知候補tupleも完了前のbounded処理で削除し、古いInboxを永久保持しない。
WAL・バックアップ・SSDからの物理消去を保証しない。

## 即時遮断と観測

公開GET、新規C/U/A、Retry、BeginAttemptは永続障壁で抑止する。Rejectを含め、削除済みActor宛の新しいHTTP試行を共通配送ポリシーで拒否する。既に開始したHTTP要求を取り消せるとは主張しない。
遅いFinish・Redis照合のTransitionも同じTxで配送ID・ジョブ世代・pending/queuedと取消意図を照合し、HTTP成功証拠の記録前にcancelledへ確定する。
sent/dead/cancelledや既存BeginAttempt証拠を変更しない。相手HTTP2xxの観測とSQLite sent/相手の削除反映を区別する。

認証必須の管理画面に取消処理中・通知配送行を準備中・ローカル整理完了・通知配送行の展開完了を表示する。
整理中の取消数は暫定値。メンバー解除履歴は対象Followのsource/recipient取消数を加算し、Actor整理側はその取消scopeの物理取消数を別に持つ。
監視名は固定aggregateだけで、Actor/ドメインをlabelにしない。ローカル整理完了は配送成功や相手側削除の完了ではない。

## 合成100万件の測定

コード `f3bfcfe`、Linux/amd64・Go1.27.5、各1回。受理時のSQLite処理と、その後の保守APIの連続呼出しを別に計時した。

| 合成fixture | SQLite受付 | 後続整理の全完了 | batch数 |
| --- | --- | --- | --- |
| 原本100万件、退会済み転送元の履歴照合を含む | 1.359 ms | 694.074秒（11分34秒） | 46,881 |
| 参照100万件、承認済み候補1024件、転送元参加世代の退会 | 16.570 ms | 913.446秒（15分13秒） | 54,709 |

参照側は100万件の自前Undoと配送行を検証し、両caseで対象の未取消配送が0であることと原本Deleteの過去宛先数を検証した。
測定全体はfixture構築・ビルドを含め1744.007秒。子プロセス最大RSS 815672 KiBはfixture/ビルド込みで、取消処理単体のRSSではない。
原本fixture本文は2バイト、公開Deleteは最小の合成原本とfixture署名を使う。HTTP受信・鍵取得・暗号検証・mkq投入・送信・相手の反映を計測していない。
通常Outboxの周期、通常配送、Redis待ちも整理時間に含まないため、実運用の整理はさらに長くなる。これはproductionの処理期限やp95/p99の保証ではない。
Go sourceは測定中不変、開始時checkout clean、所有一時データの削除後にだけ成功記録を保存した。実測値は[機械可読記録](ACTOR-DELETE-STAGING-RESULTS.json)、検証と判断は[レビュー報告](ACTOR-DELETE-STAGING-REVIEW.md)。

正式公開・実サーバー互換・FreeBSD実機・長期運転の未達を、この変更だけで解消したとは扱わない。
