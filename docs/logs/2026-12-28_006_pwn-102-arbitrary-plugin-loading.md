# PWN-102 プラグインホストの任意プラグイン読み込み

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-102
- スコープ: `runtime/pwnet-plugin-host`、`runtime/pluginhost`、`format/clap`、既存 PoC ゴールデン維持のための `network/config` / `network/agent` / `network/daemon` / `network/ctl` / `runtime/pwnetctl`、`docs/`、本ログ
- テスト担当: Caster（subagent）

## 目的

プラグインホストから `gain` フィクスチャ固有の処理を除去し、VST2 / VST3 / CLAP の
任意プラグインを設定またはローカル IPC の選択で 1 つ読み込めるようにした。
実プラグインの入力・出力チャネル数（非対称・0 チャネル方向を含む）と MIDI
ポートを保持し、読み込み・activate・ID 選択の失敗を構造化エラーへ変換して
リソースとプロセスを残さないことを確認した。

## 変更内容

### プラグインホストの任意プラグイン読み込み

- `runtime/pwnet-plugin-host/plugin.go` から Gain ID `1` の探索、`-6 dB`
  初期値設定、2 in / 2 out 固定検査を削除した。
- `NewPluginInstance` は `pluginhost.Config{Plugin: cfg.PluginPath, PluginID: cfg.PluginID}`
  と `OpenOptions{SampleRate, BlockSize, MaxBlockFrames}` を `pluginhost.Open` に渡す。
  形式判定は `format.Detect` / `pluginhost.Open` に委譲した。
- `Describe()` の実入力・出力チャネル数を保持し、`ProcessFloat` は入力・出力を
  独立に検証する。0 チャネル方向では空スライスを受け付け、非対称チャネル数では
  実チャネル数と異なるバッファを `ErrInvalidAudioBuffer` で拒否する。
- `Resume()` の前後で `EditorIdle` を呼び、activate 中の restart / rescan 要求を
  返却前に drain する汎用ライフサイクル処理として維持した。
- 読み込み・activate 失敗時の `closeWithError` 経路を維持し、CLAP entry / VST3
  モジュールが Close されることを entry trace で確認した。

### プラグイン ID 選択の厳密化

- `format/clap.OpenOptions` に `RequirePluginID` を追加し、複数のプラグインを
  含む CLAP モジュールで ID 未指定を `ErrMultiplePlugins` として拒否できるように
  した。単一プラグインのモジュールは従来どおり ID なしで開ける。
- `runtime/pluginhost.OpenOptions` から `RequirePluginID` を CLAP アダプタへ渡し、
  `runtime/pwnet-plugin-host` は常に `RequirePluginID: true` を指定する。
- 複数クラス VST3 は既存の `format/vst3` 選択検証で ID 未指定・未知 ID を拒否し、
  VST2 の ID 指定は `resolvePluginFormat` / 設定検証で拒否する。ローカル IPC では
  選択検証エラーを `invalid_message`、読み込み・activate 失敗を
  `plugin_load_failed` として返替し、同一プラグインホストで `ping` や再試行が
  継続できる。

### 既存 PoC ゴールデン維持のための明示パラメータ設定

- PWN-102 で暗黙の `-6 dB` 設定を削除したため、CLAP `gain` の
  `ramp-pair-v1` ゴールデン検証は `id:1=0.35` を明示設定するよう更新した。
- 既存の loopback / ゴールデンテストを壊さないため、`param.set` の最小経路を
  `network/agent` / `network/daemon` / `network/ctl` に追加し、`pwnetctl` に
  繰り返し指定可能な `-param <parameterId|index:n>=<value>` を追加した
  （`network/config` で構文・有限値・`[0,1]` を検証する）。これは PWN-202 /
  PWN-403 の一部を先行して満たすが、PWN-102 の互換性維持に必要な範囲に留めた。
- `network/loopback/loopback_test.go` の `ctlArgs` に `-param id:1=0.35` を追加し、
  既存ゴールデン出力を維持した。
- `runtime/pwnet-plugin-host` のゴールデン処理テストと stream テストでも
  パラメータを明示設定するようにした。

### テストとドキュメント

- `runtime/pwnet-plugin-host/pwn102_test.go` を追加し、以下を検証した。
  - VST2 / VST3 / CLAP の既存フィクスチャを形式指定あり・なしで読み込み、
    既定のパラメータ設定なし（CLAP gain の `id:1` が 0.5 のまま）で作成できる。
  - VST3 `gain-multibus` の 3 in / 2 out 非対称チャネルと CLAP no-audio の
    0 in / 0 out を読み込み、`ProcessFloat` の実チャネル検証を行う。
  - 複数プラグイン同梱 CLAP / 複数クラス VST3 の ID 未指定・存在しない ID、
    VST2 ID 指定を構造化エラーにし、失敗後も同一ホストで再試行できる。
  - activate 失敗時に `plugin_load_failed` を返し、entry trace が `ID` になって
    モジュールが解放される。設定サンプルレート・フレームサイズが Info に反映される。
- `network/agent/pwn102_test.go` を追加し、エージェント経由の不正 ID / activate
  失敗でプラグインホスト子プロセスが残留せず、有効な ID での再作成が成功する
  ことを確認した。
- 既存テスト `TestPluginInstanceAcceptsArbitraryPluginLayouts` へ置き換え、
  チャネル不一致設定・パラメータなしプラグインを受理しつつ Close で解放される
  ことを確認した。
- `network/config/config_test.go` に `-param` の正常系・異常系テストを追加した。
- `docs/tasks/plugin-with-network.md` の PWN-102 を完了に更新し、
  `docs/network/spec.md` / `runbook.md` / `features.md` の暗黙設定・任意読み込みの
  記述を現行実装に合わせた。

## Caster によるテスト

### 1 回目: 合格

- `CGO_LDFLAGS=-L/lib go test ./runtime/pwnet-plugin-host ./format/clap ./runtime/pluginhost ./network/agent ./network/config ./network/ctl ./network/daemon ./network/loopback ./runtime/pwnetctl -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -count=1 -race`: 成功、race 検出なし
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功
- 変更・追加 Go ファイルの `gofmt -l`: 出力なし
- `git diff --check`: 成功
- overlay 追加プローブ（すべて成功）:
  - CLAP / VST2 / VST3 のローカル IPC `instance.create`、形式自動判定、
    `ProcessFloat`。
  - 3 in / 2 out、0 in / 0 out、一時フィクスチャの 0 in / 2 out と 2 in / 0 out
    の読み込み・バッファ検証。
  - 複数同梱 CLAP / 複数クラス VST3 / VST2 ID の拒否、失敗後の同一ホストでの
    `ping`・再試行・`shutdown`。
  - CLAP activate 時 restart の drain、rescan 後の 11 パラメータ、latency / tail
    更新、VST3 実行時 restart 後の処理継続。
  - activate 失敗時のモジュール解放と同一ホストでの再試行、OpenOptions の
    サンプルレート実渡し。
  - エージェント経由の ID エラー・activate 失敗時の子プロセス消滅と再作成、
    および `param.set` 正常系・`parameter_not_found`・`parameter_read_only`。
- 判定: 合格（必須の修正要求なし）。非ブロッキングの改善提案として、0 チャネル
  方向の正式フィクスチャ・テスト追加（PWN-105）、`SetParam` / `param.set` 中継の
  単体異常系テスト追加、単一プラグイン CLAP の実 `PluginID` 取得（PWN-103）、
  VST3 `RestartIOChanged` 後のチャネル更新（PWN-103 以降）が挙げられた。

## 変更ファイル

- `runtime/pwnet-plugin-host/plugin.go`
- `runtime/pwnet-plugin-host/plugin_test.go`
- `runtime/pwnet-plugin-host/stream_test.go`
- `runtime/pwnet-plugin-host/pwn102_test.go`
- `format/clap/instance.go`
- `runtime/pluginhost/pluginhost.go`
- `runtime/pluginhost/inner_clap.go`
- `network/agent/instance.go`
- `network/agent/pwn102_test.go`
- `network/config/config.go`
- `network/config/config_test.go`
- `network/config/parse.go`
- `network/daemon/daemon.go`
- `network/daemon/session.go`
- `network/ctl/params.go`
- `network/loopback/loopback_test.go`
- `runtime/pwnetctl/main.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/spec.md`
- `docs/network/runbook.md`
- `docs/network/features.md`
- `docs/logs/2026-12-28_006_pwn-102-arbitrary-plugin-loading.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(pluginhost): load arbitrary VST2/VST3/CLAP plugins for PWN-102

- remove gain-fixture default parameter, fixed channel checks, and gain-only setup from the plugin host
- pass plugin selection, plugin ID, sample rate, and block options to runtime/pluginhost with real channel and MIDI metadata
- require plugin IDs for multi-plugin CLAP modules and map load, activation, and ID selection failures to structured local IPC errors
- validate asymmetric and zero-channel buffers and keep generic main-thread lifecycle draining around activation
- add explicit param.set forwarding and pwnetctl -param id:1=0.35 to preserve existing loopback and golden tests
- add PWN-102 runtime/agent tests, update docs and task status, and record the Caster test log
```
