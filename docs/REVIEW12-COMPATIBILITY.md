# 第12次　7実装のリレー互換性

> 以下は第12次時点の調査記録。[第16次](REVIEW16-REPORT.md)で個別許可の相互購読を追加した。Mitraの実機互換性は引き続き未確認。


2026-12-12。公式開発ブランチを固定して調査した。リリース版と稼働設定は協力時に別途採取する。[前回のリリース調査](REVIEW6-UPSTREAM.md)も参照。リンクは確認したソースで、実機合格を意味しない。

## 購読の入口と相違点（013〜024）

| 実装・対象版 | 登録と送信側の処理 | FediSpanとの接続条件・未確認点 |
|---|---|---|
| Mastodon main [a86e3ea2](https://github.com/mastodon/mastodon/blob/a86e3ea2f8f4cdaf5c6bb648703fb8b4c7fc8c9d/app/models/relay.rb) | acctで探索。[Follow対象はPublic](https://github.com/mastodon/mastodon/blob/a86e3ea2f8f4cdaf5c6bb648703fb8b4c7fc8c9d/app/serializers/activitypub/relay/follow_serializer.rb)。broadcastとbidirectionalを区別 | accepted状態と両方向の流通を個別に観測。設定名だけで逆Follow必須と判断しない |
| Misskey develop [75f662d6](https://github.com/misskey-dev/misskey/blob/75f662d6aec02aac9b9cbe159431a1d072e17e42/packages/backend/src/core/RelayService.ts) | リレーInbox登録、Public購読、Acceptで登録先を照合 | 登録URLとActorのInbox一致、承認状態、Undo後の停止を確認 |
| Elythia develop [23948956](https://github.com/elythia-network/elythia/blob/239489562fd423d90d3f8f87cefd0ae1788140bc/internal/core/relay/relay.go) | 登録したリレーとFollow・Accept・解除を照合 | 実際のFollow対象と署名部品の有効化を確認。本文の公開範囲を検証 |
| Iceshrimp.NET dev [ddb02d7d](https://iceshrimp.dev/iceshrimp/Iceshrimp.NET/src/commit/ddb02d7d91e472501cab05e200f578076a763f7b/Iceshrimp.Backend/Core/Services/RelayService.cs) | FollowをレンダリングしAccept時に登録を照合 | 生成されたFollowと登録Inbox、Announceの受理を確認 |
| Pleroma develop [d1211e63](https://git.pleroma.social/pleroma/pleroma/-/blob/d1211e63b7107b17bafd1f1e38cbe27a6dd23368/lib/pleroma/web/activity_pub/relay.ex) | 正規Gitから取得。対象ユーザーとローカルリレーを引数にCommonAPI.followを呼ぶ。公開Createのpublish経路あり | Actor宛購読で相互FollowとAcceptの要否を実測。Akkomaと引数順が異なる。順序だけから方向を断定しない |
| Akkoma develop [3e9ad30e](https://akkoma.dev/AkkomaGang/akkoma/src/commit/3e9ad30e1e769f26e2898c93c0df608b8af3c686/lib/pleroma/web/activity_pub/relay.ex) | ローカルリレーと対象ユーザーを引数にCommonAPI.followを呼ぶ | Actor宛購読と逆方向の要否を確認。Create以外のpublishを前提としない |
| Mitra 6.1.1-dev [86aa85c9](https://codeberg.org/silverpill/mitra/src/commit/86aa85c940451ead57dc998882bfbf23750f3351/docs/relays.md) | LitePubとMastodon方式の一部。ユーザーがリレーをFollowし、リレーがユーザーをFollowして再投稿を受ける | **通常ユーザー方式は未対応**。Personは422。自動化ユーザーのService型をホスト管理者の証拠にしない。ホスト単位の招待は保留 |

## 署名と転送の照合

- [Mastodon](https://github.com/mastodon/mastodon/blob/a86e3ea2f8f4cdaf5c6bb648703fb8b4c7fc8c9d/app/services/activitypub/process_activity_service.rb)の署名とproof、[Misskey](https://github.com/misskey-dev/misskey/blob/75f662d6aec02aac9b9cbe159431a1d072e17e42/packages/backend/src/queue/processors/InboxProcessorService.ts)と[Elythia](https://github.com/elythia-network/elythia/blob/239489562fd423d90d3f8f87cefd0ae1788140bc/internal/core/federation/ld_signature_verifier.go)のRsaSignature2017関連処理を照合した。署名の実際の選択と複数添付時の正規化結果は未確認。
- [Iceshrimp.NET](https://iceshrimp.dev/iceshrimp/Iceshrimp.NET/src/commit/ddb02d7d91e472501cab05e200f578076a763f7b/Iceshrimp.Backend/Core/Middleware/InboxValidationMiddleware.cs)の署名者の認証、[Akkoma](https://akkoma.dev/AkkomaGang/akkoma/src/commit/3e9ad30e1e769f26e2898c93c0df608b8af3c686/lib/pleroma/web/plugs/mapped_signature_to_identity_plug.ex)のactor照合を確認。Pleromaの原本署名対応は未確定。
- Mitraの[Actor生成](https://codeberg.org/silverpill/mitra/src/commit/86aa85c940451ead57dc998882bfbf23750f3351/mitra_activitypub/src/actors/builders.rs)は通常ユーザーと自動化ユーザーを区別する。[署名生成](https://codeberg.org/silverpill/mitra/src/commit/86aa85c940451ead57dc998882bfbf23750f3351/apx_core/src/http_signatures/create.rs)にはRSAとEd25519の経路がある。[Follow生成](https://codeberg.org/silverpill/mitra/src/commit/86aa85c940451ead57dc998882bfbf23750f3351/mitra_activitypub/src/builders/follow.rs)と[Accept処理](https://codeberg.org/silverpill/mitra/src/commit/86aa85c940451ead57dc998882bfbf23750f3351/mitra_activitypub/src/handlers/accept.rs)を取得。使用される鍵と相手側反映は未測定。

## 双方向の扱い（025〜036）

片方向が既定です。第16次で、明示した相手に対する逆Followの送信とAccept・Reject・Undoの照合を追加しました。Mitraの個人購読は指定Actorに限定し、ホスト全体の権限を与えません。相手の実装名だけで相互購読を有効にしないでください。

[設定と実測条件](REVIEW16-REPORT.md) · [署名付き応答と解除](REVIEW16-FIX1-DESIGN.md) · [運用手順](REVIEW10-OPERATIONS.md)

### 第12次時点の制約（履歴）

第12次では Service または Application からの Follow を受け、登録 Inbox に Accept を返す片方向のみを扱っていました。相互購読の設計課題は、参加先ごとの明示設定、個人の権限、世代照合、同時 Follow、遅延応答、解除と再参加でした。既存の片方向登録は自動変更しません。

## 協力者との受入記録

各実装でインストール版・設定・登録入力形式を記録し、次の5段階を個別判定する。識別子は試験内の仮名を用い、実際のURL、署名値、本文を残さない。

1. 探索後のActor型、個別InboxとsharedInboxの選択、Followのactor・object・idの対応。
2. Accept内のFollowと元要求の対応、相手内部の承認状態、逆Followの要否、各方向の流通。
3. HTTP署名形式・必須ヘッダー・原本証明の種類、Create・Announce・Questionの表示。
4. Update・非公開化・Delete・Undo後の表示と公開GET、再参加前の旧世代拒否。
5. 429・503の再試行間隔、上限、購読停止、復旧後の欠落。障害は合意した隔離先だけで実施する。
