# X-24 回帰テスト・fuzz・CI race の整備

- 日付: 2026-12-15
- ブランチ: `remaining-tasks`
- 対応項目: `docs/tasks/done/2026-12-27_001_current-tasks.md` X-24 / T-01〜T-08（VST2 / VST3 の X-24 を含む）
- スコープ: `runtime/*`、`gui/x11`、`lib/*`、`internal/*`、`.github/workflows/test.yml`、`docs/tasks/done/2026-12-27_001_current-tasks.md`

## 目的

- **X-24 / T-01〜T-08**: standalone / pluginhost / JACK / X11 / ラッパーの回帰テスト、
  state デコーダ・CLAP descriptor・VST2 event・MIDI 長の fuzz target、CI の `-race`
  実行を追加する。
- **VST2 X-24**: 32-bit 境界変換、ローダ異常系、ラッパー state のテストを整備する。
- **VST3 X-24**: ラッパー越しの state / editor / 複数インスタンスと JACK の callback
  ライフサイクルを検証する。
- テスト追加の過程で見つかった VST2 ラッパーの time info probe の不具合を修正する。

## 実装

### テスト追加

- `runtime/pluginhost/version_test.go`
  - `ApplyConfig` の既定値・上書き・負値 I/O clamp を検証する
    `TestApplyConfigDefaultsAndBounds` を追加した。
  - `UniqueIDFor` の空入力・空 part 境界と `VersionNumber` の空白付き数値を追加した。
- `runtime/jack/lifecycle_test.go`（新規）
  - VST2 / VST3 / CLAP の `bufferSizeChanged`、`sampleRateChanged`、`process`、
    `signalDone`、`runClientLoop` をモックで検証する。
  - CLAP の service による sample rate 反映と VST3 の service reactivation を確認する。
  - CLAP / VST2 の state part をファイル経由で保存・復元する round-trip を追加した。
- `gui/x11/x11_test.go`
  - 無効な parent / `DISPLAY` なしの `OpenEmbedder` 失敗を追加した。
  - VST2 editor の `ConfigureWindow` と `WM_NORMAL_HINTS` 更新、無効サイズの既定値
    正規化を Xvfb 上で検証するテストを追加した。
- `runtime/vst2plugin/load_failure_test.go`（新規）
  - 不正 wrapper state とロード失敗後の state 復元が、設定・パラメータ・chunk・
    表示更新を変更しないことを検証する。
  - `receiveVstTimeInfo` の capability が probe 結果に追従することを検証する。
- `runtime/vst3plugin/load_failure_test.go`
  - 不正 wrapper state が VST3 ラッパーの状態を変更しないことを追加した。
- `runtime/vst2plugin/integration_test.go`（新規）
  - c-shared `plugwith-vst2.so` を内部 VST3 フィクスチャで開き、state round-trip、
    複数インスタンスの独立性、`HasEditor` / `EditorRect` を検証する。
  - 内部プラグインのロード失敗後に state を拒否し、表示メタデータを変更しないことを
    検証する。
  - 外側ホストの time info 提供有無による `receiveVstTimeInfo` と、内部 VST2
    フィクスチャ `runtime/vst2plugin/testdata/time_info.c` への time info forwarding
    を検証する。
- `runtime/vst3plugin/wrapper_integration_test.go`（新規）
  - c-shared `plugwith-vst3.so` を内部 VST3 フィクスチャで開き、state round-trip、
    不正 state 拒否、複数インスタンスの独立性、`CreateView` / `ViewSize` を検証する。
- `runtime/pluginhost/vst2_failures_test.go`
  - `vst2Hosted.SetCallbacks` が内部 VST2 の `Host.TimeInfoFunc` を切り替えることを
    検証する。
- `lib/vst2/loader_test.go`
  - 存在しないファイル・ディレクトリ・非共有ライブラリ・エントリポイントなしの
    連続失敗後にも正常なプラグインをロードできることを追加した。
  - 空パスが `LoadError` になることを追加した。
- `runtime/pluginhost/state_test.go` / `internal/wrapperstate/state_test.go` /
  `runtime/jack/state_test.go` / `lib/clap/module_test.go` /
  `runtime/vst2plugin/plugin_test.go` / `internal/midi/midi_test.go`
  - 6 つの fuzz target（`FuzzHostedStateDecoders`、`FuzzCodecDecode`、
    `FuzzJACKStateDecode`、`FuzzDescriptorInfo`、`FuzzDecodeMIDIEvent`、
    `FuzzMIDIMessage`）を追加した。

### 実装修正

- `runtime/vst2plugin/plugin.go`
  - `loadErr` を追加し、内部プラグインのロード失敗後は state 復元を拒否して
    設定・表示名・パラメータ・chunk を変更しないようにした。
  - time info probe を `VSTPluginMain` 内から最初の dispatch / process 時に移した。
    `lib/vst2` は `VSTPluginMain` から戻ってから外側 callback を登録するため、
    従来の probe は常に失敗していた。
  - probe は `p.mu` の外で実行し、atomic な probe state で再入時は skip する。
    結果は `atomic.Bool` に保持し、成功時は `p.host.SetCallbacks` を更新する。
  - `parseEvents` の MIDI 長・byteSize 検証を `decodeMIDIEvent` に分離した。
- `runtime/pluginhost/inner_vst2.go`
  - `vst2Hosted.SetCallbacks` が現在の callback に合わせて `Host.TimeInfoFunc` を
    設定・解除するようにした。
- `runtime/vst2plugin/hosted.go`
  - time info capability のコメントと atomic 読み取りを更新した。
- `lib/clap/module.go`
  - CLAP descriptor の検証を純粋な `descriptorInfo` に分離し、fuzz 可能にした。
- `.github/workflows/test.yml`
  - `go test -race ./...` の step を追加した。

### ドキュメント

- `docs/tasks/done/2026-12-27_001_current-tasks.md`
  - X-24、VST2 / VST3 の X-24、T-02〜T-08 を `[x]` にした。
  - 解決済み課題に X-24 の実装・検証・残制約を追加した。
  - V2-10 の probe タイミングを実装に合わせて更新した。

## テスト

- Caster による独立検証:
  - 1 回目: FAIL。全コマンド（gofmt / diff --check / vet / test / short / race / Xvfb gui / fuzz）は
    成功したが、次の修正要求を受けた。
    - VST2 ラッパーが内部 VST2 をラップする場合、probe 成功後に
      `host.SetCallbacks` が呼ばれず `Host.TimeInfoFunc` が更新されない。
    - `probeTimeInfoOnce` が `p.mu` 保持中に外側 callback を呼んでおり、再入で
      デッドロックし得る。
    - `docs/logs/2026-12-15_003_x-24-regression-tests.md` が未作成。
    - T-03 の process 検証範囲と VST2 32-bit テストの docs 表現が実態とずれている。
    - `hosted.go` / `plugin.go` の time info コメントが旧実装のまま。
    - `effEditOpen(nil)` テストを Xvfb でも確認するのが安全。
  - 対応: `vst2Hosted.SetCallbacks` で `TimeInfoFunc` を更新し、probe をロック外・
    atomic state に変更し、内部 VST2 fixture と pluginhost の SetCallbacks テストを
    追加した。CLAP / VST3 の lifecycle テストに process を追加した。docs とコメントを
    修正し、Xvfb 上で VST2 ラッパーの editor テストを再確認した。
  - 2 回目: PASS。全コマンド（gofmt / diff --check / vet / test / short / race / Xvfb gui / Xvfb vst2plugin / fuzz seed と短時間）が成功し、前回の必須指摘がすべて解消していることを確認した。
    - 非ブロッカーの改善提案: 初回 process 経路での `SetCallbacks` がメインスレッド待ちになる可能性、probe と並行 close の理論上の UAF 窓、初回 probe 完了前の並行呼び出し、内部 VST2 の `effOpen` 中は probe 前のため false になる点。
- 手元検証（修正後）:
  - `CGO_LDFLAGS=-L/lib go test ./... -count=1` / `-short -count=1` が全パッケージ成功。
  - `CGO_LDFLAGS=-L/lib go vet ./...`、`gofmt -l .`、`git diff --check` 成功。
  - Xvfb 上で `gui/x11` の全テストと VST2 ラッパーの editor テストが成功。
  - 6 つの fuzz target を seed / 短時間で実行して成功（1 回目 Caster 実行）。

## 動作

- 既存の standalone / pluginhost / JACK / X11 / ラッパーの動作は維持される。
- VST2 ラッパーは外側ホストが time info を提供する場合だけ `receiveVstTimeInfo` を
  肯定し、内部 VST2 にも `HostGetTime` / `sendVstTimeInfo` を提供する。
- ロード失敗後の VST2 / VST3 ラッパーは state を適用せず、パススルーを維持する。

## 残スコープ

- 実 JACK サーバ、実 DAW、実 X11 上のプラグイン editor 表示は未検証。JACK はモック、
  X11 は Xvfb、ラッパーは実フィクスチャの c-shared テストで代替した。
- 32-bit 実機・実ビルドは 32-bit libc ヘッダと上流 `pipelined.dev/audio/vst2` の
  制約により未実行。境界変換は既存の `IntSize` 分岐テストで担保する。
- fuzz は seed corpus と短時間実行のみで、長時間キャンペーンは CI に入れていない。
- `lib/clap` / `lib/vst3` の実サードパーティプラグインでの確認は未実施。
- VST2 ラッパーの初回 time info probe は通常の dispatch 順では問題ないが、並行 close / 初回呼び出しの順序保証は追加していない。内部 VST2 が `effOpen` 中に `receiveVstTimeInfo` を問い合わせる場合は probe 前のため false になる。

## 変更ファイル

- `.github/workflows/test.yml`
- `docs/tasks/done/2026-12-27_001_current-tasks.md`
- `docs/logs/2026-12-15_003_x-24-regression-tests.md`
- `gui/x11/x11_test.go`
- `internal/midi/midi_test.go`
- `internal/wrapperstate/state_test.go`
- `lib/clap/module.go`
- `lib/clap/module_test.go`
- `lib/vst2/loader_test.go`
- `runtime/jack/lifecycle_test.go`
- `runtime/jack/state_test.go`
- `runtime/pluginhost/inner_vst2.go`
- `runtime/pluginhost/state_test.go`
- `runtime/pluginhost/version_test.go`
- `runtime/pluginhost/vst2_failures_test.go`
- `runtime/vst2plugin/hosted.go`
- `runtime/vst2plugin/integration_test.go`
- `runtime/vst2plugin/load_failure_test.go`
- `runtime/vst2plugin/plugin.go`
- `runtime/vst2plugin/plugin_test.go`
- `runtime/vst2plugin/testdata/time_info.c`
- `runtime/vst3plugin/load_failure_test.go`
- `runtime/vst3plugin/wrapper_integration_test.go`

## コミット

本ログを含むコミット:

```
test: add X-24 regression, fuzz, and race coverage

- add standalone/pluginhost/JACK/X11/wrapper regression tests and c-shared tests
- add state, CLAP descriptor, VST2 event, and MIDI fuzz targets
- fix VST2 wrapper time-info probe timing and inner VST2 callback forwarding
- reject VST2 wrapper state restore after inner plugin load failure
- run go test -race in CI and update X-24 docs and work log
```
