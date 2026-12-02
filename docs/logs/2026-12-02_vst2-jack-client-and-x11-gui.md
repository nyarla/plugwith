# VST2 プラグインの JACK クライアント化と X11 GUI 表示

- 日付: 2026-12-02
- ブランチ: `jack-client`
- コミット:
  - `5616b08 feat(jack): add VST2 JACK client`
  - `0a09508 feat(jack): add X11 plugin editor support`

## 目的

VST2 プラグインを JACK クライアントとして読み込み、音声処理と MIDI 入出力を
行えるようにする。あわせて VST2 のプラグイン種別（Instrument / Effect など）
を検出し、JACK のポート構成へ反映する。

さらに `-gui` 指定時に VST2 プラグインのエディタを X11 ウィンドウ内に表示
できるようにする。今回のスコープはリアルタイム音声処理、MIDI、X11 GUI までで、
パラメータ操作 UI、プリセット管理、複数プラグインのチェインは対象外。

## 成果物

```
cmd/plugwith-jack-client/main.go      CLI、JACK クライアント起動、GUI 起動
cmd/plugwith-jack-client/client.go    JACK の process callback と VST2 音声処理
cmd/plugwith-jack-client/portplan.go  プラグイン種別から JACK ポート構成を決定
cmd/plugwith-jack-client/midi.go     JACK MIDI と VST2 イベントの変換
cmd/plugwith-jack-client/x11.go      X11 ウィンドウと VST2 エディタ
cmd/plugwith-jack-client/*_test.go   ポート構成・MIDI 長・X11 サイズ計算の単体テスト
host/instance.go                     Open / Instance（ロード済みプラグインの保持）
host/kind.go                         Kind と MIDI ケイパビリティ判定
host/host.go                         イベント送受信、sizeWindow、CanDo 応答
host/inspect.go                      Info に Kind / MIDI チャンネル / HasEditor を追加
cmd/plugwith/format.go               info 表示に Kind / MIDI / Editor を追加
host/testdata/gain.c                 processFloat を追加して音声処理テストを可能に
default.nix                          新コマンド・JACK 依存・vendorHash の更新
arion-compose.nix                    libjack2.dev を追加
.github/workflows/test.yml           libjack-jackd2-dev の導入
README.md                            使い方、ポート仕様、X11 GUI、制限の追記
go.mod / go.sum                      go-jack と xgb の追加
```

## 実装内容

### VST2 プラグインのロードと種別検出

`host.Open` と `host.Instance` を追加した。`ProbeWith` は `Open` の結果から
`Info` を返し、情報表示後は閉じる。JACK クライアントは `Instance` を保持して
プラグインをロードしたまま音声処理に使う。

`host.Kind` は以下を組み合わせてプラグイン種別を判定する。

- `effFlagsIsSynth`
- `effGetPlugCategory`
- `effGetNumMidiInputChannels` / `effGetNumMidiOutputChannels`

`Kind` は `instrument` / `effect` / `analysis` / `mastering` / `room-fx` /
`generator` などに分類する。`effFlagsIsSynth` はカテゴリより優先する。
カテゴリが Effect でも Synth フラグを持つプラグインがあるため。

MIDI 受信可否は `receiveVstEvents` / `receiveVstMidiEvent` と MIDI 入力
チャンネル数、Instrument かどうかで判定する。MIDI 送信可否は
`sendVstEvents` / `sendVstMidiEvent` と MIDI 出力チャンネル数で判定する。

### JACK ポート構成

`makePortPlan` は `Info` から以下のポートを作る。

- Instrument: `midi_in`、プラグインが宣言する音声出力。
  音声入力があるプラグインでは `audio_in_*` も作る。
- Effect / Analysis / Mastering など: プラグインが宣言する
  `audio_in_*` / `audio_out_*`。
- Generator: プラグインが宣言する音声出力（通常は入力なし）。
- MIDI 受信可能: `midi_in`。
- MIDI 送信可能: `midi_out`。

ポートは自動接続しない。JACK の patchbay または `jack_connect` で接続する。

### JACK process callback と音声処理

- JACK のサンプルレートとバッファサイズを `effSetSampleRate` /
  `effSetBufferSize` でプラグインへ通知する。
- プラグインが float32 処理に対応していれば `ProcessFloat`、そうでなければ
  `ProcessDouble` を使う。
- 音声入力ポートを VST2 バッファへコピーし、処理後に音声出力ポートへ戻す。
- 音声入力が 0 の Instrument でも C 側へ渡すポインタが有効になるよう、
  最低 1 チャンネルのダミーバッファを確保する。
- JACK のバッファサイズが大きくなった場合はプラグインのバッファを再確保する。
  process callback 中に再確保が発生した場合は、初回だけログを出す。

MIDI は `jack.Port.GetMidiEvents` の結果を `vst2.Events` に変換し、
`PlugProcessEvents` でプラグインへ渡す。プラグインから
`HostProcessEvents` で返された MIDI / SysEx は JACK の `midi_out` へ書き込む。
SysEx の C メモリは変換後に解放する。

### ホストコールバック

`host.Host` に以下を追加した。

- `SendEvents` / `ReceiveEvents`: `sendVstEvents` / `receiveVstEvents` などの
  `HostCanDo` 応答に使う。
- `ProcessEvents`: プラグインからホストへのイベント通知。
- `SizeWindow`: `audioMasterSizeWindow` 相当。エディタのリサイズ要求を受ける。

`HostCanDo` は MIDI イベント、タイム情報、`startStopProcess`、`sizeWindow`
など、実装済みの機能だけ Yes を返す。

JACK クライアントでは `effOpen` 中に MIDI 対応を問い合わせるプラグインが
あるため、ロード時は `SendEvents` / `ReceiveEvents` を楽観的に有効にし、
ポート作成後に実際のポート構成へ合わせて絞り込む。

### X11 GUI

`-gui` 指定時、`effFlagsHasEditor` を持つプラグインのエディタを X11
ウィンドウに表示する。

- X11 接続は `github.com/jezek/xgb` を使う。pure Go なので `libX11` の
  開発ファイルはビルドに不要。
- GUI を扱う goroutine は `runtime.LockOSThread` で OS スレッドに固定する。
  GUI ツールキットが同一スレッドを要求することが多いため。
- `effEditGetRect` でエディタサイズを取得する。取得できない場合は
  640x480 を使う。
- ホスト側で X11 の親ウィンドウを作成し、`WM_NAME` / `WM_CLASS` /
  `WM_PROTOCOLS` / `WM_NORMAL_HINTS` を設定してから `effEditOpen` に
  X11 Window ID を渡す。
- `WM_DELETE_WINDOW` を受けた場合、または X11 ウィンドウが破棄された場合は
  GUI を終了し、JACK クライアント全体を終了する。
- 約 60Hz で `effEditIdle` を呼び出し、X11 イベントとサイズ変更要求を処理する。
- 終了時は `effEditClose` を呼んでから X11 ウィンドウを破棄する。

`effEditTop` は `pipelined.dev/audio/vst2` で未 export のため、
`PlugEditIdle + 1` として opcode 値を定義している。

プラグインが `audioMasterSizeWindow` を送った場合は `Host.SizeWindow` から
X11 イベントループへサイズ要求を渡し、`ConfigureWindow` と
`WM_NORMAL_HINTS` の更新を行う。ウィンドウマネージャにリサイズを制限される
ことがないよう、サイズヒントを先に更新してからウィンドウをリサイズする。

### Nix / CI

- `default.nix` の `subPackages` に `cmd/plugwith-jack-client` を追加。
- `libjack2` / `libjack2.dev` / `pkg-config` を build inputs に追加。
- `CGO_ENABLE` の typo を `CGO_ENABLED` に修正。
- `proxyVendor` の vendorHash を go-jack 追加時と xgb 追加時に更新。
- CI で `libjack-jackd2-dev` をインストール。
- arion コンテナに `libjack2.dev` を追加。

## 設計判断と根拠

### `Probe` ではなく `Open` / `Instance` を追加

JACK クライアントでは情報収集後もプラグインをロードしたままにする必要がある。
`Probe` は情報収集後にプラグインを閉じるため、再度ロードするとプラグインの
静的状態や初期化コストの問題がある。`Open` で「ロード済み・開始済み」の
インスタンスを返し、`ProbeWith` はその薄いラッパーにした。

### プラグイン種別を JACK ポートへ反映

VST2 の `numInputs` / `numOutputs` だけでは Instrument と Effect の区別が
できない。一方、JACK では Instrument に MIDI 入力を用意する必要がある。
そこでカテゴリ、Synth フラグ、MIDI チャンネル数、CanDo を組み合わせて
ポート構成を決める。プラグインが宣言する音声 I/O はそのまま尊重する。

### X11 に xgb を使う

VST2 エディタは X11 Window ID を親として受け取る。Xlib を cgo で使うと
`libX11` の開発ファイルがビルド依存になるが、xgb は pure Go で X11
プロトコルを直接扱えるため、ビルド環境を増やさずに済む。

### GUI を閉じたら JACK クライアントも終了

GUI だけ閉じて音声処理を継続する状態は、操作手段のないクライアントが
残るため分かりにくい。今回は GUI を JACK クライアントのライフサイクルと
一致させ、ウィンドウを閉じたらプロセス全体を終了する。

### 新規ファイルと Nix の git-aware source

`nix build .` は git-aware source を使うため、未追跡の新規ファイルは
ビルド対象に含まれない。実装中に `host/kind.go` などが含まれず
`undefined: Kind` になったため、新規ファイルは `git add` してから
Nix ビルドする必要がある。

## 検証

```console
$ go test ./...
$ go vet ./...
$ go test -race ./...
```

`go test` は C フィクスチャをビルドして以下を確認する。

- `Probe` / `Scan` が従来どおり動く
- `Open` でロードしたプラグインを `ProcessFloat` で処理できる
- `HostCanDo` と `HostProcessEvents`、`HostSizeWindow` の応答
- JACK ポート構成、MIDI メッセージ長、X11 サイズ計算の単体テスト

この環境には JACK 開発ヘッダと X11 / JACK サーバがないため、検証時は
一時的な JACK ヘッダでコンパイルを補完した。JACK サーバ接続、実際の音声
ストリーム、実プラグインの X11 エディタ表示は未検証。

`nix build .` はこの環境に `nix` がないため未実行。vendorHash は
`proxyVendor` が使う Go module cache の NAR ハッシュを再現して更新した。

手動確認:

```console
$ plugwith-jack-client -h
$ plugwith info <ビルドした gain.so>
```

## 既知の制限・上流の注意点

- JACK クライアントはパラメータ操作 UI を持たない。操作はプラグイン自身の
  エディタに依存する。
- JACK のリアルタイムスレッド内で MIDI イベント変換やバッファ再確保の
  Go 割り当てが発生する。通常のバッファサイズでは動作するが、厳密な
  リアルタイム性は保証しない。
- GUI は X11 のみ対応。Wayland ネイティブ、macOS、Windows のエディタ表示は
  未対応。
- JACK ポートは自動接続しない。
- VST2 の `effEditTop` は上流パッケージで未 export のため数値で定義している。
  上流が対応したら置き換える。
- `pipelined.dev/audio/vst2` の既知の注意点（`dlerror` の `free`、
  `Plugin.Close` の callback マップ削除、AEffect の非公開）は引き続き残る。
- Linux のみ検証済み。macOS の `.vst` バンドル、Windows の `.dll` は未検証。

## 次回の作業

1. パラメータ設定・プリセット（チャンク）の保存
2. MIDI プログラム、ベンド、オートメーションの扱い
3. 複数プラグインのチェイン
4. JACK ポートの自動接続やセッション復元
5. Wayland / macOS / Windows の GUI 対応
6. リアルタイムスレッド内の割り当て削減（MIDI・バッファ管理）
