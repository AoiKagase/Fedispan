# 長期保持と安全性台帳

現行スキーマはv20。v19投入予約を維持し、source予約triggerのみ差し替えます。新規Undoは件数上限を設けず有界Txでpending配送へ直接展開し、旧未展開台帳の残件はundo_waitで排出します。DBファイルのサイズ抑止を取消展開の停止条件にはしません。[公開ゲート](RELEASE-GATES.md)と[段階処理](ACTOR-DELETE-STAGING.md)を併読してください。

通常運用の清掃は毎分・件数制限付き。安全性情報を期限だけで消さない。
原本の消去は論理消去であり、WAL・バックアップ・SSDの物理消去を保証しない。

| 台帳 | 現行保持方針・理由 |
| --- | --- |
| enqueue_reservations | 投入結果不明もheldとして保持。試行開始・明示待機例外・取消で解放し、終端/世代変更では削除。時間だけで再投入しない |
| deferred_undos | v19残件だけを排出。新規挿入なし。展開または現在資格の不一致確認までFollow/Inboxを保持し、残件中は取消完了とせずGC保護を維持 |
| follow_history | 恒久予約。過去Follow IDの再利用と旧世代復活を防ぐ。消失した旧履歴は捏造しない |
| tentative_objects | 7日。受信時最大1000件、定期清掃は指定件数まで。恒久版障壁とは独立 |
| verified_objects / verified_aliases | 所有権・alias対応を恒久保持。本文の寿命と分離 |
| legacy_alias_claims / object_quarantine | 旧証拠と隔離を保持。自動割当て・隔離解除なし |
| objects | 著者・版・withdrawnを保持。削除Actor台帳と合わせて復活防止に使用 |
| activity_sources | 活動主体と参加世代・取消関係を保持。新規重複制御の増幅を抑止 |
| messages | 公開原本はoriginal_retention_hoursまで。終端・参照なし・withdrawn等の条件で通常清掃。Delete/Undo原本を公開投稿の取消SQLで消さない |
| deliveries | 終端保持期間後、Object公開取消に必要な履歴を残す条件で件数制限付き清掃 |
| lifecycle_tombstones | Actor別のDelete/Undo障壁を保持。未知対象の新規割当てに上限を適用 |
| lifecycle_recipients / activity_recipients | 正当な過去宛先と取消権限の証拠。単純期限清掃なし |
| delivery_versions / reference_versions | 試行・不明結果・参照取得の版障壁を恒久保持。HTTP成功の捏造禁止 |
| activity_fingerprints | 同版Updateの内容証拠を保持 |
| membership_events | 履歴・固定名累積counterの正本。認証付き表示は直近100件 |
| enqueue_retries | pending/queued現世代の不明結果を保持。成功ackと同時に消去し、旧世代・終端・孤立を件数制限付き清掃 |
| actor_deletions / actor_deletion_recipients | 削除済みActorの復活防止と過去宛先を保持。関与履歴のないActor Deleteは割り当てない |
| receipts / delivery_events / queue_samples | 設定済み保持期間・件数制限で清掃。Follow IDの予約は独立して残す |

保持期間設定もdatabase_max_mbも、物理容量の絶対上限ではない。
既知対象の安全な取消は通常投稿の受付制限で止めず、SQLite FULLでは
トランザクション失敗として扱う。新規未知制御は容量不足時に割り当てない。
WAL checkpointはPASSIVEであり、読者が残ればファイル縮小を保証しない。
VACUUMとバックアップには追加の空き領域が必要で、稼働中の自動VACUUMは追加していない。

恒久台帳の安全な集約・所有権修復・履歴不明世代の隔離は公開ゲートとして残る。
過去のDBやバックアップを無断で削除・初期化しない。

Questionのquestion_states・question_attemptsとactivity_digestsは本文ではなく版・試行・同一ID内容の安全性台帳として保持します。tentative_objectsのQuestion証拠はハッシュ・集計値のみで、既存の7日期限に従います。
## 第6次追記：v16通知会計と容量

actor_cancellationsの期限切れ未展開recipient、展開数、配送状態別会計はterminal配送行のGC後も保持する。
旧v15は残存配送行だけをbackfillし、過去に失われた欠落を0件成功と解釈しない。
未完了指示のGC pinは広いままであり、原本TTL清掃と完了時の候補tuple解放を継続する。
DB/WAL/SHM/停止バックアップ/復元・VACUUM作業域を合わせた容量評価、安全な台帳集約は未達。
復旧時に未完了指示や安全性証拠を削除しない。詳細は[第6次設計](REVIEW6-DESIGN.md)。

## 第7次：v17の原本保守と通知結果

Actor Deleteのterminal配送/messageは、削除Actor台帳と同Actor/対象URIのDelete sourceを照合してGCできます。Object用withdrawn条件と区別し、未完了指示の必要証拠pinは維持します。削除Actor・source・宛先履歴は削除しません。
`actor_notification_results`は本文/署名なしの恒久結果台帳です。候補と確認済みaudience、凍結Follow/Inbox、結果/確定時刻、配送identityを保持します。旧checked tupleで結果を判別できないものはunknown、既に消失した結果は補完しません。
局所終端清掃と期限保守を分離しました。清掃予定表は未完了原本だけを持ち、終端化/Retry/期限変更で同期します。空本文を再更新しません。本文消去・取消は各1000件/呼出、2秒context予算です。負荷時の消去滞留上限、恒久証拠の安全な集約、長期物理容量と復元作業域の予測は引き続き公開ゲートです。
