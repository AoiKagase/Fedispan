# 第8次レビュー実施計画

基準: `b52f4e00644031e84cb72f5981bf179caf9ddb78`。SQLite v17、mkq v1.7.0を起点とする。第7次の通常/race各549成功・skip1は過去証拠として保全する。製品MITは決定済み。

## 方針と境界

既存のSQLite正本、世代/CAS、署名・SSRF・容量制約を維持する。Redis内部操作は独立障害試験だけに限定する。通常配送とHTTP410の原子性は変更しない。正式公開・タグ・本番展開・上流投稿は実施しない。

## 作業順

1. [x] clean/master/origin/master/指定CIを確認し、専用ブランチを作成。Go 1.27.5を確認。
2. [x] mkq公開API・保存identity・decode・孤立状態・Delay/Marker・SharedWaiterと最新上流を独立精査。再現とAPI制約を分離した。
3. [x] SQLite必須保守と監視/Redisを分離。期限滞留の有界連続清掃と監視、最後の正常sample保持を実装。本文/配送と段階解除の実行計画回帰も追加した。
4. [x] Actor Delete新規候補の重複を抑止。一般参加解除の契約変更は所有者が明示承認し、v18で実装した。
5. [x] 実施可能な全回帰・実Redis障害・規模別測定・clean候補照合・独立レビューを行い、結果と未達を指定9成果物と現行ゲートへ記録。実環境/未実施matrixは合格とせずFとして残す。

## 変更対象と試験

`internal/relay/outbox.go`・新規保守runner・`cmd/fedispan/main.go`でRedis待機とローカル保守の依存を除去する。既存actor取消の永続cursorを再利用し、単一SQLite接続を維持する。期限処理は1回1000行/2秒を維持し、短い周期に予算内で追いつく。`internal/webui/ledger_cache.go`は正常sampleの並行参照を検証する。`internal/mkqadapter`ではJSON型付きエラーを通信障害から区別し、公開APIが返さないキュー所属を推測しない。

レビュー重点: Redis操作のtimeout中の取消進行、SQLite FULLによるロールバック、終了待機、期限切れ時の送信禁止、旧結果unknown/世代証拠の保持。新規試験のREDとGREENを別記録する。依存更新・未公開API・独自Lua・接続数変更を行わない。

## 判定方法

原因はA実装不具合/B設計性能制約/C確認済みmkq不具合/D公開API制約/E環境/F未検証に分類する。環境不足によるskipと成功を分ける。実通信・FreeBSD実機・IP秘匿は合成試験で代用しない。ソフトウェア公開と公開リレー運用は別々に判定する。

## R8-04 承認対象の契約変更案

変更前のHTTP410はdead・残存cancelled・元世代source取消・最終件数を同一Txで確定した。以下への変更案を先に提示し、承認後に実装した。

2026-12-11に所有者が明示承認。以下をv18の契約として実装し、途中件数表示・永続cursor・recipient分割・失敗譲歩・会計triggerを回帰検証する。

1. worker POSTだけを入口とし、現在配送ID/世代/recipient/Inbox/Follow/approved/共通資格を同一Txで再照合する。当該配送dead、当該Follow世代left、旧世代の恒久配送禁止、取消指示と監査eventをcommitする。
2. eventは`pending`とし最終取消件数を未確定で表示する。以降、物理行のcancel・source整理・過去の確認済みaudienceへの参照Undo生成を永続cursor付き1000行以下のTxで進める。未展開でも全配送入口と公開GETが旧世代を拒否する。
3. 全phase完了時だけeventを`completed`にして件数を確定する。クラッシュ・再実行・管理者Retryで件数を重複計上せず、旧世代を新Followへ転用しない。復元時は取消指示と配送禁止を先に確認する。
4. Undo(Follow)は本人の参加取消、Suspendは管理者の通信遮断、Blockは発信者の通信拒否として、それぞれ理由・再参加条件を保持する。communication_blocks/optouts/allowed_hostsをHTTP410から変更しない。

承認範囲は「HTTP410応答後に物理取消と最終件数が後続確定となる」原子性契約の変更。遠隔削除成功や受信とcommit間の410復元は保証しない。実装後に移行・途中クラッシュ・新Follow競合・100万件比較を必須とする。
