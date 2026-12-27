# pwnet-plugin-host のログ統合

- 日付: 2026-12-27
- ブランチ: `add-logger-support`
- 対応項目: `pwnet-plugin-host` / `runtime/pwnet-plugin-host` での共通 `logging` パッケージ利用とログレベル分け
- スコープ: `runtime/pwnet-plugin-host/`、`network/config/`、`README.md`、`docs/network/spec.md`、`docs/network/runbook.md`、本ログ
- テスト担当: Caster（subagent）

## 目的

`pwnet-plugin-host` とプラグインホスト実装に共通 `logging` パッケージを使った
ロギング機構を追加し、ログを次の 4 レベルへ分類する。

- `debug`: 起動設定、ローカル IPC の要求受信と応答書き込み、プラグイン読み込み、
  インスタンス詳細、ストリーム操作、音声パケット処理、受信ループの開始停止と
  処理数などの詳細な動作ログ
- `info`: UDP ソケットのバインド、`ready` 通知、プラグインインスタンスの作成 /
  破棄 / 終了、ストリームの作成 / 開始 / 停止、`shutdown` 要求と停止などの
  内部イベント
- `warn`: 不正・超過したローカル IPC、重複 / 未作成のインスタンス操作、
  ストリーム検証やバインドの失敗、プラグイン読み込み / 終了の失敗、音声パケットの
  破棄・処理 / 送信失敗、受信ループの失敗、後始末の失敗などの動作上の警告
- `error`: 設定 / 起動エラー、UDP バインドや `ready` 通知の失敗、ローカル IPC の
  エンコード / 書き込み / 読み込みやフレーム切り詰めの失敗、`shutdown` 時の
  致命的な終了失敗などの動作上のエラー

## 実装

### 設定と CLI

- `network/config.PluginHostConfig` に `Logging logging.Config` を追加し、
  `DefaultPluginHostConfig` は `logging.DefaultConfig()`（`info`）を設定する。
  `Validate` は不正なログレベルを `ErrInvalidConfig` で拒否する。
- `config.ParsePluginHost` は `logging.ConfigFromEnv` で
  `PLUGWITH_LOG_LEVEL` / `PLUGWITH_LOG_FILE` を読み込み、
  `logging.RegisterFlags` で `-log-level` / `-log-file` を登録する。
  コマンドライン引数が環境変数より優先される。
- `runtime/pwnet-plugin-host.Options` に `Logger *logging.Logger` を追加し、
  未指定時は no-op にした。`runtime/pwnet-plugin-host/logging.go` に
  debug / info / warn / error の補助メソッドを追加した。
- `runCLIWithOptions`（`runCLI` から利用）は `logging.New` でロガーを作り、
  `defer logger.Close()` で閉じる。`Options.Logger` が注入されている場合はそれを
  優先する。ログ設定の解析失敗やログファイルを開けない場合は stderr へエラーを
  出し、CLI では終了コード 2 を返す。
- プラグインホストは stdout をローカル IPC のフレーミングに使うため、既定の
  ログ出力先を標準エラー出力にした（`Config.File` 指定時はファイルへ追記）。
  これにより既定・`debug` のログが IPC の stdout を汚染しない。
- 既存どおり、設定・引数エラーは終了コード 2、実行時エラーは終了コード 1 とし、
  `pwnet-plugin-host: ...` の stderr 出力を維持する。

### ライフサイクル・IPC・音声ストリームのログ

- `Run` は設定解決、`validate` / 入力出力検証、audio codec 初期化、UDP バインド、
  `ready` 通知の作成 / 書き込み失敗を `error`、起動設定と解決済みオプションを
  `debug`、UDP バインドと `ready` を `info` で記録する。
- ローカル IPC ループは要求受信と応答書き込みを `debug`、不正 JSON / 不正
  フレーム / 過大フレーム / 応答メッセージ / `ready` 受信 / 未対応種別を `warn`、
  切り詰めフレーム・読み込みエラー・書き込みエラーを `error` にした。
  EOF 停止と `shutdown` 要求・停止は `info`、`shutdown` 中のストリーム / インスタンス
  終了失敗は `error` にした。
- `createInstance` / `destroyInstance` / `closeInstance` / `closeResources` は
  インスタンス作成・破棄・終了を `info`、読み込み / 終了失敗・拒否・後始末失敗を
  `warn`、読み込み開始や終了開始などの詳細を `debug` にした。
- `openStream` / `startStream` / `closeStreamByID` / `closeStream` / `bindSocket` /
  `closeSocket` はストリームと UDP ソケットの作成・開始・停止を `info`、検証拒否や
  バインド / 停止失敗を `warn`、要求内容や詳細を `debug` にした。
- `pluginHostStream` は受信ループの開始 / 停止と処理数・破棄数を `debug`、
  不正パケットのデコード失敗・プラグイン処理失敗・エンコード失敗・UDP 送信失敗・
  受信ループ失敗を `warn`、成功パケット処理を `debug` にした。通常パケットの
  debug 出力は `logger.Enabled(debug)` でガードし、無効時に引数評価や割り当てを
  増やさないようにした。ロック保持中のログ出力はない。

### ドキュメント

- `README.md` のネットワーク PoC 節と `logging` パッケージ節に、
  `pwnet-plugin-host` のログ設定・既定の標準エラー出力・レベル分類を追記した。
- `docs/network/spec.md` の設定型 / CLI フラグ表とプラグインホスト起動・終了節に、
  `PluginHostConfig.Logging`、`-log-level` / `-log-file`、環境変数、既定の出力先、
  レベル分類を追記した。
- `docs/network/runbook.md` のプラグインホスト CLI 説明にログ設定とレベル分類を
  追記した。

## テスト

- `network/config/logging_test.go` にプラグインホスト向けのテストを追加し、
  `DefaultPluginHostConfig` の既定ログ、`Validate` の不正レベル拒否、
  `-log-level` / `-log-file` の環境変数上書き、環境変数由来の設定、不正な CLI /
  環境変数レベルの拒否を検証した。
- `runtime/pwnet-plugin-host/logging_test.go` を追加し、以下を検証した。
  - debug / info / warn のライフサイクル・要求・インスタンス・ストリームログと
    正常系で error が出ないこと
  - warn レベルでのフィルタと不正メッセージ警告
  - 設定不正・UDP バインド失敗・切り詰めフレームの error ログとフィルタ
  - 音声パケットの処理 debug、破棄 warn、受信ループ停止時の処理数 / 破棄数
  - CLI の既定ログが stderr に出て stdout の IPC フレームを汚染しないこと
  - `-log-file` 出力、不正 `-log-level`、開けないログファイル、環境変数由来の
    error ログファイル出力
- `runtime/pwnet-plugin-host/stream_test.go` のテストセッションヘルパーに
  `Options` を渡せる variant を追加した。
- Caster 1 回目: 不合格。必須修正は
  `runtime/pwnet-plugin-host/logging_test.go:236-237` の
  `fixture.FramesPerPacket` を `uint64` / `uint16` へキャストするコンパイル
  エラー 1 件のみ。CLI 実動作と他パッケージは成功していた。
- 型キャストを修正し、warn 分類のドキュメントに受信ループ失敗を追記した。
- Caster 2 回目: 合格。変更要求なし。
  - `gofmt -l network/config runtime/pwnet-plugin-host logging` 出力なし
  - `git diff --check` 成功
  - `CGO_LDFLAGS=-L/lib go vet ./...` 成功
  - `CGO_LDFLAGS=-L/lib go test ./network/config ./runtime/pwnet-plugin-host ./network/pluginhost ./logging -count=1` 成功
  - 同対象の `-race -count=1` 成功、race なし
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` 全パッケージ成功
  - `CGO_LDFLAGS=-L/lib go test ./runtime/pwnet-plugin-host ./network/pluginhost ./network/agent -count=1` 成功
  - ビルドした `pwnet-plugin-host` で既定 info / stderr、`-log-level debug`、
    `PLUGWITH_LOG_LEVEL` / `PLUGWITH_LOG_FILE`、`-log-level verbose`、開けない
    `-log-file`、不正な環境変数レベル、`-h`、切り詰めフレームを確認
  - ロック保持中のログ出力、オーディオ経路の不要な割り当て、データレース、
    既存 IPC / 終了コード互換性、ドキュメント整合に問題なし

## 残スコープ

- 任意の改善提案として、`network/pluginhost/process.go` の `pluginHostArgs` は
  `PluginHostConfig.Logging` のレベル / ファイルを子プロセス CLI 引数へ伝播して
  いない。環境変数経由のログ設定は子プロセスへ引き継がれ、今回のエージェント経路
  では動作するため未変更とした。
- 作業ツリーの未追跡の SPEED-001 テストベースライン計測のための一時ファイルは既存の成果物のためコミット対象外。

## 変更ファイル

- `README.md`
- `docs/network/runbook.md`
- `docs/network/spec.md`
- `network/config/config.go`
- `network/config/logging_test.go`
- `network/config/parse.go`
- `runtime/pwnet-plugin-host/logging.go`（新規）
- `runtime/pwnet-plugin-host/logging_test.go`（新規）
- `runtime/pwnet-plugin-host/pluginhost.go`
- `runtime/pwnet-plugin-host/stream.go`
- `runtime/pwnet-plugin-host/stream_test.go`
- `docs/logs/2026-12-27_003_pwnet-plugin-host-logging.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(pwnet-plugin-host): add leveled logging

- route pwnet-plugin-host runtime and stream diagnostics through shared logging
- add PluginHostConfig.Logging with -log-level/-log-file and PLUGWITH_LOG_* support
- log lifecycle and internal events at info and detailed request/audio flow at debug
- log recoverable protocol, plugin, stream, packet, and cleanup problems as warnings
- log startup, IPC, and fatal shutdown failures as errors while keeping stdout IPC-only
- add config and runtime logging tests and document pluginHost logging behavior
```
