# Question対応の設計（第5次）

## 目的と制約

公開QuestionのCreate/Announce/Update/Delete・非公開化と、oneOf/anyOfの集計数・終了状態を扱う。
既存のHTTP/原本署名、所有権、公開範囲、参加/配送世代、原本バイト列、SQLite正本を維持する。
投票Activityや投票者一覧は対象外。RDF blank-node上限4を緩和しない。

## 上流調査

2026-12-10に以下の正規ソースを取得した。実通信試験ではない。

| 実装 | 調査対象 | 確認した形式 |
| --- | --- | --- |
| Mastodon | NoteSerializer / UpdatePollSerializer | Question、oneOf/anyOf、選択肢NoteとCollection.totalItems、votersCount、endTime/closed。投票更新はObject.updatedを必ずしも変更しない。Update IDは秒単位の場合がある |
| Misskey | ApRendererService.renderNote/renderUpdate/renderVote | Questionの集計付き選択肢、endTime/closed。投票Noteは所有者宛でPublicではない。Update envelopeにpublishedがあってもObjectの編集時刻とは別 |
| Elythia | Renderer.applyPoll/RenderQuestionUpdate | 同じ集計形。終了前endTime、終了後closed。投票更新でNoteの編集日時を捏造しない |
| Iceshrimp.NET | 正規Forgejo APIのASQuestion / NoteRenderer | 最大10選択肢、Collection.totalItems、votersCount、endTime/closed、既存Noteの公開範囲と著者 |

出典：
[Mastodon NoteSerializer](https://github.com/mastodon/mastodon/blob/main/app/serializers/activitypub/note_serializer.rb)、
[UpdatePollSerializer](https://github.com/mastodon/mastodon/blob/main/app/serializers/activitypub/update_poll_serializer.rb)、
[Misskey renderer](https://github.com/misskey-dev/misskey/blob/develop/packages/backend/src/core/activitypub/ApRendererService.ts)、
[Elythia renderer](https://github.com/elythia-network/elythia/blob/develop/internal/activitypub/renderer.go)、
[Iceshrimp.NET ASQuestion](https://iceshrimp.dev/iceshrimp/Iceshrimp.NET/src/branch/dev/Iceshrimp.Backend/Core/Federation/ActivityStreams/Types/ASQuestion.cs)、
[NoteRenderer](https://iceshrimp.dev/iceshrimp/Iceshrimp.NET/src/branch/dev/Iceshrimp.Backend/Core/Federation/ActivityPub/NoteRenderer.cs)。

## 比較と採用判断

| 方式 | 判断 |
| --- | --- |
| Update envelopeのpublishedをObject版に流用 | 不採用。Mastodonの投票Updateにはなく、編集日時とも異なる |
| 受信時刻やActivity IDのパスを新版と推定 | 不採用。遅延再送を新版にする。IDを時刻として解釈しない |
| Source版を維持し、集計の部分順序と独立revisionを追加 | 採用。本文/選択肢の内容証拠を維持し、同版の集計進行だけを明示的に認可できる |

## 契約

公開Note/Questionは同じ認可を通る。Object型を永続化し、既知ObjectのNote↔Question変更を拒否する。
非公開化は本人のローカル取消なので、公開用の集計解析に依存させない。
oneOf/anyOfは非nullの一方だけ、1〜32個。選択肢はNote/nameと集計Collectionのみ。
totalItems/votersCountは安全な非負整数。投票者列挙・個別投票の埋込みを拒否する。

Questionの内容digestは集計数と終了状態を除く全文から作り、本文を別保存しない。
同じSource版では内容digest・選択肢・既存の終了期限を変えず、各選択肢の集計数と
votersCountの非減少、open→closedだけを許可する。閉鎖後の再openや、同版での
集計減少/選択肢変更は拒否する。正当な再投票・票の削除等で集計が減る形式は、
新しいSource版がなければ未対応として記録する。

認可した集計にSQLiteの単調revisionを付ける。これはSource時刻ではない。
受信した未確認の版や本文を成功配送とみなさない。Create前Updateは既存の暫定台帳に
型付きで保存し、所有権や公開原本を予約しない。正規取得で確認した最新集計より古い
原本Createを送らず、本文/IDを書き換えずに抑止する。

## 永続化と配送

SQLite v14でobjects/tentative_objectsの型、messagesのQuestion revision、
question_states（内容digest・最大Source版・集計・終了状態・revision）、
question_attempts（宛先/参加世代/配送世代別の試行とHTTP成功）を追加する。
既存DBはこれまでNoteだけを対応していたため型の既定値をNoteとする。
既存の所有権隔離・Tombstone・版台帳を保持し、自動所有権移譲を行わない。

BeginAttemptの確定前に送信しない。新しいQuestion revisionを試行した宛先には
古いrevisionを送らず、Retryも拒否する。HTTP成功と不明結果を区別する。
同版Updateのdedupe/再試行機会は現在の宛先Follow世代とQuestion revisionで判定する。
Noteの従来の同版内容証拠・版障壁は変更しない。

同じActivity IDの内容違いは拒否する。上流が秒単位IDを再利用した場合も原本IDを
書き換えず、衝突として扱う。この互換性制限を実測済みと誤記しない。

## 回帰検証

1. 公開QuestionのCreate/Announce、oneOf/anyOf、集計増加と終了、Delete/非公開化を検証する。
2. 非公開投票・voter一覧・不正集計・同版本文/選択肢変更・型変更を拒否する。
3. 古い集計の遅延worker/Retryと、新Follow世代への同じ最新集計の再送を検証する。
4. Create前Update、原本保持/消去、署名原本のバイト不変、マイグレーション/復元を検証する。
5. 既存のNote/410/AddBulk/所有権/JSON-LDの全回帰と独立レビューを行う。

## 独立レビュー後の補強

署名ラッパーとcontextを除くActivity全体digestを永続保存し、原本清掃後も同IDの
内容衝突を拒否する。Create前Question Updateは型・内容digest・上限付き集計を
暫定台帳に保存し、後続の正規所有権確認後だけ対応する著者の障壁として使う。
正規取得した集計と受信Create原本の集計は別々に保持し、原子的に比較する。
参照Announceも宛先revision障壁へ含めるが、著者Activityの重複判定とは区別する。
選択肢/repliesはフィールド許可リストで個別投票を拒否し、voter情報の既知キーを
全階層で拒否する。終了期限の変更・省略は同版で認めず、閉鎖時の表現差だけを認める。
