# plugwith-vst2 のログ統合

- 日付: 2026-12-25
- ブランチ: `add-logger-support`
- 対応項目: `plugwith-vst2` での共通 `logging` パッケージ利用とログレベル分け
- スコープ: `runtime/vst2plugin/`、`runtime/pluginhost/`、`README.md`、本ログ
- テスト担当: Caster（subagent）

## 目的

`plugwith-vst2` の標準 `log` パッケージ出力を共通 `logging` パッケージへ
移行し、ログを次の 4 レベルへ分類する。

- `debug`: VST2 dispatch と内部プラグインホストのコールバックに加え、
  サンプルレート、バッファサイズ、チャンネル数、パラメータ / プログラム数、
  MIDI 入出力イベント数、処理ブロック数、処理精度、latency / tail、
  time info / editor / state 可否を含む詳細なストリーム状態
- `info`: プラグインの読み込み、サンプルレート・バッファサイズ変更、
  activate / deactivate、state 復元、エディタ開閉、終了などのイベント
- `warn`: 設定読み込み失敗、state 復元拒否・失敗、エディタ開始失敗、
  無音処理へのフォールバック、process 失敗など継続可能な問題
- `error`: AEffect 確保失敗、内部プラグインの読み込み・resume 失敗、
  内部 VST3 / CLAP の停止、パニック回収など処理の継続が難しいエラー

VST2 プラグインはコマンドライン引数を受け取れないため、ログ設定は環境変数で
行う。

## 実装

### 設定とロガー（`runtime/vst2plugin/config.go` / `logging.go`）

- `PLUGWITH_VST2_LOG_LEVEL` / `PLUGWITH_VST2_LOG_FILE` を追加し、共通の
  `PLUGWITH_LOG_LEVEL` / `PLUGWITH_LOG_FILE` をフォールバックにした。
  VST2 固有の変数が優先される。
- 既存の `PLUGWITH_VST2_DEBUG` を debug レベルの別名として維持した。
  明示的な `PLUGWITH_VST2_LOG_LEVEL` がある場合はそちらを優先する。
- 不正なレベルや出力ファイルを開けない場合は、既定のロガーへフォールバック
  して `[WARN] cannot configure logging: ...` を stderr へ出力する。
- 既定の出力先は従来どおり stderr、レベルは `info`。ログファイルは追記し、
  プラグインの `close` で閉じる。
- `Plugin` のロガーは leveled logger と旧テスト用の `*log.Logger` の両方を
  受け付けるようにし、既存の内部テスト・フォールバック経路を維持した。
- `wrapperconfig` の設定読み込みエラーは警告レベルへ流した。

### ストリーム状態ログ（`runtime/vst2plugin/streamlog.go`）

- `streamSnapshot` と `streamLogState` を追加した。debug レベルでは起動時、
  state / サンプルレート / バッファサイズ / activate / editor の変更時、
  および 1 秒間隔で詳細なストリーム状態を 1 行で出力する。
- process 経路では `p.mu` 保護下のカウンタ更新だけを行い、スナップショットの
  構築とログ出力は host スレッド側の dispatch 後に限定した。
- プラグインの dispatch と内部プラグインの debug コールバックは debug
  レベルで出力する。

### ライフサイクルとエラー分類（`runtime/vst2plugin/plugin.go` / `bridge.go`）

- 読み込み成功、サンプルレート / バッファサイズ変更、activate / deactivate、
  editor 開閉、state 復元、終了を `info` にした。
- state の復元拒否・失敗、state 保存失敗・サイズ超過、editor 開始失敗、
  process 失敗、inactive 時の無音フォールバック、内部プラグインの close
  失敗を `warn` にした。
- AEffect / editor rectangle の確保失敗、内部プラグインの読み込み失敗、
  resume 失敗、回収した panic を `error` にした。
- パニック回収は `p.mu` を取らずに記録し、ロガー未設定時は stderr の
  一時ロガーへフォールバックする。

### 内部プラグインホストの leveled logging

- `pluginhost.OpenOptions.Log` を追加し、`Log` が指定された場合は
  `*logging.Logger` 経由で出力する。従来の `Logger *log.Logger` も互換の
  ため残した。
- `runtime/pluginhost/logging.go` に `logSink` アダプタを追加し、VST2
  ラッパーから内部 VST2 / VST3 / CLAP のイベントをレベル付きで出力する。
- state 読み込み失敗、再 activate のロールバック、未知の restart flag、
  editor の失敗、routing 変更などを `warn`、内部プラグイン停止を `error`、
  editor / キュー / request の詳細を `debug`、restart 要求などを `info`
  に分類した。
- メインスレッドの panic 回収は `mainThreadPanicError` として識別し、
  `[ERROR] plugin main-thread call panicked: ...` を出力する。通常の失敗は
  `[WARN] plugin main-thread call failed: ...` のままにした。
- XEmbed の debug 判定を leveled logger の debug 有効状態から渡すようにし、
  未使用の `debug` フィールドを整理した。

### テストとドキュメント

- `runtime/vst2plugin/logging_test.go` を追加し、環境変数の優先順位・不正
  レベル・旧 DEBUG 別名・ファイル出力・レベルフィルタ・ストリーム状態の
  全フィールド・実 VST2 フィクスチャでの環境変数経由ログを検証した。
- `runtime/pluginhost/logging_test.go` を追加し、メインスレッド panic が
  `error`、通常の失敗が `warn` になることを検証した。
- `README.md` に VST2 のログ環境変数、レベル分類、共通変数との優先順位を
  追記し、関連する「stderr に出力」の記述をログ出力へ更新した。

## テスト

- Caster 1 回目: 不合格。
  - `gofmt -l`、`git diff --check`、`go vet ./...`、full / short / race
    テスト、c-shared ビルド、環境変数と実フィクスチャの独立確認はすべて成功。
  - 修正必須: `runtime/pluginhost` メインスレッドの panic 回収が `WARN` に
    なっており、README と要件の「panic 回収は `error`」と不一致だった。
  - 改善提案: XEmbed の debug フラグ固定、未使用の `debug` フィールドと
    `logSink.enabled`、streamlog の tail no-op と `latency_known` 未出力。
  - 対応: panic 由来を `mainThreadPanicError` で識別して `Errorf` へ変更し、
    回帰テストを追加。XEmbed debug を logger から判定し、未使用フィールドを
    削除。tail は `tailLocked()` を利用し、`latency_known` を出力・テスト
    対象に追加した。
- Caster 2 回目: 合格。
  - `gofmt -l runtime/vst2plugin runtime/pluginhost logging` 出力なし
  - `git diff --check` 成功
  - `CGO_LDFLAGS=-L/lib go vet ./...` 成功
  - `CGO_LDFLAGS=-L/lib go test ./runtime/vst2plugin ./runtime/pluginhost ./logging -count=1`
    全成功
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` 全パッケージ成功
  - `CGO_LDFLAGS=-L/lib go test -race ./runtime/vst2plugin ./runtime/pluginhost ./logging -count=1`
    成功、race なし
  - `CGO_LDFLAGS=-L/lib go build -buildmode=c-shared -o /tmp/plugwith-vst2-retest.so ./cmd/plugwith-vst2`
    成功
  - 独立 overlay テストで、環境変数の優先順位、旧 DEBUG 別名、不正設定の
    stderr フォールバック、実 VST2 フィクスチャの debug / info / error 出力、
    main-thread panic の `ERROR` と通常失敗の `WARN` を確認した。
  - 変更要求なし。

## 残スコープ

- 実 DAW や実 VST3 / CLAP プラグインの panic を使った結合確認は環境制約に
  より未実施。合成 `Hosted` と実 VST2 フィクスチャで経路を確認した。
- `runtime/vst3plugin` のラッパー本体ログの leveled logging 移行は今回の
  スコープ外。`pluginhost` の `Log` は VST2 ラッパーから利用している。
- 作業ツリーの未追跡の SPEED-001 テストベースライン計測のための一時ファイルは既存の成果物のためコミット対象外。

## 変更ファイル

- `README.md`
- `runtime/pluginhost/editor.go`
- `runtime/pluginhost/inner_clap.go`
- `runtime/pluginhost/inner_vst2.go`
- `runtime/pluginhost/inner_vst3.go`
- `runtime/pluginhost/logging.go`（新規）
- `runtime/pluginhost/logging_test.go`（新規）
- `runtime/pluginhost/mainthread.go`
- `runtime/pluginhost/pluginhost.go`
- `runtime/vst2plugin/bridge.go`
- `runtime/vst2plugin/config.go`
- `runtime/vst2plugin/hosted.go`
- `runtime/vst2plugin/logging.go`（新規）
- `runtime/vst2plugin/logging_test.go`（新規）
- `runtime/vst2plugin/plugin.go`
- `runtime/vst2plugin/streamlog.go`（新規）
- `docs/logs/2026-12-25_010_vst2-wrapper-logging.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(vst2): add leveled logging to plugwith-vst2

- route VST2 wrapper and inner pluginhost logs through logging levels
- add debug stream snapshots and plugin dispatch diagnostics
- log lifecycle events as info and recoverable problems as warn
- log load, resume, inner plugin stop, and panic failures as errors
- support PLUGWITH_VST2_LOG_* with common PLUGWITH_LOG_* fallback
- keep PLUGWITH_VST2_DEBUG as a debug level alias
- add logging regression tests and document the VST2 logging behavior
```
