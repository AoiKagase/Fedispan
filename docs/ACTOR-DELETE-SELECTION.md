# Actor Deleteの集合走査改善（不採用実験の履歴）

この一時表案は不採用です。Actor Delete限定の段階処理はその後v15で実装済みで、現行v16の契約は[ACTOR-DELETE-STAGING](ACTOR-DELETE-STAGING.md)を参照してください。以下の測定・比較・次段階案は実験時点の記録です。

100万件合成のActor Deleteが25.159秒となり、受信全体25秒の予算を超えた。
既存SQLは同じ所有Object・Actor sourceの集合を複数の文で繰り返し構築している。

## 方針

検証した案は、同一トランザクション・同一接続のTEMP主キー表へ対象IDを一度だけ選ぶ方式。
従来の反復IN副問い合わせより一時表の作成/削除が増えるが、選択と索引を再利用できる。
非同期の分割取消は即時状態・世代CAS・410原子性の再設計が必要になるため、この変更には含めない。

1. 対象は既存と同じ「隔離されていない検証済み所有Object」と本人のCreate/Update/Announce。
2. 元の履歴宛先snapshotと参加世代の解除を維持し、参照Undoも同じ対象条件を使う。
3. 配送取消・原本消去・source取消・Object撤回を同一Tx内で実行する。
4. TEMP表は成功前に削除し、失敗時はTx全体をrollbackする。
5. 既知判定は必要な存在だけを検査し、全件countを避ける。

TEMP表にはIDだけを置く。投稿本文を複製せず、キューを追加しない。
第三者Object・他Actorのboost・Delete/Undo原本・履歴・Tombstone・aliasを保全する。
新しいSQLite永続スキーマや公開APIは追加しない。

## 検証基準

小規模の全既存回帰に加え、異なるActorの連続取消と、更新失敗rollback後の同ID再試行を検査する。
100万件のActor Deleteを旧版と比較し、改善が確認できなければ採用しない。
最終結果も単発合成計測であり、実HTTPや全体の性能合格とは扱わない。

## 結果と採否

一時表案は100万件で26.132秒。基準25.159秒に対して改善を確認できず、採用しなかった。
同一環境の単発試行なので、この差だけで統計的な悪化も断定しない。
未採用の差分と実測条件を[patch](experiments/actor-delete-temp-selection.patch)と
[試行結果](experiments/actor-delete-temp-selection.json)へ保存した。
起点は`bfdc867e539d`であり、この差分は製品へ適用していない。
保存patchは文脈行なしの形式で、検証用checkoutへの適用には`git apply --unidiff-zero`を使う。
元の取消SQLを維持し、既知判定だけをcountから存在検査へ変更した。
連続Actorと途中rollback後の同ID再試行回帰は保持する。

集合の再利用だけでは受信予算の未達を解消できなかった。
次の段階では、原子的な公開/配送遮断と物理的な大量更新を分離する設計を比較する必要がある。
これは現行の確定時点に関わるため、HTTP 410を含む契約を保持するレビューが必要となる。
[承認済みの段階処理契約](ACTOR-DELETE-STAGING-PROPOSAL.md)に、Actor Delete限定で
202条件を変更する判断点と、実装前に満たす安全性条件を記録した。
