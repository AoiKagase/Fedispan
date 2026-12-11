# 第6次レビュー：未実施環境の検証手順

ここにあるOS設定は未実機検証の設計例。既存firewallを置換・flushするスクリプトではない。全試験を隔離した検証区画・架空データ・使い捨てRedisで行い、本番DB/鍵を使わない。実値はruntime設定だけへ投入し、採取結果には秘密・個人情報・実IP/内部hostを保存しない。

## R6-11：独立プロキシと送信元観測

HTTP CONNECT、HTTPS proxy、SOCKS5それぞれ認証あり/なし、IPv4/IPv6を別caseにする。A（正常）とB（接続拒否）を独立配送先に設け、FediSpanとは別ネットワークの受信点から送信元を観測する。

| 操作 | 期待結果 |
| --- | --- |
| scope=allでActor/鍵/Object/metadata取得と配送 | すべてproxy経由。URL/Host/SNI/署名/Digest/本文不変 |
| BだけCONNECT403/404/410/429/502/503/504 | A継続、Bの当該通信だけ失敗/Delay、共有breaker停止なし、参加解除なし |
| 407/外側TLS不正/停止/DNS失敗 | 共有障害、直接fallbackなし。復帰probeの重複/取消/古い成功を確認 |
| 内側TLS不正/宛先拒否、DNS回答変更 | 宛先失敗。全回答を検査し、検証済み数値IP以外へ接続しない |
| CONNECT410と登録Inbox内側POST410 | 前者は解除なし。後者だけ現Actor/Inbox/Follow/配送世代CASで解除 |

受信側観測とFediSpan側packet captureを照合する。正常時・停止中・再起動後の直接宛先TCPが0であることを確認する。pcapは本文/認証を含み得るため公開成果物へ添付せず、秘密管理された検証環境で保管し、成果物にはcase/成否/件数と匿名化した根拠だけ記録する。DNS問い合わせ、公開A/AAAA/MX、受信経路でのIP露出は、proxy送信元秘匿と別の条件である。

## OS egress制限の設計例

専用UIDまたは専用network namespace/jailを用い、proxyの指定IP/port、承認resolver、Redis、受信サービス応答だけを許可する。既存state/conntrackと先行allow ruleが制限を迂回し得るため、空の検証区画で開始する。UID規則だけではroot/別UID/別区画の通信を拘束しない。

Linux nftablesの専用output chain内で検討する規則断片（適用コマンドではない）：

```nft
meta skuid <SERVICE_UID> ct state established,related accept
meta skuid <SERVICE_UID> ip daddr <PROXY_IPV4> tcp dport <PROXY_PORT> accept
meta skuid <SERVICE_UID> ip6 daddr <PROXY_IPV6> tcp dport <PROXY_PORT> accept
# Add explicit resolver and Redis exceptions from protected runtime settings.
meta skuid <SERVICE_UID> counter drop
```

既存rulesetとのhook/priority/state/受信応答を管理者が設計し、`nft --check --file <CANDIDATE_RULESET>`で構文検査する。稼働環境へ無条件にloadしない。

FreeBSD pfの検討用断片：

```pf
pass out quick proto tcp to <PROXY_IP> port <PROXY_PORT> user <SERVICE_UID> keep state
# Add explicit resolver/Redis and inbound-response rules before the final block.
block out quick user <SERVICE_UID>
```

既存anchor、規則順、IPv6、ユーザー判定が利用できる方向とプロトコルを実機で確認し、`pfctl -nf <CANDIDATE_RULESET>`を先に使う。pfの既存設定をflushしない。

FreeBSD ipfwは既存の動的state、skipto/allow順と重複しない番号を管理者が選ぶ。次は`-n`を含む構文検査用例で、導入版のman pageと照合が必要：

```sh
ipfw -n add <ALLOW_RULE> allow tcp from me to <PROXY_IP> <PROXY_PORT> out uid <SERVICE_UID> setup keep-state
# Resolver/Redis and inbound response exceptions require their own reviewed rules.
ipfw -n add <DENY_RULE> deny ip from me to any out uid <SERVICE_UID>
```

proxy名のIP変更時はfirewall更新とDNS検証を整合させる。公式参照：[nftables matching](https://wiki.nftables.org/wiki-nftables/index.php/Matching_packet_metainformation)、[FreeBSD pf](https://man.freebsd.org/cgi/man.cgi?query=pf.conf&sektion=5)、[ipfw](https://man.freebsd.org/cgi/man.cgi?query=ipfw&sektion=8)。今回web検索は通信decodeエラーのため導入版のオンライン照合未完了。これらの規則断片を検証済み手順と扱わない。

## R6-15：FreeBSD実機case

配布候補checksumと版を照合後、既存deploy/freebsd/fedispanのrc.d例を検証領域に設置する。設定ファイルの秘密値をcommand line/logへ出さない。導入前に停止バックアップと復元先空き領域を確保する。

| 検証操作 | 確認する結果 |
| --- | --- |
| `service fedispan onestart`、`service fedispan status`、二重onestart | daemon/PIDと実プロセス一致、重複稼働なし |
| 別プロセスで同じ台帳を開く | SQLite排他ロックで拒否、既存プロセスを壊さない |
| `service fedispan onestop`、onestart、restart | SIGTERM/Graceful Shutdown/worker Drain、PID残存なし |
| 使い捨てRedis停止/データ消失/復旧、proxy停止/再開 | SQLite正本から再照合、送信済み/旧世代不復活、直接通信なし |
| quota容量不足、途中kill、整合backupの別領域復元、旧DB移行 | 不完全Txに202なし、cursor再開、v16通知会計保持、権限と所有者を確認 |

起動時・停止中・復元後に`service fedispan status`と`ps`、`procstat -f <PID>`、`sockstat`を照合し、秘密を含むraw結果は公開しない。24時間以上の連続負荷でDB/WAL/SHM・空き容量・Redisメモリ・goroutine/socket・滞留/期限切れを採取する。24時間は検証計画の初期値で、今回の実績ではない。rc.d/daemon/PIDの実動作、FreeBSDのproxy疎通、容量不足・Drain・復元はすべて実機未検証。

## R6-14/16：負荷と配布

1万/10万/100万を同一条件で比較し、HTTP受付/配送遅延p50/p95/p99、秒間件数、取消受付/完了、CPU/RSS/GC、DB/WAL/SHM、Redis、socket/goroutine、DB待機、制御と通常配送を分離して採取する。署名検証・SQLite・実Redis/mkq・独立proxy・配送先HTTPを全て含める。停止/再起動/kill/fullを組み合わせる。今回のSQL単体測定に未測定値を補完しない。

未署名RCは`python3 tools/release_artifacts.py --output <NEW_EMPTY_OUTPUT>`、回帰は`python3 -m unittest discover -s tools -p 'test_*.py'`。二重ビルド・OS別CycloneDX1.6/SBOM・license evidence・SHA256SUMSを検査する。製品LICENSE、正式module、報告窓口、署名鍵、上流の表示/全文/ソース提供義務の最終判断は所有者に残す。CI必須化/master保護は推奨のみで設定変更しない。正式タグ・Release・配布・本番展開は行わない。

master保護の推奨は、PR経由・独立承認、`linux`/`security`/`build (linux)`/`build (freebsd)`の必須成功、force push/削除禁止、workflow変更の所有者レビューである。現行job名と実runを照合して所有者が適用する。固定Action SHAは維持する。Redis serviceのversion tagはdigest固定ではないため、digest固定を行う場合も公式取得・版更新手順と併せてレビューする。
