# FediSpan 開発指示

## 目的
Go製ActivityPubリレーを段階的に完成させる。mkqを標準ジョブキューとして採用し、FreeBSD / Linuxでネイティブ稼働する構成を維持する。日本語でユーザーに報告。実装内の識別子・ログは英語を基本にする。

## 固定方針
- 正式名称は FediSpan、実行名は `fedispan`。キャッチコピーは「Bridging the Fediverse.」。モジュール名は所有者確定まで `example.com/fedispan`。バージョンは `internal/version/version.go` を正本とし、初期値は `0.1.0-dev`。
- 連合上の正規ハンドルは `handler@<PUBLIC_HOST>`。旧 `fedispan` / `relay` はWebFingerの互換エイリアス。Actor ID・base_url・署名鍵はハンドル変更で再生成しない。
- Go / net/http / mkq / Redis / SQLite。mkqは `github.com/elythia-network/mkq` のv1.6.0を起点とし、更新時はAPI・リリースノートを確認する。
- mkqを直接呼ぶ箇所は `internal/mkqadapter` だけ。アプリ側の投入は **EnqueueBatch** を維持する。現在の逐次Addを将来の公式AddBulkに差し替えられるようにする。未公開APIを仮定・捏造しない。
- SQLiteの配送台帳を正本とし、HTTP 202は受信記録と配送行のトランザクションがコミットされた後だけ返す。Redisだけに未配送の正本を持たせない。
- 一括投入は部分成功・不明結果を前提とし、配送ID+世代番号による決定的なジョブIDを維持。mkq内部のRedisキーやLuaを直接操作しない。失敗時に全件を成功扱いしない。
- 投稿本文の複製を避け、mkqジョブは配送ID・世代だけを格納する。SQLite上の送信済み/失敗/キャンセルを上書きしないCAS、宛先・送信元の参加状態を配送直前に再検証。
- セキュリティ緩和策を勝手に削除しない。HTTPS、署名・Digest、Actorとの鍵所有関係、SSRF/DNS rebinding、サイズ制限、明示的公開範囲を維持。テスト目的のローカル接続バイパスを本番に入れない。

## 最初のタスク
1. `docs/VALIDATION.md`を読み、Go 1.27.4以上で `go mod tidy`。生成したgo.sumを確認・コミット。`go test ./...`、`go test -race ./...`、`go vet ./...`、`govulncheck ./...`、Linux/FreeBSD amd64 CGO無効ビルドを行い、失敗を修正する。依存関係を根拠なく更新しない。
2. 使い捨てRedisに対して `FEDISPAN_TEST_REDIS_ADDR=... go test ./internal/mkqadapter -v`。重複ID、stall、Drain、Redis停止・再起動・データ消失、キュー登録後のクラッシュ、HTTP成功後のクラッシュ、失敗の再投入をテストする。SQLite/Redisの同時障害はバックアップ復旧手順も検証。
3. Mastodon / Misskey / Elythia / Iceshrimp.NET / Pleroma(Akkoma)を順に検証。Follow/Accept/Undo、最新MastodonのWebFinger/購読方式、署名方式、公開投稿・編集・削除・公開範囲変更・Block/opt-outを実装してから公開する。Relay自身のAnnounceを再リレーしない。厳格ポリシーの互換性改善は脅威モデルとテストをセットで行う。
4. `docs/DESIGN.md` に従ってキューのAddBulk対応と計測基盤を整備する。上流Issue #151が解決したときのみ公式APIへ切り替える。
5. 管理画面（Go templates + embed）、監視、メンバー管理、ドメイン別サーキットブレーカー、バックプレッシャー、保持期間・SQLiteの移行/バックアップを実装。認証を必須にする。FreeBSD rc.d設定例の実動作を確認。

## 完了条件

Activityライフサイクルの現行契約は `docs/LIFECYCLE.md`。原本転送は独立検証済みの公開Activityだけとし、不正・未対応原本署名を署名なし参照方式へ降格しない。非公開Update原文を保存・転送しない。Delete/Undo tombstoneはActor単位で管理し、著者とBoost実行者の権限を混同しない。原本はSQLiteに共有保存、Redisは配送ID・世代だけ。保持時間は `original_retention_hours`。Tombstone・著者・recipient履歴を本文の清掃と一緒に消さない。HTTP 2xxと相手側の編集・削除反映を区別する。

変更にはテストを追加。コードフォーマット・エラー処理・コンテキストによるキャンセル・秘密情報を含まないログを徹底。署名検証や実サーバー互換を「確認済み」とするのは実測時のみ。未解決事項・設計変更・検証結果は `docs/VALIDATION.md` とREADMEへ追記。独立した本番用ジョブキューを追加しない。将来のバックエンド抽象化よりmkqの正しさと性能を優先。
