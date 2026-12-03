# VST2 ラッパーのシム縮小と pipelined 型の再利用

- 日付: 2026-12-03
- ブランチ: `plugin-bridge-vst2`
- コミット: `refactor(vst2): reuse pipelined types in wrapper shim`

## 目的

`runtime/vst2plugin/shim.[ch]` の独自 VST2 定義を
`pipelined.dev/audio/vst2` の実装で置き換えられるか調査し、置き換え可能な
範囲を上流の公開型へ寄せる。

VST2 プラグイン側の `AEffect` とコールバック橋渡しは C ABI に依存するため、
上流の plugin API がそのまま使えるかを確認する。使えない場合は、その理由を
記録した上で、イベント・エディタ矩形・ピン・パラメータ・フラグ・カテゴリ
などの重複定義を削減する。

## 成果物

```
runtime/vst2plugin/shim.[ch]       AEffect と最小限のコールバック橋渡しだけに縮小
runtime/vst2plugin/plugin.go       イベント、エディタ矩形、ピン、フラグ、magic を上流型へ
runtime/vst2plugin/hosted.go       VstParameterProperties の独自ミラーを削除
runtime/vst2plugin/util.go         カテゴリ番号を上流の PluginCategory 定数へ
runtime/vst2plugin/vst2defs.go     受信イベントの byteSize 検証用ヘッダを追加
runtime/vst2plugin/plugin_test.go  パラメータ・ピンプロパティのテストを追加
```

## 実装内容

### 完全置換を断念した理由

`pipelined.dev/audio/vst2` v0.11.0 には plugin 側の C ブリッジ
(`include/plugin/plugin.c`) と Go の `PluginAllocator` / `Dispatcher` があるが、
このラッパーの置き換えには使えない。

- plugin 側は `-tags plugin` で有効になり、同じパッケージの host 側
  (`!plugin`) と排他になる。ラッパーは内部 VST2 プラグインをホストするため
  `format/vst2` 経由で host 側 API も必要で、両立できない。
  `go test -run '^$' -tags plugin ./runtime/vst2plugin` では
  `undefined: vst2.VST`、`undefined: vst2.Open` などでビルドが失敗した。
- plugin 側の dispatcher が処理するのは close、パラメータ名・表示・単位、
  canBeAutomated、setBufferSize、名前・ベンダー・プロダクト、カテゴリ、
  canDo、processEvents、get/setChunk 程度で、汎用 dispatch フックがない。
  ラッパーが必要とする editor、program、sample rate、mainsChanged、ピン、
  パラメータプロパティ、VST バージョン、MIDI チャンネルなどを扱えない。
- `PluginAllocator` に渡される `Host` はサンプルレート、バッファサイズ、
  プロセスレベル、タイム情報だけを公開し、元の `audioMaster` コールバックを
  ラッパーが任意の opcode へ転送できない。
- `AEffect` 相当の型やフィールドを操作する公開 API がなく、
  `numPrograms` などを設定できない。

そのため、`AEffect` レイアウト、5 つのコールバック橋渡し、`VSTPluginMain`、
`dladdr` による自己パス取得、`audioMaster` 呼び出し、`uintptr` 変換だけを
C シムに残し、それ以外の VST2 構造体定義を Go 側の上流型へ寄せた。
この判断は `shim.h` のコメントにも残している。

### 上流型への置き換え

- `plugin.go`
  - 入力イベントを `vst2.EventsPtr` / `vst2.MIDIEvent` で読み、
    C の `VstEvents` / `VstMidiEvent` accessor を削除した。
  - エディタ矩形を `vst2.EditorRectangle` に置き換え、`ERect` を削除した。
    ホストへ返す領域は従来どおり C 側で確保する。
  - ピンプロパティを `vst2.PinProperties` / `PinIsActive` / `PinIsStereo`
    に置き換え、C の `VstPinProperties` とフラグ enum を削除した。
  - プラグインフラグを `vst2.PluginHasEditor`、`PluginFloatProcessing`、
    `PluginProgramChunks`、`PluginIsSynth`、`PluginDoubleProcessing` にした。
  - マジック値を `vst2.EffectMagic` にした。
- `hosted.go`
  - `ParamInfo.fillProperties` が `vst2.ParameterProperties` と
    `vst2.ParameterFlag` の定数を直接使うようにし、独自の
    `paramProperties` ミラーとフラグ定数を削除した。
  - 上流型の `Label` / `ShortLabel` は unexported な ASCII 配列なので、
    既存の `copyASCII` へ渡すときだけ `unsafe.Slice` を使う。
- `util.go`
  - `vst2Category` の数値直書きを `vst2.PluginCategory*` に置き換えた。
- `vst2defs.go`
  - 受信イベントの `byteSize` を検証するため、VST2 イベント共通の先頭
    2 フィールドだけを持つ `vstEventHeader` を追加した。上流の
    `vst2.MIDIEvent` は `byteSize` を公開しないため、以前の C 側にあった
    `byteSize >= sizeof(VstMidiEvent)` のチェックをここで維持する。

### 残した C シム

`shim.h` は `AEffect` の先頭レイアウトと以下の関数だけを持つ。

- `pw_vst2_alloc` / `pw_vst2_free`
- `pw_vst2_link` と `VSTPluginMain`
- `pw_vst2_self_path` (`dladdr`)
- `pw_vst2_call_master` (`audioMaster` の関数ポインタ呼び出し)
- `pw_vst2_uintptr_to_ptr` (ホスト由来ポインタの変換)

`shim.c` からはパラメータプロパティの静的アサート、イベント accessor、
マジック値とフラグ・カテゴリ enum を削除した。

## 設計判断と根拠

### 上流の plugin API を使わず、公開型だけを再利用する

plugin API を無理に使うと、editor や program、sample rate、
mainsChanged などの opcode がホストへ 0 を返すようになり、既存の
VST2 プラグインとしての動作を大きく後退させる。上流の dispatcher に
汎用フックが追加されるまでは、`AEffect` ブリッジを自前で維持する方が
機能を保てる。

一方、イベントや構造体のレイアウトは上流と重複しているだけなので、
公開されている型・定数へ寄せて保守対象を減らした。完全置換が必要に
なった場合は、上流へ汎用 dispatcher、`audioMaster` の公開、`AEffect`
アクセス、または host 側と共存できる plugin ビルド分離を追加するのが
本筋になる。

### イベントの byteSize 検証を残す

上流の `EventsPtr.Event` はイベント型を見て `MIDIEvent` へキャストするが、
`byteSize` は検証しない。以前の C 実装は `byteSize >= sizeof(VstMidiEvent)`
を確認してから MIDI データを読んでいたため、Go 側でも先頭 8 バイトだけを
見るヘッダで同じ検証を維持した。

## 検証

```console
$ go test ./format/... ./runtime/vst2plugin ./cmd/plugwith-vst2 ./gui/x11
$ go test -race ./runtime/vst2plugin
$ go vet ./format/... ./runtime/vst2plugin ./cmd/plugwith-vst2 ./gui/x11
```

`plugin_test.go` では以下を確認する。

- `vst2.ParameterProperties` が 152 バイトで、switch / 整数範囲 /
  ステップ / ラベル / 短縮ラベルが正しく設定されること
- `vst2.PinProperties` に `PinIsActive` / `PinIsStereo` と
  `Input 1` のラベルが設定されること
- 既存の VST2 フィクスチャのロード、パラメータ、state chunk、MIDI 入力の
  テストが引き続き通ること

`cmd/plugwith-vst2` の c-shared ビルドテストで `VSTPluginMain` の
エクスポートも確認した。

## 既知の制限

- `AEffect` とコールバック橋渡しの C シムは残る。完全置換は上流 API の
  拡張待ち。
- `vst2.PinProperties` / `vst2.ParameterProperties` の ASCII フィールドは
  unexported のため、書き込みに `unsafe` を使っている。サイズと内容は
  テストで確認しているが、上流のレイアウト変更には追従が必要。
- イベントの `byteSize` 検証は先頭 8 バイトのヘッダを Go 側でミラーして
  おり、VST2 イベントの共通レイアウトに依存する。
- SysEx 入力は従来どおり破棄する。MIDI イベントの読み取り経路だけを
  上流型へ置き換えた。

## 次回の作業

1. 完全置換が必要になった場合に備え、上流へ汎用 dispatcher と
   `audioMaster` コールバック公開の提案を検討する。
2. 上流の plugin API が更新されたら、`-tags plugin` と host 側 API の
   共存可否を再確認する。
3. 不正な `byteSize` を持つ受信イベントのテストを追加する。
4. 残っている VST2 opcode / host opcode の数値直書きを、上流の公開定数で
   置き換えられる範囲を整理する。
