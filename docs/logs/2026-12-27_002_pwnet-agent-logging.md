# pwnet-agent のログ統合

- 日付: 2026-12-27
- ブランチ: `add-logger-support`
- 対応項目: `pwnet-agent` / `network/agent` での共通 `logging` パッケージ利用とログレベル分け
- スコープ: `runtime/pwnet-agent/`、`network/agent/`、`network/config/`、`README.md`、`docs/network/spec.md`、`docs/network/runbook.md`、本ログ
- テスト担当: Caster（subagent）

## 目的

`pwnet-agent` とエージェント実装に共通 `logging` パッケージを使ったロギング機構を
追加し、ログを次の 4 レベルへ分類する。

- `debug`: カタログ構築、接続、hello、ハートビート、イベント受信、
  プラグインホスト操作、要求処理、ストリーム操作などの詳細な動作ログ
- `info`: デーモンへの接続・登録・停止、インスタンス / ストリーム / セッションの
  作成終了などの内部イベント
- `warn`: 不正な要求、プラグインホストの起動失敗や異常終了、要求失敗、
  インスタンス喪失通知の送信失敗、後始末の失敗などの動作上の警告
- `error`: 設定・オプション・カタログエラー、デーモン接続 / hello 登録失敗、
  接続断やハートビート失敗によるエージェント停止などの動作上のエラー

## 実装

### 設定と CLI

- `network/config.AgentConfig` に `Logging logging.Config` を追加し、
  `DefaultAgentConfig` は `logging.DefaultConfig()`（`info`・標準出力）を
  設定する。`Validate` は不正なログレベルを `ErrInvalidConfig` で拒否する。
- `config.ParseAgent` は `logging.ConfigFromEnv` で
  `PLUGWITH_LOG_LEVEL` / `PLUGWITH_LOG_FILE` を読み込み、
  `logging.RegisterFlags` で `-log-level` / `-log-file` を登録する。
  コマンドライン引数が環境変数より優先される。
- `runtime/pwnet-agent` の `runCLIWithOptions` と `Run` は `logging.New` で
  ロガーを作り、`defer logger.Close()` で閉じる。`agent.Options.Logger` が
  注入されている場合はそれを優先する。ログ設定の解析失敗やログファイルを
  開けない場合は stderr へエラーを出し、CLI では終了コード 2 を返す。
- 既存どおり、設定・引数エラーは終了コード 2、接続・登録・ハートビートの
  実行時エラーは終了コード 1 とし、`pwnet-agent: ...` の stderr 出力を維持する。

### エージェントのロガーとレベル分け

- `agent.Options.Logger *logging.Logger` を追加し、未指定時は no-op にした。
  `network/agent/logging.go` に debug / info / warn / error の補助メソッドを
  追加した。
- `agent.Start` は起動設定・カタログ構築・デーモン接続・hello 登録を
  debug と info / error で記録する。接続成功と登録完了は info、接続・登録失敗は
  error にした。
- `monitor` / `Close` / `waitCause` は停止要求や接続クローズを debug、正常停止を
  info、接続断・ハートビート失敗による異常終了を error にし、デーモン接続の
  クローズ失敗を warn にした。`drainEvents` はイベント受信を debug、
  `heartbeatLoop` / `sendHeartbeat` は送信・応答・ループ開始停止を debug、
  ハートビート失敗を warn にした。
- `handleRequest` は受信と完了を debug、組み込み・委譲ハンドラの失敗を warn に
  した。`instance.create` / `instance.destroy` / `session.close` はインスタンス・
  セッションの作成終了を info、選択内容や詳細を debug にした。
- `stream.open` / `stream.start` / `stream.close` は要求内容とプラグインホストへの
  操作を debug、開閉・開始の成功を info、失敗を warn にした。
- `watchInstance` はプラグインホストの予期しない終了と Close 失敗を warn、
  正常停止を debug にした。`shutdownInstances` はアクティブインスタンス停止を
  info、停止失敗を warn、待機詳細を debug にした。`sendLostNotice` は
  インスタンス喪失とイベント送信失敗を warn、送信詳細を debug にした。

### ドキュメント

- `README.md` のネットワーク PoC と `logging` パッケージ節に、`pwnet-agent` の
  ログ設定、既定値、レベル分類を追記した。
- `docs/network/spec.md` のエージェント設定・CLI 節と `docs/network/runbook.md` の
  エージェント起動手順にログフラグ・環境変数・レベル分類を追記した。

## テスト

- `network/config/logging_test.go` に agent 向けのテストを追加し、
  `DefaultAgentConfig` のログ既定値、`Validate` の不正レベル拒否、
  `-log-level` / `-log-file` の環境変数上書き、環境変数由来の設定、
  不正な CLI / 環境変数レベルの拒否を検証した。
- `network/agent/logging_test.go` を追加し、接続・hello 登録・ハートビート・
  イベント受信・要求成功 / 失敗の debug / info / warn 出力、レベルフィルタ、
  設定・接続失敗の error 出力、インスタンス / ストリーム / セッションの
  ライフサイクル info 出力を検証した。
- `runtime/pwnet-agent/logging_test.go` を追加し、CLI の
  `-log-level debug -log-file` でライフサイクルと警告が出力されること、
  不正レベルで終了コード 2 になること、環境変数による error ログのファイル
  出力とレベルフィルタを検証した。
- Caster 1 回目: 合格。変更必須の指摘なし。
  - `gofmt -l network/config network/agent runtime/pwnet-agent logging` 出力なし
  - `git diff --check` 成功
  - `CGO_LDFLAGS=-L/lib go vet ./...` 成功、`go build ./...` 成功
  - `CGO_LDFLAGS=-L/lib go test ./network/config ./network/agent ./runtime/pwnet-agent ./logging -count=1` 成功
  - 同対象の `-race` テスト成功、race なし
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` 全パッケージ成功
  - `CGO_LDFLAGS=-L/lib go test ./network/... ./runtime/pwnet-agent/... -count=1` と `-race` 成功
  - 追加の `-race -count=5`（logging テスト）と `-race -count=3` でフレーク・race なし
  - ビルドした `pwnet-agent` で `-h`、不正 `-log-level`、開けない `-log-file`、
    既定 info / stdout、`PLUGWITH_LOG_LEVEL=debug` + `PLUGWITH_LOG_FILE`、
    環境変数由来の help 既定値を実動作確認
  - 公開 API 互換性、goroutine リーク、データレース、ドキュメント整合に問題なし
- 任意の改善提案（必須ではないため今回は未変更）:
  - `network/agent/instance.go` の一部 debug ログが `stateMu` 保持中に出力される。
    Logger は Supervisor へ再入しないためデッドロック・race はないが、ロック解放後へ
    寄せるとより安全。Caster の検証では問題は検出されなかった。
  - `runtime/pwnet-agent` の開けない `-log-file` と `-log-file ""` 上書きの
    自動テスト、および `docs/network/spec.md` の設定型表・CLI フラグ表への
    追記は未実施（既存 daemon 側の記載と同様）。開けない `-log-file` は
    Caster が手動確認済み。

## 残スコープ

- 実 JACK / X11 サーバや長時間連続運用でのログローテーション・多量出力は
  本タスクと無関係な環境依存機能として対象外。
- 環境変数 `PLUGWITH_LOG_LEVEL` が不正な場合は、CLI で有効な `-log-level` や
  `-h` を指定しても解析前にエラーになる。これは共通 `logging.ConfigFromEnv`
  を使う既存 `pwnet-daemon` / `plugwith-jack-client` と同じ挙動であり、
  今回は変更していない。
- `network/agent/logging.go` の `logEnabled` は現時点で未使用だが、
  `network/daemon/logging.go` と同様に今後の詳細ログ出力判定用に残した。
- 作業ツリーの未追跡の SPEED-001 テストベースライン計測のための一時ファイルは既存の成果物のためコミット対象外。

## 変更ファイル

- `README.md`
- `docs/network/runbook.md`
- `docs/network/spec.md`
- `network/agent/catalog.go`
- `network/agent/instance.go`
- `network/agent/logging.go`（新規）
- `network/agent/logging_test.go`（新規）
- `network/agent/supervisor.go`
- `network/config/config.go`
- `network/config/logging_test.go`
- `network/config/parse.go`
- `runtime/pwnet-agent/main.go`
- `runtime/pwnet-agent/logging_test.go`（新規）
- `docs/logs/2026-12-27_002_pwnet-agent-logging.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(pwnet-agent): add leveled logging

- route pwnet-agent and agent internals through the shared logging package
- add -log-level/-log-file and PLUGWITH_LOG_* configuration with info default
- log connection/registration/lifecycle events at info and details at debug
- log request failures, pluginHost failures, and lost notices as warnings
- log startup, connect, registration, and terminal runtime failures as errors
- add logging tests and document pwnet-agent log settings and levels
```
