# 公開準備の検証

正式配布の前に[現行の公開条件](RELEASE-GATES.md)を確認する。以下の候補と測定値は過去の記録で、現行版の配布承認には使わない。

## 第6次の未署名候補（2026-12-11）

Go1.27.5でLinux/FreeBSD amd64 CGO=0の候補生成と同一環境二重ビルド比較を実施した。
公式CycloneDX1.6 schema、バイナリ実行時依存21/23件とSBOMの一致、7checksumの照合が成功。
source_dirty=trueであり、基準revisionだけで今回のコードを識別しない。生成時の全入力指紋と
今回のruntime指紋を[第6次試験JSON](REVIEW6-TEST-RESULTS.json)へ別々に保存した。
後続の報告文書編集は候補生成時の全入力指紋に含まれない。最終runtimeコードは検証中不変。
標準ライブラリのlicense evidenceは各OS1件NOASSERTION。検出一覧は法的配布承認ではない。
正式Release・署名・外部配布は行っていない。以下の旧候補の値と混同しない。

正式タグ・Release・本番展開の前に、公開ゲートの未達を個別に消化する。
製品ライセンスは所有者指定によりMIT（ルートLICENSE）。正式モジュール名は未決。脆弱性は[GitHubの非公開報告](../SECURITY.md)を利用する。

## 今回の範囲と順序

1. 統合済みコミットの最新CIを確認する。pushの承認待ちは成功扱いにしない。
2. 公式CycloneDX Goツールv1.12.0で、対象OSごとの実際のアプリ依存を抽出する。
3. バイナリ・SBOM・依存ライセンス検出一覧・SHA-256を同時に生成する。
4. 同一環境で二重ビルドし、バイナリの一致を検査する。
5. 実行した証拠と残存ゲートを更新する。

SBOMを手書きする方式は採らず、公式ツールの検出結果を保持する。
アプリ側のgo.mod/go.sumは変更せず、生成ツールは一時ディレクトリへ導入する。
ライセンス検出はevidenceであり、適合性の法的判断・配布許諾ではない。
未検出はNOASSERTIONとして残す。標準ライブラリと同梱JSON-LDも区別する。
配布義務に応じた上流の著作権表示・全文・ソース提供の準備は別ゲートとする。

生成物へ個人パス・資格情報を保存しない。ローカルreplaceを許さず、失敗は非0終了とする。
出力先は空の専用ディレクトリとし、既存のファイルを上書き・削除しない。
成果物はdev版の検証用で、公開・署名済みReleaseとは扱わない。

公式の引数とライセンスevidenceの扱い：
[cyclonedx-gomod v1.12.0](https://github.com/CycloneDX/cyclonedx-gomod/tree/v1.12.0)。

## ローカルでの実行

Go 1.27.4以上、Python 3.10以上、Gitと、固定ツール・Goモジュールを取得できる接続を用意する。

```sh
python3 -m unittest discover -s tools -p test_release_artifacts.py
python3 tools/release_artifacts.py --output dist/release-check
```

既存の出力先は再利用しない。`--target linux`または`--target freebsd`で片方だけ検査できる。
出力は実行ファイル、対象別`.cdx.json`、`.licenses.json`、`manifest.json`、`SHA256SUMS`。
manifestには実際のrevision・作業ツリー変更有無・入力指紋・二重ビルドの一致を記録する。
同梱JSON-LDと既存のライセンス表示はプロジェクト相対パスとハッシュで別に記録する。
raw SBOMの依存グラフと検出evidenceを保持し、未検出を推測で補完しない。

CIも同じスクリプトで対象OSごとに生成し、未署名artifactとして7日間だけ保持する。
CI成功やartifact生成だけで、相互接続・FreeBSD実機・法的な配布条件を満たしたとは扱わない。

## 今回の実測（2026-12-10）

- 生成物検査の回帰6件と全体`go test ./...`が成功。
- Linux/amd64は22、FreeBSD/amd64は24依存コンポーネントを取得。
- 両対象の二重ビルド比較に成功。SHA256SUMSの7件を独立に照合。
- 両SBOMは公式仕様リポジトリの1.6 JSON Schema検証に成功。
- ライセンス検出は標準ライブラリだけNOASSERTION。製品LICENSE・配布義務の最終判断は未達。

機密情報検査は既知形式の検出であり、任意の秘密情報の不存在を証明するものではない。
独立した読み取りレビューと回帰6件の再実行で、マージ阻害事項は見つからなかった。
記録した生成物の詳細は[RELEASE-PREPARATION-RESULTS.json](RELEASE-PREPARATION-RESULTS.json)。
この段階では変更を含む作業ツリーで生成し、manifestにsource_dirty=trueを記録した。
最終のクリーンなコミットでも再実行し、そのmanifestをコミットに対応する証拠とする。
`7ece4246a393`のValidation（実行48515775530）は全4ジョブ成功。
実Redis込みの通常試験368件、race試験368件が成功し、いずれもskip0・失敗0。
両OSのビルド/SBOM生成と未署名artifact保存、脆弱性検査も成功した。
統合後のクリーンな同コミットでローカル生成を再実行し、source_dirty=false・revision一致・
SHA256SUMSの7件一致を確認した。バイナリ内のGo依存とSBOMもLinux21件・FreeBSD23件で完全一致。
後続コミットのCIと本番環境での検証は、上記結果と混同しない。

## 第7次：MITとclean候補

配布候補にルートLICENSEを同梱し、manifestへMITとLICENSEのSHA-256を記録します。第三者同梱物の個別ライセンスと表示/全文/ソース提供義務の確認は別途必要です。製品MITの採用を第三者条件の免除と扱いません。
正式Release・タグ・外部配布・本番展開は行いません。cleanコミットからの候補と過去dirty候補をmanifestのsource_revision/source_dirty/source_sha256で区別します。最終コミットの外部出力manifest・SBOM・checksumを照合し、未push差分へ既存CI成功を流用しません。

### 第7次clean候補の検証

clean実装コミット`0f80512`はsource_dirty=false。Linux/FreeBSDの二重ビルド、CycloneDX 1.6公式schema、実行時依存一致、8checksum、MIT同一LICENSEバイト・manifest hash・SBOM rootの個別照合が成功した。証拠コミット後にも最終SHAに対応する候補を外部出力する。正式公開・署名・第三者条件・独立環境の再現性は承認/検証未完了。
