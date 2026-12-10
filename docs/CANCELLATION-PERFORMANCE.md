# 100万件の取消計測

2026-12-10、Linux/amd64、Go 1.27.5。計測コードは`ca3dd68b34b2`。
詳細は[MILLION-ROW-RESULTS.json](MILLION-ROW-RESULTS.json)。

各ケースでObject・source・原本・配送・宛先履歴を100万件準備し、
対象操作の後にpending/queuedの配送が残らないことを検査した。
準備・DB破棄は操作単体の時間から除外し、各操作は1反復だけ計測した。

| 操作 | 秒/操作 |
| --- | ---: |
| Actor Delete | 25.159 |
| Suspend | 14.415 |
| Unfollow | 14.809 |
| Block | 14.297 |
| HTTP 410の登録解除 | 6.798 |

全体は準備・ビルド込み276.765秒。子プロセスの最大RSSは730824 KiB。
RSSはコンパイルとfixture構築も含み、取消単体のメモリや実HTTP workerの常駐量ではない。
各ケースのGo割当量・alloc回数はJSONを参照する。
一時DBの削除後に成功結果を保存し、実行中の入力指紋一致も確認した。

Windows側Gitでは入力をクリーンなコミットへ固定した。Linux側Gitの
source_dirty=trueは3つの非GoファイルのCRLF差によるもので、改行を正規化すると
追跡内容は同コミットと一致した。元のdirty判定と実入力指紋はJSONに残す。

## 判定と残る制限

**100万件規模を正式公開向けの性能合格とは判定しない。**
Actor Delete単体で25秒の受信処理予算を超えた。受信にはこれ以外に
鍵取得・署名検証・永続化が必要であり、同じ件数の実HTTP受信成功を保証できない。
SQLite書込みトランザクションの長時間占有も残る。
永続的な遮断と世代CASを維持した分割処理・再開設計が必要で、
HTTP 410の原子的確定契約を単純に緩和してはならない。

これは合成原本台帳の短時間計測。HTTP E2E、大量の参照Undo生成、
長時間のWAL/接続/保持傾向、p50/p95/p99、FreeBSD実機を検証したものではない。
有効な取消完走の証拠であって、未検証の処理や公開可能性の根拠へ拡張しない。

## 再実行

Linux/amd64のGoとPython 3.10以上、8 GiB以上の空き一時領域を用意する。
既存出力を上書きしないため、空いている別の出力名を使用する。

```sh
python3 tools/measure_cancellation.py --output cancellation-results.json --timeout-seconds 450
python3 -m unittest discover -s tools -p 'test_*.py'
```

外側の実行予算は最大480秒。timeout・SIGINT・SIGTERMでは所有する子群を
終了・回収してから一時領域を削除し、成功結果を保存しない。
これら3つの中断経路は実子プロセスを用いた回帰で確認した。
