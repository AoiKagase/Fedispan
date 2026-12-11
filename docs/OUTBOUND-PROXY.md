# 外部通信プロキシ

## 第6次：障害分類の修正

CONNECTの407は共有認証障害。403/404/410/429/502/503/504等の非成功は原因不明の
`connect_response`として当該処理だけを待機させ、共有breakerを開かない。次の検証済み数値IPが
あれば試す。SOCKSの明示的到達不能等は従来の宛先障害、その他のtarget応答は原因不明として扱う。
共有TCP/DNS/外側TLS/認証/不正交渉の障害は共有breakerを開き、直接通信にfallbackしない。
下記の旧「プロキシ側の交渉障害」は、現在は共有障害と原因不明の当該通信障害を分ける。
固定metric `fedispan_proxy_ambiguous_connect_failures_total`と認証済み管理画面で区別する。
管理台帳値は最大5秒のcacheを使い、500ms内に取得できなければ503。sample timestampを出す。
回帰・実環境との境界は[第6次報告](REVIEW6-REPORT.md)、運用例は[検証手順](REVIEW6-OPERATIONS.md)。

## 設定

未設定または`enabled:false`は従来の直接接続。明示的に有効化すると既定は`all`。
`HTTP_PROXY`、`HTTPS_PROXY`、`ALL_PROXY`、`NO_PROXY`は参照しない。

```json
{
  "outbound_proxy": {
    "enabled": true,
    "url": "https://proxy.example.net:8443",
    "scope": "all",
    "username": "<PROXY_USERNAME>",
    "password": "<PROXY_PASSWORD>"
  }
}
```

これは差分の例。既存の`base_url`等と合わせて設定する。認証不要なら両認証項目を
省略または空にする。URLは`http://`、`https://`、`socks5://`に対応する。
ポート省略時はそれぞれ80、443、1080。URL内のユーザー名・パスワード、パス、query、
fragmentは拒否する。ローカル/VPN内の明示的プロキシは許可するが、配送先には適用しない。

環境変数で認証する場合は`FEDISPAN_PROXY_USERNAME`と`FEDISPAN_PROXY_PASSWORD`を
両方指定する。どちらかが存在すれば環境変数の組だけを使用する。片方だけ・明示的空値は
起動エラーであり、configの値で補完しない。両方未指定の場合はconfigの組を使用する。
HTTP/HTTPSはBasic、SOCKS5はユーザー名/パスワード認証。URL認証、NTLM、Kerberos、
SOCKSのリモート宛先DNS指定（`socks5h`）は扱わない。認証情報変更後は再起動する。
認証値はそれぞれ255バイトまでとし、制御文字とユーザー名中のコロンを拒否する。

実際の資格情報は管理者がソース管理外のruntime設定または秘密管理機構から投入する。
このリポジトリ・例・作業報告へ実値を書かない。Unixで認証項目を持つconfigはownerのみ
読み書き可能な通常ファイルとする（例：`chmod 600 <RUNTIME_CONFIG>`）。Windowsでは
ACLを管理者が制限する。環境変数とconfigを併用しても、config内に秘密があれば同じ
権限制限を適用する。設定ファイルをバックアップ対象やSBOMへ含めない。

| scope | 配送POST | Actor・鍵・Object・metadata等の取得 |
| --- | --- | --- |
| `all`（有効時の既定） | プロキシ | プロキシ |
| `delivery` | プロキシ | 直接接続 |

`delivery`では取得先からオリジンIPが見える可能性がある。IP秘匿を目的とする場合は
`all`を使う。受信HTTP、SQLite、Redis、ローカル管理操作はこの設定の対象外。

## 接続と安全性

連合先URLは既存と同じHTTPSのDNS名・443のみ。IPv4/IPv6はDNS回答の接続IPを指し、
ActivityPub URLのIPリテラルを新たに許可するものではない。FediSpan側でDNSを解決し、
全回答に公開IPポリシーを適用する。一件でも私設・loopback・link-local・特殊用途IPが
あれば拒否する。HTTP CONNECTとSOCKS5には検証済み数値IPを渡し、宛先名をプロキシへ
再解決させない。IP固定はTCP接続単位であり、再利用中の検証済み接続は維持する。

元のURL、Host、request-target、TLS SNI、宛先証明書検証、各HTTP署名・原本・Digestを
変更しない。HTTPSプロキシの外側TLSも独立に検証する。証明書検証無効化やTLS傍受用CAの
自動追加はしない。プロキシが正しく宛先へ接続することは運用上の信頼境界であり、内側の
TLSが宛先名と証明書を検証する。Proxy-Authorizationはトンネル交渉だけに使用する。
X-Forwarded-For等を追加しない。リダイレクトには追従しない。

プロキシTCP、外側TLS、CONNECT/SOCKS交渉、内側TLSはそれぞれ5秒上限。全体は既存の
HTTP clientの20秒以内。応答ヘッダー10秒・64KiB、CONNECTヘッダー16KiBを上限とする。
本文は各既存fetch/配送経路の上限と全体期限を維持する。交渉完了後に交渉用deadlineを
解除し、net/httpの接続プールとHTTP/2を使う。プロキシ交渉は同時8本まで。

## 障害時

停止、DNS/TLS/認証エラー、不正応答、CONNECT拒否でも直接接続に切り替えない。
プロキシ障害で共有Circuit Breakerを30秒開き、復帰時は一つのリクエストで確認する。
配送workerは既知障害をBeginAttempt前に待機し、送信中のプロキシ障害もmkq Delayに
変換する。宛先Circuitや通常再試行回数を消費しない。既存の7日配送期限、原本保持期限、
取消・世代照合は維持するため、無期限の配送保証ではない。プロセス再起動時はbreakerの
観測状態を初期化するが、設定を再適用し、SQLite/mkqの旧ジョブも同じ経路で処理する。

CONNECTの410/407/403/429/503はプロキシ交渉エラーであり、参加解除や宛先HTTP成功と
解釈しない。内側TLS完了後の登録Inbox POST 410だけが既存の安全な参加解除へ進む。
配送先TLS失敗とローカル宛先DNS/SSRF拒否はプロキシ障害へ加算しない。
SOCKS5の明示的なネットワーク/ホスト到達不能・接続拒否・TTL超過も宛先側の障害として扱い、
別の宛先を止めない。HTTP CONNECTの非成功応答は仕様上障害箇所が曖昧なため、
プロキシ側の交渉障害として待機する。
取得失敗は既存の一時障害処理を維持し、署名済みActivityの受理を不正に確定しない。

認証済み`/admin`と`/admin/metrics`に有効状態・scope・接続観測・breaker・件数・
接続時間histogramを表示する。待機件数はbreakerが開いている間の、招待・参加世代・
共通配送資格・期限を満たすSQLiteのpending/queued行から算出する。累積Delay回数でも
Redisのジョブ数でもない。プロキシのURL・認証情報・IPを公開/管理応答に出さない。
接続観測は最後の試行結果であり、定期疎通確認や相手側の投稿反映を保証しない。

## Squid等の運用構成

Linuxではディストリビューション、FreeBSDではpackages/portsからプロキシを用意する。
下記はACLの設計例であり、Squidの導入版で設定検証と実接続試験が必要。
以下のSquid例はv7系の設定リファレンスに基づく。2026-12-11の公式参照では
[`https_port`](https://www.squid-cache.org/Doc/config/https_port/)と
[`auth_param`](https://www.squid-cache.org/Doc/config/auth_param/)はv8で利用できないと
記載されているため、v8へそのまま適用しない。導入版の保守・セキュリティ更新状況を確認する。
サービス名・パス・TLS設定構文・認証helperは導入OS/版の公式手順に合わせる。
既存設定へ追記するだけで許可順が変わらないと推定しない。

1. 接続元をFediSpan専用VPN/接続元のみに絞る。認証を追加し、最後に全拒否する。
2. CONNECT先を443に限定し、宛先私設/特殊用途IPを拒否する。数値IP CONNECTを許可する。
3. インターネットを通る認証はHTTPSプロキシかVPNを使い、TLSの証明書名と信頼鎖を検証する。
4. Linuxは導入したサービス管理、FreeBSDは導入したrc.dサービスで起動/停止を確認する。
5. 接続ログの保持・閲覧権限を制限し、障害試験後に未認証の外部接続が拒否されることを確認する。

```squidconf
# Documentation networks below are placeholders; replace outside source control.
acl relay_source src 192.0.2.10/32 2001:db8::10/128
acl CONNECT method CONNECT
acl SSL_ports port 443
acl blocked_destination dst 0.0.0.0/8 10.0.0.0/8 100.64.0.0/10
acl blocked_destination dst 127.0.0.0/8 169.254.0.0/16 172.16.0.0/12
acl blocked_destination dst 192.168.0.0/16 224.0.0.0/4 240.0.0.0/4
acl blocked_destination dst ::/128 ::1/128 fc00::/7 fe80::/10 ff00::/8
acl authenticated proxy_auth REQUIRED
auth_param basic program <BASIC_AUTH_HELPER> <PROXY_PASSWORD_FILE>
auth_param basic realm FediSpan outbound proxy
# Add a protected listener as described below before parsing this configuration.
http_access deny !CONNECT
http_access deny CONNECT !SSL_ports
http_access deny blocked_destination
http_access allow relay_source authenticated
http_access deny all
```

この例だけで特殊用途IPを完全網羅したとは扱わない。導入環境では最新の特殊用途範囲と
IPv4-mapped IPv6の扱いを確認し、アプリ側と同等以上の拒否ACLを維持する。
HTTPS listenerは導入版の`https_port`等を公式資料に従って設定し、`ssl_bump`などの
TLS傍受を使わない。認証helperの設定・資格情報・TLS秘密鍵はソース管理外で管理する。
平文HTTP CONNECTだけを使用する場合も、認証情報が平文で流れる点を理解しVPN等で保護する。

認証helperは導入パッケージの`basic_ncsa_auth`等を指定し、対応する形式の秘密ファイルを
管理者がruntime領域に作る。例えば`htpasswd -c <PROXY_PASSWORD_FILE> <PROXY_USERNAME>`は
対話でパスワードを受け取る。`-b`によるコマンド引数への秘密指定は避け、proxy実行主体だけが
秘密ファイルを読めるようにする。既存のパスワードファイルへ`-c`を使用して上書きしない。

listenerは次のどちらか一つを選び、導入版の構文とTLS対応ビルドを確認する。
平文listenerはVPN内等の保護された経路だけにbindする。

```squidconf
# HTTP CONNECT listener, protected network only:
http_port <PROTECTED_BIND_ADDRESS>:3128
```

```squidconf
# HTTPS CONNECT listener; confirm tls-cert/tls-key syntax in the installed version:
https_port <PROXY_BIND_ADDRESS>:8443 tls-cert=<PROXY_CERT_CHAIN_FILE> tls-key=<PROXY_TLS_KEY_FILE>
```

TLS証明書はFediSpanのproxy URLに指定した名前を含むものとする。ACLとlistenerの設定後、
`squid -k parse`が成功してから起動する。systemd構成のLinuxでは
`sudo systemctl enable --now squid`、FreeBSDの対応packageでは
`sudo sysrc squid_enable=YES`の後に`sudo service squid start`を使う。
サービス名は導入packageで確認する。停止・再起動、認証拒否、443以外へのCONNECT拒否、
未許可接続元拒否を検証区画で確認してからFediSpanのruntime設定を有効化する。
これらは未実測の構築例であり、Squid版の公式設定資料と照合する。
共通TLSオプションは公式[`http_port`](https://www.squid-cache.org/Doc/config/http_port/)を参照。

## OS側の二重防御と制限

FediSpan専用の実行主体/ネットワーク区画で、外向きTCPをプロキシの指定IP/ポートだけへ
許可する。Linuxはnftables等、FreeBSDはpf/ipfw等で制限する。宛先DNSを解決するための
承認済みDNS経路、Redis、必要なローカル通信、受信サービスの応答通信は別途許可する。
プロキシ名のIP変更時はDNSとfirewallを整合させる。既存のfirewallを上書きする汎用
スクリプトは提供しない。まず検証区画で直接外部TCPが拒否されることを測定する。

プロキシ運営者にはオリジンIPが見える。ローカルDNSの問い合わせ元、公開A/AAAA/MX等、
受信側のネットワーク、OSの別通信や外部監視が別経路でIPを開示し得る。
本機能だけでサーバー全体の匿名化を保証しない。

## 検証境界

ローカルの専用プロキシ/TLS配送先試験と本番ネットワークのIP確認は別々に記録する。
実行結果は[VALIDATION](VALIDATION.md)。外部プロキシによる送信元IP確認、実Squid、
FreeBSD実機、長時間負荷・障害試験は未検証。既存の[公開ゲート](RELEASE-GATES.md)を
本機能のテスト成功で置き換えない。

## 第7次：宛先ごとの曖昧障害待機

CONNECT応答、応答待ちのEOF/reset/timeoutとSOCKSのtarget応答待ち失敗は原因不明として扱います。配送では宛先ごとに30秒から指数的に待機し、Jitterと10分上限、単一probeのleaseを持ちます。古い成功や古い要求の終了で新しい待機/probeを解除しません。通常の配送試行回数を消費せず、正常な別宛先を継続します。共有認証/DNS/TCP/外側TLS・不正交渉は既存共有遮断を維持します。直接fallbackとCONNECT410による参加解除は禁止です。
プロキシの現在観測はインメモリ、待機配送件数はSQLiteの別時点の集計です。台帳集計失敗でも軽量metricsは取得でき、成功フラグ、観測/試行時刻、経過時間とstaleで区別します。第6次の「集計失敗はmetrics全体503」は過去挙動です。既存トンネルの成功と新規トンネル確立の区別、異常宛先混在時の共有half-open公平性、独立プロキシのIP秘匿は引き続き実環境ゲートです。
