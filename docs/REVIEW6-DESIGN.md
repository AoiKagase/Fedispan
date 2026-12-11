# 第6次レビュー：保守契約と未実装の設計

本書は実装済みの修正と、承認・追加実証を要する設計候補を分離する。公開判定の正本はRELEASE-GATES.md。通常Activityの202条件、HTTP410の原子性、既存の認証・版・世代障壁を変更しない。

## R6-01/03：通信段階と版障壁

| 観測 | 分類と処理 | 宛先送信・永続障壁 |
| --- | --- | --- |
| プロキシDNS/TCP/外側TLS失敗、407、SOCKS認証失敗、不正交渉 | 確認できた共有経路障害。共有breaker、30秒待機、単一probe。直接fallback禁止 | 内側POSTは未開始でもBeginAttempt済みの場合がある |
| CONNECT 403/404/410/429/502/503/504等 | 原因不明の`connect_response`。当該処理だけ失敗/Delay、共有breakerを開かず別宛先を継続。認証失敗407だけは共有障害 | CONNECT410をInbox410へ変換しない。HTTP応答を得た宛先として記録しない |
| SOCKS REP3～6 | 明示的な宛先ネットワーク/ホスト/拒否/TTL障害 | 通常宛先失敗。REP1/2/7/8等は原因不明として当該処理を待機 |
| 宛先DNS/SSRF、内側TLS失敗 | 宛先取得/接続失敗。共有breakerの障害へ加算しない | TLS失敗前ならPOSTは未送信だが、永続障壁を巻き戻さない |
| POST送信中のtimeout/cancel/reset | 送信開始・相手の処理結果が不明 | 通常retry。古い版を再有効化せず、成功も補完しない |
| 内側HTTP応答 | 宛先HTTP結果。2xxはHTTP成功だけ。登録Inboxへの410は現世代CASで解除 | 2xxと相手の編集/削除反映は別 |

`ProxyDelay`と宛先breakerはBeginAttempt前に確認するが、確認と実通信の間の競合は残る。BeginAttemptはSQLite commit前の送信を防止するためのwrite-ahead証拠であり、外部通信との原子的境界にはできない。接続前に失敗したと分かる単一実行でも、その判断をrollbackする手前でクラッシュすれば過去実行の不明結果と区別できない。世代単位の試行証拠を削除する変更は行わない。可用性上は未送信の新版が旧版再試行を抑止し得る。

共有ProxyErrorのDelayは通常宛先試行回数を消費しないが、BeginAttempt・reference_versions・Question revisionの障壁を消さない。原本有効期限、配送最大寿命、手動Retryの現世代・版検査は維持する。再起動時のbreakerは初期化されるが台帳は保持する。古い成功応答はfailureEpochで復旧に使わず、probeは終了・キャンセル時に解放する。scope=allの8交渉枠は共有のままであり、取得と配送の予約枠分離は未実装。

## R6-02：期限切れ後の正当な再通知

現行`upgradeActorDeleteTx`は、ローカル取消だけのDeleteから最初の有効な公開原本へのupgradeを認める。一方、永続activity_sourcesに同Actorのactiveなoriginal Deleteがあれば、別IDでも新たな通知展開をしない。原本清掃後もこの証拠を残すため、期限切れ欠落が新しいDeleteの到着だけで無条件に再送されることはない。

欠落先だけへの正当な再通知は未実装。候補設計には、新たな独立署名/期限の検証、元通知の欠落recipientとのCAS、凍結Follow/Inboxの一致、旧成功先/新参加先の除外、監査履歴が必要となる。削除後に鍵を取得できない場合の安全性も別ゲートであり、cache鍵の無条件利用や期限切れ原本の再加工で回避しない。

## R6-04：一般参加解除の段階化候補（未実装）

現行のHTTP410、Undo(Follow)、Suspend、Blockは同期取消を維持する。既存100万件結果で長い書込み占有が判明しており、新しい性能合格とは扱わない。

候補は、解除Txで現在のActor/Follow/Inbox/配送ID・世代と適格性を照合し、left/通信遮断/opt-outの各既存意味を個別に確定する。同一Txで監査eventと、source世代・recipient世代・履歴上限・取消対象を固定した永続指示を保存する。直後からworker/公開GET/Retry/新規受信/Finish/Redis照合に同じ指示障壁を適用し、後続の小さいTxで物理cancelと参照Undoを展開する。

ただしHTTP410の現契約はdead・残存cancel・source取消・取消件数の原子的確定まで含む。上記候補では物理cancelと件数が遅れるため契約差がある。Actor Delete例外を流用せず、所有者承認とクラッシュ/復元/古い410競合試験を必要とする。今回この契約変更は実装していない。

## R6-05/09：GC・公平性・長期容量

取消指示はtouched順で巡回し、失敗は5秒backoff、Outbox保守はRedis投入前・最大8batch/開始予算250ms/保守context2秒を維持。単一巨大Actorの参照展開も128単位/Txで分割する。恒久失敗・同時大量指示による残作業量と通常配送のp99は未実測。

未完了指示中のmessage/deliveryの広いGC pinは維持する。rowid走査は受付時の上限とcursorを持つが、VACUUMはrowidを再配置し得る。稼働台帳で通常VACUUMを行わない。バックアップのVACUUM INTOは元台帳を変更せず、復元先は既存snapshot試験と今回の疎rowid試験で確認する。復元後の再配置や手動SQLによる履歴削除を安全と推定しない。期限切れ原本本文の消去はpin中も継続し、候補tupleは完了前のbounded清掃で解放する。

verified_objects/verified_aliasesは所有権、activity_sources/activity_digestsは活動主体・内容一致、delivery_versions/reference_versions/question_attemptsは試行と版、Tombstone/actor_deletions/follow_historyは復活・再利用防止の証拠である。単純TTL削除は不可。membership_eventsの表示履歴を集約する場合も固定counterと世代証拠を独立に保存するmigrationが必要。actor_deletion_recipientsと通知計数は配送行清掃後も残す。安全な集約は未実装。

容量監視はDB本体+WALだけでは不足する。SHM、停止バックアップ、復元先、RC、VACUUM作業域を別々に測定し、最大同時作業の合計と保留中通知/取消増分を含めて余裕を取る。保持時間やdatabase_max_mbは物理上限ではない。滞留時は新規通常受付を抑え、バックアップと空き容量を確保し、failure/期限切れ/未完了指示を確認して再開する。未完了指示・安全性台帳を削除して容量回復しない。GC pinの安全な範囲縮小は未実装。

## R6-06/07：受信資源と鍵キャッシュの先行設計（未実装）

現行は本文前に全体8枠、本文256KiB、サーバーReadTimeout15秒、鍵取得ホスト別2枠・8秒、認証後ホスト2/Actor1の処理枠。申告typeだけでDelete/Follow用の予約枠を与えない。親取消の伝播と枠解放は回帰済みだが、複数許可ホストと低速本文で全8枠を占有できる。同期JSON-LDのCPU処理はグラフ上限で制限し、実行中の強制中断は保証しない。

候補は本文受信・鍵取得・認証後処理の独立した有界キュー、待機上限、認証済み制御の予約枠である。ただし未認証制御の優先は不可。本文締切と正常制御の遅延、CPU/RSS、プロキシ停止、キャンセルのE2E試験を先に設ける。HTTPサーバーの期限をアプリcontextだけで代替しない。

鍵cache候補は正規Actor URI+完全key ID+取得profileをキーとし、検証済みHTTPSレスポンスだけを格納する。最大1024正常エントリ・TTL60秒、negativeは別の最大128エントリ・TTL5秒を検討する。inflight重複抑止も全体/host上限と独立した取得deadlineを持ち、1待機者のcancelで他待機者を破壊しない。redirect・DNS/IP検査・サイズ・owner/Actor一致の検査はcache miss時も維持する。

署名不一致は1回だけfresh取得を許可し、host予算とnegative backoffでrotation攻撃を抑える。fresh不一致・失効・期限切れは拒否する。Actor削除後のcache鍵による制御受理、鍵失効の即時反映、stale鍵でのプロキシ障害回避は安全性未証明のため許可しない。TTL内の失効遅延も既存の毎回取得との仕様差であり、上記値は採用済み仕様ではない。署名の鮮度・Digest・receipt/Activity digestによるreplay抑止は別途必須。今回cacheは導入せず、取得不能は互換性制限として拒否する。

## R6-08：旧所有権修復候補（未実装）

既存audit-ownershipは移行なし・読取専用の件数調査だけである。候補の修復計画は対象Objectのhash、現隔離状態、旧証拠のhash、正規HTTPS取得と認証済み著者Activityの対応、証拠取得時刻/期限を持つdry-runとして作成する。本文・署名・実接続先・秘密を報告へ出さない。所有者の明示承認後に停止バックアップを取り、実行時に証拠を再検証してCASで隔離解除の可否だけを更新する。

著者の付替え、古いDelete/Undo/宛先履歴の新所有者への移譲、過去配送の復活は行わない。不一致は隔離継続。修復履歴は独立永続台帳へ保存し、失敗はTx rollback。バックアップ復元は新領域で検証し現台帳を破壊しない。Follow IDの完全消失は推定で修復せず、新規参加と旧履歴の隔離を明示的に扱う。CLI・証拠形式・承認実行は未実装。

## R6-10/13：監視と追加互換性

管理overviewとmetricsの台帳集計は5秒共有cache、合計500msのquery予算、失敗も5秒cacheとする。sample timestampをmetricsへ出す。集計値は最大5秒古く、失敗時は503であり0件に置換しない。配送の認可・版・世代判断にはcacheを使わない。複数SQLの値は単一Txの整合snapshotではなく近接時点の観測。raw集計の100万件性能とCPU/RSS/DB待機は別途測定し、cache導入だけでSQL自体を高速化したとは扱わない。

Service/Application/Bot Announceは明示的relay provenanceと跨relay循環/ID再生成の独立試験なしに許可しない。Article/Page・別host Inbox・追加署名は型/委任/鍵所有と脅威モデルが必要。双方向Follow・Actor置換は新Followと承認/監査/旧世代隔離が必要。いずれも今回未実装。Valkeyは実環境未検証。mkq SharedWaiterは公式API/寿命/Drain/障害の評価を先に行い、公式AddBulk adapterを迂回しない。
