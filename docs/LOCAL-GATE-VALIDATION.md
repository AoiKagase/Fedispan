# ローカル公開ゲートの追加検証

2026-12-10。実サーバー・FreeBSD実機の検証環境は未用意。
それらの成功を合成試験から推定しない。

## 独立署名fixture

Python rfc8785.py 0.1.4とcryptography 50.0.2で、架空の公開Questionの
Create・票数増加/終了Update・投票者情報を含む拒否用原本2件を署名した。
Goの正規化/署名生成を利用せず、Goで署名を検証し、Questionを解析する。
拒否用2件は署名自体が正しいことを先に確認し、その後に公開原本候補から拒否する。
本文改ざんは署名検証で拒否する。秘密鍵・seedは保存せず、公開鍵だけを残す。

保存した原本・ハッシュ・生成手順と限定事項は
[fixtureの説明](../internal/federation/testdata/independent-question-jcs/README.md)。
通常のGoテストはPythonや追加ネットワーク接続なしに静的fixtureを検査する。

W3Cのeddsa-jcs-2022とRFC8785の公式仕様を照合した。
これは独立実装同士の合成検証で、Mastodon等が実際に生成した署名や実通信の証拠ではない。
RsaSignature2017・RDF正規化・4 blank-node制限・複数添付のゲートは残る。

## Question保存層の追加回帰

1. 同じrevisionを受け取った旧Followの試行が、再参加・承認後の新Followへの配送を妨げない。
2. 同revisionのHTTP試行前失敗が3機会に達しても、新revisionの配送を妨げない。
3. 既知Questionを新しいsource版でNoteへ変更できない。
4. 実際にv14の列/台帳を除いたv13相当DBからの移行で、Note型と未配送行を保全し、配送開始できる。

これらは保存層の状態・配送資格の検証であり、相手サーバーの表示反映を証明しない。
製品コード・スキーマ・製品依存・署名ポリシーの変更はない。

## 検証コマンド

```sh
go test ./internal/federation -run '^TestIndependent' -count=1
go test ./internal/store -run '^TestQuestion' -count=1
go test ./...
python3 -m unittest discover -s tools -p test_release_artifacts.py
```

対象を限定した署名/保存層試験とPythonによる独立署名再検証は成功。
全体・race・実Redisの結果は最新コミットのValidationを別途確認する。
従来のREVIEW5集計は元のコミットの履歴として保持する。
