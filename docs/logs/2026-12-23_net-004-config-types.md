# NET-004 PoC の設定型と CLI 引数解析

- 日付: 2026-12-23
- ブランチ: `network-poc-004`
- 対応項目: `docs/tasks/network.md` NET-004
- スコープ: `network/config`、`docs/network/spec.md`、`docs/tasks/network.md`

## 目的

中央ノード、実行ノードのスーパーバイザ、ワーカー、クライアントの 4 プロセスが
起動時に使う設定型、既定値、検証、CLI 引数解析を共通パッケージ
`network/config` に定義する。設定方法は PoC では JSON 設定ファイルではなく
CLI フラグのみとし、各実行ファイルから同じ解析・検証処理を使えるようにする。

## 実装

### `network/config`

- `config.go`（新規）
  - 既定値として中央ノード待ち受け `127.0.0.1:7070`、制御 URL
    `ws://127.0.0.1:7070/v1/control`、制御パス `/v1/control`、実行ノード ID
    `exec-1`、クライアント ID `client-1`、ワーカー実行ファイル名
    `plugwith-net-worker`、UDP ホスト `127.0.0.1`、ワーカー UDP 範囲
    `20000`–`20099`、クライアント UDP 範囲 `20100`–`20199` を定義した。
  - 音声既定値は `network/audio` のデフォルトコーデック設定
    （48000 Hz / 2 ch / 128 frames）へ委譲した。
  - 設定型 `AudioConfig`、`UDPConfig`、`CentralConfig`、`ExecConfig`、
    `WorkerConfig`、`ClientConfig` と、各 `Default*Config` /
    `Default*UDPConfig` を追加した。
  - 検証メソッドを実装した。
    - 待ち受けアドレス: `host:port`、空ホスト不可、数値ポート `1`–`65535`、
      `net.ResolveTCPAddr` で解決可能。IPv6 はブラケット表記。
    - 制御 URL: `ws` / `wss`、ホストと明示ポート、パス `/v1/control` 完全一致、
      クエリ・フラグメント・ユーザー情報禁止、ホスト解決可能。
    - UDP: バインドホストが空でなく解決可能、ポートが `1`–`65535` で
      `PortMin <= PortMax`（`min == max` を許可）。
    - 音声: `network/audio` のデフォルト `Config.Validate()` に委譲し、正の
      サンプルレート・チャンネル数・フレーム数とペイロード上限
      `MaxPayloadSize()` 1168 バイト以下を検証。
    - 必須項目: 実行ノードの `NodeID` / `WorkerPath` / 1 つ以上の
      `PluginPaths`、ワーカーの `PluginPath`、クライアントの `NodeID`。
      空白のみを不可とし、パスは NUL、ID は NUL・改行を拒否。
    - エラー種別として `ErrInvalidConfig`、`ErrMissingField`、
      `ErrInvalidAddress`、`ErrInvalidPortRange`、`ErrInvalidAudio`、
      `ErrUnexpectedArgs` を定義し、フィールド・不正値を含むメッセージで
      ラップした。
- `parse.go`（新規）
  - `ParseCentral` / `ParseExec` / `ParseWorker` / `ParseClient` を追加した。
    Go 標準 `flag.FlagSet` を使い `-flag value` と `-flag=value` を受け付ける。
  - フラグ:
    - 中央ノード: `-listen` + 音声 3 フラグ。
    - 実行ノード: `-central-url`、`-node-id`、`-worker`、複数回指定可能な
      `-plugin`、UDP 3 フラグ、音声 3 フラグ。
    - ワーカー: `-plugin`、UDP 3 フラグ、音声 3 フラグ。
    - クライアント: `-central-url`、`-node-id`、UDP 3 フラグ、音声 3 フラグ。
  - 音声 3 フラグは `-sample-rate` / `-channels` / `-frames-per-packet`、UDP は
    `-udp-host` / `-udp-port-min` / `-udp-port-max`。
  - 数値フラグは `uint64` で解釈してから `uint32` / `uint16` 上限を検証し、
    巻き戻りを防いだ。
  - `-h` / `--help` は `flag.ErrHelp`、位置引数が残る場合は
    `ErrUnexpectedArgs`、解析・検証失敗時はゼロ値設定とエラーを返す。
- `config_test.go`（新規）
  - 4 プロセスの既定値、`Default*Config` の独立性と必須項目エラーを検証した。
  - 音声・UDP・中央アドレス・制御 URL・各プロセスの検証エラーを表駆動で
    検証した。
  - 既定引数、カスタムフラグ、複数 `-plugin` の順序保持、`--flag=value`、
    未知フラグ、数値不正・オーバーフロー、位置引数、help 出力、エラー時の
    ゼロ値戻りを検証した。

### ドキュメント

- `docs/network/spec.md`
  - 「PoC 設定と CLI 引数（NET-004 で確定）」を追加し、設定型と既定値、
    4 プロセスの CLI フラグ、検証規則、エラー種別、失敗時の扱いを記載した。
  - 未確定事項から設定の渡し方と既定ポートの行を削除し、NET-004 で確定済み
    である旨を追記した。PoC の未確定事項の同一内容件数を 6 件から 5 件へ
    更新した。
- `docs/tasks/network.md`
  - ステータスを NET-001〜NET-004 完了に更新し、NET-004 に完了状態を追記した。

## テスト

テスト実行はすべて Caster に委譲し、手元ではテストを実行しなかった。

- Caster 1 回目: 合格（PASS）。修正必須の指摘なし。
  - `gofmt -l network/config` 出力なし、`git diff --check` 成功。
  - `CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./network/config -count=1 -race -v` 成功
    （カバレッジ 96.3%）。`-count=10`、`-count=3 -race -shuffle=on`、
    `-count=10 -race -shuffle=on` も成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` が全 28 パッケージ
    成功（`cmd/plugwith` と `host` はテストなし）。
  - 一時モジュールから境界値・異常系を実測: UDP port `1` / `65535` /
    `min==max`、IPv6 `::1` / `::`、`localhost`、音声 146 frames（1168B）成功・
    147 frames（1176B）拒否、`uint32` / `uint16` / `uint64` 上限と超過、
    位置引数・`--`・help・未知フラグ、URL の各不正（空ホスト、クエリ、
    フラグメント、末尾 `?`、ユーザー情報、不正エスケープ、解決不能ホスト）を
    確認。パニック・数値の巻き戻りなし。
  - 非ブロッカーの所見:
    - `parsePort` の空文字分岐が到達不能。
    - UDP ポート 0 のエラーメッセージがフィールド名と値を含まず、仕様の
      「フィールド名と不正値を含める」記述と軽微にずれる。
    - 一部エラー分岐のユニットテスト未到達（`-udp-port-max` 上限超過、
      URL の `Hostname()==""` と名前解決失敗など）。
    - `DefaultControlPath` が `network/transport.DefaultPath` と重複。
    - 検証時に DNS 解決が走る。
    - ワーカーの `-plugin` を複数回指定すると最後の値が採用される。

## 動作

- 4 プロセス分の設定を CLI フラグから解析でき、不正設定はプロセス起動前に
  フィールド付きのエラーで失敗する。
- 既定値は中央ノード `127.0.0.1:7070`、制御 URL
  `ws://127.0.0.1:7070/v1/control`、音声 48000 Hz / 2 ch / 128 frames、
  ワーカー UDP `127.0.0.1:20000-20099`、クライアント UDP
  `127.0.0.1:20100-20199`。
- 実行ノードは許可プラグイン 1 個以上とワーカー実行ファイルを必須とし、
  ワーカーはプラグインを必須とする。
- 既存のプラグイン読み込み・JACK・ラッパー挙動には影響しない
  （`network/config` は新規パッケージで、`network/audio` と標準ライブラリのみに
  依存する）。

## 残スコープ

- 各 `cmd/plugwith-net-*` 実行ファイルとプロセス本体は NET-006 / NET-009 /
  NET-011 / NET-014 以降。
- 非ブロッカーの改善余地: 到達不能分岐の整理、UDP ポート 0 エラーメッセージの
  具体化、未到達エラー分岐のテスト追加、`DefaultControlPath` と
  `transport.DefaultPath` の共有または相互参照、DNS 解決を伴う検証の扱い、
  ワーカーの単一 `-plugin` 重複指定の扱い。

## 変更ファイル

- `network/config/config.go`
- `network/config/parse.go`
- `network/config/config_test.go`
- `docs/network/spec.md`
- `docs/tasks/network.md`
- `docs/logs/2026-12-23_net-004-config-types.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(network): add PoC process configs and CLI parsing

- add network/config types, defaults, validation, and flag parsing for central, exec, worker, and client processes
- add unit tests for defaults, custom flags, validation errors, help, boundaries, and overflow handling
- document CLI flag defaults and validation rules in network spec and work log
```
