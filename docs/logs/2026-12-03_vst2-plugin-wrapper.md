# VST2 プラグインとして読み込める VST2 / VST3 / CLAP ホスト

- 日付: 2026-12-03
- ブランチ: `plugin-bridge-host`
- コミット: 未コミット（作業時点）

## 目的

VST2 プラグイン（共有ライブラリ）として VST2 ホストから読み込まれ、内部で
VST2 / VST3 / CLAP のいずれか 1 つをホストする `plugwith-vst2` を追加する。
VST2 しか読み込めない DAW から VST3 / CLAP を使えるようにすることが目的。

スコープ:

- `-buildmode=c-shared` で VST2 `.so` を作る `cmd/plugwith-vst2`
- VST2 `AEffect` と `dispatcher` / `processReplacing` /
  `processDoubleReplacing` / `setParameter` / `getParameter`
- 内部 VST2 / VST3 / CLAP のロード、音声処理、float32 / float64 相互変換
- MIDI 入出力、パラメータ、VST2 state chunk
- X11 エディタの転送・埋め込み
- 環境変数、sidecar 設定ファイル、`-ldflags -X` による内部プラグイン選択

非スコープ:

- VST3 / CLAP の完全な state とプログラム切り替え
- VST3 / CLAP の GUI からのパラメータ変更のオートメーション通知
- SysEx 入力、Wayland、Windows、macOS
- 複数内部プラグインを 1 つの `.so` に同梱する機能

## 成果物

```
cmd/plugwith-vst2/                 c-shared のエントリポイントとビルドテスト
runtime/vst2plugin/shim.[ch]       VST2 AEffect と Go へのコールバック橋渡し
runtime/vst2plugin/bridge.go       cgo export と AEffect* から Plugin の検索
runtime/vst2plugin/plugin.go       dispatcher / process / state / GUI
runtime/vst2plugin/hosted.go       内部プラグインの共通インターフェース
runtime/vst2plugin/inner_vst2.go   VST2 内部ホスト
runtime/vst2plugin/inner_vst3.go   VST3 内部ホスト
runtime/vst2plugin/inner_clap.go   CLAP 内部ホスト
runtime/vst2plugin/null.go         未設定・ロード失敗時のパススルー
runtime/vst2plugin/config.go       環境変数・設定ファイル・既定値
runtime/vst2plugin/state.go        VST2 chunk のシリアライズ
runtime/vst2plugin/vst2defs.go     VST2 opcode / flag の定義
runtime/vst2plugin/*_test.go       状態・設定・各形式・opcode のテスト
format/clap/params.go              CLAP パラメータ API
format/clap/params_test.go         CLAP パラメータのテスト
format/vst3/params.go              VST3 パラメータ API
format/vst3/params_test.go         VST3 パラメータのテスト
format/vst2/host.go                ホストコールバック転送用のフック
format/clap/shim.[ch]              CLAP パラメータ用 C API
format/vst3/shim.[ch]              VST3 パラメータ用 C API
format/clap/testdata/gain.c        PLUGWITH_PARAMS 時のパラメータ実装
default.nix                        c-shared ビルドと lib/vst への配置
README.md                          使い方、設定、制限の追記
```

## 実装内容

### `cmd/plugwith-vst2`

`cmd/plugwith-vst2` は `-buildmode=c-shared` で VST2 プラグインとして
ビルドする。`main` は c-shared では呼ばれず、通常の実行ファイルとして
ビルドした場合だけビルド方法を stderr に出す。`init` で
`runtime/vst2plugin.Link()` を呼び、C シムと `VSTPluginMain` をリンクさせる。

```console
$ go build -buildmode=c-shared -o plugwith-vst2.so ./cmd/plugwith-vst2
```

### VST2 ABI の C シム

`runtime/vst2plugin/shim.[ch]` に `AEffect`、`ERect`、`VstPinProperties`、
`VstParameterProperties`、`VstEvents`、`VstMidiEvent` を定義した。

- `pw_vst2_alloc` が `AEffect` を `calloc` し、`dispatcher` / `process` /
  `processReplacing` / `processDoubleReplacing` / `setParameter` /
  `getParameter` に C の橋渡し関数を設定する
- `VSTPluginMain` は Go の `plugwithVST2Main` を呼び、Go 側で作った
  `AEffect` を返す
- `//export` する Go 関数は `goVST2Dispatch`、`goVST2ProcessFloat`、
  `goVST2ProcessDouble`、`goVST2SetParameter`、`goVST2GetParameter`
- ホストへの `audioMaster` 呼び出しは `pw_vst2_call_master` で行う
- X11 Window や `VstTimeInfo*` の整数ポインタは
  `pw_vst2_uintptr_to_ptr` で Go 側の `unsafe.Pointer` 変換を避ける

入力 `VstEvents` は MIDI のみを読み、SysEx は破棄する。`AEffect*` をキーに
した `sync.Map` で `Plugin` を引くため、`user` / `object` に Go ポインタを
埋めない。

### 内部プラグインの抽象化

`hosted` インターフェースで VST2 / VST3 / CLAP を共通化した。名前、
ベンダー、バージョン、UniqueID、カテゴリ、入出力数、パラメータ、
プログラム、MIDI 可否、state chunk、音声処理、activate / deactivate、
エディタ操作を扱う。パラメータ値は VST2 に合わせて常に正規化値 (0..1) で
受け渡しする。

各形式の実装:

- **VST2**: float / double の実装状況から内部処理モードを 1 つ選び、違う精度は
  変換する。`effProcessEvents`、`effGetChunk` / `effSetChunk`、エディタ
  opcode を内部プラグインへ転送する。内部からの `audioMasterProcessEvents`、
  `audioMasterAutomate`、`audioMasterBeginEdit` / `EndEdit`、
  `audioMasterUpdateDisplay`、`audioMasterNeedIdle` / `Idle` は VST2
  ホストへ転送する。
- **VST3**: `KeepModuleLoaded` でモジュールを保持する。float32 対応なら
  float32、そうでなければ float64 を内部処理に使う。MIDI は
  `vst3.MIDIEvent` に変換し、出力は VST2 イベントへ戻す。`effEditOpen` で
  `CreateView` → `AttachView`、`effEditIdle` で `IRunLoop` の fd とタイマー
  を処理する。
- **CLAP**: float32 のみなので double 入力は変換する。`EnterAudioThread` で
  process callback を CLAP のオーディオスレッドとしてマークする。
  `effEditOpen` で `CreateGUI("x11", false)` → `SetGUIParent` → `ShowGUI`、
  `effEditIdle` で `OnMainThread`、`FireTimers`、`TakeGUIRequests` を処理する。

`format/vst2.Host` には VST2 内部ホスト用に `Forward`、`TimeInfoFunc`、
`Automate`、`BeginEdit`、`EndEdit`、`UpdateDisplay`、`NeedIdle`、`Idle` を
追加した。

### パラメータ

- VST2 内部: 内部プラグインの正規化値をそのまま使う
- VST3 内部: `IEditController` の正規化値を使う。設定は controller を更新し、
  次の `process` の input parameter changes に予約する
- CLAP 内部: plain value を `min_value` / `max_value` で正規化する。CLAP の
  `clap_plugin_params` には `set_value` が無いため、`QueueParameter` で
  保留し、次の `process` の `CLAP_EVENT_PARAM_VALUE` に変換する

VST2 の `effGetParamName` / `Display` / `Label` は内部値を 8 バイトの
バッファへ切り詰めて返す。`effGetParameterProperties` は内部の
`VstParameterProperties` 相当の情報から組み立てる。

### state chunk と設定

`state.go` の chunk はマジック `PWV2STA\0`、バージョン 1、内部プラグインの
パス・ID・名前・ベンダー・プロダクト、VST2 内部 chunk、正規化パラメータ値を
含む。VST2 内部の `effGetChunk` はそのまま含め、VST3 / CLAP は完全な state
API が未実装のためパラメータ値だけを保存する。

`effSetChunk` では名前などの復元、停止中の内部プラグインの再ロード、
パラメータの復元、VST2 内部 chunk の適用を行う。内部を切り替えた場合は
`audioMasterIOChanged` を送る。AEffect の入出力数は state 復元前に確定する
必要があるため、初回ロード時は環境変数か設定ファイルが必要。

内部プラグインの選択は次の優先順位で解決する。

1. `PLUGWITH_VST2_PLUGIN` / `PLUGWITH_VST2_PLUGIN_ID`
2. `PLUGWITH_VST2_CONFIG` の設定ファイル
3. `.so` の隣の sidecar 設定ファイル
4. `-ldflags -X` の `defaultPluginPath` など

sidecar は `<plugwith-vst2.so>.conf`、次に `<plugwith-vst2>.conf` を探す。
`PLUGWITH_VST2_NAME` / `VENDOR` / `PRODUCT`、`PLUGWITH_VST2_DEBUG` も
使用できる。設定が無い場合やロードに失敗した場合は 2 in / 2 out の
パススルーとして読み込まれ、理由を stderr に出す。

### GUI

X11 のみ対応する。VST2 の `effEditOpen` で渡された親ウィンドウを内部
プラグインへ渡す。

- VST2 内部: `effEditGetRect` / `effEditOpen` / `effEditClose` /
  `effEditIdle` をそのまま転送する
- VST3 内部: `CreateView` → `AttachView` で X11 親ウィンドウへ埋め込む
- CLAP 内部: `clap.gui` の X11 API で埋め込む

VST2 ホストへは内部プラグインの対応状況に応じて `effFlagsHasEditor` を返す。
VST3 / CLAP で X11 埋め込みに対応しないプラグインはエディタ無しとして扱う。

### format パッケージと Nix

- `format/clap`: `ParameterCount` / `ParameterInfo` / `ParameterValue` /
  `ParameterText` / `QueueParameter` を追加
- `format/vst3`: `ParameterCount` / `Parameter` / `ParameterValue` /
  `SetParameterValue` / `ParameterString` を追加
- `format/clap` のテストフィクスチャに `PLUGWITH_PARAMS` 時のパラメータ実装を
  追加
- `default.nix`: `symlinkJoin` で CLI と VST2 プラグインをまとめ、
  `$out/lib/vst/plugwith-vst2.so` を生成する

## 設計判断と根拠

### Go の c-shared と小さな C シムで VST2 ABI を作る

VST2 は C ABI の `AEffect` と関数ポインタを要求する。Go の `//export` だけで
構造体レイアウトと関数ポインタを扱うより、`AEffect` とコールバックを C に
置き、Go の exported 関数へ橋渡しする方が安全で読みやすい。`AEffect` は
C メモリ上に置き、Go ポインタを `user` / `object` に埋めない。

### 内部プラグインの処理精度を 1 つに固定する

ラッパーは VST2 ホストに対して float32 / float64 の両方を広告し、内部
プラグインが対応する精度を優先する。違う精度はラッパーで変換するため、
float32 のみの VST2 プラグインに double の process が来てもヌル関数
ポインタを呼ばない。

### 設定を環境変数・sidecar・ldflags の三段構えにする

VST2 ホストはプラグインへコマンドライン引数を渡せない。プロセス全体で 1 つ
指定できる環境変数に加え、`.so` の隣の設定ファイルとビルド時の既定値を
用意した。複数の内部プラグインを使う場合は、設定ファイルを変えた別名の
`.so` を用意する運用にした。

### state chunk に設定も含める

VST2 ホストは state chunk をプロジェクトへ保存する。内部プラグインのパスと
ID を chunk に含めることで、環境変数が無い状態からでもプロジェクト復元時に
内部プラグインを選び直せる。ただし入出力数は state 復元前に確定している
必要があるため、初回ロード時は設定ファイルか環境変数が必要になる。

### GUI は VST2 ホストの親ウィンドウを再利用する

VST3 / CLAP 用に新しいトップレベルウィンドウを作ると、VST2 ホストの
ウィンドウ管理から外れる。`effEditOpen` の X11 Window ID を VST3 の
`AttachView`、CLAP の `SetGUIParent` に渡し、VST2 ホストのウィンドウ内に
埋め込む方針にした。

## 検証

```console
$ go test ./format/... ./runtime/vst2plugin ./cmd/plugwith-vst2 ./gui/x11
$ go vet ./format/... ./runtime/vst2plugin ./cmd/plugwith-vst2
$ go build -buildmode=c-shared -o plugwith-vst2.so ./cmd/plugwith-vst2
```

`cmd/plugwith-vst2` のテストで c-shared をビルドし、`go tool nm` で
`VSTPluginMain` のエクスポートを確認した。

`runtime/vst2plugin` のテストでは既存の C フィクスチャを使い、以下を確認した。

- VST2 / VST3 / CLAP の内部プラグインのロード
- float32 / float64 の処理と、float32 のみの VST2 内部への double 入力の変換
- VST2 ホストからのパラメータ設定・取得
- VST3 / CLAP のパラメータ API と CLAP の `QueueParameter`
- MIDI 入力が内部 CLAP / VST3 を通って出力されること
- VST2 state chunk のシリアライズ・復元
- 設定ファイルの解決順序
- `VstParameterProperties` の Go 側ミラーと C 側のサイズ一致

手動では、C の小さな VST2 ホストから `dlopen` / `VSTPluginMain` を呼び、
VST2 / VST3 / CLAP の各内部プラグインで以下を確認した。

- 音声が通ること
- `effGetChunk` が `PWV2STA` で始まる chunk を返すこと
- float32 / float64 の両方の process が動作すること
- CLAP / VST3 の MIDI 入力が VST2 ホストへ戻ること

この環境には JACK の開発ヘッダ (`jack/jack.h`) が無いため、`runtime/jack` を
含む `go test ./...` は実行できなかった。Nix も無いため `nix build` は未実行。

## 既知の制限

- VST3 / CLAP の完全な state に対応していない。state chunk に保存されるのは
  内部プラグインのパス・ID と正規化パラメータ値だけ。
- VST3 / CLAP のプログラム一覧・切り替えは未対応。VST2 ホストには
  プログラム数 0 として見える。
- VST3 / CLAP のエディタで変更したパラメータは VST2 ホストへ
  オートメーション通知されない。VST2 ホストからの `setParameter` は
  内部プラグインへ渡る。
- `effProcessEvents` は MIDI のみ転送し、SysEx 入力は破棄する。
  内部からの MIDI / SysEx 出力は VST2 ホストへ転送する。
- GUI は X11 のみ。VST3 / CLAP のフローティング、Wayland、Windows、
  macOS は未対応。
- VST3 / CLAP のライフサイクルは、VST2 ホストが同じメインスレッドから
  `effEditOpen` / `effEditIdle` / `effEditClose` を呼ぶ前提。
- VST2 ホストが `effSetBufferSize` を呼ばずにブロックサイズを大きくした場合、
  VST3 内部の `process` が activate 時の最大フレーム数を超える可能性がある。
  CLAP は `Process` 内で分割するが、VST3 はホストの通知に依存する。
- `p.mu` 保持中に VST2 ホストの `audioMaster` を呼ぶ箇所があり、ホストが
  同期的にプラグインへ戻る再入可能なコールバックは考慮していない。
- 1 つの `.so` につき 1 つの内部プラグイン。複数使う場合は設定ファイルを
  変えた別名の `.so` を用意する。
- Linux のみ検証。Nix パッケージの c-shared ビルドは未検証。

## 次回の作業

1. VST3 の `IComponent::getState` / `setState` と CLAP の `clap.state` を
   ラッパーの state chunk に統合する。
2. VST3 / CLAP のプログラムリストを VST2 の `numPrograms` /
   `effSetProgram` へ写像する。
3. VST3 / CLAP の出力パラメータ変更を `audioMasterAutomate` へ転送する。
4. 実際の DAW と Surge / Ildaeil で GUI 埋め込みと state 復元を検証する。
5. SysEx 入力の転送と VST2 SysEx レイアウトの実機検証。
6. 内部プラグイン切り替え時の AEffect 入出力数のホスト通知方法を検討する。
7. Nix 環境で `nix build` と生成した `.so` のロードを確認する。
8. リアルタイムスレッド内の割り当て削減とホストコールバックの
   再入安全性を改善する。
