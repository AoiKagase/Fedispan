# 時刻表示の検証

公開画面と管理画面はJST、アプリケーションログは同じ時刻をオフセット付きで表示する。SQLiteの保存値、集計区間、公開JSON、HTTP署名用の日時は変更しない。

次の3件はGo 1.27.5で成功した。

1. `TestJSTMidnight` でUTCの12月31日15時がJSTの翌年1月1日0時になり、グラフが23時から0時に切り替わることを確認した。未設定の期限は「なし」のまま。
2. `TestLogTimeJST` で同じ年越しのログに `+09:00` が付くことを確認した。
3. `TestStatusAndConsolePresentation` で公開画面の時刻見出しと管理画面の描画を確認した。

```sh
go test ./internal/webui ./cmd/fedispan -run 'Test(JSTMidnight|LogTimeJST|StatusAndConsolePresentation)$'
```
