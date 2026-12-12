# ActivityPub 上流調査と実機検証手順

最新の調査は[第12次の7実装比較](REVIEW12-COMPATIBILITY.md)。Pleromaを公式Gitで確認し、Mitraを追加した。以下の六実装の記録は調査時点のもの。

現行のSQLite v23は、明示設定した相手に限り[相互購読](REVIEW16-REPORT.md)を扱います。[ライフサイクル](LIFECYCLE.md)と[公開条件](RELEASE-GATES.md)を参照してください。7実装との実通信は未確認です。

> 以下はSQLite v16以前を含む調査時点の記録です。当時の「未対応」は現在の判定には使いません。[第6次調査](REVIEW6-UPSTREAM.md)も参照してください。

## 第5次：Actor Deleteの対応範囲

2026-12-10にMastodon mainのDeleteActorSerializer、DeleteAccountService、
ActivityPub::Activity::Deleteを取得して確認した。Actorとobjectが同じURIの
Delete、`#delete`識別子、リレーInboxへの配送を確認した。
出典とFediSpanの制限は[REVIEW5-REPORT.md](REVIEW5-REPORT.md)。
署名検証済み自己DeleteのURI/Actor/Tombstoneをローカル取消に使用し、
個人情報を含む埋め込みActor原本は転送しない。鍵を取得できなければ拒否する。
上流ソース調査と実サーバー相互接続の成功は区別する。
Questionは末尾の限定対応を参照。Bot Announce、追加署名、双方向Follow、別ホストInboxは引き続き
未対応。六実装とFreeBSD実機の試験手順は下記の既存手順を引き継ぐ。

## 履歴：第4次の互換性調査

URI Undo Follow/Block、埋め込みNote形式Undo Announce、Update alias補完を
ローカルInbox回帰で検証。初回Createとalias申告には正規HTTPS取得を用いる。
Mastodonの現行NoteSerializerとDeleteのalias検索を再確認したが、六実装の
実通信・実際の編集/削除反映を今回確認したものではない。
第4次時点ではQuestion等は未拡張だった。現在の限定Questionは[QUESTION-DESIGN](QUESTION-DESIGN.md)を参照。Bot Announce/双方向Follow/追加署名/別ホスト委任は未対応。
固定contextと4 blank-node等の上限は維持する。詳細・表は
[REVIEW4-REPORT.md](REVIEW4-REPORT.md)、残条件は [RELEASE-GATES.md](RELEASE-GATES.md)。


## 2026-12-10 HTTP 410による自動参加解除

指定のMastodonコミット`0de93163c80dbf94627cd8fcca8c02b5e618207c`の一次ソースを再取得した。

- [inboxes_spec.rb](https://github.com/mastodon/mastodon/blob/0de93163c80dbf94627cd8fcca8c02b5e618207c/spec/requests/activitypub/inboxes_spec.rb)：恒久停止/完全削除の個別Inbox POSTが410、一時停止/削除待ちが202であるテストを確認。Shared Inboxも署名ありの通常POSTは202とする。
- [account_owned_concern.rb](https://github.com/mastodon/mastodon/blob/0de93163c80dbf94627cd8fcca8c02b5e618207c/app/controllers/concerns/account_owned_concern.rb)：ユーザー名/数値IDによるActor選択と恒久利用不能時のgone応答。
- [tag_manager.rb](https://github.com/mastodon/mastodon/blob/0de93163c80dbf94627cd8fcca8c02b5e618207c/app/lib/activitypub/tag_manager.rb)：インスタンスActor・numeric AP ID・ユーザー名でInboxルートを切り替える。
- [relay.rb](https://github.com/mastodon/mastodon/blob/0de93163c80dbf94627cd8fcca8c02b5e618207c/app/models/relay.rb)：Follow/Undo配送のActorにAccount.representativeを利用する。

FediSpanはこれらのパスやActor型を判定条件にしない。workerのPOSTについて、SQLiteの現在の登録Actor・Inbox完全一致・Follow/配送世代・approved・配送資格が一致する参加登録だけをleftへ変更する。一般ユーザーの個別Inbox/Actor/Note GETの410で同じドメインの参加Actorを解除しない。Shared Inboxは明示的にその参加登録のInboxとして記録されているときだけ同様に処理し、同じInboxの他Actorへ解除を広げない。実装詳細は[LIFECYCLE.md](LIFECYCLE.md)。

ローカルTransport試験で`/actor/inbox`、`/inbox`、任意パス、登録済みActorの`/users/bot/inbox`と`/ap/users/12345/inbox`を試験。GET410、遅延410、再参加、管理者/リモート遮断との競合も合成データで検証した。実Mastodon/Misskey等のサーバー試験とは区別する。各実装の実環境では、他参加者の継続・個別ユーザーの削除・参加Actor Inboxの410・新Follow→管理者承認・旧ジョブ不復活を追加測定する。実相互接続は未実施。

## 2026-12-10 第3次レビュー追記

最新の実装/ローカル検証と未検証マトリクスは[REVIEW3-REPORT.md](REVIEW3-REPORT.md)。6実装の実サーバー相互接続は引き続き未実施。既存の再現手順を使い、各ケースに管理者Suspend→Unblock→新Follow→承認→新世代配送を追加する。リモートBlockは相手のUndo Blockが必要で、管理者解除とは別に試験する。

Mastodon mainの[Delete](https://github.com/mastodon/mastodon/blob/main/app/lib/activitypub/activity/delete.rb)と[Undo](https://github.com/mastodon/mastodon/blob/main/app/lib/activitypub/activity/undo.rb)を一次ソースで再取得した。URI照合に加え、該当経路で`atomUri`とaccountを用いた代替検索がある。したがって同ホスト・同著者だけを根拠にaliasを信用せず、FediSpanが正規Note/本人Activityから記録したObject対応を照合する。不明な旧データは原本転送を抑止し、認可済みローカル取消を維持する。ソースの確認は実接続の成功を意味しない。

14種類の合成JSON-LD形状を追加。画像4枚だけの4 blank-nodeは通る小型例があるが、画像4枚＋匿名タグは5個になり拒否される。interactionPolicyや他の匿名ノードが併存するとさらに制限へ達する。カスタム絵文字形状はASの名前付きImageに限定した合成例で、実Mastodon Emoji拡張全体の互換性を保証しない。完全な上流生成/署名fixtureの独立相互検証は未実施。未知context、重要語彙の変更、原本の意味差を許可して回避しない。

mkqは[Issue #151](https://github.com/Elythia-Network/mkq/issues/151)がclosed、[v1.7.0のqueue.go](https://github.com/Elythia-Network/mkq/blob/v1.7.0/queue.go)に正式な`Queue.AddBulk(ctx, []BulkJob)`と`BulkAddError`を確認した。この調査時点ではv1.6.0・逐次投入を維持した。その後v1.7.0・公式AddBulkへ切替済み。現行契約は[DESIGN](DESIGN.md#バッチ投入と計測)、対象ソース別の実Redis結果は[VALIDATION](VALIDATION.md)を参照する。

## 外部レビュー修正時の再調査

Mastodonの最新安定リリースAPIは`v5.0.0`を返した。`main`と`v5.0.0`の[ContextHelper](https://github.com/mastodon/mastodon/blob/v5.0.0/app/helpers/context_helper.rb)、[Adapter](https://github.com/mastodon/mastodon/blob/main/app/lib/activitypub/adapter.rb)、[NoteSerializer](https://github.com/mastodon/mastodon/blob/main/app/serializers/activitypub/note_serializer.rb)、[DeleteNoteSerializer](https://github.com/mastodon/mastodon/blob/main/app/serializers/activitypub/delete_note_serializer.rb)を再取得した。inline定義、NoteのinteractionPolicy、Tombstone.atomUri、Activity IDの`#delete`を確認した。`mastodon_profile_test.go`はこの形に基づく架空データであり、上流サーバーが生成した通信記録ではない。RSA正規化を別のライブラリ入口で生成し、語彙IRIの手計算N-Quads期待値と既存W3C JCSベクトルも検証する。同じJSON-LDライブラリへの依存を完全に独立した相互検証と表現しない。

Misskey developの[contexts.ts](https://github.com/misskey-dev/misskey/blob/develop/packages/backend/src/core/activitypub/misc/contexts.ts)を再取得し、固定AS/securityとMisskey拡張を調査。Elythia developの[LD検証器](https://github.com/elythia-network/elythia/blob/develop/internal/core/federation/ld_signature_verifier.go)、[InboxCompactContext](https://github.com/elythia-network/elythia/blob/develop/internal/activitypub/ld/compact_context.go)、[renderer](https://github.com/elythia-network/elythia/blob/develop/internal/activitypub/renderer.go)、[types.goの送信用定義](https://github.com/elythia-network/elythia/blob/develop/internal/activitypub/types.go)も確認した。Elythiaの受信compact語彙と送信語彙を同一と仮定しない。Elythia送信用のschema.org/、Keyの絶対IRI、Hashtag/sensitiveのAS絶対IRI、quoteUrl等も正確な固定値だけを追加した。任意のprefix置換は認めない。Iceshrimp.NETの現行正規サイトのraw/source取得は失敗し、今回のinline送信定義の再確認は未完了。ミラーだけを根拠に正式対応としない。Pleroma/Akkomaの現行安定版再取得も未完了で、下表の以前のソース調査を実測結果へ読み替えない。

| 実装 | 今回のローカル確認 | 実サーバー相互接続 |
| --- | --- | --- |
| Mastodon | v5.0.0 ContextHelperを照合。Create/Update/Delete/Announce/UndoのRSA形式fixture、JCS付きatomUri/#deleteのInbox→SQLite→workerを確認 | 未実施 |
| Misskey | 現行developのinline定義を調査し、既知語彙の固定照合を実装 | 未実施 |
| Iceshrimp.NET | 現行inline定義の正規ソース再取得未完了 | 未実施 |
| Elythia | 現行developの検証・compact・renderer/types.goを調査。送信用固定定義差の回帰テストを追加 | 未実施 |
| Pleroma | 現行安定版の再調査未完了 | 未実施 |
| Akkoma | 現行安定版の再調査未完了 | 未実施 |

4 blank-node上限は維持する。通常のinteractionPolicyだけで匿名ノードを2個使うため、IDなし添付が3件以上ある等のNoteは拒否され得る。fixtureの添付は空であり、複数画像付き投稿の完全互換は確認していない。拒否を回避するために原本を書き換えたり、無効原本を参照方式に降格したりしない。

## 将来の互換性拡張（今回の必須修正とは別）

| 項目 | 重要度・実現性 | 必要な作業・依存・セキュリティ境界 |
| --- | --- | --- |
| Question/アンケートUpdate | 高、実装可能 | NoteSerializerはpoll時Question。現行Note限定を拡張し、選択肢/時刻/著者/公開範囲・正規化負荷を試験。追加ライブラリは必須ではない |
| Article/Page | 中、実装可能 | 各型の公開範囲・所有権・編集意味を定義。Note型名の単純置換で対応としない |
| インスタンスActor | 高、限定対応済み | FollowはService/Application。未知Actor型や購読契約は実装別に試験する |
| 正当なService/Application Announce | 中、未対応 | 現行はループ候補として拒否。botとrelayの識別・ループ検証が必要。単純に型拒否を解除しない |
| Actor URI/公開鍵IDの別形式 | 中、実装可能 | FetchActorの単一RSA・actor#key制約、複数鍵、assertionの所有関係を再設計。既存Go crypto/x509を利用可能。DIDは別課題 |
| 別ホストsharedInbox | 高、要脅威モデル | 委任の根拠、招待/宛先認可、SSRF/DNS再束縛・遮断の適用が必要。任意URLを許可しない |
| WebFingerによるリモートActor解決 | 中、未対応 | ローカル発見応答とは別。subject/self link/HTTPS/リダイレクト・サイズ制限を照合するresolverが必要 |
| Mastodon新旧購読 | 高、形式調査のみ | 旧Inbox入力、新handle入力・broadcast/bidirectionalのサーバー実測。既存ハンドル応答だけで参加成功としない |
| Pleroma/Akkoma双方向Follow | 高、未実測 | 現行Follow/Acceptに加えて逆方向Followの要求・Actor・対象を現行上流と実機で確認 |
| URI Undo Follow/Block | 中、未対応 | 現行URI UndoはAnnounce履歴。Follow/Blockを既存member/optout台帳から本人・対象・世代一致で解決し、任意URL取得はしない |
| FEP-8b32追加suite | 中、要仕様検証 | 現行eddsa-jcs-2022以外は拒否。各suiteの鍵型・multicodec・proof・公式ベクトルとDoS上限を追加する |
| mldsa44-jcs-2024 | 中、プリミティブは利用可能 | このGo 1.27.5のcrypto/mldsaはMLDSA44を提供。FEP固有profile/Multikey/署名長・本文上限・公式ベクトルは未実装。現在のbase58上限を無条件に広げない |
| HTTP署名の追加アルゴリズム | 中、実装可能 | Go Ed25519/ML-DSAを使えてもRFC 9421のalg/鍵所有関係/辞書/サイズ上限/両端試験が別途必要。現行RSA限定を維持 |

上記の実現性はコード/既取得上流資料とローカルGo標準ライブラリに基づく設計評価であり、各プロトコル拡張の実装・相互接続完了を意味しない。

調査日: 2026-12-09。以下は取得時点の開発ブランチのソース調査であり、安定版の動作保証でも FediSpan との相互接続結果でもない。実サーバーへの接続、購読、投稿の反映は未実測。HTTP 202 とアプリケーション上の反映を分けて記録する。

## 調査した版

| 上流 | ブランチ | 調査時のコミット |
| --- | --- | --- |
| Mastodon | main | `bc9fbd587f2f7052a2c3b8600cf42ea9ce70c96f` |
| Misskey | develop | `a999470c8a56211ab30434a229fa307630a9357b` |
| Elythia | develop | `6e81f20efac6a76a9151c698a73964bcf1f29da7` |
| Iceshrimp.NET | dev | `ef4e5d12e3cdc22d40e4ba15c0d805cdfab5ef9c` |
| Akkoma | develop | `3e9ad30e1e769f26e2898c93c0df608b8af3c686` |
| Pleroma | 未取得 | 正規サイトのソース/API取得が404。Akkomaを代用しない |
| noellabo/pub-relay | main | `f40750e2b061b12d9f791a3ed03371c97e43ce9e` |
| yukimochi/Activity-Relay | master | `204ffcadc8fba26460b5d8f3574ac3a5016e0f53` |

GitHub API の既定ブランチ先頭と Forgejo の branches API の commit.id を取得。Iceshrimp.NET/Akkoma の raw URL はHTML等を返したため、正規 Forgejo contents API の base64 本文を読んだ。個別実測時にはインストールした版のコミット、設定、署名方式を別途記録する。

## 原文転送・証明・変更通知の比較

| 上流 | 原文転送・署名のソース上の事実 | Announce / Update / Delete / Undo の注意点 |
| --- | --- | --- |
| Mastodon | HTTP署名者とactorが異なる場合、LD署名とFEP-8b32 proofを検証して原actorを決定。認証できないactorのままdispatchしない。`RsaSignature2017`、`eddsa-jcs-2022`、`mldsa44-jcs-2024`の実装がある。[受信処理](https://github.com/mastodon/mastodon/blob/bc9fbd587f2f7052a2c3b8600cf42ea9ce70c96f/app/services/activitypub/process_activity_service.rb)、[LD署名](https://github.com/mastodon/mastodon/blob/bc9fbd587f2f7052a2c3b8600cf42ea9ce70c96f/app/lib/activitypub/linked_data_signature.rb)、[Object Integrity Proof](https://github.com/mastodon/mastodon/blob/bc9fbd587f2f7052a2c3b8600cf42ea9ce70c96f/app/lib/activitypub/object_integrity_proof.rb) | relayからのAnnounceでは対象statusを解決した後、relayによるboostを作成せず終了する。対象URIのAnnounceを受け取っただけで編集・削除・boost取消が適用されるとは言えない。[Announce](https://github.com/mastodon/mastodon/blob/bc9fbd587f2f7052a2c3b8600cf42ea9ce70c96f/app/lib/activitypub/activity/announce.rb) |
| Misskey | HTTP検証失敗またはactor不一致時にLD署名分岐へ進み、`RsaSignature2017`以外を明示的に拒否。検証用JSON-LDをcompactする。FEP-8b32 proofの同等対応は今回確認していない。[InboxProcessorService](https://github.com/misskey-dev/misskey/blob/a999470c8a56211ab30434a229fa307630a9357b/packages/backend/src/queue/processors/InboxProcessorService.ts) | Create/Delete/Update/Announce/Undoの個別dispatchが存在する。dispatchの存在とrelay経由での更新反映は別の確認事項。[ApInboxService](https://github.com/misskey-dev/misskey/blob/a999470c8a56211ab30434a229fa307630a9357b/packages/backend/src/core/activitypub/ApInboxService.ts) |
| Elythia | `LDSignatureVerifier`はRsaSignature2017を検証し、検証済みcompact本文とcreatorを返す。署名付き文書はその本文を処理する設計。署名の鮮度制限もある。relay送信へのLD署名は依存部品が配線された場合に有効。[検証器](https://github.com/elythia-network/elythia/blob/6e81f20efac6a76a9151c698a73964bcf1f29da7/internal/core/federation/ld_signature_verifier.go)、[relay service](https://github.com/elythia-network/elythia/blob/6e81f20efac6a76a9151c698a73964bcf1f29da7/internal/core/relay/relay.go) | relay actor判定の専用hookをAnnounce処理に持つ。受信処理に変更通知の経路があっても、relay出力がそれを運ぶかは実測対象。[processor](https://github.com/elythia-network/elythia/blob/6e81f20efac6a76a9151c698a73964bcf1f29da7/internal/core/federation/processor.go) |
| Iceshrimp.NET | InboxValidationMiddlewareでHTTP署名を検証し、解決した署名者を後段へ渡す。このファイルだけでは原文のLD署名/proof対応を確定できないため未確認とする。[middleware](https://iceshrimp.dev/iceshrimp/Iceshrimp.NET/src/commit/ef4e5d12e3cdc22d40e4ba15c0d805cdfab5ef9c/Iceshrimp.Backend/Core/Middleware/InboxValidationMiddleware.cs) | Announceは対象Noteを解決し、`IsRelayActor`ならrenoteを作らず終了。Undo(Announce)は専用取消、Update/Deleteも個別handlerがある。[ActivityHandlerService](https://iceshrimp.dev/iceshrimp/Iceshrimp.NET/src/commit/ef4e5d12e3cdc22d40e4ba15c0d805cdfab5ef9c/Iceshrimp.Backend/Core/Federation/ActivityPub/ActivityHandlerService.cs) |
| Pleroma | [正規ソース](https://git.pleroma.social/pleroma/pleroma)の取得失敗。現行版の署名・relay契約は未確認。 | Akkomaから推測しない。全項目を実測待ちとする。 |
| Akkoma | HTTP署名者のap_idとpayload actorが一致しない場合、MappedSignatureToIdentityPlugはvalid_signatureをfalseにする。原文をrelay HTTP署名だけで再送する方式との互換性を仮定しない。[identity plug](https://akkoma.dev/AkkomaGang/akkoma/src/commit/3e9ad30e1e769f26e2898c93c0df608b8af3c686/lib/pleroma/web/plugs/mapped_signature_to_identity_plug.ex) | relay.publishは公開CreateをCommonAPI.repeatへ渡し、それ以外はNot implementedを返す。relay経路で編集・削除が自動伝播すると判断できない。[relay.ex](https://akkoma.dev/AkkomaGang/akkoma/src/commit/3e9ad30e1e769f26e2898c93c0df608b8af3c686/lib/pleroma/web/activity_pub/relay.ex) |
| pub-relay | `signature`の存在を判定し、公開Create/Announceなら受信本文を転送する。存在判定は暗号学的なLD署名検証ではない。署名なしCreate/Announceはobject IDを使ったrelay自身のAnnounceへ進む。[activity.cr](https://github.com/noellabo/pub-relay/blob/f40750e2b061b12d9f791a3ed03371c97e43ce9e/src/activity.cr)、[inbox](https://github.com/noellabo/pub-relay/blob/f40750e2b061b12d9f791a3ed03371c97e43ce9e/src/web_server/inbox_handler.cr) | 公開Update/Delete/Undo/Move/Like/Add/Removeも原文転送の対象。publishedなし、30分より古いactivityや既知IDは早期終了する。[送信管理](https://github.com/noellabo/pub-relay/blob/f40750e2b061b12d9f791a3ed03371c97e43ce9e/src/subscription_manager/subscription_manager.cr) |
| Activity-Relay | 公開Create/Update/Delete/Moveをsubscriberへ原文配送。followerにはinner object IDを参照するrelay Announceを生成。HTTP Digest/RSA署名の検証はあるが、これを原actorのLD署名/proof検証と同一視しない。[handle](https://github.com/yukimochi/Activity-Relay/blob/204ffcadc8fba26460b5d8f3574ac3a5016e0f53/api/handle.go)、[decode](https://github.com/yukimochi/Activity-Relay/blob/204ffcadc8fba26460b5d8f3574ac3a5016e0f53/api/decode.go) | LitePub Announceのstring objectを取得し、取得したactivity IDをAnnounceする。UndoはFollow取消だけを扱い、Undo(Announce)を中継する経路はこのhandlerにない。[resolver](https://github.com/yukimochi/Activity-Relay/blob/204ffcadc8fba26460b5d8f3574ac3a5016e0f53/api/resolver.go) |

## 購読契約とWebFinger

Mastodonの現行Relayモデルはacct入力とbidirectionalを持ち、送信FollowのobjectはPublic collection。actorの`webfinger`属性を優先し、必要時にWebFingerのsubjectとself linkを照合する。FediSpanの正規ハンドルと互換エイリアスの応答だけで購読完了としない。[Relay model](https://github.com/mastodon/mastodon/blob/bc9fbd587f2f7052a2c3b8600cf42ea9ce70c96f/app/models/relay.rb)、[Follow serializer](https://github.com/mastodon/mastodon/blob/bc9fbd587f2f7052a2c3b8600cf42ea9ce70c96f/app/serializers/activitypub/relay/follow_serializer.rb)、[actor resolution](https://github.com/mastodon/mastodon/blob/bc9fbd587f2f7052a2c3b8600cf42ea9ce70c96f/app/services/activitypub/process_account_service.rb)。

Misskey/Elythia/Iceshrimp.NETはrelay専用system actorからFollowし、登録済みrelayとの対応を確認してAcceptを処理する。解除はUndo(Follow)。Akkomaはrelay actorから相手actorへのFollowを使用する。pub-relayとActivity-RelayにはPublic購読とactor宛購読の分岐があるため、Follow object、Accept object、相互Followの有無をそれぞれ保存して比較する。[Misskey RelayService](https://github.com/misskey-dev/misskey/blob/a999470c8a56211ab30434a229fa307630a9357b/packages/backend/src/core/RelayService.ts)、[Iceshrimp.NET RelayService](https://iceshrimp.dev/iceshrimp/Iceshrimp.NET/src/commit/ef4e5d12e3cdc22d40e4ba15c0d805cdfab5ef9c/Iceshrimp.Backend/Core/Services/RelayService.cs)。

## 厳格ポリシー

FediSpanでは、無効または未対応の原文証明を拒否し、署名を削除して弱い経路へ切り替えない。HTTP署名によるrelayの認証と、転送本文の原actorの認証を分ける。FEP-8b32の後方互換規定は既存LD署名を外す余地を認めるが、本プロジェクトの拒否ポリシーの緩和を要求するものではない。[FEP-8b32](https://codeberg.org/fediverse/fep/src/branch/main/fep/8b32/fep-8b32.md)、[Mastodon security](https://docs.joinmastodon.org/spec/security/)。

原文転送では署名・proofの対象本文を保持する。relay自身のAnnounceを作る場合は、原文が検証済みでもUpdate/Delete/UndoをAnnounceへ置換して意味が保存されるとは限らない。relay生成Announceは再relayしない。新しい署名方式への対応は固定コンテキスト、鍵所有関係、改竄・未知型・原actor不一致・リプレイの否定テストと同時に追加する。

## 六実装の再現手順（すべて未実施）

Mastodon → Misskey → Elythia → Iceshrimp.NET → Pleroma → Akkomaの順に、各実装について以下の5段階を反復する。公開HTTPS、DNS、テスト用actorのみを使い、実在アカウント・鍵・本文を成果物へ含めない。送信元Aと受信先Bの間に直接Followがない構成とし、relay以外の配送経路による偽陽性を除く。各確認期限は通常60秒、非同期ジョブが残る場合は最大300秒とし、期限超過を失敗として記録する。

1. **参加**: Mastodon 5.0以降は`handler@<PUBLIC_HOST>`、旧Mastodon/Misskeyは`https://relay.example/inbox`、Pleroma/Akkoma方式は`https://relay.example/actor`を参加元の管理画面に指定する。WebFinger・Actor GET・Follow/AcceptとFediSpanの承認状態、ID・Actor・Objectの対応を記録する。双方向Followは未対応で、HTTP 202だけでは成功にしない。
2. **公開投稿とboost**: Aで識別可能な架空本文`relay-check-v1`を公開投稿。Bの連合タイムラインとBのオブジェクト取得/APIで同一URI・作者・本文を確認。Bから検索して新規取得する前に自動到着を確認する。続けてAの別actorから公開boostし、Bでboostのactorと対象が一致し、relay actorによる偽boostが増えないこと、ループ配送が発生しないことを確認する。
3. **編集と取消**: 同一投稿を`relay-check-v2`へ編集。受信Update、FediSpanの配送結果、Bの同一URIの本文・編集時刻を確認する。次にboostを取消し、Undo(Announce)の受信とBのboost消失を確認する。元投稿が残ることも確認。各段階でHTTP結果と実際の状態を別欄に記録する。
4. **削除と公開範囲**: 投稿を削除し、DeleteがBで同じ対象へ適用されることを確認。別の公開投稿で、上流が公開範囲変更を提供するなら公開から限定公開へ変更し、以降のrelay配送停止と上流仕様に従った既存コピーの扱いを確認。機能がない場合は「非対応」と記録し、削除後の限定公開新規投稿で代替。初めから限定公開・directの投稿は配送されないことも確認する。
5. **退会と拒否**: 管理画面からrelay解除し、Undo(Follow)と双方の無効状態を確認。新規公開投稿が届かないこと、解除前に待機中だった配送も直前再検証で止まることを確認する。再参加後はBlock/opt-outによる配送停止、無効proof・未知proof型・原actor不一致の拒否を確認し、弱い署名への切替なしを記録する。

pub-relayとActivity-Relayは別relayとして同じA/B構成へ差し替え、同じ5段階を行う。成功・失敗をFediSpanへ転用しない。Pleroma/Akkomaの操作は各導入版の管理画面または同梱relay管理タスクのhelpで確認し、別実装のコマンドを流用しない。

### 記録用テンプレート

| 実装・版 / ケース | 入力activityと署名方式 | relay受信 / 配送HTTP | Bの実際の状態・確認時刻 | 判定 |
| --- | --- | --- | --- | --- |
| `<SOFTWARE>@<COMMIT>` / `<CASE>` | `<TYPE>`, `<ORIGINAL_AUTH>` | `<INBOUND_STATUS>`, `<OUTBOUND_STATUS>` | `<OBSERVED_EFFECT>`, `<UTC_TIME>` | 未実施 / 成功 / 失敗 / 非対応 |

本文や実環境URLを保存する代わりに架空の論理IDで関連付ける。診断用の実ID・認証情報は管理対象外の検証環境に保持し、公開成果物には含めない。必要な根拠は、サーバー別の参加状態、原activityと変換後activityの型、署名方式、HTTP結果、リモートDB/API/画面で観測した効果、配送件数、再試行・重複の有無。実測が終わるまでREADME/VALIDATIONの実サーバー互換状態は未確認のままとする。


## Questionの限定対応（SQLite v14）

公開QuestionのCreate/Update/Announceを、既存の所有権・公開範囲・署名検証と共通の取消ポリシーで扱います。同一のsource版では選択肢と内容が同じ場合の票数増加・終了だけを別revisionで管理します。票数減少・再開・内容変更には新しいsource版が必要です。個別投票や投票者情報、非空の埋め込みコレクションは拒否し、受信原本を書き換えません。Noteとの型変更は拒否します。署名正規化上限4は維持し、未対応署名を参照方式へ降格しません。実サーバー互換性は未検証です。詳細は QUESTION-DESIGN.md（docs内）を参照してください。
## 第6次：2026-12-11の正規上流再調査

[REVIEW6-UPSTREAM.md](REVIEW6-UPSTREAM.md)に、5実装の開発branchとrelease/tagの版・SHAを記録した。
Pleromaの正規取得は再試行しても未完了。六実装の実通信・上流生成独立署名fixtureは未検証であり、
HTTP2xxやソース調査で投稿/編集/削除反映の成功を代替しない。従来の調査記録は履歴として保持する。

## 第7次の境界

v17の通知結果sentはHTTP成功であり、相手側Actor/投稿の削除反映を保証しません。期限切れやunknownを成功に補完せず、新しいDeleteによる自動再通知は導入していません。六実装の実通信・上流生成署名fixture・複数添付・Question・実際の編集/削除反映は引き続き公開ゲートです。既存の実行手順と期待結果を継続使用します。
