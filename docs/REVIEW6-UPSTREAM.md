# 第6次レビュー：正規上流の再取得

取得日：2026-12-11（日本時間）。R6-12のソース調査記録。
過去の調査は[ACTIVITYPUB-COMPATIBILITY.md](ACTIVITYPUB-COMPATIBILITY.md)に保全する。
今回の値は取得時点の公開API応答であり、以降の最新版を保証しない。
開発ブランチのコード確認と、リリース版の存在確認を区別する。
六実装とのA→FediSpan→B実通信、上流生成の独立署名fixture、編集・削除の相手側反映はすべて未検証。

## 今回取得した版とコミット

| 実装 | リリース／タグの確認 | 開発ブランチと取得時SHA | 状態 |
| --- | --- | --- | --- |
| Mastodon | `v5.0.1`、公開日時 `2026-12-10T16:15:11Z`、タグ解決SHA `653bf4a2b1fdd1933390c74d5f1b84ab5b2e567b` | `main`：`d87c4aa7fc9893c889f546574366e89b3ca83272` | 正規API・開発版ソース取得成功 |
| Misskey | `2026.11.1`、公開日時 `2026-11-26T10:16:00Z`、タグ解決SHA `f14aeee1bdb6a97e8f5d1ff3ecfb570cc5ad608c` | `develop`：`a999470c8a56211ab30434a229fa307630a9357b` | 正規API・開発版ソース取得成功 |
| Elythia | `2.3.0`、公開日時 `2026-11-22T16:02:20Z`、タグ解決SHA `bfb10b8fe931cbb8ea4c8ba6a9d7285f24bbb17c` | `develop`：`74f36914f60831a8df573757a6f50f7b58db83af` | 正規API・開発版ソース取得成功 |
| Iceshrimp.NET | `releases/latest`は404。tags一覧の先頭は`v2026.1.4-beta`、SHA `a8a26417701caa640377387919e02860aa0bcfb9`。安定版とは判定しない | `dev`：`ddb02d7d91e472501cab05e200f578076a763f7b` | 正規API・開発版ソース取得成功、latest release未取得 |
| Pleroma | 未取得 | `develop`を要求したが未取得。過去SHAからの推測なし | 正規API/rawが404、リポジトリHTML取得は`IncompleteRead` |
| Akkoma | `v3.20.1`、公開日時 `2026-09-27T14:33:53Z`、タグ解決SHA `98dd958886a8b0ef65d5bd827aba3789f1dc5116` | `develop`：`3e9ad30e1e769f26e2898c93c0df608b8af3c686` | 正規API・開発版ソース取得成功 |

GitHubでは`releases/latest`・`branches/<branch>`・`commits/<tag>`、
Forgejoでは`branches/<branch>`・`releases/latest`・`tags`または`git/refs/tags/<tag>`を使用。
`target_commitish`をタグのcommit SHAとして転記せず、タグを別途解決した。
Iceshrimp.NETのタグ一覧先頭は取得順序上の事実であり、安定版認定ではない。
PleromaをAkkomaの結果で代用しない。

正規エンドポイント：

- Mastodon：[release](https://api.github.com/repos/mastodon/mastodon/releases/latest)、[main](https://api.github.com/repos/mastodon/mastodon/branches/main)、[tag commit](https://api.github.com/repos/mastodon/mastodon/commits/v5.0.1)。
- Misskey：[release](https://api.github.com/repos/misskey-dev/misskey/releases/latest)、[develop](https://api.github.com/repos/misskey-dev/misskey/branches/develop)、[tag commit](https://api.github.com/repos/misskey-dev/misskey/commits/2026.11.1)。
- Elythia：[release](https://api.github.com/repos/elythia-network/elythia/releases/latest)、[develop](https://api.github.com/repos/elythia-network/elythia/branches/develop)、[tag commit](https://api.github.com/repos/elythia-network/elythia/commits/2.3.0)。
- Iceshrimp.NET：[dev](https://iceshrimp.dev/api/v1/repos/iceshrimp/Iceshrimp.NET/branches/dev)、[release要求](https://iceshrimp.dev/api/v1/repos/iceshrimp/Iceshrimp.NET/releases/latest)、[tags](https://iceshrimp.dev/api/v1/repos/iceshrimp/Iceshrimp.NET/tags?limit=5)。
- Akkoma：[release](https://akkoma.dev/api/v1/repos/AkkomaGang/akkoma/releases/latest)、[develop](https://akkoma.dev/api/v1/repos/AkkomaGang/akkoma/branches/develop)、[tag ref](https://akkoma.dev/api/v1/repos/AkkomaGang/akkoma/git/refs/tags/v3.20.1)。

## コードを読めた範囲

### Mastodon

上記`main` SHAの[ProcessActivityService](https://github.com/mastodon/mastodon/blob/d87c4aa7fc9893c889f546574366e89b3ca83272/app/services/activitypub/process_activity_service.rb)と
[Relayモデル](https://github.com/mastodon/mastodon/blob/d87c4aa7fc9893c889f546574366e89b3ca83272/app/models/relay.rb)を正規raw URLで取得した。
HTTP送信者とActivity actorが異なるときのLD署名検証、FEP-8b32 proof検証、
最後のactor一致判定、bidirectional/broadcast、FollowとUndo送信経路を確認した。
上流に署名除去を含む処理があっても、FediSpanの不正・未対応原本署名拒否を緩和しない。
今回WebFingerの全経路、追加proof方式、v5.0.1実機は検証していない。

### Misskey

上記`develop` SHAの[InboxProcessorService](https://github.com/misskey-dev/misskey/blob/a999470c8a56211ab30434a229fa307630a9357b/packages/backend/src/queue/processors/InboxProcessorService.ts)と
[RelayService](https://github.com/misskey-dev/misskey/blob/a999470c8a56211ab30434a229fa307630a9357b/packages/backend/src/core/RelayService.ts)を取得した。
HTTP署名不成立または署名者とactor不一致時のLD署名分岐、`RsaSignature2017`型制約、
LD検証後のactor一致、Follow/Undo生成、Accept処理時のrelay Inbox対応確認を読んだ。
FEP-8b32等の同等対応や、2026.11.1での実通信をこのファイルだけで保証しない。

### Elythia

上記`develop` SHAの[LD署名検証器](https://github.com/elythia-network/elythia/blob/74f36914f60831a8df573757a6f50f7b58db83af/internal/core/federation/ld_signature_verifier.go)と
[relay service](https://github.com/elythia-network/elythia/blob/74f36914f60831a8df573757a6f50f7b58db83af/internal/core/relay/relay.go)を取得した。
検証済みcreatorとcompact本文を返す設計、署名鮮度の上限、
LD署名用部品の設定、配送本文生成、Follow/Undo経路を確認した。
コードの設定関数が存在することを、稼働環境で署名部品が接続済みである証拠とは扱わない。
2.3.0での実通信・Question・添付等は未検証。

### Iceshrimp.NET

正規Forgejo contents APIのbase64本文を復号し、上記`dev` SHAの
[InboxValidationMiddleware](https://iceshrimp.dev/iceshrimp/Iceshrimp.NET/src/commit/ddb02d7d91e472501cab05e200f578076a763f7b/Iceshrimp.Backend/Core/Middleware/InboxValidationMiddleware.cs)、
[ActivityHandlerService](https://iceshrimp.dev/iceshrimp/Iceshrimp.NET/src/commit/ddb02d7d91e472501cab05e200f578076a763f7b/Iceshrimp.Backend/Core/Federation/ActivityPub/ActivityHandlerService.cs)、
[RelayService](https://iceshrimp.dev/iceshrimp/Iceshrimp.NET/src/commit/ddb02d7d91e472501cab05e200f578076a763f7b/Iceshrimp.Backend/Core/Services/RelayService.cs)を読んだ。
HTTP署名検証と後段への認証Actor設定、Delete/Undo/Updateの個別dispatch、
Actor Delete対象一致判定、relay Announce処理、Follow/Undo、Accept時の登録Inbox照合を確認した。
原本LD署名/proof方式の全対応は、この範囲では確定できない。
betaタグでの実機互換性は未検証。

### Pleroma

正規[リポジトリ](https://git.pleroma.social/pleroma/pleroma)のHTMLは`IncompleteRead`。
以下の正規エンドポイントを再試行したが、すべてHTTP 404だった。

- [develop branch API](https://git.pleroma.social/api/v4/projects/pleroma%2Fpleroma/repository/branches/develop)
- [latest release API](https://git.pleroma.social/api/v4/projects/pleroma%2Fpleroma/releases/permalink/latest)
- [project検索API](https://git.pleroma.social/api/v4/projects?search=pleroma&simple=true&per_page=5)
- [relay.ex raw](https://git.pleroma.social/pleroma/pleroma/-/raw/develop/lib/pleroma/web/activity_pub/relay.ex)

今回の版・SHA・コードは未取得。404はActivityPubの参加解除やActor削除の証拠ではなく、
調査用HTTP取得の失敗として記録する。Pleroma本体の不具合やプロジェクト廃止を意味しない。

### Akkoma

正規Forgejo contents APIから、上記`develop` SHAの
[MappedSignatureToIdentityPlug](https://akkoma.dev/AkkomaGang/akkoma/src/commit/3e9ad30e1e769f26e2898c93c0df608b8af3c686/lib/pleroma/web/plugs/mapped_signature_to_identity_plug.ex)と
[relay.ex](https://akkoma.dev/AkkomaGang/akkoma/src/commit/3e9ad30e1e769f26e2898c93c0df608b8af3c686/lib/pleroma/web/activity_pub/relay.ex)を読んだ。
署名ユーザーの`ap_id`とpayload actorの一致判定、不一致時の署名無効化、
relay Follow/unfollow経路、relay publishの公開Create経路を確認した。
このpublish実装はCreate以外を未実装エラーとするため、
relay経由のUpdate/Delete/Undo伝播を推測しない。v3.20.1での実通信は未検証。

## 取得失敗と証拠の限界

最初のweb検索1回と正規URL open1回はいずれも`error decoding response body`で失敗した。
制限環境内のGitHub API取得6要求も`URLError`だった。
許可付きの正規公開API取得へ切り替え、上記の成功結果を取得した。
Iceshrimp.NETのrelease 404とPleromaの失敗は解消していない。

今回確認したのは公開APIの版情報と、特定commitの限定ソースである。
上流サーバーが生成した独立署名fixture、HTTP Signature/LD Signature/Data Integrity Proofの
方式別相互接続、WebFingerの全経路、双方向Follow、410、再参加、Note/Question、
複数添付、Actor Delete/Tombstone、実際の編集・削除・Boost取消を成功扱いしない。
公開ゲートの判定は[RELEASE-GATES.md](RELEASE-GATES.md)を正本とし、
六実装の独立サーバー試験が終わるまで実互換性ゲートを残す。
