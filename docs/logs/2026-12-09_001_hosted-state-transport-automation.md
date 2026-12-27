# Hosted の完全 state / latency / tail / transport / output automation

- 日付: 2026-12-09
- ブランチ: `task-x-27`
- 対応項目: `docs/tasks/done/2026-12-27_001_current-tasks.md` X-27
- スコープ: `runtime/pluginhost`、`format/vst3`、`format/clap`、
  `lib/vst2`、`lib/vst3`、`lib/clap`、`runtime/vst2plugin`、
  `runtime/vst3plugin`

## 目的

`Hosted` は VST2 / VST3 / CLAP の内部プラグインをラッパーから共通に扱う
抽象だが、state は `GetChunk` / `SetChunk` しかなく、VST3 / CLAP では常に
nil だった。latency、tail、time info / process context、output parameter
changes も `Hosted` から到達できず、内部が VST3 / CLAP のラッパーは次の情報を
すべて失っていた。

- component / controller state、`clap.state`
- レイテンシとテール
- JACK / ホストのトランスポート
- 内部プラグインが process 中に発行するオートメーション

X-27 の目的は、これらを `Hosted` の共通 API として追加し、各形式の
アダプタで実装すること。既存のラッパー state 経路（`GetChunk` /
`SetChunk`）も共通 state に接続し、VST3 / CLAP 内部の完全な state が
ラッパーの state chunk に保存されるようにする。

## 方針

- state は形式ごとの不透明なバイト列として `Hosted.State` / `SetState` に
  集約する。
  - VST2: bank と program chunk を 1 つの envelope に格納する。
  - VST3: component と controller を 1 つの envelope に格納する。
  - CLAP: `clap.state` のストリームをそのまま返す。
- latency / tail は `ok` 付きで返す。テールなしは `0, true`、無限テールは
  `InfiniteTail = -1, true` とする。32 ビット環境でも `uint32` の
  `0xFFFFFFFF` を `int` に収める必要がない。
- transport は `SetTimeInfo(*vst2.TimeInfo)` を共通入口にする。VST3 / CLAP
  アダプタがそれぞれ `ProcessContext` / `clap_event_transport` へ変換する。
- output parameter changes は process 後のキューから
  `TakeOutputParameterChanges` で取り出す。`Index` はラッパーが使う
  パラメータ index、`ID` は VST3 / CLAP の安定 ID。
- `SetTimeInfo` と `TakeOutputParameterChanges` はオーディオスレッドから
  呼ばれるため、`mainThreadHosted` では main thread へディスパッチせず、
  呼び出し元スレッドで panic ガード付きで実行する。
- state 復元時は、復元前にキューされたホストオートメーションを破棄する。
  そうしないと次の process で古い値が復元 state を上書きする。

## 変更内容

### `runtime/pluginhost`

- `Hosted` に次の API を追加した。
  - `State` / `SetState`
  - `CanSaveState` / `CanRestoreState`
  - `Latency` / `Tail`
  - `SetTimeInfo`
  - `TakeOutputParameterChanges`
- `ParamChange{Index, ID, Frame, Value}` を追加した。`Value` は [0, 1] に
  正規化する。VST3 で ID が現在のパラメータへ対応しない場合は `Index = -1`、
  CLAP は正規化に必要な descriptor がないため未知 ID を捨てる。
- `InfiniteTail = -1` を追加し、VST3 `kInfiniteTail` と CLAP
  `UINT32_MAX` を共通表現へ変換する。
- `state.go` を追加し、VST2 / VST3 の state envelope を実装した。
  magic、version、各 half の長さ、trailing bytes、64 MiB 上限を検証する。
- `transport.go` を追加し、VST2 `TimeInfo` から VST3 `ProcessContext` /
  CLAP transport への変換を実装した。
  - VST2 の valid フラグを VST3 / CLAP の対応フラグへ写像する。
  - CLAP の拍 / 秒位置は 1<<31 の fixed point へ変換する。
  - NaN / Inf / 極端な値はクランプする。
- `inner_vst2.go`
  - `State` は bank / program chunk を envelope に格納する。
  - `SetState` は空でない half だけを適用する。bank しか持たない
    プラグインへ空の program chunk を送って bank を消さないため。
  - `Latency` は `AEffect.InitialDelay`、`Tail` は `effGetTailSize` を使う。
  - `SetTimeInfo` はコピーを保持し、`audioMasterGetTime` のコールバックから
    返す。close 後は latency / tail を `ok=false` にする。
  - `TakeOutputParameterChanges` は nil。VST2 内部のオートメーションは
    従来どおり `audioMasterAutomate` 経由で転送される。
- `inner_vst3.go`
  - `State` / `SetState` は component / controller を envelope 化する。
  - `GetChunk` / `SetChunk` は共通 state へ接続した。
  - `Latency` / `Tail` は VST3 `Info` を使い、`kInfiniteTail` を
    `InfiniteTail` に変換する。
  - `SetTimeInfo` は `SetProcessContext` / `ClearProcessContext` を呼ぶ。
  - process 後に `OutputParameterChanges` を読み、ID から wrapper index へ
    変換して保持する。index map は open 時に構築する。
- `inner_clap.go`
  - `State` / `SetState` / `HasState` を接続し、復元時に pending parameter を
    破棄する。
  - `Latency` / `Tail` は `format/clap.Info` を使う。
  - `SetTimeInfo` は CLAP transport を設定 / クリアする。
  - process 結果の parameter value event を wrapper index と正規化値へ変換する。
- `null.go` は未設定ラッパー用に state なし、latency / tail 不明を返す。
- `mainthread.go`
  - state、latency、tail、capability は main thread へディスパッチする。
  - `SetTimeInfo` / `TakeOutputParameterChanges` はオーディオスレッドに残し、
    inline の panic ガードだけを適用する。

### `format/vst3`

- `State{Component, Controller}` と `Instance.State` / `SetState` を追加した。
- `ProcessContext`、`SetProcessContext`、`ClearProcessContext`、
  `OutputParameterChanges`、`ParameterChange` を追加した。

### `format/clap`

- `Info` に `LatencySamples` / `TailSamples` を追加した。
- `HasState` / `State` / `SetState` を追加した。
- `ProcessContext`、`SetProcessContext`、`ClearProcessContext` を追加した。
- `ProcessResult.ParameterChanges` を追加し、`clap_event_param_value` を
  output parameter change として返すようにした。

### `lib/vst2` / `lib/vst3` / `lib/clap`

- `lib/vst2.Plugin.InitialDelay` を追加した。
- `lib/vst3.Instance.ClearProcessContext` / `ClearPendingParameters` と
  C シムの対応関数を追加した。`SetState` の成功後に pending automation を
  破棄する。
- `lib/clap.Instance.ClearPendingParameters` を追加した。

### ラッパー

- `runtime/vst2plugin`
  - `effGetTailSize` は `Hosted.Tail()` を使う。無限 / 不明は VST2 の
    unknown 規約に合わせて `1`、テールなしは `0`、有限値はその値。
- `runtime/vst3plugin`
  - `getLatencySamples` / `getTailSamples` を Go bridge の
    `LatencySamples` / `TailSamples` へ接続した。
  - 未知テールは `kNoTail`、`InfiniteTail` は `kInfiniteTail` を返す。
  - cgo export 数と panic ガードのテストを更新した。

## 回帰テスト

- `runtime/pluginhost`
  - VST2 / VST3 state envelope の round-trip、短すぎる入力、magic 不一致、
    trailing bytes、未知 version、長さ上限、巨大 encode の拒否。
  - VST2 bank / program の復元、bank-only state が program chunk で
    上書きされないこと。
  - VST2 の `InitialDelay` / `TailSize`、close 後の `ok=false`。
  - VST3 / CLAP の state round-trip、latency / tail、無限テール sentinel、
    transport 設定 / クリア、output parameter changes の index / 正規化。
  - VST3 / CLAP の state 復元後に pending automation が復元値を上書きしない
    こと。
  - VST2 `TimeInfo` から VST3 / CLAP transport への変換（valid フラグ、
    fixed point、NaN / Inf / 極端値）。
  - main thread dispatch の全メソッド網羅と、transport / output changes が
    呼び出し元スレッドで動くこと。
- `format/vst3`
  - state round-trip、controller なし、malformed state、close 後。
  - output parameter changes、process context の round-trip と clear。
- `format/clap`
  - state round-trip、`clap.state` なし、latency / tail、output parameter
    changes、transport がプラグインへ届くこと、clear。
- `runtime/vst2plugin`
  - 内部 VST3 / CLAP の latency / tail / state 取得。
  - `effGetTailSize` の有限 / 0 / 負 / 無限 / 不明。
- `runtime/vst3plugin`
  - `TailSamples` / `LatencySamples` の有限 / 0 / 負 / 無限 / 不明 /
    未設定ラッパー。
  - panic ガードと export 数の更新。

## 検証

- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 全パッケージ成功。
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功。
- `gofmt -l .`: 出力なし。
- Caster による独立検証:
  - 初回 PASS。
  - 追加修正後の再検証で、VST3 の `kInfiniteTail` を `kNoTail` に反転して
    いる点を FAIL。
  - `InfiniteTail` を導入して修正し、最終再検証で PASS。
  - Caster は `/tmp` に無限テールの VST3 / CLAP フィクスチャを作り、
    VST3 / VST2 ラッパーの c-shared ビルド経由でも `kInfiniteTail` / `1`
    への変換を確認した。

## 残スコープ

- JACK から `SetTimeInfo` を呼ぶ transport 配線（V3-08 / CL-13 / X-07）。
- VST3 / VST2 ラッパーの process から `TakeOutputParameterChanges` を
  外側ホストへ渡す配線（V3-07 / V3-03）。
- CLI / JACK の state 永続化（V3-06 / CL-11）。
- VST3 `restartComponent` 後の latency / tail 再取得（V3-11 / CL-15）。

## 備考

- 作業ツリーにあった `arion-compose.nix` の変更、`.tmp-arion-*`、`result`、
  `AGENTS.md` は今回の X-27 と無関係なためコミット対象外とした。
