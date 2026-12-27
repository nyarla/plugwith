# X-09 / X-10 ホスト処理の共通抽象化と重複ユーティリティの統合

- 日付: 2026-12-15
- ブランチ: `remaining-tasks`
- 対応項目: `docs/tasks/done/2026-12-27_001_current-tasks.md` X-09 / X-10
- スコープ: `internal/*`、`runtime/jack`、`runtime/pluginhost`、
  `runtime/vst2plugin`、`runtime/vst3plugin`、`format`、`lib/vst2`、
  `docs/tasks/done/2026-12-27_001_current-tasks.md`

## 目的

- **X-09**: VST2 / VST3 / CLAP の JACK runtime とラッパー内アダプタに同じ
  ような処理が並置され、メインスレッド、停止処理、イベント変換、state、
  レイテンシ、再 activate を 3 箇所へ反映する必要があった。特に JACK CLAP と
  `clapHosted` で `stop_processing` の実装が分かれていた。
- **X-10**: `midiMessageLength`、`copyASCII`、`expandHome`、`allocFloats` /
  `allocDoubles`、両ラッパーの `config.go` / `state.go` などが重複し、
  片方だけ修正される余地が残っていた。

## 実装

### 共通ユーティリティ（X-10）

- `internal/midi` を追加した。`MessageLength` は MIDI 1.0 の固定長
  メッセージ長を返し、SysEx 開始 `0xF0` と未定義の `0xF4` / `0xF5` は 0 に
  した。`ClampData` / `IsSysEx` を JACK CLAP / VST3 の MIDI 変換、
  `inner_vst2.midiBytes`、`vst2plugin.parseEvents`、`vst2MIDIBytes` で使う。
  `format/clap`、JACK、pluginhost、VST2 ラッパーにあった重複実装を削除した。
- `internal/ascii` を追加し、VST2 の ASCII バッファ向けに `Copy`（127 超を
  落とす）と `CopyPrintable`（非印字を `_` にする）を提供した。
  `lib/vst2`、`format/vst2`、`runtime/vst2plugin` の重複実装を統合した。
- `internal/pathutil.ExpandHome` を追加し、`format/scan.go`、
  `format/vst2/scan.go`、ラッパー設定の `~` 展開を統一した。
- `internal/audiobuf` を追加し、JACK CLAP / VST3 の `allocFloats` /
  `allocDoubles` とビュー再利用を `AllocFloat32` / `AllocFloat64` /
  `ResizeViews` に統合した。
- `internal/wrapperconfig` を追加し、両ラッパーの環境変数・明示設定ファイル・
  sidecar・`-ldflags -X` 既定値のフィールド単位マージ、設定ファイル解析、
  sidecar 探索を統合した。`pluginhost.Config` は
  `wrapperconfig.Config` の alias にした。
- `internal/wrapperstate` を追加し、両ラッパーの state v1 / v2 の
  エンコード・デコード（長さ付き TLV、CRC32、未知フィールドの読み飛ばし）を
  統合した。パラメータ fallback は `pluginhost.RestoreWrapperParams` に移し、
  ラッパー側は既存テストと内部利用のための薄い互換ラッパーだけにした。
  `runtime/vst2plugin/util.go` は削除した。
- 設定・state の magic、バージョン、フィールド順、上限、エラー文言、優先順位は
  変更前と互換である。

### ホスト処理の共通化（X-09）

- `runtime/pluginhost` の `Hosted` から処理系メソッドを `ProcessHost` と
  して切り出し、`Hosted` に埋め込んだ。
- `runtime/pluginhost/editor.go` の `editorEmbedder` に CLAP / VST3 の
  XEmbed 開始・終了・Pump を統一した。
- `optionalLatency` / `optionalTail` に latency / tail の `uint32` 変換と
  `InfiniteTail` 変換を統一した。
- `convertMIDIEvents` にラッパー入力 MIDI のフレームクランプと空イベント除外を
  統一した。
- `internal/audiostop.Handshake` を追加し、JACK CLAP と `clapHosted` の
  `stop_processing` 待ち合わせを共通化した。完了チャネルを公開してから要求
  フラグを立て、`Complete` がチャネル作成前に走る窓をなくした。
- `internal/reactivate` を追加し、JACK CLAP / VST3 と `clapHosted` /
  `vst3Hosted` の deactivate / activate、旧設定への 1 回だけのロールバック、
  致命的状態への遷移を統一した。JACK では再 activate のエラー文言に
  サンプルレートを含める。
- `runtime/jack/runtime.go` を追加し、次を VST2 / VST3 / CLAP で共有した。
  - ポート登録・解除（VST3 の sidechain 名を含む）と失敗時の後始末
  - JACK クライアント接続と起動エラー
  - process / buffer size / sample rate / shutdown callback の登録と activate
  - sample rate / buffer size の既定値解決
  - session state の読み書きとエラー文脈
  - 起動情報の表示（`Plugin: <name> (<kind>)` を含む）
  - 16ms tick の共通クライアントループ（context / server shutdown /
    editor close / fatal error / tick 処理）
- これにより各形式の runtime にはプラグイン形式固有の作成・activate・process・
  GUI だけが残る。

## テスト

- 新規 `internal/*` テスト:
  - `internal/midi`: 全ステータス種別のメッセージ長、`ClampData`、`IsSysEx`
  - `internal/ascii`: `Copy` / `CopyPrintable` の切り詰め・非印字・NUL 終端
  - `internal/pathutil`: `~` / `~/` / 絶対・相対パス
  - `internal/audiobuf`: チャネル確保・負フレーム・ビュー再利用
  - `internal/audiostop`: 完了待ち、タイムアウト、キャンセル、チャネル公開順序、
    Begin / Complete 並行実行
  - `internal/reactivate`: Activated / RolledBack / Failed、ロールバック失敗、
    設定不変時の非再試行、nil callback
  - `internal/wrapperconfig`: 優先順位、sidecar、明示ファイル、解析エラー
  - `internal/wrapperstate`: VST2 / VST3 ラウンドトリップ、マジック不一致、
    チェックサム、trailing byte、未知フィールド、不正フィールド、上限、
    legacy 形式
- `runtime/jack/runtime_test.go`: session state helper、クライアントループの
  cancel / shutdown / fatal / editor close / service→tick / tick error、
  VST2 / VST3 / CLAP の起動情報出力（kind と Format、重複なし）。
- `runtime/pluginhost/samples_test.go`: latency / tail の nil・0・有限・
  `UINT32_MAX` 変換。
- `runtime/pluginhost/reactivate_test.go`: 再 activate ロールバックと
  失敗時設定復元。
- 既存の wrapper state / config テスト、`format/clap`、`lib/vst2`、
  JACK MIDI、pluginhost / JACK の既存テストを維持した。

### Caster による独立検証

- 1 回目: 不合格。
  - `printSessionInfo` が kind を出さず VST2 / VST3 の起動情報が退行し、
    CLAP は残存行で `Plugin:` が二重出力になっていた。
  - `audiostop.Handshake.Begin` がチャネル作成前に要求フラグを立てており、
    `Complete` と競合すると最大 500ms の待ちと `stop_processing` 二重呼び出しの
    窓があった。
  - JACK の再 activate ロールバック重複、import グループ、未使用ヘルパー、
    テスト不足の指摘。
- 対応: 起動情報に kind を渡して重複行を削除し出力テストを追加。
  `Handshake.Begin` をチャネル作成→フラグ設定の順に修正して順序・並行テストを
  追加。`internal/reactivate` を導入して JACK の重複も統合。未使用ヘルパーと
  import を整理し、追加テストを実施。
- 2 回目: 合格。`-count=1` / `-short` / `-race -count=1` / `go vet` /
  `gofmt` / 4 種ビルド成功。変更パッケージの `-race -count=3` は
  HEAD でも再現する既存フレーク（`runtime/pluginhost` 2 件、
  `lib/vst2` の非冪等テスト 1 件）を除いて成功。
- 3 回目: 合格。非ブロッカーの未使用パススルー・JACK エラー文言・
  `Fail` nil ガード・CLAP 起動情報テストを整理した後も同コマンドが成功。
  残指摘は `unquote` の未使用残存と本ログの未作成のみで、動作影響なし。
- 対応: `unquote` を両ラッパーから削除し、本ログを作成。
- 4 回目: 合格。最終作業ツリーで `go test ./... -count=1`（27 パッケージ、
  PASS 1293）、`-short`、`-race -count=1`、`go vet`、`gofmt -l`、
  4 種ビルドがすべて成功。既知の既存フレークを除く `-race -count=3` も成功。
  新規・変更テストの `-race -count=10` と
  `internal/reactivate` の `-race -count=3` を確認。

## 動作

- JACK の起動情報は VST2 / VST3 / CLAP 共通の関数で出力し、
  `Plugin: <name> (<kind>)` を 1 回だけ表示する。CLAP / VST3 は `Format:` 行も
  表示する。
- CLAP の `stop_processing` は JACK / ラッパーとも同じハンドシェイクを使い、
  音声スレッドが先に完了して待ち合わせがタイムアウトする競合窓がない。
- サンプルレート変更時の再 activate は、新旧設定の比較と 1 回だけのロールバックを
  JACK / ラッパーで共有する。
- MIDI 1.0 の固定長メッセージ長は全ランタイムで同じ値を返す。SysEx は呼び出し側で
  扱い、0xF0 / 0xF4 / 0xF5 を固定長 MIDI イベントとして扱わない。
- ラッパー state と設定の外部形式・優先順位は従来と変わらない。

## 残スコープ

- 実 JACK サーバでのポート登録・callback 設定・起動情報表示の実行確認、
  実 X11 サーバ / 実 DAW での XEmbed・stop_processing・restart の結合確認は
  未実施。テストはユニットテストと既存のネイティブフィクスチャまで。
- `runtime/pluginhost/editor.go` の `parent == 0` 早期 return と `Close` の
  二重呼び出しを直接検証する単体テストはない。
- 既存の非冪等・タイミング依存テスト:
  `lib/vst2.TestPluginLifecycleAndMetadata` は `-count` 反復でグローバル
  カウンタが累積し、`runtime/pluginhost` の
  `TestCLAPQueueParamValueDoesNotEnterParams` /
  `TestMainThreadHostedDeferredRingReportsLatestValue` はサービス tick と
  競合し得る。いずれも HEAD で再現する既存問題で、今回は修正していない。
- `internal/reactivate.Plan` は `Deactivate` / `Fail` / `Logf` を nil 許容だが、
  `SetSettings` / `Activate` は呼び出し元が必ず渡す契約である。
- X-25（不明カテゴリを Effect にしない）は今回のスコープ外で未修正のまま。

## 変更ファイル

- `internal/ascii/ascii.go`, `internal/ascii/ascii_test.go`
- `internal/audiobuf/buffer.go`, `internal/audiobuf/buffer_test.go`
- `internal/audiostop/handshake.go`, `internal/audiostop/handshake_test.go`
- `internal/midi/midi.go`, `internal/midi/midi_test.go`
- `internal/pathutil/path.go`, `internal/pathutil/path_test.go`
- `internal/reactivate/reactivate.go`, `internal/reactivate/reactivate_test.go`
- `internal/wrapperconfig/config.go`, `internal/wrapperconfig/config_test.go`
- `internal/wrapperstate/state.go`, `internal/wrapperstate/state_test.go`
- `runtime/jack/clap.go`
- `runtime/jack/runtime.go`, `runtime/jack/runtime_test.go`
- `runtime/jack/vst2.go`, `runtime/jack/vst2_midi.go`
- `runtime/jack/vst2_runtime_test.go`, `runtime/jack/vst2_test.go`
- `runtime/jack/vst3.go`
- `runtime/pluginhost/editor.go`
- `runtime/pluginhost/inner_clap.go`
- `runtime/pluginhost/inner_vst2.go`
- `runtime/pluginhost/inner_vst3.go`
- `runtime/pluginhost/pluginhost.go`
- `runtime/pluginhost/reactivate.go`, `runtime/pluginhost/reactivate_test.go`
- `runtime/pluginhost/samples.go`, `runtime/pluginhost/samples_test.go`
- `runtime/pluginhost/state.go`
- `runtime/vst2plugin/config.go`
- `runtime/vst2plugin/hosted.go`
- `runtime/vst2plugin/plugin.go`
- `runtime/vst2plugin/state.go`
- `runtime/vst2plugin/util.go`（削除）
- `runtime/vst3plugin/config.go`
- `runtime/vst3plugin/state.go`
- `format/clap/events.go`, `format/clap/events_test.go`
- `format/scan.go`
- `format/vst2/host.go`, `format/vst2/scan.go`
- `lib/vst2/ascii.go`, `lib/vst2/ascii_test.go`, `lib/vst2/plugin.go`
- `docs/tasks/done/2026-12-27_001_current-tasks.md`
- `docs/logs/2026-12-15_001_x-09-x-10-host-abstraction-utilities.md`（本ファイル）

## コミット

本ログを含むコミット:

```
refactor(runtime): unify host abstractions and shared utilities

- add shared internal packages for MIDI, ASCII, audio buffers, stop handshakes, reactivation, wrapper config and state
- consolidate JACK client setup, state I/O, startup output and run loop across VST2, VST3 and CLAP
- share pluginhost editor embedding, latency/tail, MIDI conversion and the ProcessHost interface
- update X-09/X-10 task docs and add the work log
```
