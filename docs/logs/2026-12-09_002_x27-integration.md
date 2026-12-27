# X-27 の Hosted API を JACK / ラッパーへ配線

- 日付: 2026-12-09
- ブランチ: `task-x-27`
- 対応項目: `docs/current-tasks.md` X-27 / X-07 / V2-13 / V3-03 /
  V3-06 / V3-07 / V3-08 / CL-11 / CL-12 / CL-13
- スコープ: `runtime/jack`、`runtime/vst2plugin`、`runtime/vst3plugin`、
  `runtime/pluginhost`、`format/vst2`、`runtime/standalone`

## 目的

X-27 で `Hosted` に追加した state / latency / tail / transport / output
parameter changes は、API とアダプタだけでは実際のホスト経路で使われて
いなかった。今回の目的は、次の利用箇所を実装すること。

- JACK から VST2 / VST3 / CLAP へ transport を渡す。
- JACK の起動・終了でプラグイン state を保存・復元する。
- 内部プラグインの latency / tail を `info`、JACK、ラッパーへ伝える。
- 内部 VST3 / CLAP の output parameter changes を VST2 / VST3 ホストへ
  転送する。
- ラッパー state を `Hosted.State` / `SetState` に切り替える。
- 外側ホストの transport を `Hosted.SetTimeInfo` へ渡す。

## JACK transport

### `runtime/jack/transport.go` / `transport_linux.go`

- `jack_transport_query` を cgo で呼び、`jack_position_t` の frame / BBT /
  tempo / time signature / tick を `jackTransport` にコピーする。
- go-jack は client / port の C ハンドルを公開しないため、構造体の
  `handler` フィールドを名前で確認して取り出す。フィールドが見つからない
  場合は transport / port latency を無効化し、任意のポインタを JACK へ
  渡さない。
- JACK の BBT は 1 始まりの bar / beat と denominator 基準の tick なので、
  VST2 の quarter-note 位置へ変換する。
- 非 Linux では transport クエリと port latency を no-op にし、音声処理だけ
  を継続する。

### `runtime/jack/vst2.go`

- `Host.TimeInfoFunc` を設定し、process のたびに JACK transport を
  VST2 `TimeInfo` として返す。
- `TransportChanged` は直前の transport state と比較して設定する。
- `start` でも最初の transport を設定してから `Resume` する。

### `runtime/jack/vst3.go` / `clap.go`

- process のたびに JACK transport を VST2 `TimeInfo` へ変換し、X-27 の
  `pluginhost.VST3ProcessContextFromTimeInfo` /
  `CLAPProcessContextFromTimeInfo` を使って各形式の process context に
  設定する。
- 既存の VST3 / CLAP 変換を再利用するため、JACK とラッパーで transport の
  解釈が分岐しない。

## latency / tail

- `format/vst2.Info` に `LatencySamples` / `TailSamples` を追加し、
  `AEffect.InitialDelay` / `effGetTailSize` から収集する。
- VST2 ラッパーは `AEffect.initialDelay` を `Hosted.Latency()` から設定する。
- JACK は起動時に `Latency:` / `Tail:` を表示し、有限の latency を出力
  ポートの `jack_port_set_latency` へ設定する。
- `standalone` の VST2 / CLAP `info` にも latency / tail を表示する。
- 無限テールは VST3 `kInfiniteTail`、VST2 の unknown `1` へ変換する。

## state

- JACK に `-state <file>` / `-save-state <file>` を追加した。
- `runtime/jack/state.go` は magic / version / format / 名前付きパートを持つ
  小さな state envelope を実装する。
  - VST2: bank / program chunk
  - VST3: component / controller
  - CLAP: `clap.state`
- 読み込みはプラグインの activate / resume 前、保存は JACK クライアント停止
  後・プラグイン破棄前に行う。保存は一時ファイルへ書き、fsync してから
  rename し、ディレクトリも best-effort で fsync する。
- state の format が違うファイルは拒否し、64 MiB 上限と trailing bytes、
  宣言長が残りバイト数を超えないことを検証する。
- ラッパーの `GetState` / `SetState` は `Hosted.State` / `SetState` を優先する。
  古い VST2 ラッパーが保存した生 chunk は、完全 state のデコードに失敗した
  場合だけ `GetChunk` / `SetChunk` へフォールバックする。

## output parameter changes

### VST2 ラッパー

- process 成功後に `Hosted.TakeOutputParameterChanges()` を drain し、
  有効な index の変更を `audioMasterAutomate` へ転送する。
- VST2 内部プラグインは従来どおり `audioMasterAutomate` コールバックで
  直接転送されるため、二重送信しない。

### VST3 ラッパー

- `Bridge` に output parameter changes のキューを追加し、process 成功後に
  内部 changes を追加する。ホストが `outputParameterChanges` を渡さない
  ブロックでは消費せず、次の process へ持ち越す。
- C++ shim に次の export を追加した。
  - `goVST3OutputParameterChangeCount`
  - `goVST3OutputParameterChange`
  - `goVST3ClearOutputParameterChanges`
- `Component::process` は内部 changes を `outputParameterChanges` の
  `IParamValueQueue` へ追加する。frame はブロック内にクランプする。
- 外側 VST3 ホストの `ProcessData.processContext` を Go へ渡し、
  `Hosted.SetTimeInfo` へ変換する `goVST3SetTransport` も追加した。

## 回帰テスト

- `runtime/jack/transport_test.go`
  - JACK BBT / tick / tempo / time signature から VST2 TimeInfo への変換。
  - `TransportChanged`、無効な BBT の非漏洩。
  - VST3 / CLAP context への変換と fixed-point の境界。
  - latency / tail の表示。
- `runtime/jack/state_test.go`
  - state envelope の round-trip、format / magic / version / trailing /
    duplicate / 過大な part の拒否。
  - ファイルの round-trip と format 不一致の拒否。
  - nil instance のエラー。
- `runtime/vst2plugin/output_changes_test.go`
  - float / double process 後の output changes 消費。
- `runtime/vst3plugin/output_changes_test.go`
  - index の有効性、value の clamp、キューへの追加。
  - inactive / process error 時のクリア。
  - VST3 ProcessContext から `SetTimeInfo` への変換と clear。
- `runtime/vst2plugin/state_selection_test.go` /
  `runtime/vst3plugin/state_selection_test.go`
  - `Hosted.State` / `SetState` の優先と、旧 chunk へのフォールバック。
- `format/vst2/inspect_test.go`
  - fixture の latency 42 / tail 321。
- `runtime/pluginhost/transport_test.go`
  - VST3 ProcessContext から VST2 TimeInfo への逆変換と round-trip。

## Caster 指摘への追加修正

- `vst2Runtime.timeInfo` を `atomic.Pointer[vst2.TimeInfo]` に変更し、
  audio thread の更新とホストスレッドの `audioMasterGetTime` の間の
  torn read をなくした。
- `format/vst3.Instance.SetState` は空の component / controller half を
  plugin へ渡さず、`ClearPendingParameters` だけを行う。VST3 ラッパーと
  JACK の state 復元もこの経路を使う。
- `format/vst3` に half 別の `SetComponentState` / `SetControllerState` と
  `ClearPendingParameters` を公開した。
- JACK の VST3 state parts は空 half を保存しない。空 part リストは no-op
  として扱う。
- VST2 の `effGetTailSize == 1` を unknown/unbounded として
  `InfiniteTail` / `^uint32(0)` に正規化した。
- JACK の latency 0 表示を `none` に統一し、未使用の transport フィールドを
  削除した。

## 検証

- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 全パッケージ成功。
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功。
- `gofmt -l .`: 出力なし。
- `CGO_LDFLAGS=-L/lib go test -race ./runtime/jack ./runtime/pluginhost ./runtime/vst2plugin ./runtime/vst3plugin -count=1`: 成功。
- Caster の独立検証で 2 回 PASS。1 回目は指定 4 コマンドと E2E、2 回目は
  atomic / 空 half / fsync 修正後の回帰確認。

## 残スコープ

- JACK クライアントはパラメータホストを持たないため、output parameter
  changes の通知先はラッパーのみ。JACK ではログ / UI への反映は行っていない。
- VST2 の `audioMasterGetInputLatency` / `OutputLatency` はホスト自身の遅延を
  返す API であり、内部プラグインの `InitialDelay` とは意味が異なるため
  実装していない。
- VST3 / CLAP の program list / program 切り替えは引き続き未対応。
- JACK の transport クエリは Linux のみ。非 Linux は no-op。
