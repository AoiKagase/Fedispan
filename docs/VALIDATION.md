# Friendica 互換 Actor の検証

## Friendica 2026.08-rc

[RC版の公開定義](https://github.com/friendica/friendica/blob/92ea6059404978cfca66799bcc71cbcaaebe6802/src/Protocol/ActivityPub.php) は開発版の EmojiReact、emojiReactions、votersCount を含まない。従来の解析処理がこのFollowを署名検証前に拒否することを再現した。修正後の `TestFriendicaRCFollow` は固定定義と生成した原本署名を検証し、定義や宛先の改変を拒否する。公開RC版のDB番号は1609で、報告の1610とは異なる。実際の投稿本文や相手の実装との完全一致は未確認。

専用Inboxの解析失敗はHTTP 400で、応答は改行込みで17バイト。長さだけでは原因を確定できない。更新後に再試行し、次のコマンドで直近の診断を確認する。

```sh
journalctl -u fedispan.service --since "5 minutes ago" -o cat --no-pager | grep 'friendica inbox parse rejected'
```

`unknown_inline_context` は未知のインライン定義、`invalid_activity` はその他の解析失敗を示す。各理由はプロセスごとに1分に1回まで記録する。本文・署名・接続元情報は記録しない。診断が出ない場合は、反映したバイナリとリバースプロキシの上流応答を確認する。

## 安定版のFollowとHTTP 400

[Friendica 2026.05の定義](https://github.com/friendica/friendica/blob/2026.05/src/Protocol/ActivityPub.php)は開発版にある拡張8項目を含まない。専用Actor宛のFollowを模した独立したJSONで、修正前の `Parse` が `unrecognized original context definition` を返すことを確認した。Inboxはこの段階でHTTP 400を返すためHTTP署名方式の変更では解消しない。

修正後の `TestFriendicaStableFollow` で安定版の解析、生成した原本署名の検証、宛先の改変拒否、定義の欠落・追加・別名の拒否を確認した。検証するのは既知の定義一式に限る。実際のリクエスト本文は未取得であり、実機の400の原因や再送結果は確定していない。再発時は相手のバージョンと応答本文の固定エラー名を確認する。署名ヘッダーや投稿本文は記録しない。

## 事前登録なしの手動承認

`manual_approval` で専用Actorを有効にし、未招待のService・Applicationによる署名付きFollowを模擬HTTPで検証した。事前登録なしの申請、重複時の保留、管理画面の承認・却下、再起動後のReject署名、承認後の本人署名投稿、Accept送信後の新着配送を確認した。招待制、明示指定Actor、通常Inboxと専用Inboxの分離、個人の参加拒否、申請の鍵取得上限を維持する。Friendica実機との接続は未検証。

## 参加サーバーのアイコン

Go 1.27.5 で対象テストの再実行、`go test ./...`（12パッケージ、746件）、`go vet ./...` に合格した。

`go test ./internal/federation ./internal/store -run 'Metadata|Icon|FetchBudget' -count=1` で模擬応答と更新間隔を確認する。NodeInfo、Mastodon の GET、Misskey の POST（認証なし、固定本文）、Actor への代替取得を対象とする。画像だけは別ホストの HTTPS URL を許可し、Actor ID 不一致や SVG は採用しない。公開可否は引き続き現在の参加世代と掲載同意などで判定する。

外部アイコンの模擬テストでは、4種類の取得元、Mastodon での同一ホスト優先、外部 SVG から参加 Actor への代替取得、無効な URL の拒否、Cookie・認証ヘッダーの不送信、リダイレクトの拒否を確認した。画像配信元にリレーからのアクセスが発生する。NodeInfo の探索先、取得予算、プロキシの選択、DNS 検査と掲載同意の条件は変更しない。

サイトアイコンの代替取得では、従来の固定パスを推測せず、ページが明示する同一ホストの画像を使用する。ブラウザーで未表示3件のページに 128px、192px、256px の PNG があることを確認した。TestSiteIconFallback と TestSiteIconScope で3種類の模擬応答、寸法超過時の切り替え、外部ホスト・SVG・本文中の指定の除外、読み取り上限とキャンセルを検証した。変更後の本番リレーによる再取得と表示は未検証。

招待用 nginx のパス正規表現は許可5件・拒否6件を確認した。実機では `nginx -t` 後、公開一覧から参照される画像の応答が PNG で、掲載同意を解除すると他の掲載者が共有していない画像が 404 になることを確認する。実サーバーの API 応答、プロキシ経由の実通信、nginx 実機は未検証。

## 共通検証

設定とロールバック条件は [Friendica 互換 Actor](FRIENDICA.md) を参照。SQLite v23の既存列とmetadataを利用し、移行や鍵の再生成を行わない。

1. 模擬HTTPで通常Actorの公開文書が変わらないこと、専用URLと署名鍵の分離、宛先の取り違え拒否、Accept送信前の配送抑止、承認後の新着の双方向振り分けを確認した。承認済みホストの本人署名Createを受理し、個人によるFollow・Block・他者のUndoと署名者の詐称を拒否した。
2. 署名対象の本文長、固定JSON-LD定義、生成したRsaSignature2017付きFollowと改変拒否を検査した。署名を生成するテストは同じRDF正規化実装を使用する。Friendica実機の署名検証は未実施。
3. 再起動後の再試行、HTTP 410、古いジョブの無効化、再参加時の手動承認、参照UndoのID維持を確認した。Linux用テストをWSLで実行し、専用鍵の復元・紛失・差し替えを検査した。
4. 実環境では既存の購読を残して1ホストを追加し、登録、Accept、双方の新着表示、編集・削除、解除、再参加を順に確認する。HTTP成功と投稿反映は別々に記録し、変更前後のキュー滞留・署名失敗・重複配送・配送遅延を比較する。実サーバー間の結果と長時間負荷は未確認。

```sh
go test ./internal/federation ./internal/relay ./cmd/fedispan -run Friendica -count=1
```

Go 1.27.5で通常テスト、Friendica関連のrace検査、go vet、govulncheck、CGO無効のLinux・FreeBSD amd64ビルドが成功した。WSLで招待CLIと鍵のバックアップ・復元試験が成功した。mkqadapterは使い捨てのMemuraiで試験した。Redis本体やFreeBSD実機での検証は別途必要。

# 時刻表示の検証

公開画面と管理画面はJST、アプリケーションログは同じ時刻をオフセット付きで表示する。SQLiteの保存値、集計区間、公開JSON、HTTP署名用の日時は変更しない。

次の3件はGo 1.27.5で成功した。

1. `TestJSTMidnight` でUTCの12月31日15時がJSTの翌年1月1日0時になり、グラフが23時から0時に切り替わることを確認した。未設定の期限は「なし」のまま。
2. `TestLogTimeJST` で同じ年越しのログに `+09:00` が付くことを確認した。
3. `TestStatusAndConsolePresentation` で公開画面の時刻見出しと管理画面の描画を確認した。

```sh
go test ./internal/webui ./cmd/fedispan -run 'Test(JSTMidnight|LogTimeJST|StatusAndConsolePresentation)$'
```


## 管理画面の構成と確認手順

`TestAdminNavigation` で空の台帳、承認待ち件数、参加状態の絞り込み、詳細の対象限定、未知の対象・状態、確認表示だけでは遮断しないことを検査。全体の `go test ./...` と `go vet ./internal/webui ./internal/store` が成功。架空データを使った6画面の静的レンダリングをヘッドレスEdgeで確認し、幅1366px・390pxでページ全体に横方向のはみ出しなし。実端末・実サーバー接続、全状態での視覚検査は未実施。詳細の履歴は全体の直近取得分から対象Actorを抽出するため、過去の全件を保証しません。

## 公開ステータスの表示確認

- `go test ./internal/webui` で正常時の4つのグラフ領域、参加方法へのリンク、受信と配送完了の列、取得失敗時の表示を確認する。
- 架空の参加サーバーを使った静的な描画例をヘッドレスEdgeで確認した。幅320、390、800、1366pxでページと一覧、グラフ、タブに横方向のはみ出しはなく、矢印・Home・Endでのタブ操作、時間別集計の展開、参加方法への移動を確認した。実機と本番データでの表示は未検証。
