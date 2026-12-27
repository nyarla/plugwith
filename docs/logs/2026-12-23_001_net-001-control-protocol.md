# NET-001 制御プレーンの JSON メッセージ型とエンベロープ

- 日付: 2026-12-23
- ブランチ: `network-poc-001`
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-001
- スコープ: `network/proto`、`docs/network/spec.md`、`docs/tasks/done/2026-12-24_001_network.md`

## 目的

NET-001 として、中央ノード・実行ノード・クライアントが共有する制御プレーンの
JSON エンベロープ、メッセージ型、検証規則、構造化エラーを `network/proto` に
定義する。PoC で使う制御メッセージをすべて Go の型で表現し、JSON の
round-trip、入力検証、不正入力をプロセスを落とさずエラーへ変換する経路を
単体テストで確認する。

## 実装

### `network/proto`

- `protocol.go`（新規）
  - プロトコルバージョン `1`、全メッセージ種別（`hello` / `welcome`、
    `heartbeat` / `heartbeat.ack`、`error`、`session.*`、`instance.*`、
    `connection.*`、`stream.*`、`event.*`）、ロール・形式・メディア・状態の
    列挙型、固定エラーコードを定義した。
  - `Error` を `code` / `message` の構造化エラーとして定義し、`error` を
    実装した。`AsError` でデコード・検証エラーから構造化エラーを取り出せる。
- `payloads.go`（新規）
  - PoC の要求・成功結果・イベントのペイロード型（`Hello`、`Welcome`、
    `Heartbeat`、`HeartbeatAck`、`SessionCreate`、`SessionCreated`、
    `SessionClose`、`SessionClosed`、`InstanceCreate`、`InstanceInfo`、
    `InstanceDestroy`、`InstanceDestroyed`、`ConnectionCreate`、
    `ConnectionInfo`、`ConnectionRemove`、`ConnectionRemoved`、`StreamOpen`、
    `StreamOpenResult`、`StreamStart`、`StreamStartResult`、`StreamClose`、
    `StreamCloseResult`、`EventInstanceLost`、`EventStreamState`、
    `EventParamChanged`）と周辺型（`UDPEndpoint`、`CatalogEntry`、
    `Environment`、`AudioPorts`、`PluginSelection`、`InstanceTarget`、
    `EndpointRef`）を追加した。
  - 必須フィールド、正のサンプルレート・チャンネル・フレーム数・ポート、
    列挙値、非負カウンタ、有限値などの検証を各型に実装した。
- `message.go`（新規）
  - 共通エンベロープ（`v`、`type`、`id`、`replyTo`、`sessionId`、`ok`、
    `payload`、`result`、`error`）を `Message` の JSON 表現として実装し、
    `Decode` / `Encode` / `Validate` / `NewRequest` / `NewEvent` /
    `NewSuccessResponse` / `NewErrorResponse` を追加した。
  - 要求・イベントと応答の排他関係、`ok: true` と `result`、`ok: false` と
    `error` の整合、応答での `payload` 禁止、応答専用の `welcome` /
    `heartbeat.ack`、セッション必須種別の `sessionId` を検証する。
  - 不正な JSON、オブジェクト以外、型不一致、バージョン不一致、未知種別、
    必須フィールド欠落、ペイロード・結果型の不一致を、パニックさせず
    `invalid_message` / `unsupported_version` / `unsupported_message` の
    構造化エラーへ変換する。
  - 未知フィールドはエンベロープ・ペイロード・結果・エラーの各階層で無視し、
    再エンコード時は保持しない。
- `proto_test.go`（新規）
  - 全メッセージ種別の要求・成功応答・失敗応答・イベントの JSON round-trip
    （`Encode` / `Decode` と `json.Marshal` / `json.Unmarshal` の両経路）を検証した。
  - エンベロープの JSON フィールド、未知フィールドの無視、不正 JSON・
    バージョン・未知種別・必須フィールド欠落・矛盾した応答フィールド・
    不正なペイロード/結果を表形式で検証した。
  - コンストラクタの検証、型不一致、NaN、不正メッセージからエラー応答への
    変換、型ヘルパーを検証した。
  - `FuzzDecode` を追加し、任意入力を構造化エラーまたは検証済みメッセージへ
    変換できることを確認できるようにした。

### ドキュメント

- `docs/network/spec.md`
  - 制御プレーンの共通エンベロープ、メッセージ種別と型、検証規則、未知
    フィールドの扱い、固定エラーコードを「制御プレーン PoC メッセージ仕様」に追記した。
  - 未確定事項の節に、エンベロープ・メッセージ型・検証規則は NET-001 で
    確定済みであることを追記した。
- `docs/tasks/done/2026-12-24_001_network.md`
  - ステータスを NET-001 完了に更新し、NET-001 の状態を追記した。

## テスト

- Caster による独立検証:
  - 1 回目: 不合格。`StreamState` 定数 `StreamStarted` と `stream.start` の
    成功結果型 `StreamStarted` が同名で `network/proto` がコンパイル不能に
    なっていた。あわせて `docs/network/spec.md` の新節が `入出力` 表の途中に
    挿入されて表が分断されていたこと、`docs/tasks/done/2026-12-24_001_network.md` の完了日と
    作業ログの日付不一致、作業ログの検証結果未記載を指摘された。
  - 対応: ストリーム結果型を `StreamOpenResult` / `StreamStartResult` /
    `StreamCloseResult` に改名し、`Encode(nil)` と明示的な `null` の
    `ok` / `replyTo` / `error` を拒否するよう検証を強化した。仕様書の節配置と
    日付を修正し、境界値・null・`Encode(nil)` のテストを追加した。
  - 2 回目: 合格（PASS）。前回の必須指摘 4 件と非ブロッカー対応がすべて
    解消していることを確認した。
    - `gofmt -l ./network/proto`、`git diff --check`、`go vet ./...` が成功。
    - `go test ./network/proto -count=1 -race` が成功（サブテスト含む 134 件、
      カバレッジ 83.6%）。
    - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` が全 27 パッケージ成功。
    - `go test ./network/proto -run FuzzDecode -v -count=1` のシード 9 件が成功。
    - `FuzzDecode` を 20 秒実行して約 160 万 exec がクラッシュ・ハングなしで完了。
    - 境界値（port/sampleRate/streamId/channels の上限・超過、`null` フィールド、
      `Encode(nil)`、`v` の非整数表記）を実測し、パニックせず構造化エラーまたは
      受理として扱われることを確認した。
    - 非ブロッカーとして、port/sampleRate の最大値受理側の対称テスト不足、
      nil レシーバ防御分岐の未カバー、重複 JSON キーの last-wins、
      `v: 1.0` が `invalid_message` になる点の確認が挙げられた。
- テスト実行は Caster に委譲し、手元ではテストを実行しなかった。

## 動作

- 有効な PoC 制御メッセージは JSON へエンコードし、デコード後に同じ型付き
  構造へ復元できる。
- 未知フィールドを含むメッセージは受理される。
- 不正メッセージはプロセスを落とさず、エラーコード付きの構造化エラーとして
  呼び出し側へ返り、エラー応答へ変換できる。
- 既存のプラグイン読み込み・JACK・ラッパー挙動には影響しない（`network/proto`
  は標準ライブラリのみに依存する新規パッケージ）。

## 残スコープ

- WebSocket トランスポート、要求応答の対応付け、タイムアウトは NET-002。
- UDP 音声パケットの仕様・コーデックは NET-003。
- 各ノードでの実際のメッセージ処理・状態遷移は NET-006 以降。
- 非ブロッカーの改善余地: port/sampleRate の最大値受理側の境界テスト追加、
  nil レシーバ防御分岐の明示、重複 JSON キーの扱いと `v: 1.0` のエラーコードの
  仕様確認。

## 変更ファイル

- `network/proto/protocol.go`
- `network/proto/payloads.go`
- `network/proto/message.go`
- `network/proto/proto_test.go`
- `docs/network/spec.md`
- `docs/tasks/done/2026-12-24_001_network.md`
- `docs/logs/2026-12-23_001_net-001-control-protocol.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(network): add control-plane JSON message protocol

- add network/proto envelope, typed PoC messages, validation, and structured errors
- add round-trip, validation, boundary, and fuzz tests
- document settled control message rules in network spec and work log
```
