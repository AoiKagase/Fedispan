# 第10次・承認待ち設計

対象: 開始時SQLite v20。初回commitではA/Bを調査のみとして停止した。その後、所有者がAの既存audit reason拡張＋v21移行と、Bの定数方式を承認した。追加の表・索引・設定キー・状態機械が必要になれば、その項目を停止する。

## A. allowed_hosts除外の永続記録

開始時点では設定だけを戻すとapprovedが復活する。Followは`follow_history`に永続記録され、既知IDの再送は参加を再開しない。`membership_events.reason`はCHECKで5種類に限定され、再参加のauto_approve抑止はinbox_goneだけである。従って「leftへ更新するだけ」では要件を満たさない。初回調査の4種類という記載はv11の定義だけを見た誤りであり、v14で加わったactor_deletedもv21で維持する。

| 案 | 移行と整合性 | 判断 |
| --- | --- | --- |
| 追加表なし・既存reason再利用 | v21不要。既存admin_suspendの取消処理を使い、通信遮断は追加せず既存遮断は維持する。再参加の自動承認をadmin_suspend履歴でも抑止する必要がある。ただし通常の管理者Suspendとの区別をauditに残せず、意味の変更が広い | 非推奨。所有者が監査上の区別を不要と判断した場合だけ候補 |
| 追加表なし・既存auditのreason拡張 | v21必要。membership_eventsのCHECKを移行しallowed_hosts_removedを追加。既存の即時参加終了・対象Follow取消指示・監査を同一Txで再利用。新Followも履歴を見てpending固定とし、明示approveだけで復帰する | 推奨。新しい永続表・索引・状態は不要だが、既存表の再構築を含む移行の承認が必要 |
| 専用の除外記録表 | v21必要。actor/Follow/除外時刻を記録し既存auditと同一Txで確定。既存auditを変更せず区別できるが、データの重複と新しい表が増える | 追加表の明示承認が必要 |

起動時は招待外のapproved/pendingを検査し、件数とホストだけを報告して通常運用前に終了する。停止中CLIは各対象世代を再照合し、既存段階取消/同期取消を使う。DB行を削除しない。途中失敗後も起動検査が残件を拒否する。unblockは通信遮断だけを解除し、参加・optout・取消済み配送を復活させない。除外操作は既存communication_blocks/optoutsを書き換えない。

rollbackは停止バックアップからDB・鍵・設定を一組で別領域へ復元し、専用Redis/prefixで再照合する。v21をv20バイナリで開かない。表なし・移行なし案でも、旧コードのauto_approve再許可を避けるため除外完了後の無条件downgradeを認めない。

試験: 除外後のserve拒否、pending/approved混在、CLI再実行/途中停止、設定再追加と旧Follow再送で配送/公開0件、新Followはauto_approveでもpending、管理者承認後だけ再開、既存block/optout維持、同期/段階取消とauditの未確定件数、移行/バックアップ復元を検証する。現在の設定では過去に除外された事実を観測できないため、運用中の設定編集では必ず除外CLIを先行させる手順が必要。

## B. 外向き取得の上限

| 方式 | 既定値・異常値 | 判断 |
| --- | --- | --- |
| 定数 | ホスト別2 req/s・burst 4、全体8 req/s・burst 16。設定キーなし。2〜5ホストの初期招待運用を想定した暫定値。8並列/ホスト2並列/8秒等の既存制限を維持 | 初期段階の推奨。実測で妥当性を判断し、公開SLOにしない |
| 設定 | 候補キーfetch_rate_per_host、fetch_burst_per_host、fetch_rate_total、fetch_burst_total。省略時は上記値。0/負数/非有限/型不一致は起動エラーで無効化を認めない。burstは整数、上限の有効範囲も検証 | 新設定キー4個の承認が必要 |

取得先の正規化したhostnameでtoken bucketを共有する。全体bucketとホストbucketを同じmutexで判定し、片方だけtokenを消費しない。ホスト状態は最大100件を案とする。満杯時は拒否し、token補充済みかつ使用中でないentryだけを退去対象にする。entry追い出しによるburst再獲得を許さない。未認証Activity種別による優先枠やX-Forwarded-Forの解釈は追加しない。

取得経路: `FetchActorWithFormat`（HTTP鍵）、`OriginalVerifier`のactor文書取得、`FetchDocument`/`FetchPublicNote`（正規Object・委任actor）、`FetchServerMetadata`内のNodeInfo discovery/文書/icon。すべてa.HTTP/OutboundClients.Fetchを使う。配送POSTと混同せず、元URL/Host/SNI/署名を維持しSSRF検査・proxy契約を残す。metadataの別ホスト取得も実際の取得先bucketで計上する。新しいclient wrapperは承認後に追加し、全取得経路を網羅する。

制限エラーはerrors.Isで伝播する固定sentinelを提案。鍵・原本検証・正規取得から429とRetry-Afterへ到達させ、receipt/202を作らない。既存の一時取得失敗への変換で429を失わないよう各層の変換を試験する。metrics候補はfedispan_fetch_requests_total、fedispan_fetch_limited_total、fedispan_fetch_failures_total。host/IP/URLラベルなし、秘密値・接続先をログへ出さない。

認証後・原本署名の外部取得前に通常Create/Announce/公開Updateの参加資格を確認する案もB承認後に実装する。投稿Actorと署名transportの委任を考慮し、認証済みtransportのホスト参加資格を確認する。Follow/Block、非公開化Update、過去参加者の正当な取消を妨げず、Tx最終認可を維持する。「未承認Createの取得0件」はtransport認証後の追加取得0件を意味する。fresh鍵取得自体も0件にする要求なら、署名検証前の認可情報利用になるため別途判断が必要。

RED案: 匿名偽keyIdの逐次要求、正当な署名の逐次要求、ホスト間合算、burst回復、状態上限、metadataを含む全経路、429/Retry-After/receipt不在、未承認Createの認証後取得0件、正常配送・取消。承認待ちのREDは通常suiteを恒常的に失敗させない専用起動形式にする。

## 追加依頼: mkq更新

公式v1.8.0のCHANGELOG/APIを確認し更新する。Goの最低値は依存の要求する1.27.5へ合わせる。EnqueueBatchと既存公式AddBulkを維持し、追加のstatus APIや内部Redis操作へ切り替えない。Job ID検証強化とdecode error分類を回帰試験する。A/Bに依存しない更新として個別commitする。

## 最終レビューで見つかったAの設計不足

起動検査が読み取り専用のままでは、一度除外を検出して停止しても、CLIを実行せず設定を元へ戻すだけで旧approvedが有効になる。単に「CLIを先に実行する」と手順書へ書く方法は永続保証ではない。

補強案は、起動時に未招待approved/pendingを検出したら既存stageMembershipTxで対象Followをleftとし、allowed_hosts_removed auditとmembership_cancellationsを同一Txでcommitして、起動を拒否する方式。以後は設定を戻しても、このreasonの未完了取消がある間は起動拒否を継続する。停止中exclude-uninvited CLIは対象の段階取消だけを既存の有界runnerで完了させる。新Followとapproveは従来どおり必須で、通信遮断/opt-outを変更しない。起動時DB変更を所有者が追加承認し実装した。新しい表・索引・設定・状態は追加しない。容量/backoff等で進まない場合はCLIを未完了で終了し、起動拒否を維持する。CLIの整理完了は遠隔Undo成功を意味しない。

### 第10次追加修正1による判断の変更

所有者は設定ミスで参加終了が確定する危険を避けるため、上記の起動時自動確定を廃止した。確定前の設定差戻しで旧承認を維持する。停止中CLIで対象を明示し、全件を単一Txで確定した後は旧承認を復活させない。[現行手順](REVIEW10-OPERATIONS.md)を参照する。
