# NET-011 中央ノードの WebSocket サーバとノード登録

- 日付: 2026-12-24
- ブランチ: `network-poc-011`
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-011
- スコープ: `network/central`、`runtime/network-central`、`cmd/plugwith-net-central`、`network/transport`、`docs/network/spec.md`、`docs/tasks/done/2026-12-24_001_network.md`

## 目的

NET-011 として、中央ノードがクライアントと実行ノードの WebSocket 接続を
受け付け、`hello` / `welcome` 登録、ノード種別・能力・UDP エンドポイント・
カタログの保持、ハートビート死活監視、切断時のノード削除、再接続、登録済み
ノードへの要求・イベント送信を実装する。未知ノードや切断済みノードへの
送信がエラーになり、中央ノード本体や他の接続が落ちないことを自動テストで
確認する。

## 実装

### `network/transport`

- `ConnRequestHandler` 型と `ServerOptions.ConnHandler` /
  `ClientOptions.ConnHandler` を追加し、要求を受け取った `*transport.Conn` を
  ハンドラへ渡せるようにした。既存の `Handler` は互換を維持し、`ConnHandler`
  が設定されている場合はそちらを優先する。`ConnHandler` の panic も
  `invalid_message` 応答へ変換し、プロセスを落とさない。
- `transport_test.go` に `TestConnHandlerTakesPrecedenceAndRecoversPanic` を
  追加し、`ConnHandler` 優先・panic 変換・panic 後の継続利用を検証した。

### `network/central`

- `central.go` / `node.go`（新規）
  - 中央ノードの WebSocket サーバ `Server` と、起動・終了ライフサイクル
    `NewServer` / `Serve` / `Start` / `Run` / `Close` / `Done` / `Err` /
    `Wait` / `Addr` / `URL` を追加した。`Start` は `config.CentralConfig` を
    検証して待ち受け、`Serve` は任意の `net.Listener` 上でブロックして動く。
    終了時は全接続・監視 goroutine を回収し、`Close` は冪等でハングしない。
  - `Options` に `CentralID`（既定 `central-1`）、`NodeIDPrefix`（既定
    `node-`）、`HeartbeatTimeout`（既定 5 秒）、`IDPrefix`（既定 `central-`）、
    `Handler`、`Events`、`EventBuffer`、`MaxMessageBytes`、`WriteTimeout` を
    定義した。負の値は `ErrInvalidOptions` で拒否する。
  - 接続ごとに `hello` を受けて一意なノード ID（既定 `node-<連番>`）を割り当て、
    `welcome` で `nodeId` と `centralId` を返す。接続ごとの登録状態を管理し、
    `hello` 前の要求・重複 `hello`・別ノード ID のハートビートを
    `invalid_message` で拒否する。登録直前に接続が閉じた競合も除去する。
  - `role`、能力、UDP エンドポイント、カタログ、接続時刻、最終ハートビート
    時刻を `Node` スナップショットとして保持し、`Nodes()`（登録順）と
    `Node(id)` からコピーで取得できるようにした。名前はノード ID ではなく
    メタデータとして保持し、再接続は新しい ID で受け付ける。
  - ハートビート受理で `LastSeen` を更新し、`HeartbeatTimeout` を超えた
    ノードを監視 goroutine が登録から削除して接続を閉じる。切断・読み取り失敗
    でも登録を削除する。
  - `Request(ctx, nodeID, ...)` と `SendEvent(ctx, nodeID, ...)` を追加した。
    未知・削除済みノードは `ErrUnknownNode`、接続終了済みノードは
    `ErrNodeDisconnected`（送信中の切断は `transport.ErrDisconnected` を包含）
    を返し、中央ノードと他の接続は動作を継続する。
  - `hello` / `heartbeat` 以外の登録済みノード要求を `NodeRequestHandler` へ
    委譲し、ノードから届いたイベントを到着順に `Options.Events(nodeID, msg)`
    へ渡す。イベント購読者がブロックしても `Server.Close()` はその完了を
    待たない。
- `central_test.go`（新規）
  - `TestClientAndExecRegistrationHeartbeatAndDisconnectReconnect`:
    クライアント・実行ノード登録、`welcome`、ノードメタデータとコピー、
    ハートビート、切断削除、同名再接続で新 ID になること、再接続後の
    ハートビートを検証した。
  - `TestRegistrationValidationAndHandler`: `hello` 前要求・重複 `hello`・
    別ノード ID のハートビート拒否、エラー後の接続継続、ハンドラ未指定時の
    `unsupported_message` を検証した。
  - `TestHeartbeatTimeoutAndKeepAlive`: 定期ハートビートで維持されること、
    途切れ後にノード削除・接続クローズ・送信エラーになることを検証した。
  - `TestNodeMessagingEventsAndUnknownNodes`: 中央→ノード要求の結果・
    構造化エラー・panic 変換、ノード→中央要求の `Handler` 呼び出しと Node
    スナップショット、イベントの中継・順序・送信元 nodeID、中央→ノード
    イベント、未知ノード・空 ID・切断済みノードのエラー、切断後も他ノードへ
    到達できることを検証した。
  - `TestOptionsAndLifecycle`: 負のオプション拒否、設定不正、待ち受け失敗、
    起動・`Addr`/`URL`・二重 `Serve` 拒否・`Close` 冪等性・`Done`/`Err`/`Wait`・
    親コンテキストキャンセル・`Run` 終了・`Serve(nil)` エラーを検証した。

### `runtime/network-central` と `cmd/plugwith-net-central`

- `runtime/network-central/main.go`（新規）
  - `Main` で SIGINT / SIGTERM を `signal.NotifyContext` で扱い、
    `config.ParseCentral` の設定で `central.Run` を実行する。
  - `-h` / `--help` は終了コード 0、設定・引数エラーは stderr 出力で終了コード
    2、待ち受け・実行時エラーは stderr 出力で終了コード 1 とする。
  - テスト用に `runCLI` / `runCLIWithOptions` と
    `Run(ctx, args, opts, stderr)` を提供した。
- `runtime/network-central/main_test.go`（新規）
  - CLI のヘルプ・設定エラー終了コード、任意オプション付き起動と
    `hello`/`welcome`、キャンセル時の終了コード 0 と接続クローズ、待ち受け
    失敗の終了コード 1、`Run` のオプション反映とキャンセル、設定エラーを
    検証した。
- `cmd/plugwith-net-central/main.go`（新規）
  - `networkcentral.Main(os.Args[1:])` を呼び出す薄い実行ファイルを追加した。

### ドキュメント

- `docs/network/spec.md`
  - 制御プレーン WebSocket トランスポート節に `ConnHandler` の追加と優先順位を
    追記した。
  - 「中央ノードの WebSocket サーバとノード登録（NET-011 で確定）」を追加し、
    サーバ・ライフサイクル、`Options` と既定値、登録とノード ID、ハートビート
    死活監視と切断・再接続、ノード送信と `Handler` / `Events`、CLI 終了コード
    を記載した。
  - 未確定事項の前置きに NET-011 確定済みを追記した。
- `docs/tasks/done/2026-12-24_001_network.md`
  - ステータスを NET-001〜NET-011 完了に更新し、NET-011 に完了状態を追記した。

## テスト

テスト実行とレビューはすべて subagent Caster に委譲し、手元ではテストを
実行しなかった。

- Caster 1 回目: 不合格（FAIL）。
  - 必須指摘: `network/central/central_test.go` の
    `TestNodeMessagingEventsAndUnknownNodes` が、中央→ノードの
    `Server.Request` とノード→中央の `Options.Handler` を混同していた。
    `Server.Request` の応答はノード側 `transport.ClientOptions.Handler` が返す
    必要があり、テストは `unsupported_message` で決定論的に失敗して後半の
    イベント・未知ノード・切断検証へ到達していなかった。
  - 非ブロッカー所見: `Options.Events` コールバックがブロックすると `Close()`
    が待ち続ける、`handleConn` の `stopping` 分岐と `handleHello` 登録・切断の
    競合余地、切断直後のイベントの送信元 nodeID、`ClientOptions.ConnHandler`
    を含む transport テスト不足、ハートビートテストの余裕、仕様の文言。
  - 対応: テストを中央→ノード（ノード側ハンドラの結果・エラー・panic 変換）と
    ノード→中央（中央 `Options.Handler` の Node スナップショット・結果・
    エラー・panic 変換）の 2 方向へ分け、後半のイベント中継・`SendEvent`・
    未知/切断済みノード・他ノード継続の検証が実行されるようにした。あわせて
    `handleHello` で登録直後の接続終了を確認して削除し、イベントドレインを
    `Close()` の待ち対象外にして送信元 nodeID を保持し、`Options.Events` の
    挙動を仕様へ追記、ハートビートテストのタイムアウトを 250ms に広げ、
    transport に `ConnHandler` 優先・panic 変換テストを追加した。
- Caster 2 回目: 合格（PASS）。必須指摘なし。
  - `gofmt -l network/central runtime/network-central cmd/plugwith-net-central
    network/transport` 出力なし、`git diff --check` 成功、
    `CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./network/central ./runtime/network-central
    ./network/transport -count=1 -race -v` 全件成功（`TestNodeMessagingEventsAndUnknownNodes`
    の後半も成功）。`-count=5 -race`、`-count=20 -race -shuffle=on`、
    対象テスト `-count=20 -race` も失敗・データレースなし。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` と `./... -count=1` が
    全パッケージ成功。
  - `go build -o /tmp/plugwith-net-central ./cmd/plugwith-net-central` 成功。
    `-h`/`--help`=0、設定・引数エラー=2、使用中ポートでの待ち受け=1、
    SIGINT/SIGTERM=0 を実バイナリで確認した。
  - 仕様 `docs/network/spec.md` NET-011 節・`docs/tasks/done/2026-12-24_001_network.md` の完了状態と
    実装・テストの整合を確認した。
  - 非ブロッカーの改善余地として、`stopping` 分岐の理論上の登録窓、切断直後の
    キュー済みイベントの nodeID、未起動 `Close()` の `Done()` 挙動、
    `ClientOptions.ConnHandler` の直接テスト、仕様文言の軽微な修正が挙げられた
    （仕様の誤記「非負の `ListenAddr`」は作業ログ作成前に修正した）。

## 動作

- `plugwith-net-central` は `-listen` と音声フラグを検証し、`/v1/control` で
  WebSocket 接続を待ち受ける。クライアント・実行ノードは最初の `hello` で
  登録され、中央ノードが接続ごとに `node-1`, `node-2`, ... のノード ID を
  割り当てて `welcome` で返す。
- 登録済みノードはハートビートで死活を更新し、タイムアウトまたは切断で登録
  から削除される。同じ名前で再接続すると新しいノード ID が割り当てられる。
- 中央ノードは登録済みノードへ要求・イベントを送信でき、未知・切断済みノード
  への送信はエラーになるが中央ノードと他の接続は継続する。ノード起点の要求・
  イベントは `Options.Handler` / `Options.Events` へ渡される。
- 既存の実行ノード・ワーカー・クライアント・プラグインホスト機能には影響
  しない（transport へ後方互換の任意ハンドラを追加し、新規パッケージ・実行
  ファイル・ドキュメントを追加した）。

## 残スコープ

- 中央ノードのセッションとインスタンス管理・実行ノードへの中継は NET-012。
- 接続とストリーム管理は NET-013 以降。
- 非ブロッカーの改善余地: `stopping` 分岐の登録窓、切断直後のイベント nodeID、
  未起動 `Close()` と `Done()` の仕様明確化、`ClientOptions.ConnHandler` の
  直接テスト。

## 変更ファイル

- `network/transport/conn.go`
- `network/transport/server.go`
- `network/transport/transport_test.go`
- `network/central/central.go`
- `network/central/node.go`
- `network/central/central_test.go`
- `runtime/network-central/main.go`
- `runtime/network-central/main_test.go`
- `cmd/plugwith-net-central/main.go`
- `docs/network/spec.md`
- `docs/tasks/done/2026-12-24_001_network.md`
- `docs/logs/2026-12-24_003_net-011-central-websocket-server.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(network): add central node WebSocket server and node registration

- add network/central server with hello/welcome node registration, node IDs, metadata snapshots, heartbeat liveness timeout, disconnect removal, reconnect, and node request/event messaging
- add transport ConnHandler support with precedence, panic recovery, and tests
- add runtime/network-central CLI application and cmd/plugwith-net-central with config validation, signal handling, and exit codes
- add central registration, heartbeat, messaging, lifecycle, CLI, and transport tests
- document the NET-011 central node contract and mark NET-011 complete
- add NET-011 work log
```
