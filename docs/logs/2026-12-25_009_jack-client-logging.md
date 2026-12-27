# plugwith-jack-client のログ統合

- 日付: 2026-12-25
- ブランチ: `add-logger-support`
- 対応項目: `plugwith-jack-client` での共通 `logging` パッケージ利用とログレベル分け
- スコープ: `runtime/jack/`、`gui/x11/`（JACK クライアントが使う VST2 / VST3 / CLAP エディタ）、`README.md`、本ログ
- テスト担当: Caster（subagent）

## 目的

`plugwith-jack-client` の標準 `log` パッケージや直接の `fmt` 出力を共通
`logging` パッケージへ置き換え、ログを次の 4 レベルへ分類する。

- `debug`: プラグイン呼び出し・ホストコールバックに加え、サンプルレート、
  バッファサイズ、チャンネル数、MIDI イベント数、transport、xrun、CPU
  負荷、ポート一覧を含む詳細なストリーム状態
- `info`: JACK の routing 変更、ポート名変更、自クライアントのポート登録・
  再構成、transport 状態の変化、プラグインの再 activate、起動・終了などの
  イベント
- `warn`: xrun、process 失敗、バッファ拡大、port rescan の未適用、state
  保存失敗、再 activate の継続可能な失敗、X11 エディタの回復可能な問題
- `error`: プラグイン検出・読み込み失敗、JACK 接続失敗、致命的な再 activate
  失敗など、クライアントの実行を継続できないエラー

## 実装

### 設定とエラー出力

- `runtime/jack/run.go` で `logging.ConfigFromEnv` と
  `logging.RegisterFlags` を使い、`PLUGWITH_LOG_LEVEL` / `PLUGWITH_LOG_FILE`
  と `-log-level` / `-log-file` を有効にした。`-debug` は
  `-log-level debug` の別名として扱い、プラグインへの debug コールバックも
  debug レベルで有効になる。
- `Run` が作るロガーを `defer logger.Close()` で閉じ、起動後から実行中の
  致命的エラーを `logger.Error` で出力する。`Main` は同じエラーを二重に
  stderr へ出さないよう `loggedError` で判定する（ログ設定自体の解析失敗など
  ロガー生成前のエラーは従来どおり stderr へ表示）。
- `config.debugEnabled` により、`-debug` または debug レベルのロガーで
  VST2 / VST3 / CLAP のプラグイン debug コールバックと X11 エディタの
  debug ログを有効化する。

### ストリーム状態ログ（`runtime/jack/streamlog.go`）

- `streamSnapshot` と `streamLogState` を追加した。`debug` レベルでは起動時と
  1 秒ごとの service tick で、形式、active / paused / failed、処理精度、
  サンプルレート、JACK / 最大バッファサイズ、容量、直前フレーム数、
  ブロック数、入出力チャンネル数、MIDI 入出力イベント数、transport 状態・
  フレーム・有効ビット・テンポ、xrun 数、CPU 負荷、realtime 可否、ポート
  一覧を 1 行で出力する。
- transport の状態変化は `info` で出力する。debug が無効な場合は
  `streamSnapshot`（ポート一覧コピー、JACK の CPU 負荷問い合わせ、VST3 の
  `IsActive`）を作らず、transport 状態だけを読む軽量経路を通る。
- `runtime/jack/rtlog.go` の lock-free リングにメッセージレベルを追加し、
  process callback からの警告（バッファ拡大・process 失敗）を service tick
  で `[WARN]` として出力する。process callback の割り当て・ロックなしは
  維持した。

### JACK コールバックと runtime のレベル分け

- `configureJACKClientWithLogger` を追加し、共有の JACK クライアント設定で
  xrun、port connect、port registration、port rename コールバックを登録する。
  - port connect: `JACK routing changed: connected/disconnected <src> -> <dst>` を `info`
  - port rename: `JACK port renamed: <old> -> <new>` を `info`
  - port registration: `JACK port registered/unregistered` を `debug`
  - xrun: 回数を数えて `JACK xrun detected (total=N)` を `warn`
- VST2 / VST3 / CLAP の各 runtime を `*logging.Logger` に移行し、Mutex
  保護下でブロック数・MIDI イベント数などの統計を更新するようにした。
  バッファサイズ・サンプルレート変更、port 登録・再構成、restart、latency /
  tail 変更、state 読み込み・保存成功は `info`、parameter rescan などの
  詳細要求は `debug`、未知の restart flag や未適用の port rescan は `warn`
  に分類した。
- VST3 / CLAP の致命的な再 activate / restart 失敗は `fail` で記録して
  run loop を終了させ、`Run` が `error` として出力する。
  `runClientLoop` は context cancel と fatal error が同時に成立しても fatal
  error を優先して返す。
- `saveSessionState` の失敗は `warn`、成功は `info` にした。

### X11 エディタ

- `gui/x11` の VST2 / VST3 / CLAP エディタのロガーを `*logging.Logger` に
  変更し、起動・リサイズ・ウィンドウツリーなどの詳細を `debug`、X11 接続
  ロストやマップ失敗・WM プロパティ設定失敗などの回復可能な問題を `warn`、
  ウィンドウ破棄・クローズ要求・GUI 終了を `info` に分類した。
- `gui/x11/embed.go` はラッパー（`runtime/pluginhost`）からも使われるため、
  今回のスコープ外として標準 `log` のまま残した。

## テスト

- `runtime/jack/logging_test.go` を追加し、以下を検証した。
  - debug ストリーム状態の全フィールド、1 秒間隔の抑制、強制出力、transport
    変化の `info` 出力、レベルによるフィルタ
  - VST2 / VST3 / CLAP 各 runtime のスナップショット
  - JACK port connect / rename / registration / xrun コールバックのレベル
  - state 保存成功・失敗のレベル、client loop の終了ログ
  - `ctx.Done()` と fatal error の競合時に fatal error を返すこと
  - `-debug` の有効判定、`Run` の環境変数設定、`Run` の致命的エラー出力
- `runtime/jack/rtlog_test.go` をレベル付き drain に更新し、レベル保持・
  フィルタ・満杯時 drop・truncate・並行 producer / drain・非割り当てを
  検証した。`runtime/jack/clap_request_test.go` と
  `runtime/jack/vst3_restart_test.go` に実フィクスチャでの `info` / `warn` /
  `debug` 出力と `Run -debug` の結合テストを追加した。
- Caster 1 回目: 合格。ただし推奨として、context cancel 時の fatal error
  取りこぼし、debug 無効時の `streamSnapshot` 常時実行、README のポート
  登録レベルの表現、`Run` の環境変数 / `-debug` 結合テスト不足が挙げられた。
  これらを修正し、回帰テストを追加した。
- Caster 2 回目: 合格。変更要求なし。
  - `gofmt -l runtime/jack gui/x11 logging` 出力なし
  - `git diff --check` 成功
  - `CGO_LDFLAGS=-L/lib go vet ./...` 成功
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` 全パッケージ成功
  - `CGO_LDFLAGS=-L/lib go test ./runtime/jack ./gui/x11 ./logging -count=1`
    成功
  - `CGO_LDFLAGS=-L/lib go test -race ./runtime/jack ./gui/x11 ./logging -count=1`
    成功、race なし
  - `CGO_LDFLAGS=-L/lib go test ./runtime/jack -count=1` 成功
- CLI の手動確認（Caster）: `PLUGWITH_LOG_LEVEL=error` /
  `PLUGWITH_LOG_FILE`、`-log-level` / `-log-file` / `-debug`、不正な
  `-log-level` の挙動を確認した。

## 残スコープ

- 実 JACK サーバと実 X11 サーバを使ったライブの routing / xrun / transport
  変化・GUI 表示は環境制約により未確認。コールバック関数の単体テストと
  コードレビュー、X11 非使用時のコンパイル・vet・既存テストで代替した。
- `gui/x11/embed.go` と `runtime/pluginhost` のラッパー側ロギング、および
  他コマンドへの `logging` 統合は今回のスコープ外。
- 作業ツリーの未追跡の SPEED-001 テストベースライン計測のための一時ファイルは既存の成果物のためコミット対象外。

## 変更ファイル

- `README.md`
- `gui/x11/clap.go`
- `gui/x11/vst2.go`
- `gui/x11/vst3.go`
- `gui/x11/x11_test.go`
- `runtime/jack/clap.go`
- `runtime/jack/clap_request_test.go`
- `runtime/jack/logging_test.go`（新規）
- `runtime/jack/portplan.go`
- `runtime/jack/reactivate_test.go`
- `runtime/jack/rtlog.go`
- `runtime/jack/rtlog_test.go`
- `runtime/jack/run.go`
- `runtime/jack/runtime.go`
- `runtime/jack/runtime_test.go`
- `runtime/jack/streamlog.go`（新規）
- `runtime/jack/vst2.go`
- `runtime/jack/vst3.go`
- `runtime/jack/vst3_restart_test.go`
- `docs/logs/2026-12-25_009_jack-client-logging.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(jack): integrate leveled logging into plugwith-jack-client

- route JACK client logs through logging with debug/info/warn/error levels
- log detailed stream state at debug and JACK routing/lifecycle events at info
- log xruns, process failures, port rescans, and state save failures as warnings
- log unrecoverable startup and runtime failures as errors
- support -log-level/-log-file and PLUGWITH_LOG_* settings with -debug alias
- migrate VST2/VST3/CLAP runtimes and X11 editors to logging.Logger
- add logging tests and document the JACK client log levels
```
