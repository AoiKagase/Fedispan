# ActivityPub 接続ガイド

**以下は接続試験で確認する項目です。7実装とも実サーバーでの相互運用は未確認です。** 相手のバージョン・設定ごとに、登録方法と購読状態を確認してください。

| 相手 | 協力先と確認すること |
| --- | --- |
| Mastodon | WebFingerでの探索、Public宛Follow、片方向・双方向それぞれの購読状態 |
| Misskey | 登録したリレーInboxとActorが示すInboxの一致、Accept後の状態、解除後の停止 |
| Elythia | Follow対象、Accept照合、原本署名方式と公開範囲 |
| Iceshrimp.NET | Follow生成、登録先との照合、Announce受理 |
| Pleroma・Akkoma | 各実装でActor宛Followの向き、逆Followの要否、公開投稿の送受信 |
| Mitra | Actor型、RSAによるHTTP署名の可否、本人限定の相互購読、再投稿形式 |

## 登録情報

- 正規ハンドルは `handler@<PUBLIC_HOST>`。WebFingerは旧名の `relay` と `fedispan` も解決します。
- Actorは `https://relay.example/actor`、Inboxは `https://relay.example/inbox` の形式です。実際には運用者の正規ホストを使います。
- HTTP署名の鍵IDはActor IDにフラグメントを付けた形で、所有者の一致が必要です。InboxはActorと同じホストに置きます。
- 片方向ではServiceまたはApplicationからのPublic宛またはリレーActor宛Followを扱います。Personをサーバーの代表として扱いません。

[相互購読の設定](MUTUAL-FOLLOW.md)を照合し、[限定接続手順](OPERATIONS.md#限定接続試験)に従ってください。HTTP 2xxだけでは購読成立や投稿反映を確認できません。
