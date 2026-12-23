# NET-006 ワーカープロセス骨格とローカル制御 IPC

- 日付: 2026-12-23
- ブランチ: `network-poc-006`
- 対応項目: `docs/tasks/network.md` NET-006
- スコープ: `cmd/plugwith-net-worker`、`network/worker`、`docs/network/spec.md`、`docs/tasks/network.md`

## 目的

NET-006 として、実行ノードのスーパーバイザから独立して起動・制御・終了
できるワーカープロセスの土台を作る。ワーカー実行ファイルと、stdin / stdout
パイプ上のフレーム化 JSON によるローカル制御 IPC を実装し、起動完了通知、
制御コマンド処理、終了要求、不正メッセージのエラー返却、異常終了の検知と
プロセス回収を、プラグインをロードしない状態でも単体・結合テストで確認
できるようにする。

## 実装

### `cmd/plugwith-net-worker`

- `main.go`（新規）
  - `network/worker.RunCLI` を呼び出すワーカー実行ファイルを追加した。
  - `config.ParseWorker` で NET-004 のワーカー設定フラグを解析・検証する。
    `-h` / `--help` は終了コード `0`、設定・引数エラーは stderr 出力で
    終了コード `2`、実行時エラーは終了コード `1` とする。

### `network/worker`

- `frame.go`（新規）
  - LF 終端の 1 行 1 フレーム JSON を読み書きする `FrameReader` /
    `FrameWriter` を追加した。既定の上限は `DefaultMaxFrameBytes`（64 KiB、
    末尾 LF を除き CRLF の CR は含む）。CRLF は受理して CR を取り除く。
  - 上限超過フレームは行末まで読み捨てて `ErrFrameTooLarge` を返し、次の
    フレーム読み取りを継続できる。切り詰め EOF は `ErrTruncatedFrame`、
    生の CR / LF を含む書き込みは `ErrInvalidFrame` とする。
  - `FrameWriter` は mutex で複数 goroutine からのフレーム書き込みを直列化し、
    1 フレームごとにフラッシュする。
- `protocol.go`（新規）
  - ローカル IPC のエンベロープ（`v` / `type` / `id` / `replyTo` / `ok` /
    `payload` / `result` / `error`）とメッセージ型 `ready` / `ping` /
    `shutdown` / `error` を定義した。エラーは `network/proto` の
    `*proto.Error` と固定コードを共有する。
  - `Ready{PID}`、`Ping`、`PingResult{PID}`、`Shutdown{Reason}`、
    `ShutdownResult{State: "stopped"}` と、要求・通知・成功応答・エラー応答・
    エラー通知のコンストラクタを追加した。
  - `Decode` / `Encode` / `Validate` で必須フィールド、型、明示的 `null`、
    応答フィールドの整合、未知フィールド無視（再エンコード時は保持しない）を
    検証し、不正入力をパニックさせず `invalid_message` /
    `unsupported_version` / `unsupported_message` の構造化エラーへ変換する。
- `worker.go`（新規）
  - `Run` で設定検証後に `ready` 通知（PID 入り、ID は `worker-<連番>`）を
    書き出し、stdin から要求を読む制御ループを実装した。
  - `ping` に PID 付き成功応答、`shutdown` に `state: "stopped"` の成功応答を
    返してフラッシュ後に終了コード `0` で終了する。stdin の EOF も正常終了
    として扱う。
  - 不正 JSON、未知種別、不正ペイロード、応答方向のメッセージ、上限超過、
    `ready` の要求受信などには `error` 応答/通知を返してループを継続する。
    要求 ID を復元できる場合は `replyTo` に設定する。部分フレームのまま EOF
    の場合はエラー通知を書いて `ErrTruncatedFrame` を返して終了する。
- `process.go`（新規）
  - スーパーバイザ側の `StartProcess` と `Process` を追加した。
    `config.WorkerConfig` からワーカー CLI 引数を組み立て、stdin / stdout
    パイプ付きの別プロセスとして起動し、`ready` 通知を待つ。起動タイムアウトは
    `ErrTimeout` とする。
  - `Request` は `id` / `replyTo` で応答を対応付け、呼び出し側 context に
    期限がなければ既定 5 秒でタイムアウトする。`ok: false` は
    `*proto.Error` として返す。`Ping` / `Shutdown` の型付きヘルパーを追加した。
  - 早期終了・シグナル終了などの想定外の終了は `ErrProcessExited` として
    終了状態と stderr 末尾 64 KiB を含めて返し、待機中の要求も同じエラーで
    解除する。正常終了時に残っていた待機要求も `ErrProcessExited` で解除する。
  - `Shutdown` は成功応答とプロセス終了を待ち、タイムアウト時は kill して
    回収する。`Close` は stdin を閉じて EOF 終了を待ち、タイムアウト時は
    kill して回収する冪等な後始末を提供する。`Kill` / `Wait` / `Done` /
    `Err` / `PID` / `Ready` / `AsyncError` を公開した。
- テスト（新規）
  - `protocol_test.go`: 全メッセージ種別の round-trip、未知フィールド無視、
    表駆動の不正 JSON・バージョン・種別・欠落・型不一致・明示的 `null`・
    矛盾応答・未知エラーコード検証、コンストラクタ検証、フレームの CRLF /
    上限 / 切り詰め / 書き込み拒否 / 並行書き込みを検証した。
  - `worker_test.go`: in-memory の起動→ping→複数不正入力→shutdown の
    ライフサイクル、EOF、上限超過後の復帰、切り詰め EOF、不正設定、
    `RunCLI` の終了コードと stdout / stderr を検証した。
  - `process_test.go`: `go build` した実ワーカーバイナリを別プロセスで起動し、
    `StartProcess`→`ready`→`ping`→`shutdown`→PID 消滅を検証した。stdin EOF
    による `Close`、起動失敗時の stderr 付き `ErrProcessExited`、kill 後の
    `Wait` / `Close`、要求タイムアウトと強制回収、起動タイムアウト、garbage
    stdout、即時 exit 0、実行ファイル不在、16 並列 ping、生のパイプで不正
    フレーム後も継続して正常終了することを検証した。

### ドキュメント

- `docs/network/spec.md`
  - 「ワーカープロセスとローカル制御 IPC（NET-006 で確定）」を追加し、
    stdin / stdout の 1 行 1 フレーム JSON、64 KiB 上限と CRLF / 上限超過の
    扱い、エンベロープとエラーコード、`ready` / `ping` / `shutdown` /
    `error` の方向と payload / result、CLI 終了コード、EOF / 異常終了 /
    タイムアウト / `Close` / `Shutdown` の振る舞いを記載した。
  - 未確定事項の前置きに NET-006 確定済みを追記した。
- `docs/tasks/network.md`
  - ステータスを NET-001〜NET-006 完了に更新し、NET-006 に完了状態を追記した。

## テスト

テスト実行はすべて Caster に委譲し、手元ではテストを実行しなかった。

- Caster 1 回目: 不合格（FAIL）。
  - 必須指摘 1: `Message.Validate()` が `validatePayload` / `validateResult` /
    `validateError` の戻り値 `*proto.Error`（nil の場合も型付き nil）をそのまま
    `error` として返しており、成功時も非 nil エラーになっていた。その結果
    `Encode` / `Decode` / コンストラクタ / `Run` / `StartProcess` が失敗し、
    13 テストが失敗していた。
  - 必須指摘 2: `TestWorkerRunOversizedFrameRecovers` は読み書き共通の
    `MaxFrameBytes: 128` に対しエラー応答フレームが 130 バイトとなり、上限超過
    エラー応答自体を書けず `ErrFrameTooLarge` で終了していた。
  - 非ブロッカーとして、CRLF の上限計算の仕様明確化、待機要求の終了時解除の
    仕様明記、起動タイムアウト・garbage stdout・即時 exit 0・実行ファイル
    不在・並列 ping などのテスト補強提案があった。
  - 対応: `Validate()` の成功経路を明示的な `return nil` に修正した。
    上限超過テストを `MaxFrameBytes: 256` / 512 バイトのゴミ行へ変更し、
    仕様に CRLF の上限計算と「エラー応答を書ける上限が必要」を追記した。
    CRLF 境界、`StartTimeout`、garbage stdout、即時 exit 0、実行ファイル不在、
    16 並列 ping のテストを追加し、終了時に待機要求を `ErrProcessExited` で
    解除する旨を仕様へ追記した。
- Caster 2 回目: 合格（PASS）。修正必須の指摘なし。
  - `gofmt -l network/worker cmd/plugwith-net-worker` 出力なし、
    `git diff --check` 成功、未追跡ファイルの行末空白なし、
    `CGO_LDFLAGS=-L/lib go vet ./...` 成功、ワーカービルド成功。
  - `go test ./network/worker -v -count=1` がトップレベル 25 テスト
    （サブテスト含む）すべて成功。`-count=20`、`-race -count=5`、
    `-race -count=10` もすべて成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`、
    `go test ./... -count=1`、`go test -race ./... -count=1`、
    `go test ./network/... -count=1` がすべて成功。
  - 手動 CLI 確認で CRLF の ping / shutdown 正常終了、部分フレーム EOF の
    error 通知と終了コード 1、`--help` 終了コード 0、未知フラグ終了コード 2
    を確認した。
  - 一時モジュールからの実測で、待機中要求の kill / 正常 exit 0 による
    即時 `ErrProcessExited` 解除、`ok:false` 応答の `*proto.Error` 化、
    ready 後の非同期エラー通知、実ワーカーの lifecycle を確認した。
  - 非ブロッカーの改善余地として、呼び出し側 deadline がある場合の
    `StartTimeout` / `ShutdownTimeout` の扱いの明確化、ready 後のプロトコル
    違反の表面化、待機中要求の終了解除・`ok:false` 応答・CLI 直接実行の
    自動テスト追加、64 KiB 付近の境界テスト、ID 形式アサーション、
    不正 UTF-8 / 重複 JSON キーの仕様化が挙げられた。

## 動作

- `StartProcess` でワーカーを別プロセスとして起動すると、設定検証後に
  `ready`（PID 入り）が返り、`Ping` で疎通確認、`Shutdown` または stdin EOF で
  正常終了し、プロセスが回収される。
- 不正なローカル IPC メッセージ、未知種別、不正バージョン、不正ペイロード、
  上限超過フレームに対して構造化エラーを返し、ワーカーはハング・残留せず
  制御ループを継続できる。`shutdown` 後は成功応答を返して終了する。
- ワーカーの早期終了・クラッシュ・シグナル終了は `ErrProcessExited` として
  終了状態と stderr を伴って返り、待機中の要求もハングせず解除される。
  要求・起動・終了のタイムアウトと `Close` の強制回収で残留プロセスを
  残さない。
- 既存のプラグイン読み込み・JACK・ラッパー・制御プレーン挙動には影響しない
  （`network/worker` は新規パッケージ、`cmd/plugwith-net-worker` は新規
  実行ファイルで、既存コードは変更していない）。

## 残スコープ

- ワーカーでの CLAP `gain` のロードと音声処理は NET-007。
- ワーカーの UDP ソケット・音声ストリームは NET-008。
- 実行ノードのワーカー起動監視とローカル IPC 中継は NET-010。
- 非ブロッカーの改善余地: deadline 指定時の `StartTimeout` /
  `ShutdownTimeout` の上限扱い、ready 後のプロトコル違反の `Err()` / 待機
  要求への反映、待機中要求の終了解除と `ok:false` 応答の自動テスト、
  64 KiB 付近のフレーム境界テスト、ID 形式のアサーション、不正 UTF-8 /
  重複 JSON キーの扱いの仕様化。

## 変更ファイル

- `cmd/plugwith-net-worker/main.go`
- `network/worker/frame.go`
- `network/worker/protocol.go`
- `network/worker/worker.go`
- `network/worker/process.go`
- `network/worker/worker_test.go`
- `network/worker/protocol_test.go`
- `network/worker/process_test.go`
- `docs/network/spec.md`
- `docs/tasks/network.md`
- `docs/logs/2026-12-23_net-006-worker-ipc.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(network): add worker process skeleton and local IPC

- add cmd/plugwith-net-worker and network/worker framed JSON stdio IPC
- add ready, ping, shutdown, structured error handling, and process supervisor helper with timeouts and cleanup
- add protocol, frame, worker, process, and integration tests
- document worker IPC contract in network spec and mark NET-006 complete
- add NET-006 work log
```
