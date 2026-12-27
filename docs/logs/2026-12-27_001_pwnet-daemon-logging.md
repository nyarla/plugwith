# pwnet-daemon のログ統合

- 日付: 2026-12-27
- ブランチ: `add-logger-support`
- 対応項目: `pwnet-daemon` / `network/daemon` での共通 `logging` パッケージ利用とログレベル分け
- スコープ: `runtime/pwnet-daemon/`、`network/daemon/`、`network/config/`、`README.md`、`docs/network/spec.md`、`docs/network/runbook.md`、本ログ
- テスト担当: Caster（subagent）

## 目的

`pwnet-daemon` とデーモン実装に共通 `logging` パッケージを使ったロギング機構を
追加し、ログを次の 4 レベルへ分類する。

- `debug`: リクエスト受信、ハートビート、イベント送受信、セッション操作の
  前後、シャットダウン処理などの詳細な動作ログ
- `info`: 待ち受け開始・停止、接続受付・切断、ノード登録、セッション /
  インスタンス / 接続の作成・終了、ストリーム開始などの内部イベント
- `warn`: ハートビートタイムアウト、不正な要求、ロールバック、イベント転送
  失敗、ノード異常切断、後始末失敗などの動作上の警告
- `error`: 待ち受け失敗、設定・サーバ起動失敗、サーバ異常終了などの動作上の
  エラー

## 実装

### 設定と CLI

- `network/config.DaemonConfig` に `Logging logging.Config` を追加し、
  `DefaultDaemonConfig` は `logging.DefaultConfig()`（`info`・標準出力）を
  設定する。`Validate` は不正なログレベルを `ErrInvalidConfig` で拒否する。
- `config.ParseDaemon` は `logging.ConfigFromEnv` で
  `PLUGWITH_LOG_LEVEL` / `PLUGWITH_LOG_FILE` を読み込み、
  `logging.RegisterFlags` で `-log-level` / `-log-file` を登録する。
  コマンドライン引数が環境変数より優先される。
- `runtime/pwnet-daemon` の `runCLIWithOptions` と `Run` は `logging.New` で
  ロガーを作り、`defer logger.Close()` で閉じる。`daemon.Options.Logger` が
  注入されている場合はそれを優先する。ログ設定の解析失敗やログファイルを
  開けない場合は stderr へエラーを出し、CLI では終了コード 2 を返す。
- 既存どおり、設定・引数エラーは終了コード 2、待ち受け・実行時エラーは
  終了コード 1 とし、`pwnet-daemon: ...` の stderr 出力を維持する。

### デーモンのロガーとレベル分け

- `daemon.Options.Logger *logging.Logger` を追加し、未指定時は no-op にした。
  `network/daemon/logging.go` に debug / info / warn / error の補助メソッドを
  追加した。
- `daemon.Start` / `Serve` / `initServe` / `runServe` / `Close` で、起動設定の
  debug、待ち受け開始と停止の info、設定・待ち受け失敗とサーバ異常終了の
  error を記録する。停止要求や待機詳細は debug にした。
- `handleConn` は接続受付・切断を info、transport の詳細や正常切断理由を
  debug、異常切断を warn にした。監視ループのハートビートタイムアウトと
  シャットダウン中の接続拒否は warn にした。
- `handleConnRequest` / `handleHello` / `handleHeartbeat` はリクエスト受信と
  完了を debug、ノード登録と切断を info、不正な hello / heartbeat / 未登録
  要求とハンドラ失敗を warn にした。登録時の能力・カタログ・UDP endpoint は
  debug に出力する。
- `session.go` はセッション作成・終了、インスタンス作成・破棄、ストリーム
  開始を info、内部状態変化やクリーンアップ開始を debug、セッション失敗、
  エージェント切断によるインスタンス喪失・ストリーム失敗、後始末失敗、
  イベント転送失敗を warn にした。
- `connection.go` は接続作成・終了を info、ロールバックと best-effort
  クローズ失敗を warn、既に停止済みの接続を debug にした。`Request` /
  `SendEvent` の送受信詳細は debug にした。

### ドキュメント

- `README.md` のネットワーク PoC と `logging` パッケージ節に、`pwnet-daemon`
  のログ設定、既定値、レベル分類を追記した。
- `docs/network/spec.md` のデーモン CLI 節と `docs/network/runbook.md` の
  デーモン起動手順にログフラグ・環境変数・レベル分類を追記した。

## テスト

- `network/config/logging_test.go` を追加し、`-log-level` / `-log-file` の
  環境変数上書き、環境変数由来の設定、不正な CLI / 環境変数レベルの拒否を
  検証した。
- `network/daemon/logging_test.go` を追加し、接続受付・ノード登録・
  ハートビート・不正要求・切断の debug / info / warn 出力、レベルフィルタ、
  待ち受け失敗の error 出力、セッション作成 / インスタンス作成 / セッション
  終了の info 出力を検証した。
- `runtime/pwnet-daemon/logging_test.go` を追加し、CLI の
  `-log-level debug -log-file` でライフサイクルと警告が出力されること、
  不正レベルで終了コード 2 になること、環境変数による error ログのファイル
  出力とレベルフィルタを検証した。
- Caster 1 回目: 合格。変更要求なし。
  - `gofmt -l network/config network/daemon runtime/pwnet-daemon logging` 出力なし
  - `git diff --check` 成功
  - `CGO_LDFLAGS=-L/lib go vet ./...` 成功
  - `CGO_LDFLAGS=-L/lib go test ./network/config ./network/daemon ./runtime/pwnet-daemon ./logging -count=1` 成功
  - 同対象の `-race` テスト成功、race なし
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` 全パッケージ成功
  - `CGO_LDFLAGS=-L/lib go test ./network/... ./runtime/pwnet-daemon/... -count=1` と `-race` 成功
  - ビルドした `pwnet-daemon` で `-h`、既定 stdout、`-log-level` / `-log-file`、
    環境変数と CLI の優先順位、ファイル追記、不正レベル、不正ログファイル、
    SIGINT / SIGTERM 終了コードを実動作確認
  - ロック保持中のログ出力、goroutine リーク、データレース、既存 API 互換性、
    ドキュメントとの不整合なし

## 残スコープ

- 実 JACK / X11 など本タスクと無関係な環境依存機能は対象外。
- 環境変数 `PLUGWITH_LOG_LEVEL` が不正な場合は、CLI で有効な `-log-level` や
  `-h` を指定しても解析前にエラーになる。これは共通 `logging.ConfigFromEnv`
  を使う既存 `plugwith-jack-client` と同じ挙動であり、今回は変更していない。
- `network/daemon/logging.go` の `logEnabled` は現時点で未使用だが、今後の
  詳細ログの出力判定用に残した。
- 作業ツリーの未追跡の SPEED-001 テストベースライン計測のための一時ファイルは既存の成果物のためコミット対象外。

## 変更ファイル

- `README.md`
- `docs/network/runbook.md`
- `docs/network/spec.md`
- `network/config/config.go`
- `network/config/parse.go`
- `network/config/logging_test.go`（新規）
- `network/daemon/connection.go`
- `network/daemon/daemon.go`
- `network/daemon/logging.go`（新規）
- `network/daemon/logging_test.go`（新規）
- `network/daemon/session.go`
- `runtime/pwnet-daemon/main.go`
- `runtime/pwnet-daemon/logging_test.go`（新規）
- `docs/logs/2026-12-27_001_pwnet-daemon-logging.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(pwnet-daemon): add leveled logging

- route pwnet-daemon and daemon internals through the shared logging package
- add -log-level/-log-file and PLUGWITH_LOG_* configuration with info default
- log requests/heartbeats/events at debug and connection/lifecycle events at info
- log protocol, timeout, rollback, and cleanup problems as warnings
- log listen failures and abnormal server termination as errors
- add logging tests and document pwnet-daemon log settings and levels
```
