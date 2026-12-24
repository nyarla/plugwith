# NET-018 PoC 実行手順と任意の LAN 手動確認

- 日付: 2026-12-24
- ブランチ: `network-poc-18`
- 対応項目: `docs/tasks/network.md` NET-018
- スコープ: `docs/network/runbook.md`、`docs/network/spec.md`、`docs/tasks/network.md`、`README.md`

## 目的

NET-018 として、Linux ネイティブ環境でネットワーク PoC をビルド・実行し、
4 プロセス構成と UDP 音声往復を再現する手順、loopback 自動テストの実行方法、
任意の LAN 2 マシン手動確認手順、実施結果、既知の制限を文書化した。実 LAN の
確認は任意であり PoC の合否には含めない。実施環境が単一 Linux マシンのため
未実施として記録した。

## 実装

### `docs/network/runbook.md`（新規）

- 必要なものとして Linux ネイティブ環境、Go 1.26 以降、C コンパイラ、
  開発環境の `CGO_LDFLAGS=-L/lib`、実 JACK / X11 サーバ不要を記載した。
- ビルド手順として 4 実行ファイル
  （`plugwith-net-central` / `plugwith-net-exec` / `plugwith-net-worker` /
  `plugwith-net-client`）と `lib/clap/testdata/gain.c` の CLAP `gain`
  フィクスチャを `/tmp/plugwith-poc` などへビルドするコマンドを記載した。
- 4 プロセスの役割と起動方法を表にし、中央ノード・実行ノードは手動起動、
  ワーカーは実行ノードが `-worker` で指定した実行ファイルを `instance.create`
  時に子プロセス起動することを明記した。
- loopback の手動操作例として、中央ノード（`127.0.0.1:7070`）、実行ノード
  （`-central-url` / `-node-id` / `-worker` / `-plugin` / UDP 20000–20099）、
  クライアント（`-plugin` / `-target-node-id` / `-duration 500ms` /
  `-output` / UDP 20100–20199）のコマンドと、成功時の終了コード・stderr・
  `pseudo-output.json` の期待値（48000 Hz、2 ch、128 frames、4 packets、
  512 frames、1024 samples など）を記載した。
- 終了・後始末の確認方法と、loopback 自動テスト 5 ケース（音声往復、ロード失敗、
  不正制御、ワーカークラッシュ、制御タイムアウト）および全パッケージテスト・
  `-short` の扱いを記載した。
- 任意の LAN 2 マシン手動確認として、マシン A（中央ノード・実行ノード・
  ワーカー）とマシン B（クライアント）の構成、TCP 7070 と UDP
  20000–20099 / 20100–20199 のファイアウォール、`-udp-host` に到達可能な LAN
  IP を指定する必要性、クライアントの `-plugin` を実行ノードのカタログ登録
  パスと完全一致させる必要性、実行コマンドを記載した。
- 実施結果として、2026-12-24 時点で loopback 自動テストは Linux x86_64・
  Go 1.27.4・gcc 16.2.0 で成功、実 LAN 2 マシン間確認は未実施（単一マシン環境
  のため）と理由、実施時に記録する項目を記載した。
- 既知の制限として Linux ネイティブのみ、Wine / Windows / macOS 対象外、
  複数中央ノード・IPC 共有グループ対象外、1 プラグイン・1 ストリーム、
  認証・暗号化・NAT・永続化・自動再起動・MIDI・パラメータ・state・GUI・
  JACK ブリッジ・ジッタ・ドリフト・再送・パケット損失補正対象外を記載した。

### ドキュメント更新

- `docs/network/spec.md`
  - 「PoC 実行手順と LAN 手動確認（NET-018 で確定）」を追加し、runbook の
    ビルド・実行・自動テスト・任意 LAN 確認手順、実施結果、既知の制限を要約した。
  - 未確定事項の前置きに NET-018 確定済みを追記し、未確定事項表から
    「実 LAN の 2 マシン間確認の実施者と記録方法」を削除した。
  - `docs/network/0000-poc.md` と同一の未確定事項数の記載を、残った 1 件
    （UDP パケットの損失・順序入れ替え時の扱い）に合わせて更新した。
- `docs/tasks/network.md`
  - ステータスを NET-001〜NET-018 完了に更新し、NET-018 に完了状態を追記した。
- `README.md`
  - 「ネットワーク PoC」節を追加し、`docs/network/runbook.md` への参照と
    対象外範囲（Wine / Windows / macOS、複数中央ノード、IPC 共有グループ、
    JACK ブリッジなど）を記載した。

## テスト

最終検証は subagent Caster に委譲した。

- Caster 1 回目: 合格（PASS）。ブロッカーなし。
  - `git diff --check`、`gofmt -l .`、`CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -count=1` 全パッケージ成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` 全パッケージ成功。
  - `CGO_LDFLAGS=-L/lib go test ./network/loopback -count=1 -v` で 5 テストと
    サブテストがすべて PASS。
  - `CGO_LDFLAGS=-L/lib go test ./network/fixture -count=1` 成功、`-short` で
    `TestGainFixtureMatchesGolden` の skip を確認。
  - runbook のビルド・4 プロセス起動・クライアント実行を一時ディレクトリで
    再現し、終了コード 0、stderr 空、`pseudo-output.json` の全メタデータ一致、
    ゴールデンとの最大差分 0.0、`-duration 0` の動作、SIGTERM 後の残留プロセス・
    未解放ポートなしを確認。
  - 非ブロッカーとして、runbook と spec の既知の制限に「複数中央ノード」
    「IPC 共有グループ」を明示する提案を受けた。
- 指摘対応: `docs/network/runbook.md` と `docs/network/spec.md` の既知の制限へ
  複数中央ノード・IPC 共有グループが対象外である旨を追記した。
- Caster 2 回目: 合格（PASS）。ブロッカー・変更要求なし。
  - 前回指摘の反映、ドキュメントのみの変更であること、未確定事項表の整合性を確認。
  - `git diff --check`、`gofmt -l .`、`CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -count=1` 全パッケージ成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` 全パッケージ成功。
  - `CGO_LDFLAGS=-L/lib go test ./network/loopback -count=1 -v` 5 テストすべて PASS。
  - テスト前後で `plugwith-net-*` の残留プロセス、TCP 7070・UDP
    20000–20099 / 20100–20199 の未解放ソケットなしを確認。

## 動作

- runbook の手順に従って 4 バイナリと `gain.clap` をビルドし、中央ノード・
  実行ノード・クライアントを起動すると、実行ノードがワーカーを子プロセスとして
  起動し、クライアントが既知波形を UDP で送受信して `gain` の期待出力を
  `pseudo-output.json` に保存する。
- クライアント終了後にワーカーと UDP ポートが解放され、中央ノード・実行ノードは
  SIGINT / SIGTERM で正常終了して残留リソースを残さない。
- 任意の LAN 2 マシン確認は、マシン A の到達可能な LAN IP とファイアウォール
  設定を明示して同じクライアント CLI を実行する手順として文書化している。

## 残スコープ

- PoC のタスク NET-001〜NET-018 はすべて完了。
- 実 LAN の 2 マシン間手動確認は任意の確認であり、2026-12-24 時点では未実施。
  実施した場合は `docs/network/runbook.md` の「実施結果」に記録する。
- UDP パケットの損失・順序入れ替え時の扱いは PoC 後のデータプレーン実装で決定する。

## 変更ファイル

- `docs/network/runbook.md`（新規）
- `docs/network/spec.md`
- `docs/tasks/network.md`
- `README.md`
- `docs/logs/2026-12-24_net-018-runbook-lan.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
docs(network): add NET-018 PoC runbook and LAN verification guide

- add runbook for build, four-process startup, client CLI usage, expected pseudo output, cleanup, and loopback tests
- document optional two-machine LAN UDP verification steps, firewall settings, and result recording
- record loopback test success and unperformed LAN check with reason and known PoC limitations
- update network spec unresolved items, task status, and README link for NET-018
- add NET-018 work log
```
