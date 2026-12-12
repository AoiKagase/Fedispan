# 第10次・限定招待運用の準備

## 運用段階

| 段階 | 対象 | 移行条件 |
| --- | --- | --- |
| 0 | 外部から隔離したステージング | 外向き通信・署名・データ・バックアップを検証する。実サーバーを無断で負荷対象にしない |
| 1 | 協力者の2〜5ホストへの限定招待 | 第10次P0修正と以下の受入試験に合格し、所有者が明示的に開始する |
| 2 | 招待10〜100ホスト | 段階1の実測を評価し、容量・公平性・緊急停止の追加設計を所有者が承認する |
| 3 | 不特定多数が参加する公開リレー | 現在不可。ソース公開とは別の判断 |

## 招待ホストの除外

第10次追加修正1から、設定の記載漏れだけで参加を終了しない。招待外の approved / pending があると、serve は件数と確認手順を示し、Redis・HTTPの起動前に停止する。起動検査は参加状態、監査、取消指示、配送を変更しない。通常起動のDB移行・鍵の関連付けは従来どおり行う。

1. サービスを停止し、設定変更前に `./fedispan -config <LOCAL_CONFIG> check-invitations` を実行する。既存の未完了分は先に再開する。
2. DB・鍵・設定を一組でリポジトリ外にバックアップし、設定から対象ホストを外す。
3. 設定変更後に同じ確認コマンドを実行する。対象ホストと状態を照合し、誤りがあれば設定を戻して再確認する。確定前の差戻しで旧承認は維持される。
4. 除外を確定する場合だけ `./fedispan -config <LOCAL_CONFIG> exclude-uninvited host-a.example host-b.example` のように対象全件を指定する。順不同で、重複・過不足・引数なしは拒否する。
5. 再度 `check-invitations` を実行し、終了値0と `ready` を確認してからサービスを再開する。

確認CLIはデータロックを保持し、SQLiteを `mode=ro` で開く。移行や鍵の登録は行わない。v21・base_url・既存Actor鍵の一致を確認し、管理者向けJSONにschema、base_url、対象ホストと状態、未完了件数を表示する。標準出力は保護し、通常ログへ転送しない。対象件数は `excluded_count`、未完了件数は `pending_cancellations` で確認できる。除外候補ありは `review_exclusions`、未完了ありは `resume_required` で、どちらも終了値1。確認不能も終了値1となる。

**中断時** は `check-invitations` で確定状況を確認する。未完了がある場合は `./fedispan -config <LOCAL_CONFIG> exclude-uninvited --resume` を実行する。旧版で確定済みの分も含め、既存の allowed_hosts_removed だけを進める。新規除外と同時には実行できない。残件がない場合は変更せず成功する。新しい候補は再確認して別途確定する。

**確定の境界** は、全対象のホスト・Actor・Follow世代・状態を再照合して left・監査・取消指示を一括commitした時点。確定後の設定差戻しで旧Followは復活しない。通信遮断とopt-outは変更しない。履歴と配送資格に応じて参照Undoの配送行が作られ、サービス再開後に送信され得る。

`allowed_hosts: []` でも対象者や残件がなければこの検査を通る。設定に残したままのホストを除外予定とは判定できない。誤記が設定検証で拒否された場合は設定を修正する。

取消は既存の段階処理で進む。leftと旧Follow禁止・取消指示・auditのcommitが先であり、物理取消件数は完了まで未確定である。停止中CLIは招待除外の取消だけを有界Txで進め、すべて完了した後にだけ成功を返す。容量/backoff等で進まなければ未完了エラーと起動拒否を維持する。待機を隠した成功や無期限の空回りはしない。容量で停止した場合は停止バックアップを保全し所有者へ判断を戻し、配送行/本文の手動削除やRedis消去で回避しない。整理完了は通知行のローカル確定であり、遠隔UndoのHTTP成功ではない。

再追加後も旧Followの再送では復帰しない。新Followと管理者のapproveが必要で、auto_approveにも除外履歴の制約が適用される。公開一覧・アイコン・参照ActivityのGETは現行allowed_hostsでも絞る。管理者は除外済みホストへもsuspend/listing-hideを実行できる。

SQLiteはv21。既存membership_eventsのreason CHECKだけを拡張し、event ID・既存reason・索引・会計triggerを維持する。新しい永続表・索引・設定キーはない。rollbackは停止時バックアップを別領域へ復元する。v21 DBを旧バイナリで開かない。

## 停止予算と再起動

HTTP Shutdown 15秒、バックグラウンド停止10秒、Drain 25秒、Stop 8秒の独立予算、合計58秒。systemdのTimeoutStopSec=65に対し7秒を最終処理へ残す。各段階が失敗しても後続段階を試し、秘密値を含まない段階名をログへ残して非ゼロ終了する。HTTP Shutdown失敗時は接続をCloseする。Drain後は独立contextでStopを待ち、Redis clientを閉じる前にworkerの巻き取りを試す。時間切れは配送完了の証拠ではなく、再開時にSQLiteとmkqを再照合する。

systemdでは`sudo systemctl stop fedispan.service`を使う。明示的なstop jobのための終了はRestart=on-failureでも自動再起動しない。一方、サービス外からの単独SIGTERMは停止処理失敗時の非ゼロ終了で再起動し得る。killだけを緊急停止手順にしない。`systemctl is-active fedispan.service`、MainPID、待受、外向き接続とログを確認する。失敗終了は`systemctl show fedispan.service -p Result -p ExecMainStatus -p NRestarts`でも確認する。起動失敗を避けるためだけに終了コードを0へ変えない。[systemd.service](https://www.freedesktop.org/software/systemd/man/latest/systemd.service.html#Restart=)

FreeBSDでは`service fedispan stop`を使う。例のdaemonは`-p`が子プロセスPIDを記録するため、rc.dのprocnameもfedispan実行ファイルへ合わせる。`-r`/`-R`による再起動は設定しない。子の非ゼロ終了をdaemonが自動再起動する構成ではない。PIDファイルだけで停止成功とせず、対象PIDの実行ファイル・待受・daemon/子の残存を確認する。65秒を超える場合はまず外向き通信を遮断したまま証拠を保存し、対象PIDを再照合して強制終了を判断する。実機のrc.subr/daemon挙動は受入試験で確認する。[daemon(8)](https://man.freebsd.org/cgi/man.cgi?query=daemon&sektion=8)

上記は公式仕様と設定例に基づく手順であり、この修正の単体試験だけでsystemd/FreeBSD実機の停止・再起動確認を完了したとはしない。

## OSでの緊急停止

| 順序 | 実施内容 |
| --- | --- |
| 1 egress遮断 | サービス専用の事前検証済みOS firewall/ネットワークACLを適用する。直接通信・proxy・IPv4/IPv6・既存接続を含めて止める。Linuxは`sudo nft -f <EGRESS_BLOCK_RULESET>`、FreeBSDは`sudo pfctl -f <EGRESS_BLOCK_RULESET>`を配置先に合わせて用意する。共用機で無関係な通信を一括遮断しない |
| 2 連合受付を503 | リバースプロキシのPOST /inboxを503へ切り替え、設定検査後にreloadする。既存POSTの終了と外部からの503応答を確認する |
| 3 サービス停止 | Linuxは`sudo systemctl stop fedispan.service`。FreeBSDは`service fedispan stop`。サービス外のkillだけで済ませない |
| 4 停止確認・保全 | PID・待受・外向き通信・再起動回数を確認し、停止したDB/WAL・鍵・設定・必要な監査をリポジトリ外のアクセス制限した領域へ保全する。秘密値をチケットやログへ転記しない |
| 5 明示的な再開 | 原因・取消/不明結果・復元整合性を確認し所有者が承認する。受付503とegress遮断を維持して起動・健全性を確認し、必要なegressだけを許可した後に受付を戻す |

`allowed_hosts: []`やRedis FLUSHALLを緊急停止の代わりに使わない。前者は外向き通信をOSで遮断せず、後者は配送の正本でも停止操作でもなく、復旧・不明結果の照合を悪化させる。既存のRedisジョブだけを削除して配送取消と扱わない。

## 段階1の機能受入・15項目

各項目を協力者の実サーバーで記録する。HTTP 2xxと相手側への編集/削除反映を分け、署名値・本文・接続先の機密詳細を報告書へ貼らない。

| ID | 確認内容 |
| --- | --- |
| F01 | 招待外・未承認の受付/配送を拒否し、HTTPS/SSRF/DNS rebinding対策を維持する |
| F02 | Follow/Accept、管理者承認、重複Followと旧世代再送を確認する |
| F03 | handlerハンドルと互換alias、最新MastodonのWebFinger/購読方式を実測する |
| F04 | 対応するHTTP/原本署名方式、鍵所有関係、Digest、失効・不正署名を確認する |
| F05 | 公開Createと正規Object確認、receipt/配送Tx commit後だけの202を確認する |
| F06 | 公開Announce、第三者著者、Relay自身のAnnounceの非再リレーを確認する |
| F07 | 公開Update、版障壁、同版の内容証拠、遅延worker/Retryを確認する |
| F08 | 本人Delete、著者ごとのTombstone、他者Object保護、相手側反映を確認する |
| F09 | 非公開化Update、本文の非保存/非転送、既存公開GETの取消を確認する |
| F10 | Boost本人のUndoと他者Boostの維持、原本/参照方式の差を確認する |
| F11 | Undo(Follow)と再参加、同期/段階取消、旧Followと新Followの分離を確認する |
| F12 | Block/opt-out、管理者Suspend/Unblock、承認・取消が自動復活しないことを確認する |
| F13 | 配送POSTの厳密identity照合付き410のみ参加解除し、GET/CONNECTの410では解除しない |
| F14 | 設定除外で起動拒否、確定前の差戻しで承認維持。明示確定後は中断再開・設定再追加でも旧配送/公開0件、新Followと承認後だけ再開する |
| F15 | 公開同意/一覧/アイコン/参照GET、除外済みlisting-hide/suspend、管理認証と固定名metricsの非機密性を確認する |

## 段階1の障害受入・9項目

| ID | 確認内容 |
| --- | --- |
| E01 | 無署名/偽keyId/分散送信元、ホスト別と合算rate/burst、429/Retry-After、receipt不在、正常な取消の上限内処理 |
| E02 | 専用Redisの停止/再起動/消失、重複ID・stall・保存identity、SQLite正本からの回復 |
| E03 | キュー登録直後のクラッシュ、部分/不明AddBulk結果、held予約の再照合とbackoff |
| E04 | HTTP成功直後のクラッシュ、BeginAttempt commit前の非送信、遅延HTTP結果と世代/版障壁 |
| E05 | SQLite busy・容量不足・ディスク不足、503/再試行、集計失敗時のfail-closedと監視継続 |
| E06 | proxy認証/停止/曖昧CONNECT/宛先障害、直接fallbackと環境proxy迂回なし、他宛先継続 |
| E07 | 配送中停止、各停止段階の期限/失敗終了、systemd stop後の非再起動、FreeBSD PID/daemon/rc.d実機 |
| E08 | SQLite/Redis同時喪失、停止バックアップから別領域への復元、DB・鍵・base_urlの一致 |
| E09 | 継続負荷、取消/通常配送の公平性、容量回復、再開時の重複/欠落調査と緊急停止の全順序 |

定量値は暫定の観測目安であり製品契約ではない。段階1はまず2〜5ホスト、連続24時間の観測を案とし、障害注入は各3分を目安に協力者と調整する。p50/p95/p99、CPU/RSS、未配送件数・最古経過、Redis操作数、取消の未確定/確定件数を記録し、試験前の基準と比較する。固定rate値から配送遅延や遠隔削除の成功を保証しない。未実施欄を成功で埋めず、R9-02/R9-03と同期Undo経路の判断は所有者へ戻す。

## 取得予算の受入観測

ホスト別2 GET/秒（burst 4）、合算8 GET/秒（burst 16）を維持する。初回Createで同一ホストへ3 GETを要する場合、他の取得や再試行を除く定常計算は毎分40件。後段で429を受けると再送時の鍵取得から予算を消費する。署名検証前の取得が合算枠を占めると正当な受信にも429が返り得る。MastodonやMisskey側で再試行を使い切る可能性があり、回数と欠落は対象バージョンでの実測が必要。

1. 正当なActivityの429率、ホスト別・合算GET率、202件数とGET件数の比を測る。
2. 初回POSTから202までのp95・p99と、202未達件数を分ける。
3. 相手側のretry・failed件数と、Delete・Undoの受付遅延を記録する。
4. 隔離環境で認証前負荷を止めてから正常受付に戻るまでの時間を測る。
5. 協力先でActor取得に要するCPUと応答時間を観測する。

ホスト別の観測は試験環境内に限る。本番metricsのラベルは増やさない。実測で不足した場合は取得上限の見直しを先に検討する。鍵キャッシュは導入せず、必要時には失効とローテーションを別途設計し承認を得る。
