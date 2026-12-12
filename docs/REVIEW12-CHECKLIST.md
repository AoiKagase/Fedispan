# 公開前チェックリスト（第12次〜第16次）

[第14次の結果](REVIEW14-REPORT.md)・[案内専用起動](REVIEW15-REPORT.md)を反映。Mitraを含む7実装が対象。[相互購読の試験](REVIEW16-REPORT.md)を追加。実機での成立は未確認。

対象は新規SQLite v23。各項目の実装と最も近い回帰試験を併記する。合格は記載したローカル条件に限る。要修正は追加設計・試験を要する項目を含む。未対応行の試験は現行の境界を示し、未実装の機能を検証していない。実機確認待ちは環境固有の確認が残る。

[上流比較](REVIEW12-COMPATIBILITY.md)・[試験範囲](REVIEW12-TESTS.md)・[判定](REVIEW12-REPORT.md)。入口の許可リストはアプリのルートと別に検証する。

## R12-01 探索・接続（P0）

| ID | 確認対象 | 実装 | 関連試験 | 判定 | 根拠または残作業 |
|---|---|---|---|---|---|
| 001 | WebFingerのURLエンコード | [relay](../internal/relay/relay.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | URL符号化済みacct |
| 002 | subjectと互換ハンドル | [relay](../internal/relay/relay.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 003 | aliasesとselfリンク | [relay](../internal/relay/relay.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | 自己リンクと別名の一致 |
| 004 | Actorとbase_url | [relay](../internal/relay/relay.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 005 | Actor型・Inbox・Outbox | [relay](../internal/relay/relay.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 006 | 公開鍵のownerとkeyId | [relay](../internal/relay/relay.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 007 | 空のCollection | [relay](../internal/relay/relay.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 008 | NodeInfoリンクと2.1 | [relay](../internal/relay/relay.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | 両URLでJSON応答 |
| 009 | Content-TypeとAccept | [relay](../internal/relay/relay.go) | [review12_test](../internal/relay/review12_test.go) | 実機確認待ち | 実装別Acceptと応答の型を照合 |
| 010 | GET・HEAD・未対応メソッド | [relay](../internal/relay/relay.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | ActorのHEAD本文なし・POST 405 |
| 011 | 末尾スラッシュと未知resource | [relay](../internal/relay/relay.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | 未知acctとActor末尾スラッシュは404 |
| 012 | 外部HTTPS名の維持 | [relay](../internal/relay/relay.go) | [review12_test](../internal/relay/review12_test.go) | 実機確認待ち | 外部名でHost・公開URLを比較 |

## R12-02 7実装との互換性（P0）

| ID | 確認対象 | 実装 | 関連試験 | 判定 | 根拠または残作業 |
|---|---|---|---|---|---|
| 013 | 登録URLとハンドル | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [public_discovery_test](../internal/relay/public_discovery_test.go) | 実機確認待ち | 7実装の比較表と相手側記録を照合 |
| 014 | Followのactor・object・id | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [public_discovery_test](../internal/relay/public_discovery_test.go) | 実機確認待ち | 7実装の比較表と相手側記録を照合 |
| 015 | Acceptのobject照合 | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [public_discovery_test](../internal/relay/public_discovery_test.go) | 実機確認待ち | 7実装の比較表と相手側記録を照合 |
| 016 | 逆方向Follow要否 | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [public_discovery_test](../internal/relay/public_discovery_test.go) | 実機確認待ち | 7実装の比較表と相手側記録を照合 |
| 017 | 購読成立の内部条件 | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [public_discovery_test](../internal/relay/public_discovery_test.go) | 実機確認待ち | 7実装の比較表と相手側記録を照合 |
| 018 | sharedInboxと個別Inbox | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [public_discovery_test](../internal/relay/public_discovery_test.go) | 実機確認待ち | 7実装の比較表と相手側記録を照合 |
| 019 | HTTP署名と必須ヘッダー | [signature](../internal/federation/signature.go) | [message_signature_test](../internal/federation/message_signature_test.go) | 実機確認待ち | 7実装の比較表と相手側記録を照合 |
| 020 | 原本署名と転送 | [signature](../internal/federation/signature.go) | [message_signature_test](../internal/federation/message_signature_test.go) | 実機確認待ち | 7実装の比較表と相手側記録を照合 |
| 021 | Create・Announce形式 | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [lifecycle_inbox_test](../internal/relay/lifecycle_inbox_test.go) | 実機確認待ち | 7実装の比較表と相手側記録を照合 |
| 022 | Update・Delete・Undo解釈 | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [lifecycle_inbox_test](../internal/relay/lifecycle_inbox_test.go) | 実機確認待ち | 7実装の比較表と相手側記録を照合 |
| 023 | 非公開化の反映 | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [lifecycle_inbox_test](../internal/relay/lifecycle_inbox_test.go) | 実機確認待ち | 7実装の比較表と相手側記録を照合 |
| 024 | 相手側の再試行・購読停止 | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [lifecycle_inbox_test](../internal/relay/lifecycle_inbox_test.go) | 実機確認待ち | 7実装の比較表と相手側記録を照合 |

## R12-03 双方向Follow（P0）

[第16次詳細設計と実装順](REVIEW16-DESIGN.md)を参照。設計レビューと実装合格を別々に記録する。


| ID | 確認対象 | 実装 | 関連試験 | 判定 | 根拠または残作業 |
|---|---|---|---|---|---|
| 025 | 要求する実装と設定 | [相互購読](../internal/store/mutual.go) | [試験](../internal/store/mutual_test.go) | 実機確認待ち | 各実装と設定ごとの必要性を協力先と照合 |
| 026 | 送信先Actor | [相互購読](../internal/store/mutual.go) | [試験](../internal/relay/mutual_test.go) | 合格 | 契約Actorに限定。別Actorと別Inboxを拒否 |
| 027 | Actor対象とPublic対象 | [相互購読](../internal/store/mutual.go) | [試験](../internal/relay/mutual_test.go) | 合格 | accountは自Actor宛限定。Publicは代表契約だけ |
| 028 | Accept・Reject照合 | [相互購読](../internal/store/mutual.go) | [試験](../internal/relay/mutual_test.go) | 合格 | 本人署名と文字列・埋込参照を検証 |
| 029 | 同時Follow | [相互購読](../internal/store/mutual.go) | [試験](../internal/store/mutual_test.go) | 合格 | 同一Fの並行32件で各配送1件 |
| 030 | 無限往復防止 | [相互購読](../internal/store/mutual.go) | [試験](../internal/store/mutual_test.go) | 合格 | 応答は状態更新だけ。重複しても再生成しない |
| 031 | 重複・遅延Accept | [相互購読](../internal/store/mutual.go) | [試験](../internal/store/mutual_test.go) | 合格 | 重複・別ID・世代交代・期限到達 |
| 032 | 片方向成立時の資格 | [相互購読](../internal/store/mutual.go) | [試験](../internal/store/mutual_test.go) | 合格 | 受信継続、成立前の配送なし、成立後の新着のみ |
| 033 | 双方のUndo | [相互購読](../internal/store/mutual.go) | [試験](../internal/relay/mutual_test.go) | 合格 | 本人Undoと逆Undo、解除中の削除 |
| 034 | 旧購読世代の無効化 | [相互購読](../internal/store/mutual.go) | [試験](../internal/store/mutual_test.go) | 合格 | 再参加後の旧応答と世代違いRetryを拒否 |
| 035 | 拒否・タイムアウト復旧 | [相互購読](../internal/store/mutual.go) | [試験](../internal/store/mutual_test.go) | 合格 | Reject・期限・Retry・打切り世代を検証 |
| 036 | 片方向参加先への影響 | [相互購読](../internal/store/mutual.go) | [試験](../internal/store/store_test.go) | 合格 | 設定省略時は片方向の既存回帰試験を維持 |

## R12-04 参加・承認・退会（P0）

| ID | 確認対象 | 実装 | 関連試験 | 判定 | 根拠または残作業 |
|---|---|---|---|---|---|
| 037 | 招待外の取得抑止 | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [public_discovery_test](../internal/relay/public_discovery_test.go) | 合格 | 外部GET・POSTとも0件 |
| 038 | pending投稿制限 | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [review10_fetch_test](../internal/relay/review10_fetch_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 039 | 承認とAcceptの原子性 | [store](../internal/store/store.go) | [review12_test](../internal/store/review12_test.go) | 合格 | 配送行INSERT失敗でpending維持、Acceptと配送0件 |
| 040 | 成功前の通常配送禁止 | [store](../internal/store/store.go) | [review12_test](../internal/store/review12_test.go) | 合格 | 承認後の503で配送保留 |
| 041 | 成功前投稿の滞留禁止 | [accept](../internal/store/accept.go) | [public_discovery_test](../internal/relay/public_discovery_test.go) | 合格 | 早着分0件、新着だけ配送 |
| 042 | 失敗と手動Retry | [accept](../internal/store/accept.go) | [accept_gate_test](../internal/store/accept_gate_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 043 | 重複Followと再承認 | [store](../internal/store/store.go) | [accept_gate_test](../internal/store/accept_gate_test.go) | 合格 | 重複時の再生成0件 |
| 044 | Undoと承認の競合 | [membership_staging](../internal/store/membership_staging.go) | [review12_test](../internal/store/review12_test.go) | 合格 | 承認前後のUndoでapprovedなし、配送0件 |
| 045 | 退会直後の再参加 | [accept](../internal/store/accept.go) | [accept_gate_test](../internal/store/accept_gate_test.go) | 合格 | 再参加後に旧Accept成功を適用しない |
| 046 | 旧workerの遅延成功 | [accept](../internal/store/accept.go) | [accept_gate_test](../internal/store/accept_gate_test.go) | 合格 | 退会・再参加後の旧世代成功を拒否 |
| 047 | Inbox変更後の旧配送 | [accept](../internal/store/accept.go) | [review12_test](../internal/store/review12_test.go) | 合格 | 登録Inboxの変更後にEligibleとBeginAttemptが拒否 |
| 048 | 除外・差戻し・確定 | [invitation](../internal/store/invitation.go) | [invitation_atomic_test](../internal/store/invitation_atomic_test.go) | 合格 | 複数除外の一括rollbackと世代照合 |
| 049 | Suspend・Unblockと再承認 | [store](../internal/store/store.go) | [review3_inbox_test](../internal/relay/review3_inbox_test.go) | 合格 | 解除後も新Followと承認が必要 |
| 050 | 410後の再参加 | [inbox_gone](../internal/store/inbox_gone.go) | [inbox_gone_test](../internal/relay/inbox_gone_test.go) | 合格 | 左記回帰試験の対象範囲のみ |

## R12-05 署名・鍵（P0）

| ID | 確認対象 | 実装 | 関連試験 | 判定 | 根拠または残作業 |
|---|---|---|---|---|---|
| 051 | 署名パス・クエリ | [signature](../internal/federation/signature.go) | [review12_test](../internal/federation/review12_test.go) | 合格 | 別に計算した署名でメソッド・パス・クエリの変更を拒否 |
| 052 | Host・Date・Digest・Content-Type | [signature](../internal/federation/signature.go) | [review12_test](../internal/federation/review12_test.go) | 合格 | Content-Typeを含む署名で変更を拒否 |
| 053 | ヘッダー順序・表記 | [signature](../internal/federation/signature.go) | [review12_test](../internal/federation/review12_test.go) | 合格 | 異なるヘッダー順序とHTTP名の表記揺れ |
| 054 | 署名ヘッダー不足と重複 | [signature](../internal/federation/signature.go) | [review12_test](../internal/federation/review12_test.go) | 合格 | Date欠落・Digest重複・署名対象重複 |
| 055 | 鍵所有関係 | [activity](../internal/federation/activity.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | 不同ownerは503、参加行・receiptは0件 |
| 056 | 鍵更新 | [activity](../internal/federation/activity.go) | [public_discovery_test](../internal/relay/public_discovery_test.go) | 合格 | 同一keyIdで公開鍵差し替え |
| 057 | 遅延した旧鍵署名 | [activity](../internal/federation/activity.go) | [public_discovery_test](../internal/relay/public_discovery_test.go) | 合格 | 旧鍵401、新鍵202 |
| 058 | 取得不能時の再試行 | [activity](../internal/federation/activity.go) | [key_fetch_budget_test](../internal/relay/key_fetch_budget_test.go) | 合格 | 8秒の取得期限と再試行 |
| 059 | 削除後の鍵取得不能 | [activity](../internal/federation/activity.go) | [review5_inbox_test](../internal/relay/review5_inbox_test.go) | 実機確認待ち | 削除後の署名不能を成功扱いしない |
| 060 | 時計差 | [signature](../internal/federation/signature.go) | [review12_test](../internal/federation/review12_test.go) | 合格 | ±300秒は許可、±301秒は拒否 |
| 061 | 同一Activity再送 | [lifecycle](../internal/store/lifecycle.go) | [review12_test](../internal/store/review12_test.go) | 合格 | 同一本文8件から1配送。異内容は別の回帰試験 |
| 062 | 署名者と著者の分離 | [original](../internal/federation/original.go) | [lifecycle_inbox_test](../internal/relay/lifecycle_inbox_test.go) | 合格 | 原本署名失敗時の参照転送なし |
| 063 | 正規化上限 | [context_policy](../internal/federation/context_policy.go) | [context_policy_test](../internal/federation/context_policy_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 064 | 独立署名ベクトル | [original](../internal/federation/original.go) | [independent_question_test](../internal/federation/independent_question_test.go) | 合格 | 合成Questionおよび別実装のPOST検算。上流生成物は未確認 |

## R12-06 外部通信（P0）

| ID | 確認対象 | 実装 | 関連試験 | 判定 | 根拠または残作業 |
|---|---|---|---|---|---|
| 065 | HTTPSと証明書 | [transport](../internal/federation/transport.go) | [proxy_security_test](../internal/federation/proxy_security_test.go) | 合格 | プロキシと宛先のTLS独立性。実証明書運用は別 |
| 066 | DNS回答と接続先 | [transport](../internal/federation/transport.go) | [proxy_security_test](../internal/federation/proxy_security_test.go) | 合格 | 直接接続時の全回答検証と数値IP指定をコードで確認。proxyでは混在回答の拒否試験 |
| 067 | IPv4・IPv6 | [transport](../internal/federation/transport.go) | [proxy_security_test](../internal/federation/proxy_security_test.go) | 実機確認待ち | 両系統で外部プロキシ経由の送信元を測定 |
| 068 | 再解決時の検証 | [transport](../internal/federation/transport.go) | [proxy_security_test](../internal/federation/proxy_security_test.go) | 合格 | 再解決した名前を接続に使用しないトンネル試験 |
| 069 | リダイレクト抑止 | [transport](../internal/federation/transport.go) | [inbox_gone_test](../internal/relay/inbox_gone_test.go) | 合格 | 301・302・307・308で要求1回 |
| 070 | HTTP・HTTPS CONNECT | [proxy](../internal/federation/proxy.go) | [proxy_test](../internal/federation/proxy_test.go) | 合格 | ローカルトンネルの範囲 |
| 071 | SOCKS5 | [proxy_socks](../internal/federation/proxy_socks.go) | [proxy_test](../internal/federation/proxy_test.go) | 合格 | ローカルトンネルの範囲 |
| 072 | 適用範囲 | [proxy_config](../internal/federation/proxy_config.go) | [proxy_config_test](../internal/federation/proxy_config_test.go) | 合格 | 無効・all・deliveryを比較 |
| 073 | 認証の優先順位 | [proxy_config](../internal/federation/proxy_config.go) | [proxy_config_test](../internal/federation/proxy_config_test.go) | 合格 | 完全な認証ペアと部分指定拒否 |
| 074 | 障害時の直接接続禁止 | [proxy](../internal/federation/proxy.go) | [proxy_isolation_test](../internal/federation/proxy_isolation_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 075 | 障害分類 | [ambiguous_proxy](../internal/relay/ambiguous_proxy.go) | [ambiguous_proxy_test](../internal/relay/ambiguous_proxy_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 076 | CONNECT 410の分離 | [ambiguous_proxy](../internal/relay/ambiguous_proxy.go) | [ambiguous_proxy_test](../internal/relay/ambiguous_proxy_test.go) | 合格 | 宛先POST 410以外では解除しない |
| 077 | タイムアウト | [transport](../internal/federation/transport.go) | [review14_linux_test](../internal/federation/review14_linux_test.go) | 合格 | Linux実TCPで最初の接続待ちから次候補へ2.501秒で切替。外部経路は別 |
| 078 | キャンセルと接続解放 | [transport](../internal/federation/transport.go) | [proxy_lifecycle_test](../internal/federation/proxy_lifecycle_test.go) | 合格 | キャンセル後の待機解除 |
| 079 | アイドル接続管理 | [transport](../internal/federation/transport.go) | [review13_test](../internal/federation/review13_test.go) | 合格 | ローカルTLSで100回を1接続で処理、61秒後に再接続 |
| 080 | 機密情報非露出 | [proxy_metrics](../internal/federation/proxy_metrics.go) | [proxy_export_test](../internal/federation/proxy_export_test.go) | 実機確認待ち | 運用ログを含む出力先を点検 |

## R12-07 HTTP応答・再試行（P0）

| ID | 確認対象 | 実装 | 関連試験 | 判定 | 根拠または残作業 |
|---|---|---|---|---|---|
| 081 | Retry-After秒数とHTTP日付 | [relay](../internal/relay/relay.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | 秒・HTTP日付・過去の日付 |
| 082 | 不正値と上限 | [relay](../internal/relay/relay.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | 不正入力と8時間上限を修正 |
| 083 | バックオフと集中防止 | [adapter](../internal/mkqadapter/adapter.go) | [review13_test](../internal/mkqadapter/review13_test.go) | 合格 | 実Redisで64ジョブの初回再試行の分散を計測。後続回の分散は未測定 |
| 084 | 試行上限とdead | [adapter](../internal/mkqadapter/adapter.go) | [redis_retry_test](../internal/relay/redis_retry_test.go) | 合格 | 実Redisで明示遅延100ms、12回で停止、照合dead、世代Retry後sent |
| 085 | 手動Retry世代 | [store](../internal/store/store.go) | [accept_gate_test](../internal/store/accept_gate_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 086 | 宛先障害の局所化 | [circuit](../internal/relay/circuit.go) | [circuit_test](../internal/relay/circuit_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 087 | 回路開放・復帰 | [circuit](../internal/relay/circuit.go) | [circuit_test](../internal/relay/circuit_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 088 | HTTP成功直後のクラッシュ | [relay](../internal/relay/relay.go) | [crash_test](../internal/relay/crash_test.go) | 合格 | HTTP 204後の停止と再起動。重複可能性は残る |

## R12-08 投稿ライフサイクル（P0）

| ID | 確認対象 | 実装 | 関連試験 | 判定 | 根拠または残作業 |
|---|---|---|---|---|---|
| 089 | 公開Create | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [lifecycle_inbox_test](../internal/relay/lifecycle_inbox_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 090 | 第三者Announce | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [lifecycle_inbox_test](../internal/relay/lifecycle_inbox_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 091 | 自身の再転送禁止 | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | 自身をactorとするAnnounceは403、外部GETなし |
| 092 | 複数リレー循環 | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [review12_test](../internal/relay/review12_test.go) | 実機確認待ち | 複数中継後の再流入で新規配送0件 |
| 093 | 公開範囲 | [activity](../internal/federation/activity.go) | [federation_test](../internal/federation/federation_test.go) | 合格 | 明示公開のみ |
| 094 | to・cc・audience | [activity](../internal/federation/activity.go) | [federation_test](../internal/federation/federation_test.go) | 合格 | 公開はto必須。ccのみの未収載を拒否。audience単独の許可なし |
| 095 | Note・Question | [question](../internal/federation/question.go) | [question_test](../internal/federation/question_test.go) | 合格 | 対応するQuestion形状のみ |
| 096 | 添付・絵文字・投票・CW | [original](../internal/federation/original.go) | [mastodon_profile_test](../internal/federation/mastodon_profile_test.go) | 実機確認待ち | 上流の独立した複数添付署名が必要 |
| 097 | 原本と参照 | [lifecycle_forward](../internal/store/lifecycle_forward.go) | [original_delivery_test](../internal/relay/original_delivery_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 098 | Update順序逆転 | [delivery_versions](../internal/store/delivery_versions.go) | [review_order_test](../internal/relay/review_order_test.go) | 合格 | 先行Createが終端するまでUpdate待機 |
| 099 | 先行Update | [delivery_versions](../internal/store/delivery_versions.go) | [lifecycle_forward_test](../internal/store/lifecycle_forward_test.go) | 合格 | 先行非公開Updateが遅延Createを抑止する範囲 |
| 100 | 同一版内容差 | [delivery_versions](../internal/store/delivery_versions.go) | [review13_test](../internal/store/review13_test.go) | 合格 | 同版Updateの異内容を同一ID・別ID、現世代・再参加で拒否 |
| 101 | 非公開化 | [lifecycle](../internal/store/lifecycle.go) | [lifecycle_forward_test](../internal/store/lifecycle_forward_test.go) | 合格 | 非公開Update原本の消去 |
| 102 | 先行Delete | [lifecycle](../internal/store/lifecycle.go) | [lifecycle_forward_test](../internal/store/lifecycle_forward_test.go) | 合格 | 本人単位の先行Deleteを維持 |
| 103 | 本人Deleteと第三者保護 | [lifecycle](../internal/store/lifecycle.go) | [lifecycle_forward_test](../internal/store/lifecycle_forward_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 104 | Boost単位のUndo | [lifecycle](../internal/store/lifecycle.go) | [lifecycle_inbox_test](../internal/relay/lifecycle_inbox_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 105 | Actor Delete通知 | [actor_delete_staging](../internal/store/actor_delete_staging.go) | [actor_delete_staging_test](../internal/store/actor_delete_staging_test.go) | 合格 | 段階取消の中断再開まで。大量時の公平性は別 |
| 106 | Tombstoneと再送 | [lifecycle](../internal/store/lifecycle.go) | [lifecycle_test](../internal/store/lifecycle_test.go) | 合格 | 所有者別の再送抑止 |
| 107 | Object IDとalias | [object_metadata](../internal/store/object_metadata.go) | [review3_test](../internal/store/review3_test.go) | 合格 | 別Objectへのalias再割当て拒否 |
| 108 | 公開GETと資格 | [public](../internal/store/public.go) | [withdrawal_regression_test](../internal/store/withdrawal_regression_test.go) | 合格 | 退会後の公開読取り制御 |

## R12-09 取得予算（P0）

| ID | 確認対象 | 実装 | 関連試験 | 判定 | 根拠または残作業 |
|---|---|---|---|---|---|
| 109 | 種別別GET回数 | [fetch_budget](../internal/federation/fetch_budget.go) | [review14_test](../internal/relay/review14_test.go) | 合格 | 署名済みAnnounce/Create各2、Undo/Update/Delete各1 GET。Followは121の関連試験。検証した形式限定 |
| 110 | Follow集中 | [fetch_budget](../internal/federation/fetch_budget.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | 12回の同一Followを連続投入し、制限中は外部取得なし。長期再試行は未確認 |
| 111 | 正当投稿の429率 | [fetch_budget](../internal/federation/fetch_budget.go) | [review12_test](../internal/relay/review12_test.go) | 実機確認待ち | 正当な投稿だけで継続流量を増やす |
| 112 | 再送増幅 | [fetch_budget](../internal/federation/fetch_budget.go) | [review12_test](../internal/relay/review12_test.go) | 実機確認待ち | 相手側の再試行打切りまで記録 |
| 113 | ホスト間公平性 | [fetch_budget](../internal/federation/fetch_budget.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | ホスト別・全体の枠。長時間公平性は未測定 |
| 114 | 低速本文の占有 | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [review14_test](../internal/relay/review14_test.go) | 合格 | 8枠占有中Undoは429・GETなし。解放後の同一ID再送は約5msで202、取消確認 |
| 115 | 低速鍵取得時の分離 | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [key_fetch_budget_test](../internal/relay/key_fetch_budget_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 116 | Delete・Undoの処理機会 | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [review10_fetch_test](../internal/relay/review10_fetch_test.go) | 合格 | 予算内の正常な制御受付 |
| 117 | 大容量Activity | [relay](../internal/relay/relay.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | 256KiBの空白は構文エラー400、1バイト超過は413 |
| 118 | 正規化CPU | [original](../internal/federation/original.go) | [normalization_linux_test](../internal/federation/normalization_linux_test.go) | 合格 | Linuxで4ノード受理・5ノード拒否各50回のプロセスCPUと経過時間を計測 |
| 119 | goroutine・メモリ解放 | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [review14_test](../internal/relay/review14_test.go) | 合格 | 80件予熱後800件中断。GC後goroutine差0、生存ヒープ差+6400バイト |
| 120 | 制限解除後の回復 | [fetch_budget](../internal/federation/fetch_budget.go) | [fetch_budget_test](../internal/federation/fetch_budget_test.go) | 合格 | 左記回帰試験の対象範囲のみ |

## R12-10 SQLite・Redis（P0）

| ID | 確認対象 | 実装 | 関連試験 | 判定 | 根拠または残作業 |
|---|---|---|---|---|---|
| 121 | commit後だけ202 | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | Followで書込競合時503・receiptなし、解除後202で1件。投稿の全障害経路は別 |
| 122 | receiptと配送の原子性 | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [storage_test](../internal/store/storage_test.go) | 合格 | SQLite満杯でreceiptが残らない範囲 |
| 123 | 同時受信 | [inbox_lifecycle](../internal/relay/inbox_lifecycle.go) | [review12_test](../internal/store/review12_test.go) | 合格 | 8件同時受信で論理配送1件 |
| 124 | 部分成功 | [bulk](../internal/mkqadapter/bulk.go) | [outbox_test](../internal/relay/outbox_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 125 | 結果不明 | [bulk](../internal/mkqadapter/bulk.go) | [upstream_probe_test](../internal/mkqadapter/upstream_probe_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 126 | Redis停止復帰 | [outbox](../internal/relay/outbox.go) | [recovery_test](../internal/mkqadapter/recovery_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 127 | Redis消失後の再構築 | [outbox](../internal/relay/outbox.go) | [recovery_test](../internal/mkqadapter/recovery_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 128 | キュー登録直後の停止 | [outbox](../internal/relay/outbox.go) | [crash_test](../internal/mkqadapter/crash_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 129 | 送信直前停止 | [outbox](../internal/relay/outbox.go) | [crash_test](../internal/relay/crash_test.go) | 合格 | 子プロセスをBeginAttempt前とPOST直前で停止。受信0件、HTTP成功後の未確定分は同一本文で再送 |
| 130 | 成功直後停止 | [outbox](../internal/relay/outbox.go) | [crash_test](../internal/mkqadapter/crash_test.go) | 合格 | 重複の可能性を残す。exactly-once保証なし |
| 131 | 旧ジョブ拒否 | [store](../internal/store/store.go) | [accept_gate_test](../internal/store/accept_gate_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 132 | SQLite busy | [storage](../internal/store/storage.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | BEGIN IMMEDIATE保持中503、解除後に同一Follow成功 |
| 133 | ディスク満杯 | [storage](../internal/store/storage.go) | [review12_test](../internal/relay/review12_test.go) | 実機確認待ち | 合成SQLITE_FULL試験と実ディスク不足を分離 |
| 134 | 通常と制御の容量 | [admission_capacity](../internal/store/admission_capacity.go) | [review9_control_capacity_test](../internal/store/review9_control_capacity_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 135 | 現役Accept保持 | [accept](../internal/store/accept.go) | [accept_gate_test](../internal/store/accept_gate_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 136 | 退会後の清掃 | [accept](../internal/store/accept.go) | [accept_gate_test](../internal/store/accept_gate_test.go) | 合格 | 退会・再参加後の旧Accept清掃 |
| 137 | 長期台帳容量 | [storage](../internal/store/storage.go) | [review7_performance_test](../internal/store/review7_performance_test.go) | 実機確認待ち | 100万行での単発値と長期増加率を分ける |
| 138 | 停止バックアップ復旧 | [backup](../cmd/fedispan/backup.go) | [recovery_integration_test](../cmd/fedispan/recovery_integration_test.go) | 合格 | 左記回帰試験の対象範囲のみ |

## R12-11 大量配送と公平性（P1）

| ID | 確認対象 | 実装 | 関連試験 | 判定 | 根拠または残作業 |
|---|---|---|---|---|---|
| 139 | 単一宛先集中 | [enqueue_window](../internal/store/enqueue_window.go) | [review9_fix_window_test](../internal/store/review9_fix_window_test.go) | 合格 | 満杯宛先の後続選択 |
| 140 | 2〜100ホスト均等配送 | [relay](../internal/relay/relay.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | 2・5・10・25・50・100、送信元除外、他は各1件 |
| 141 | 低速と正常の混在 | [circuit](../internal/relay/circuit.go) | [review12_test](../internal/relay/review12_test.go) | 合格 | 低速1件の待機中に正常先が成功し429後に回復。継続負荷は別 |
| 142 | 制御と通常の公平性 | [enqueue_candidates](../internal/store/enqueue_candidates.go) | [review14_test](../internal/store/review14_test.go) | 合格 | 各区分の最古を12周期連続選択。制御だけのときも空き枠を使用。未確定予約は優先 |
| 143 | 大量Actor Delete | [actor_delete_staging](../internal/store/actor_delete_staging.go) | [review14_test](../internal/store/review14_test.go) | 合格 | 257投稿の先行Actor、期限切れ1件、後続は2回目に進み両Actor完了 |
| 144 | 大量Undo(Follow) | [membership_staging](../internal/store/membership_staging.go) | [review8_membership_performance_test](../internal/store/review8_membership_performance_test.go) | 合格 | 1万・10万・100万件とも旧世代の残数0、新世代のAccept維持 |
| 145 | 大量参照Undo | [reference_undo](../internal/store/reference_undo.go) | [review14_test](../internal/store/review14_test.go) | 合格 | 256件×2先の参照Undoを照合。並行Ingest最大2.38ms、12ステップ |
| 146 | 連続410 | [inbox_gone](../internal/store/inbox_gone.go) | [review13_test](../internal/relay/review13_test.go) | 合格 | 12宛先の模擬HTTP 410をworker並行処理。対象だけleft・dead、他2件approved |
| 147 | 取消中の再参加 | [membership_staging](../internal/store/membership_staging.go) | [membership_staging_test](../internal/store/membership_staging_test.go) | 合格 | 取消タスクの再開と新Follow |
| 148 | GCと配送競合 | [storage](../internal/store/storage.go) | [review7_cleanup_test](../internal/store/review7_cleanup_test.go) | 合格 | 原本清掃・Retry・期限の競合 |
| 149 | 監視の影響 | [ledger_cache](../internal/webui/ledger_cache.go) | [review14_test](../internal/webui/review14_test.go) | 合格 | 100件の試行開始〜sent台帳操作で集計なし／ありp95約5.26／5.18ms。HTTP時間は除外 |
| 150 | 長時間後の資源回復 | [maintenance](../internal/relay/maintenance.go) | [maintenance_test](../internal/relay/maintenance_test.go) | 実機確認待ち | 30分・2時間・24時間でRSSと最古待機を比較 |

## R12-12 管理・監視・停止（P0）

| ID | 確認対象 | 実装 | 関連試験 | 判定 | 根拠または残作業 |
|---|---|---|---|---|---|
| 151 | 認証とセッション | [auth](../internal/webui/auth.go) | [auth_test](../internal/webui/auth_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 152 | CSRFと認可 | [auth](../internal/webui/auth.go) | [auth_test](../internal/webui/auth_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 153 | 承認とAccept結果 | [server](../internal/webui/server.go) | [inbox_gone_test](../internal/webui/inbox_gone_test.go) | 合格 | 認証画面で申請中、pending/queued、dead、Retry、sent、停止を照合 |
| 154 | Retry重複 | [store](../internal/store/store.go) | [review12_test](../internal/store/review12_test.go) | 合格 | 同世代の4件中1件だけ成功。ストア層で照合 |
| 155 | Suspend・Unblock・除外競合 | [store](../internal/store/store.go) | [review13_test](../internal/store/review13_test.go) | 合格 | 除外先行と停止先行を比較。古い除外確認を拒否し解除後も再承認不可 |
| 156 | 掲載同意 | [public](../internal/store/public.go) | [public_test](../internal/store/public_test.go) | 合格 | 掲載同意と承認の両方が必要 |
| 157 | healthzとDB停止 | [relay](../internal/relay/relay.go) | [health_test](../internal/relay/health_test.go) | 合格 | 集計不可時200、停止時503 |
| 158 | readyzとRedis停止 | [server](../internal/webui/server.go) | [server_test](../internal/webui/server_test.go) | 合格 | キュー停止時503。復旧は別途確認 |
| 159 | 集計失敗とキャッシュ | [ledger_cache](../internal/webui/ledger_cache.go) | [ledger_cache_test](../internal/webui/ledger_cache_test.go) | 合格 | 左記回帰試験の対象範囲のみ |
| 160 | ログ・監視の非機密性 | [proxy](../internal/webui/proxy.go) | [proxy_test](../internal/webui/proxy_test.go) | 実機確認待ち | プロキシ以外も含む全出力を照合 |
| 161 | SIGTERMとDrain | [shutdown](../cmd/fedispan/shutdown.go) | [signal_linux_test](../cmd/fedispan/signal_linux_test.go) | 合格 | Linuxの一時DB・Redisでready後SIGTERM、正常終了と待受停止。処理中のDrainは別試験 |
| 162 | 停止期限超過 | [shutdown](../cmd/fedispan/shutdown.go) | [shutdown_test](../cmd/fedispan/shutdown_test.go) | 合格 | 独立した停止予算と失敗伝播 |
| 163 | 多重起動 | [lock](../internal/datalock/lock.go) | [lock_test](../internal/datalock/lock_test.go) | 合格 | 同じ領域の排他 |
| 164 | 未完了処理の再開 | [maintenance](../internal/relay/maintenance.go) | [review13_test](../internal/store/review13_test.go) | 合格 | 参加取消途中のファイルDB再開・最終件数、Actor Deleteは既存子プロセス停止試験 |
| 165 | Linuxサービス | [shutdown](../cmd/fedispan/shutdown.go) | [shutdown_test](../cmd/fedispan/shutdown_test.go) | 実機確認待ち | 隔離環境で実測し運用記録を残す |
| 166 | FreeBSD rc.d | [shutdown](../cmd/fedispan/shutdown.go) | [shutdown_test](../cmd/fedispan/shutdown_test.go) | 実機確認待ち | 隔離環境で実測し運用記録を残す |

## R12-13 案内公開（P0）

| ID | 確認対象 | 実装 | 関連試験 | 判定 | 根拠または残作業 |
|---|---|---|---|---|---|
| 167 | 新規DB・配送0件 | [専用起動](../cmd/fedispan/discovery.go) | [起動試験](../cmd/fedispan/discovery_test.go) | 合格 | 初期DDLとidentity以外の業務行を拒否 |
| 168 | 空の招待と自動承認無効 | [専用起動](../cmd/fedispan/discovery.go) | [起動試験](../cmd/fedispan/discovery_test.go) | 合格 | 専用起動は招待指定を拒否、自動承認は設定で禁止 |
| 169 | 案内と静的ファイル | [専用起動](../cmd/fedispan/discovery.go) | [起動試験](../cmd/fedispan/discovery_test.go) | 実機確認待ち | 固定文だけを提供、外部から静的ファイル配信なしを確認 |
| 170 | 探索URL公開 | [専用起動](../cmd/fedispan/discovery.go) | [起動試験](../cmd/fedispan/discovery_test.go) | 実機確認待ち | 外部HTTPSで正規の探索URLと応答を照合 |
| 171 | Inbox外部遮断 | [専用起動](../cmd/fedispan/discovery.go) | [起動試験](../cmd/fedispan/discovery_test.go) | 実機確認待ち | 専用プロセスはInbox未登録。実入口でも遮断を確認 |
| 172 | 管理・監視経路の分離 | [専用起動](../cmd/fedispan/discovery.go) | [起動試験](../cmd/fedispan/discovery_test.go) | 実機確認待ち | 管理・監視未登録。別待受の外部遮断を確認 |
| 173 | Collection・Activity非公開 | [専用起動](../cmd/fedispan/discovery.go) | [起動試験](../cmd/fedispan/discovery_test.go) | 実機確認待ち | Collection・Activity未登録。外部からも拒否を確認 |
| 174 | 外向き通信遮断 | [専用起動](../cmd/fedispan/discovery.go) | [起動試験](../cmd/fedispan/discovery_test.go) | 実機確認待ち | Redis・連合処理は未起動。実OSの遮断記録が必要 |
| 175 | 受付前の明記 | [専用起動](../cmd/fedispan/discovery.go) | [起動試験](../cmd/fedispan/discovery_test.go) | 実機確認待ち | 外部から受付前の明記を目視 |
| 176 | 鍵・Actor ID継続 | [専用起動](../cmd/fedispan/discovery.go) | [起動試験](../cmd/fedispan/discovery_test.go) | 実機確認待ち | 実環境再起動前後で鍵とActor IDを照合 |
| 177 | 招待開始と再起動 | [invitation](../internal/store/invitation.go) | [invitation_startup_test](../internal/store/invitation_startup_test.go) | 実機確認待ち | 合意済みのホストだけを開放 |
| 178 | 緊急停止と再開 | [shutdown](../cmd/fedispan/shutdown.go) | [shutdown_test](../cmd/fedispan/shutdown_test.go) | 実機確認待ち | 送信遮断から保全・再開まで通しで実施 |
