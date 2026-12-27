# NET-002 WebSocket ライブラリ選定と共通トランスポート

- 日付: 2026-12-23
- ブランチ: `network-poc-002`
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-002
- スコープ: `network/transport`、`go.mod` / `go.sum`、`default.nix`、`docs/network/spec.md`、`docs/tasks/done/2026-12-24_001_network.md`

## 目的

NET-002 として、制御プレーンの WebSocket ライブラリを選定し、中央ノード・
実行ノード・クライアントが共有するサーバ／クライアント接続、JSON text
frame の送受信、要求 ID と応答の対応付け、タイムアウト、イベント受信、
接続断・無効メッセージ・タイムアウト時のエラーを `network/transport` に
実装する。loopback 上の自動テストで複数要求の応答対応付けとタイムアウトを
確認し、採用ライブラリと接続仕様を `docs/network/spec.md` に反映する。

## 実装

### 採用ライブラリと依存

- `github.com/coder/websocket` v1.8.17 を採用した。
  - ISC ライセンスで、追加の実行時依存はない。
  - Go 1.26 以降を要求し、本リポジトリの Go バージョンと一致する。
  - コンテキスト対応 API、`http.Handler` との統合、RFC 6455 対応を評価した。
  - 比較候補の `gorilla/websocket` も RFC 6455 対応・追加依存なしだが、
    `coder/websocket` の API とメンテナンス状況、ライセンスを優先した。
- `go.mod` / `go.sum` に `github.com/coder/websocket v1.8.17` を追加した。
- `default.nix` の `vendorHash` を新しい Go module cache の NAR ハッシュ
  （`sha256-NEXcFDNtxxxGVEHgxtxrzKiv80JnHk8/ZdzMxU20MUE=`）へ更新した。
  この環境には Nix がないため `nix build` は未実行だが、既存の module cache
  から旧 `vendorHash` を再現できる手順で新しいハッシュを算出した。

### `network/transport`

- `errors.go`（新規）
  - `ErrDisconnected`（接続断・送受信失敗）、`ErrInvalidMessage`（不正な
    frame / JSON / プロトコル検証失敗・サイズ超過）、`ErrTimeout`（要求
    期限切れ）を定義した。
- `conn.go`（新規）
  - `Conn` で WebSocket 接続ごとの読み取りループ、接続内一意な `id` 採番、
    `replyTo` による pending 要求との対応付け、応答の `ok: false` を
    `*proto.Error` として返す経路を実装した。
  - `Request` / `RequestWithTimeout` / `SendEvent` / `Events` / `Done` / `Err` /
    `Close` を実装した。タイムアウトは `ErrTimeout`（`context.DeadlineExceeded`
    を包含）を返し、遅延応答は破棄して接続を再利用できる。
  - 呼び出し側 context は送信前に検査し、実際の `ws.Write` には渡さない。
    `coder/websocket` は書き込み context のキャンセルで下位ソケットを閉じる
    ため、送信はトランスポート所有の `WriteTimeout` で行い、超過時のみ
    部分フレーム送出の可能性があるものとして接続を閉じる。
  - サーバ・クライアント双方で相手からの要求をハンドラ処理できる。
    未登録ハンドラ・不正な結果・ハンドラ panic は構造化エラー応答へ変換し、
    プロセスを落とさない。
  - イベントは `Conn.Events()` へ到着順に配送する。バッファは有界で、
    満杯時は受信ループを待機させてバックプレッシャーをかけ、イベントを
    落とさない。接続終了時に channel を閉じる。
  - 無効メッセージは `ErrInvalidMessage` で当該接続のみを WebSocket の
    ポリシー違反で閉じ、サーバ・他接続・プロセスを維持する。
  - `Close` は待機中要求を `ErrDisconnected` で解除し、`readLoop` の読み取りを
    キャンセル可能 context に依存させないことで `StatusNormalClosure` の
    クローズハンドシェイクを成立させる。ピア起点切断や再呼び出しでも冪等。
- `server.go`（新規）
  - `Dial` と `Server`（`/v1/control` のみ受け付け、他パスは 404）、
    `ClientOptions` / `ServerOptions`、Origin 検証、受信サイズ上限
    （既定 8 MiB）、`OnConn`、接続追跡、context キャンセル・`Shutdown` による
    待ち受けと全接続の終了を実装した。
- `transport_test.go`（新規）
  - loopback での複数同時要求の応答対応付け（遅い要求と速い要求の順序
    入れ替わりを含む）、24 並列要求、要求タイムアウト後の接続再利用、
    双方向要求、イベント順序・バッファ飽和時のバックプレッシャー・
    channel 終了、最大メッセージ境界、不正 JSON・binary frame・未知種別・
    サイズ超過の接続単位切断とサーバ継続、ハンドラ未登録・不正結果・panic、
    ピア切断時の pending 解除、Close の冪等性と正常クローズハンドシェイク、
    ピア非正常 close、サーバ context 停止・`Shutdown`、Origin 検証、
    `WriteTimeout`、呼び出し側 context キャンセル／期限切れ後の接続維持を
    検証する。

### ドキュメント

- `docs/network/spec.md`
  - 「制御プレーン WebSocket トランスポート（NET-002 で確定）」を追加し、
    採用ライブラリ・ライセンス・ビルド、`ws://<host>:<port>/v1/control`、
    text frame のみ、8 MiB 上限、要求応答・タイムアウト・イベント配送
    （バックプレッシャーと head-of-line blocking）、エラー種別、クローズ
    ハンドシェイク、WriteTimeout 時の切断、replyTo 偽装の既知制約を記録した。
  - 未確定事項から WebSocket ライブラリの行を削除した。
- `docs/tasks/done/2026-12-24_001_network.md`
  - ステータスを NET-002 完了に更新し、NET-002 の状態を追記した。

## テスト

テスト実行はすべて Caster に委譲し、手元ではテストを実行しなかった。

- Caster 1 回目: 不合格。
  - `TestPeerCloseUnblocksPendingRequest` で、ピア起点切断後の
    `Conn.Close()` が `io.EOF` を正常扱いせずエラーを返す問題を指摘された。
  - あわせてイベント用内部キューの無制限増加と、境界・終了処理テストの
    不足を指摘された。
  - 対応: `Close()` で既に閉じた接続・`io.EOF`・`io.ErrUnexpectedEOF` を
    正常扱いにし、無制限キューを廃止して `Events()` の有界バッファ＋
    バックプレッシャー方式へ変更した。イベント飽和・channel 終了・最大
    メッセージ境界・負のタイムアウト・非正常 close のテストを追加した。
- Caster 2 回目: 不合格。
  - B1: 呼び出し側 context のキャンセルが `ws.Write` 経由で接続全体を
    破壊する問題を指摘された。
  - B2: `Close()` が読み取り context のキャンセルでソケットを即時クローズ
    してしまい、クローズハンドシェイクが成立しない問題を指摘された。
  - 対応: 呼び出し側 context は送信前検査のみに使い、実送信はトランスポート
    所有の `WriteTimeout` context に変更した。`readLoop` の読み取りを
    `context.Background()` にし、`Close()` は `terminate` 後に
    `ws.Close(StatusNormalClosure)` を実行してから readLoop の終了を待つ
    順序に変更した。呼び出し側 context キャンセル・Close ハンドシェイク・
    `Shutdown`・Origin・`WriteTimeout` のテストを追加し、仕様に
    バックプレッシャーの head-of-line blocking、WriteTimeout 時の切断、
    replyTo 偽装の既知制約を追記した。
- Caster 3 回目: 合格（PASS）。
  - `gofmt -l ./network/transport` が出力なし。
  - `git diff --check`（未追跡ファイルは `git diff --no-index --check` で補完）
    が成功。
  - `CGO_LDFLAGS=-L/lib go vet ./...` が成功。
  - `CGO_LDFLAGS=-L/lib go test ./network/transport -count=1 -race -v` が
    全 18 テスト（サブテスト含む）成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` が全パッケージ成功。
  - `go test ./network/transport -count=10 -race`、重要テスト `-count=30`、
    `-race -shuffle=on` が成功し、フレーク・データレースなし。
  - `CGO_LDFLAGS=-L/lib go build ./...` と `go mod verify` が成功。
  - Nix がないため `default.nix` の `vendorHash` は Nix ビルドでは未検証。
    非ブロッカーとして、WriteTimeout 時の返却エラー型アサート、書き込み中
    context キャンセル経路、`OriginPatterns` 許可リスト、Shutdown の
    context タイムアウト経路、`protocolError` の close handshake 最大待機の
    仕様化が挙げられた。

## 動作

- loopback 上の WebSocket サーバ・クライアントで、複数同時要求の応答が
  `id` / `replyTo` により正しく対応付く。
- 要求タイムアウトは `ErrTimeout` を返し、遅延応答を破棄して接続を継続
  利用できる。呼び出し側 context の事前キャンセル／期限切れでも接続を
  壊さない。
- イベントは到着順に `Conn.Events()` へ届き、接続終了時に channel が閉じる。
- 不正メッセージは対象接続のみを `ErrInvalidMessage` で切断し、サーバは
  他の接続を受け付け続ける。
- `Close()` は正常クローズハンドシェイクを行い、ピアが
  `StatusNormalClosure` を観測する。ピア起点切断後も冪等に成功する。
- 既存のプラグイン読み込み・JACK・ラッパー挙動には影響しない
  （`network/transport` は `network/proto` と `coder/websocket` に依存する
  新規パッケージ）。

## 残スコープ

- UDP 音声パケットの仕様・コーデックは NET-003。
- 各ノードでの実際の登録・セッション・インスタンス・ストリーム処理は
  NET-006 以降。
- 非ブロッカーの改善余地: WriteTimeout 時の返却エラー型テスト、
  `OriginPatterns` 許可リストと Shutdown timeout のテスト、
  `protocolError` の close handshake 待機時間の仕様化、ピア起点要求
  goroutine 数の上限検討、Nix 環境での `vendorHash` 実ビルド確認。

## 変更ファイル

- `network/transport/errors.go`
- `network/transport/conn.go`
- `network/transport/server.go`
- `network/transport/transport_test.go`
- `go.mod`
- `go.sum`
- `default.nix`
- `docs/network/spec.md`
- `docs/tasks/done/2026-12-24_001_network.md`
- `docs/logs/2026-12-23_003_net-002-websocket-transport.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(network): add shared WebSocket control transport

- add network/transport with coder/websocket server/client, request correlation, timeouts, events, and structured transport errors
- add loopback tests for correlation, timeout, close handshake, invalid messages, shutdown, origin, and write timeout
- document transport library, connection rules, and error semantics in network spec and tasks
- update Go dependencies and Nix vendorHash for coder/websocket
```
