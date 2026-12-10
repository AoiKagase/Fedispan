# 独立実装によるQuestion署名fixture

すべて架空のActivityPubデータ。rfc8785.py 0.1.4とcryptography 50.0.2の
Ed25519実装で生成した。Goの正規化・署名関数は生成に使用していない。
一時鍵はプロセス内だけに保持し、秘密鍵・seedは保存していない。
ここにある鍵は署名検証用の公開鍵だけであり、実サービスでは使用しない。

`create.json`は公開Question、`update.json`は同じpublished版の票数増加と終了。
拒否用2件も暗号学的に正しく署名されているが、envelopeの投票者情報または
埋め込み個別投票を含むため、公開原本の転送候補として拒否しなければならない。
manifestは原本・proof構成・documentのSHA-256と生成ライブラリの版を記録する。

`go test ./internal/federation -run '^TestIndependent' -count=1`で、独立署名の検証・
Question解析・改ざん拒否・署名が正しくても個別投票を拒否することを検査する。
PythonはGoテスト/製品実行には不要。生成と再検証にだけ必要。
再検証用のPython環境はリポジトリ外で管理し、次の固定版を導入する。

```sh
python -m pip install rfc8785==0.1.4 cryptography==50.0.2
python tools/generate_question_fixture.py --verify --output internal/federation/testdata/independent-question-jcs
```

新規生成は空の別ディレクトリへ行う。ランダム鍵を保存しないため、新規生成時には
公開鍵と署名値が変わる。既存ファイルの上書きは拒否する。プロジェクトで再検証した後、
既存fixtureを交換する場合は署名値だけでなくmanifestとActor公開鍵も一緒にレビューする。
このfixtureには上流サーバー生成・実通信・RDF正規化の証拠はない。
RsaSignature2017や、4 blank-node制限の互換性確認を代替しない。

方式の根拠：
[W3C EdDSA Data Integrity / eddsa-jcs-2022](https://www.w3.org/TR/vc-di-eddsa/#eddsa-jcs-2022)、
[RFC 8785](https://www.rfc-editor.org/rfc/rfc8785)、
[Python RFC8785実装](https://github.com/trailofbits/rfc8785.py)。
