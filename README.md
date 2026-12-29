# plugwith

VST2 / VST3 / CLAP プラグインホスト（開発中）。プラグインの情報を表示する
スタンドアロン CLI `plugwith` と、VST2 / VST3 / CLAP プラグインを JACK
クライアントとして動かす `plugwith-jack-client` を実装しています。また、
VST2 / VST3 ホストから読み込めるラッパープラグイン `plugwith-vst2` /
`plugwith-vst3` を提供します。

## 必要なもの

- Go 1.26 以降
- cgo が使える C / C++ コンパイラ（`lib/vst2` が cgo を、
  VST3 対応が C++ の shim を使います）
- CLAP の C ヘッダ（`lib/clap/include` に同梱、追加の依存は不要）
- VST3 の C++ ヘッダ（`lib/vst3/include` に同梱、追加の依存は不要。MIT、
  `lib/vst3/include/LICENSE` を参照）
- JACK 2 の開発ファイル（`plugwith-jack-client` と `pwnet-jack` が `libjack` を使います）
- `plugwith-jack-client -gui` を使う場合は X11 の `DISPLAY`

Debian / Ubuntu では `libjack-jackd2-dev` をインストールしてください。
X11 接続は Go のバインディングを使うため、ビルドに `libX11` の開発ファイルは
必要ありません。

## ビルド

```console
$ go build -o plugwith ./cmd/plugwith
$ go build -o plugwith-jack-client ./cmd/plugwith-jack-client
$ go build -buildmode=c-shared -o plugwith-vst2.so ./cmd/plugwith-vst2
$ go build -buildmode=c-shared -o plugwith-vst3.so ./cmd/plugwith-vst3
```

## 使い方

```console
$ ./plugwith info /path/to/plugin.so
Path:              /usr/lib/vst/gain.so
Format:            VST 2.4
Name:              Gain
Product:           plugwith test plugin
Vendor:            nyarla
Category:          Effect
Kind:              effect
Unique ID:         tset (0x74736574)
Version:           1000
Vendor version:    1234
Inputs / outputs:  2 in / 2 out
MIDI inputs / outputs: 0 / 0
Parameters:        2
Programs:          2
Latency:           42 samples
Tail:              321 samples
Current program:   Init
Precision:         float32
Editor:            no
Flags:             floatProcessing, programChunks

Capabilities:
  ...
  bypass               no
  supportsDouble       yes

Parameters:
  #  Name  Value  Display  Unit  Kind
  0  Gain  0.5    +0.50    db    int 0..100
  1  Mode  1      +1.00    -     switch

Programs:
  0  Init
  1  Loud
```

サブコマンド:

| コマンド | 説明 |
| --- | --- |
| `plugwith info <plugin>...` | プラグインの情報を表示する（`plugwith <plugin>` も同じ） |
| `plugwith scan [path]...` | VST2 / VST3 / CLAP プラグインを走査して一覧表示する |
| `plugwith paths` | OS ごとの既定の VST2 ディレクトリを表示する |

オプション（`info` / `scan` 共通）:

| オプション | 説明 |
| --- | --- |
| `-json` | JSON で出力する（常に配列） |
| `-short` | パラメータ・プログラム・ケイパビリティ・bus の一覧を省略する |
| `-debug` | プラグインへの dispatch とホストコールバックを表示する |
| `-timeout <duration>` | 1 プラグインあたりの制限時間（既定 30s、0 で無効） |

オプションはプラグインのパスの後ろに書いても構いません
（`plugwith info plugin.so -json`）。

`scan` はディレクトリを再帰的に走査し、プラットフォームの VST2 拡張子
（Linux では `.so`）、`.vst3` バンドル、`.clap` を探します。`.vst3` バンドルは 1 プラグインとして扱い、
内部の `.so` を二重に列挙しません。明示したプラグインのパスは拡張子に
関係なく調べます。存在しないパスは警告してスキップし、残りのパスの走査は
継続します。`[path]` を省略したときの既定ディレクトリは VST2 のものです。

## VST3 プラグイン

`.vst3` バンドル（`Contents/<machine>-linux/*.so` を含むディレクトリ）は
`plugwith info` で情報を表示できます。バンドル内の共有ライブラリを直接
指定することもできます。1 つのモジュールが複数の audio module class を
公開する場合は、同じパスを持つ項目が複数表示されます。

```console
$ ./plugwith info /usr/lib/vst3/Gain.vst3
Path:                   /usr/lib/vst3/Gain.vst3
Format:                 VST3 (VST 3.8.1)
Name:                   Gain
Vendor:                 nyarla
Version:                1.2.3
Category:               Audio Module Class
Sub-category:           Fx, Analyzer
Kind:                   analysis
Unique ID:              11111111222233334444555566667777
Inputs / outputs:       2 in / 2 out
MIDI inputs / outputs:  1 / 0
Buses:                  1 audio in, 1 audio out, 1 event in
Parameters:             2
Programs:               2
Latency:                7 samples
Tail:                   none
Precision:              float32, float64
Editor:                 no
Module:                 /usr/lib/vst3/Gain.vst3/Contents/x86_64-linux/Gain.so
```

VST3 のパラメータは正規化値とプラグインの表示値を表示します。`Buses:` は
有効な audio / event bus（channel 数が 1 以上）の本数の要約で、`-short` を
付けない場合は bus ごとの
media type・direction・main / aux・channel 数・名前も表示します。aux の
audio 入力 bus は sidechain 入力です。`Inputs / outputs` と
`MIDI inputs / outputs` は全 bus の合計です。音声処理とエディタ表示は
`plugwith-jack-client` から利用できます。`plugwith scan` は `.vst3`
バンドルを再帰探索します。既定ディレクトリは VST2 のものだけです。

VST3 モジュールは一度ロードすると、プラグインの `ModuleExit` / `dlclose`
中に補助スレッドが動いていることによるクラッシュを避けるため、
`plugwith` の probe 子プロセスと `plugwith-jack-client` ではプロセス終了まで
保持します。probe 中はクラッシュを避けるために `createView` を呼ばないため、
`plugwith info` の VST3 `Editor:` は常に `no` になります。`Open` した
インスタンスでは `createView("editor")` が X11 埋め込み対応のビューを返せる
かを一度だけ確認し、`HasEditor` は「edit controller がある」ではなく
「X11 ビューを作れる」を表します。`plugwith-jack-client -gui` の事前確認も
この値を使います。

## CLAP プラグイン

`.clap` 拡張子のプラグインは `plugwith info` で情報を表示できます。
CLAP ライブラリは 1 ファイルに複数のプラグインを含められるため、その場合は
同じパスを持つ項目が複数表示されます。

```console
$ ./plugwith info /usr/lib/clap/gain.clap
Path:                   /usr/lib/clap/gain.clap
Format:                 CLAP 1.2.10
Name:                   Gain
Vendor:                 nyarla
Kind:                   effect
Unique ID:              jp.nyarla.plugwith.gain
Version:                1.2.3
Inputs / outputs:       unknown
MIDI inputs / outputs:  unknown
Parameters:             unknown
Programs:               unknown
Editor:                 no
Probe:                  descriptor only (ports, parameters, latency and state are not inspected)
Features:               audio-effect, stereo
```

`plugwith info` の CLAP 対応は descriptor から読み取れる情報（名前、
ベンダー、バージョン、features、URL など）だけを表示します。音声ポート数・
パラメータ数・レイテンシ・tail は `unknown` になり、`Probe:` 行で
descriptor のみを読んだことを明示します。JSON では `"descriptorOnly": true`
になります。`Path:` は入力が相対パスでも絶対パスで表示されます。`Open` する
`plugwith-jack-client` では、これらの能力情報と state を利用できます。
`plugwith scan` は `.clap` を再帰探索します。既定ディレクトリは VST2 の
ものだけです。

## JACK クライアント

VST2 / VST3 / CLAP プラグインを読み込み、そのプラグインを JACK クライアント
として公開します。形式はファイルから自動判定します（`.clap` / `.vst3`
拡張子、または `VSTPluginMain` / `clap_entry` / `GetPluginFactory` シンボルの
有無）。拡張子のないパスは VST2 → CLAP → VST3 の順に調べます。

```console
$ plugwith-jack-client /usr/lib/vst/gain.so
Plugin: Gain (effect)
Vendor: nyarla
Client: Gain
Ports:  audio_in_1, audio_in_2, audio_out_1, audio_out_2
Latency: 42 samples
Tail: 321 samples
2026-12-25T10:20:30.123Z [INFO] active; press Ctrl-C to quit
```

オプション:

| オプション | 説明 |
| --- | --- |
| `-name <name>` | JACK クライアント名（既定: プラグイン名） |
| `-plugin-id <id>` | bundled CLAP ライブラリ内のプラグイン、または VST3 の audio module class を選択する |
| `-state <file>` | 起動前にプラグイン state を読み込む |
| `-save-state <file>` | 終了時にプラグイン state を保存する |
| `-gui` | プラグインのエディタを X11 ウィンドウで表示する（VST2 / VST3 / CLAP） |
| `-gui-floating` | CLAP GUI を埋め込みではなくフローティングで表示する |
| `-gui-embedded` | CLAP GUI を強制的に埋め込みで表示する |
| `-double` | CLAP プラグインが対応する場合に 64-bit 音声を使う（CLAP 以外ではエラー） |
| `-log-level <level>` | ログの最小レベル（`debug` / `info` / `warn` / `error`、既定 `info`） |
| `-log-file <file>` | ログを標準出力の代わりにファイルへ追記する |
| `-debug` | debug ログを有効にする（`-log-level debug` の別名） |
| `-version` | バージョンを表示する |

ログの出力先とレベルは環境変数 `PLUGWITH_JACK_CLIENT_LOG_LEVEL` /
`PLUGWITH_JACK_CLIENT_LOG_FILE` でも指定でき、未指定の項目は共通の
`PLUGWITH_LOG_LEVEL` / `PLUGWITH_LOG_FILE` にフォールバックします。
コマンドライン引数が環境変数より優先されます。`logging` パッケージの
出力形式は `2026-12-25T10:20:30.123Z [INFO] message` です。レベルは次の
粒度で使い分けます。

- `debug`: プラグイン呼び出し・ホストコールバックと、サンプルレート、
  バッファサイズ、チャンネル数、MIDI イベント数、transport、xrun、
  CPU 負荷、ポート一覧を含むストリーム状態
- `info`: JACK のルーティング変更・ポート名変更、自クライアントのポート
  登録・再構成、transport 状態の変化、プラグインの再 activate、起動・終了
  などのイベント（他クライアントのポート登録・解除は `debug`）
- `warn`: xrun、処理失敗、バッファ拡大、port rescan の未適用、state 保存
  失敗など、継続可能だが注意を促す問題
- `error`: プラグイン読み込み失敗、JACK 接続失敗、致命的な再 activate
  失敗など、クライアントの実行を継続できないエラー

### プラグイン種別とポート

VST2 のカテゴリ（`effGetPlugCategory`）と `effFlagsIsSynth` から
プラグイン種別を判定し、JACK のポート構成に反映します。

| 種別 | ポート |
| --- | --- |
| Instrument（Synth / IsSynth） | `midi_in` と、プラグインが宣言する音声出力。音声入力があるプラグインでは `audio_in_*` も作成 |
| Effect / Analysis / Mastering など | プラグインが宣言する `audio_in_*` と `audio_out_*` |
| Generator | プラグインが宣言する音声出力（通常は入力なし） |
| MIDI 送受信に対応するプラグイン | 上記に加えて `midi_in` / `midi_out` |

MIDI を受け取れるかは `receiveVstEvents` / `receiveVstMidiEvent` の
`effCanDo`、`effGetNumMidiInputChannels`、および Instrument かどうかで
判定します。MIDI を送信できるかは `sendVstEvents` / `sendVstMidiEvent` と
`effGetNumMidiOutputChannels` で判定し、Yes の場合だけ `midi_out` を
作成します。

VST3 では `IComponent::getBusCount` / `getBusInfo` が返す audio bus の
`channelCount` を合計した数だけ `audio_in_*` / `audio_out_*` を作成します。
aux の audio 入力 bus（sidechain）のチャンネルは `sidechain_in_*` という
名前になります。チャンネル順はプラグインへ渡す bus 順のままで、名前だけ
で main 入力と sidechain 入力を区別できます。sidechain が main 入力の間に
挟まる場合は `audio_in_*` の番号が飛ぶことがあります（例: `audio_in_1`,
`audio_in_2`, `sidechain_in_1`, `audio_in_4`）。event bus に入力があれば
`midi_in`、出力があれば `midi_out` を作成します。複数の event bus は 1 本の
MIDI ポートにまとめられ、bus ごとの区別は残りません。音声 bus も event bus
も持たないコンポーネントにはポートを作成しません。

CLAP では `clap.audio-ports` 拡張の各ポートの `channel_count` を合計した
数だけ `audio_in_*` / `audio_out_*` を作成します。`clap.note-ports` に
入力ポートがあれば `midi_in`、出力ポートがあれば `midi_out` を作成します。
`clap.audio-ports` を持たないプラグインには音声ポートを作成しません。

ポートは自動接続しません。`jack_connect` や patchbay で接続してください。

```console
$ jack_connect system:capture_1 Gain:audio_in_1
$ jack_connect system:capture_2 Gain:audio_in_2
$ jack_connect Gain:audio_out_1 system:playback_1
$ jack_connect Gain:audio_out_2 system:playback_2
```

サンプルレートとバッファサイズは JACK から取得し、VST2 では
`effSetSampleRate` / `effSetBufferSize`、VST3 では `setupProcessing` で
プラグインへ通知します。JACK 側でバッファサイズが変わった場合はホスト側の
バッファを再確保し、VST3 では必要に応じて 1 サイクルを複数の `process` に
分割します。VST2 / VST3 の処理精度はプラグインが float 処理に対応していれば
float32、そうでなければ float64 を使います。CLAP は既定で float32 を使い、
`-double` を指定すると全 audio port が 64-bit 対応のときだけ float64 を使います。

VST3 と CLAP では JACK のバッファサイズ以上（最低 8192 フレーム）を最大
ブロックサイズとして activate します。JACK 側でバッファが大きくなった場合は
1 回の JACK サイクルを複数の `process` 呼び出しに分割します。CLAP の
`start_processing` / `stop_processing` は JACK の process コールバック
（オーディオスレッド）で呼び、サンプルレートが変わったときは停止完了後に
メインスレッドで deactivate / activate し直します。CLAP の 64-bit 処理は
`clap.audio-ports` の `CLAP_AUDIO_PORT_SUPPORTS_64BITS` を見て選びます。
JACK クライアントは終了までプラグインのモジュールを保持するため、終了時に
VST2 の `dlclose`、CLAP の `clap_entry.deinit` / `dlclose`、VST3 の
`ModuleExit` は呼びません。

VST3 の activate / deactivate とサンプルレート変更時の再 activate は
メインスレッドで行い、process コールバックとは mutex で直列化します。

### X11 GUI

`effFlagsHasEditor` を持つ VST2 プラグイン、`IEditController::createView` が
X11 ビューを返す VST3 プラグイン、CLAP GUI に対応するプラグインは `-gui` で
エディタを表示できます。

```console
$ plugwith-jack-client -gui /usr/lib/vst/some-synth.so
Plugin: Some Synth (instrument)
Client: Some_Synth
Ports:  audio_out_1, audio_out_2, midi_in
Editor: X11 window opened
2026-12-25T10:20:30.123Z [INFO] active; press Ctrl-C to quit
```

X11 への接続は Go の X11 バインディング（`github.com/jezek/xgb`）で行い、
VST2 の `effEditGetRect` / `effEditOpen` / `effEditIdle` / `effEditClose` を
GUI スレッドで呼び出します。プラグインが `audioMasterSizeWindow` で要求
したサイズ変更も X11 ウィンドウへ反映します。GUI を閉じると JACK
クライアントも終了します。

`-gui` は `DISPLAY` が設定された X11 環境で使用してください。プラグインが
エディタを持たない場合はエラーになります。

VST3 では `IEditController::createView("editor")` でビューを作成し、
`IPlugView::isPlatformTypeSupported("X11EmbedWindowID")` を確認してから
X11 ウィンドウへ `attached()` します。プラグインからの
`IPlugFrame::resizeView` は X11 ウィンドウのリサイズと `IPlugView::onSize`
に反映します。VSTGUI や DPF/DGL ベースの GUI が必要とする Linux の
`IRunLoop` もホスト側で提供し、登録されたファイルディスクリプタとタイマーを
メインスレッドで処理します。XEmbed の `EMBEDDED_NOTIFY` とフォーカス移動も
CLAP と同じように行います。

CLAP では `clap.gui` 拡張の X11 API を使います。プラグインが
`get_preferred_api` でモードを指定していればそれに従い、指定がなければ
埋め込み（`is_floating=false`）を試します。Wayland セッション
（`WAYLAND_DISPLAY` または `XDG_SESSION_TYPE=wayland`）では Xwayland の
埋め込みが真っ黒になることがあるため、フローティングに対応していれば
フローティングを使います。

埋め込み GUI が直後に閉じられた場合や、子ウィンドウが表示されていない
場合は、一度だけフローティングで再試行します。最初からフローティングを
使う場合は `-gui-floating` を指定してください。ウィンドウのリサイズは、
プラグインが `can_resize` を返す場合は X11 のウィンドウ操作に追従し、
プラグインからの `request_resize` も反映します。`clap_host_gui` の
`request_show` / `request_hide` / `closed` も処理します。

古い `clap-juce-extensions` を使うプラグイン（Odin2 など）は、
`clap_plugin_gui.show()` を実装せず常に false を返します。この場合でも
`set_parent` の時点でプラグインの X11 子ウィンドウが作られていれば、
ホストは表示を継続します。子ウィンドウも作られない場合だけエラーにします。

CLAP のホスト拡張として `clap.timer-support` と `clap.thread-check` を
公開します。`clap-juce-extensions`（JUCE ベース）と DPF/DGL ベースの GUI は
ホストのタイマーで GUI のイベントループを回すため、timer-support が無いと
ウィンドウが黒いまま操作できません。
ホストはプラグインの X11 子ウィンドウをマップし、入力フォーカスを
プラグインへ移し、XEMBED の FOCUS_IN / WINDOW_ACTIVATE を送ります。
プラグインのウィンドウをホスト側で消去・再描画することはしません。
埋め込み GUI の起動に失敗した場合は、プラグインが対応していれば
フローティング GUI で一度だけ再試行します。

## VST2 プラグインとして使う

`plugwith-vst2` は VST2 プラグイン（共有ライブラリ）としてビルドでき、
VST2 ホストから読み込むと内部で VST2 / VST3 / CLAP のいずれか 1 つを
ホストします。VST2 しか読み込めないホストで VST3 や CLAP を使うための
ブリッジです。

```console
$ go build -buildmode=c-shared -o plugwith-vst2.so ./cmd/plugwith-vst2
```

Nix パッケージでは `$out/lib/vst/plugwith-vst2.so` にインストールされます。

内部プラグインは環境変数で指定します。

```console
$ PLUGWITH_VST2_PLUGIN=/usr/lib/vst3/Surge.vst3 \
  your-vst2-host /path/to/plugwith-vst2.so
```

| 環境変数 | 説明 |
| --- | --- |
| `PLUGWITH_VST2_PLUGIN` | 内部プラグインのパス |
| `PLUGWITH_VST2_PLUGIN_ID` | bundled CLAP のプラグイン ID、または VST3 の class ID |
| `PLUGWITH_VST2_NAME` | VST2 ホストに表示する名前（既定: 内部プラグイン名） |
| `PLUGWITH_VST2_VENDOR` | ベンダー名（既定: 内部プラグインのベンダー） |
| `PLUGWITH_VST2_PRODUCT` | プロダクト名 |
| `PLUGWITH_VST2_CONFIG` | 下記の設定ファイルを明示する |
| `PLUGWITH_VST2_LOG_LEVEL` | ログの最小レベル（`debug` / `info` / `warn` / `error`、既定 `info`） |
| `PLUGWITH_VST2_LOG_FILE` | ログを標準エラー出力の代わりにファイルへ追記する |
| `PLUGWITH_VST2_DEBUG` | `1` で debug ログを有効にする（`PLUGWITH_VST2_LOG_LEVEL=debug` の別名） |

VST2 ラッパーはコマンドライン引数を受け取らないため、ログ設定は環境変数で
指定します。`PLUGWITH_VST2_LOG_LEVEL` / `PLUGWITH_VST2_LOG_FILE` が設定されて
いる場合は共通の `PLUGWITH_LOG_LEVEL` / `PLUGWITH_LOG_FILE`
（`plugwith-jack-client` と共通）より優先され、どちらも未指定なら既定の
`info` と標準エラー出力を使います。ログは次の粒度で出力します。

- `debug`: VST2 dispatch と内部プラグインホストのコールバックに加え、
  サンプルレート、バッファサイズ、チャンネル数、MIDI イベント数、処理ブロック数、
  レイテンシ / tail、処理精度、state・editor 状態を含む詳細なストリーム状態
- `info`: プラグインの読み込み、サンプルレート・バッファサイズの変更、
  activate / deactivate、state 復元、エディタ開閉、終了などのイベント
- `warn`: 設定読み込み失敗、state 復元拒否・失敗、エディタ開始失敗、
  無音処理へのフォールバック、process 失敗など継続可能な問題
- `error`: AEffect 確保失敗、内部プラグインの読み込み・resume 失敗、
  内部 VST3 / CLAP の停止、パニック回収など処理の継続が難しいエラー

同じ `.so` を複数のプラグインで使う場合は、`.so` の隣に設定ファイルを
置きます。設定ファイルは `<plugwith-vst2.so>.conf`、または拡張子を除いた
`<plugwith-vst2>.conf` の順に探します。

```ini
# plugwith-vst2.so.conf
plugin = /usr/lib/vst3/Surge.vst3
plugin-id = 0123456789abcdef0123456789abcdef
name = Surge XT (wrapped)
vendor = nyarla
```

設定は環境変数、設定ファイル、`-ldflags -X` で埋め込んだ既定値の順に
マージされ、環境変数が最も優先されます。環境変数でプラグインを指定した
場合も、明示設定ファイルがなければ sidecar を読み、未設定のフィールド
だけを補います。設定したプラグインのパスは読み込み時に絶対パスへ正規化
されます。ビルド時に固定する場合は次の変数を使えます。

```console
$ go build -buildmode=c-shared \
  -ldflags "-X github.com/nyarla/plugwith/runtime/vst2plugin.defaultPluginPath=/usr/lib/vst3/Surge.vst3" \
  -o plugwith-vst2.so ./cmd/plugwith-vst2
```

`defaultPluginID` / `defaultName` / `defaultVendor` も同様に指定できます。

音声処理は float32 / float64 の両方を受け付けます。内部プラグインが
float32 のみ、または float64 のみの場合は、ラッパーが変換します。内部
プラグインが MIDI 入力を受け取れる場合は VST2 の `effProcessEvents` を
転送し、MIDI 出力を持つ場合は `audioMasterProcessEvents` で VST2 ホストへ
転送します。SysEx の入力は現時点では破棄します。

内部 VST3 の複数 audio bus は平坦化され、VST2 ホストには合計チャンネル数の
1 組として見えます。sidechain / aux 入力の区別は VST2 ホスト側には残りません。

エディタは X11 のみ対応しています。VST2 の `effEditOpen` で渡された
親ウィンドウを内部プラグインへ渡します（VST3 / CLAP はホストのウィンドウに
埋め込みます）。`effEditIdle` で VST3 の `IRunLoop` と CLAP のタイマー・
`on_main_thread` を処理します。

VST2 の state chunk には内部プラグインのパス・ID、内部プラグインの完全な
state（VST2 は bank / program chunk、VST3 は component / controller、
CLAP は `clap.state`）、正規化パラメータ値を保存します。state は長さ付き
フィールドと CRC32 を持つ形式で、未知フィールドを読み飛ばせるため、将来の
フィールド追加でも古い実装が壊れません。旧形式の state も読み込めます。
パラメータは内部プラグインの安定 ID を優先して復元し、ID を持たない VST2
内部では index を使います。VST3 内部のプログラム一覧と切り替え（program
change パラメータ経由）に対応します。
CLAP にはプログラムの概念がないため、プログラム操作はありません。

state はホストのプロジェクトファイルに保存されるため、読み込む側では
中身を信頼しません。state に記録された内部プラグインのパス・ID は、
現在の設定（環境変数・設定ファイル・`-ldflags`）と照合します。一致しない
state はパラメータも内部 chunk も含めて丸ごと拒否し、理由をログに
出力します。`effSetChunk` から内部プラグインを切り替えることはできない
ため、別のプラグインへ差し替えたい場合は設定を変更してラッパーを読み込み
直してください。パスの比較では相対パス・絶対パス・シンボリックリンクの
違いを吸収します。設定側のパスは読み込み時に絶対化して state へ記録します。
旧 state に記録された相対パスはプロセスの作業ディレクトリ基準で解決される
ため、作業ディレクトリが変わると一致せず拒否されます。`effSetChunk` は
chunk を読み戻して反映を検証し、chunk 非対応や無視された復元は成功扱いに
しません。state で表示名・ベンダー・プロダクトが変わった場合は、内部
プラグインの identity を再計算して `audioMasterUpdateDisplay` でホストへ
通知します。

内部 VST2 の `effEditOpen` が失敗した場合はラッパーも失敗を返します。
内部プラグインの `Resume` に失敗した場合は、外側ホストが成功と判断しても
process は出力を無音で埋め、理由をログに出力します（VST2 の
`effMainsChanged` には失敗を返す規約がありません）。外側ホストが time info
を提供しない場合、内部 VST2 には `receiveVstTimeInfo` を提供すると嘘を
つかず、`sendVstTimeInfo` も 0 を返します。

設定が見つからない場合や内部プラグインの読み込みに失敗した場合でも、
`plugwith-vst2` は 2 in / 2 out のパススルー・プラグインとして読み込まれ、
理由をログに出力します。

## VST3 プラグインとして使う

`plugwith-vst3` は VST3 プラグイン（共有ライブラリ）としてビルドでき、
VST3 ホストから読み込むと内部で VST2 / VST3 / CLAP のいずれか 1 つを
ホストします。VST3 しか読み込めないホストで VST2 や CLAP を使うための
ブリッジです。

```console
$ go build -buildmode=c-shared -o plugwith-vst3.so ./cmd/plugwith-vst3
```

Nix パッケージでは
`$out/lib/vst3/plugwith-vst3.vst3/Contents/x86_64-linux/plugwith-vst3.so`
にインストールされます。

内部プラグインは環境変数で指定します。

```console
$ PLUGWITH_VST3_PLUGIN=/usr/lib/vst/some-synth.so \
  your-vst3-host /path/to/plugwith-vst3.so
```

| 環境変数 | 説明 |
| --- | --- |
| `PLUGWITH_VST3_PLUGIN` | 内部プラグインのパス |
| `PLUGWITH_VST3_PLUGIN_ID` | bundled CLAP のプラグイン ID、または VST3 の class ID |
| `PLUGWITH_VST3_NAME` | VST3 ホストに表示する名前（既定: 内部プラグイン名） |
| `PLUGWITH_VST3_VENDOR` | ベンダー名（既定: 内部プラグインのベンダー） |
| `PLUGWITH_VST3_PRODUCT` | プロダクト名 |
| `PLUGWITH_VST3_CONFIG` | 下記の設定ファイルを明示する |
| `PLUGWITH_VST3_LOG_LEVEL` | ログの最小レベル（`debug` / `info` / `warn` / `error`、既定 `info`） |
| `PLUGWITH_VST3_LOG_FILE` | ログを標準エラー出力の代わりにファイルへ追記する |
| `PLUGWITH_VST3_DEBUG` | `1` で debug ログを有効にする（`PLUGWITH_VST3_LOG_LEVEL=debug` の別名） |
| `PLUGWITH_VST3_IDLE_THREAD` | `1` で `IRunLoop` の無いホスト向け補助 idle スレッドを有効にする（CLAP / JUCE では非推奨） |

VST3 ラッパーはコマンドライン引数を受け取らないため、ログ設定は環境変数で
指定します。`PLUGWITH_VST3_LOG_LEVEL` / `PLUGWITH_VST3_LOG_FILE` が設定されて
いる場合は共通の `PLUGWITH_LOG_LEVEL` / `PLUGWITH_LOG_FILE`
（`plugwith-jack-client` と共通）より優先され、どちらも未指定なら既定の
`info` と標準エラー出力を使います。`PLUGWITH_VST3_LOG_LEVEL` が未指定なら
`PLUGWITH_VST3_DEBUG=1` が共通の `PLUGWITH_LOG_LEVEL` より優先され、
`PLUGWITH_VST3_LOG_LEVEL` は旧 `PLUGWITH_VST3_DEBUG` より優先されます。不正な
レベルや開けないログファイルでは stderr に警告を出し、既定の `info`・標準
エラー出力へフォールバックします。ログは次の粒度で出力します。

- `debug`: 代表的な VST3 ホスト呼び出し、C++ shim の editor timer / idle
  診断、内部プラグインホストの診断に加え、サンプルレート、バッファサイズ、
  チャンネル数、パラメータ / プログラム数、MIDI イベント数、処理ブロック数、
  処理精度、レイテンシ / tail、transport、エディタサイズ、state・editor
  状態、編集キューを含む詳細なストリーム状態
- `info`: プラグインの読み込み、サンプルレート・バッファサイズの変更、
  activate / deactivate、state 復元、エディタ開閉・リサイズ、終了などの
  イベント
- `warn`: 設定読み込み失敗、state 復元拒否・失敗、state 保存失敗・サイズ超過、
  エディタ開始・リサイズ失敗、編集キュー溢れ、無音処理へのフォールバック、
  process 失敗、内部プラグインの close 失敗など継続可能な問題
- `error`: 内部プラグインの検査・読み込み失敗、activate 失敗、内部プラグイン
  の停止、パニック回収など処理の継続が難しいエラー

同じ `.so` を複数のプラグインで使う場合は、`.so` の隣に設定ファイルを
置きます。設定ファイルは `<plugwith-vst3.so>.conf`、または拡張子を除いた
`<plugwith-vst3>.conf` の順に探します。内容は `plugwith-vst2` と同じです。

```ini
# plugwith-vst3.so.conf
plugin = /usr/lib/vst3/Surge.vst3
plugin-id = 0123456789abcdef0123456789abcdef
name = Surge XT (VST3 wrapped)
vendor = nyarla
```

設定は環境変数、設定ファイル、`-ldflags -X` で埋め込んだ既定値の順に
マージされ、環境変数が最も優先されます。環境変数でプラグインを指定した
場合も、明示設定ファイルがなければ sidecar を読み、未設定のフィールド
だけを補います。設定したプラグインのパスは読み込み時に絶対パスへ正規化
されます。ビルド時に固定する場合は次の変数を使えます。

```console
$ go build -buildmode=c-shared \
  -ldflags "-X github.com/nyarla/plugwith/runtime/vst3plugin.defaultPluginPath=/usr/lib/vst3/Surge.vst3" \
  -o plugwith-vst3.so ./cmd/plugwith-vst3
```

`defaultPluginID` / `defaultName` / `defaultVendor` も同様に指定できます。

VST3 の audio bus は入力・出力それぞれ 1 本で、内部プラグインのチャンネル
数をそのまま公開します。MIDI を受け取れる内部プラグインには event 入力
bus を、MIDI を送信できる場合は event 出力 bus を作成します。内部
プラグインの複数バス構成は平坦化されるため、VST3 ホスト側には 1 本の
bus として見えます。sidechain / aux 入力や複数の event bus の区別は VST3
ホスト側には残りません。

処理は float32 / float64 の両方に対応します。内部プラグインが片方だけに
対応する場合はラッパーが変換します。VST3 ホストからの note / poly
pressure / MIDI CC / SysEx は内部プラグインの MIDI 入力へ変換し、内部
プラグインの MIDI 出力は VST3 の event に戻します。VST2 内部プラグインの
オートメーションは VST3 のパラメータ変更としてホストへ通知します。
`beginEdit` / `endEdit` / `updateDisplay` は `IComponentHandler` の gesture
通知として別経路で渡し、オーディオスレッドの process が消費することは
ありません。

パラメータは VST3 の ParamID として内部プラグインの安定 ID を公開し、
`IEditController` の表示文字列・ステップ数・オートメーション可否を内部
プラグインから取得します。安定 ID を持たない VST2 内部では 0 から始まる
インデックスを ParamID として使います。オートメーションと state も同じ
ID で対応付けます。内部プラグインのプログラム一覧は `IUnitInfo` の
program list として公開します。VST3 内部は program change パラメータ経由で
切り替え、VST2 内部は `SetProgram` 経由で切り替えます。CLAP にはプログラムの
概念がありません。VST3 が複数の program list を持つ場合は先頭のリストだけを
公開します。

state は VST3 の `IComponent::getState` / `setState` と
`IEditController::getState` / `setState` に保存します。ラッパーの設定、
内部プラグインの完全な state（VST2 は bank / program chunk、VST3 は
component / controller、CLAP は `clap.state`）、正規化パラメータ値を
含みます。state は長さ付きフィールドと CRC32 を持つ形式で、未知フィールド
を読み飛ばせます。旧形式の state も読み込めます。パラメータは安定 ID を
優先して復元し、ID を持たない VST2 内部では index を使います。

state はホストのプロジェクトファイルに保存されるため、読み込む側では
中身を信頼しません。state に記録された内部プラグインのパス・ID は、
現在の設定と照合し、一致しない state はパラメータも内部 chunk も含めて
丸ごと拒否します。`setState` はその場合に失敗を返し、理由をログに
出力します。state から内部プラグインを切り替えることはできないため、
別のプラグインへ差し替えたい場合は設定を変更してラッパーを読み込み直して
ください。パスの比較では相対パス・絶対パス・シンボリックリンクの違いを
吸収します。設定側のパスは読み込み時に絶対化して state へ記録します。
旧 state に記録された相対パスはプロセスの作業ディレクトリ基準で解決される
ため、作業ディレクトリが変わると一致せず拒否されます。

エディタは X11 のみ対応しています。VST3 ホストから渡された X11 親
ウィンドウを内部プラグインの VST2 / VST3 / CLAP エディタへそのまま渡し、
ラッパー自身の `IPlugView` がサイズとライフサイクルを中継します。CLAP /
VST3 の内部エディタには `gui/x11` の XEmbed 処理を使い、
`XEMBED_EMBEDDED_NOTIFY`、子ウィンドウの map、フォーカス移動を行います。

内部プラグインの `OnMainThread` / timer / host request は、ホストの idle
に依存しない `pluginhost` の 16ms メインスレッドサービスが回します。
VST3 ラッパーの controller gesture（`beginEdit` / `endEdit` /
`restartComponent`）は、エディタを開いていないホストでも `Bridge` の
16ms サービス goroutine が外側 `IComponentHandler` へ配信します。

ホストが Linux の `IRunLoop` を提供する場合、外側 `IPlugView` の tick も
内部エディタの idle と controller の編集通知に使います。`IRunLoop` が無い
ホストでは外側 view の tick は既定で無効ですが、内部プラグインの idle は
上記の 16ms サービスが回すため停止しません。どうしても外側 view の tick が
必要な場合だけ `PLUGWITH_VST3_IDLE_THREAD=1` で 16ms 間隔の補助スレッドを
使えますが、CLAP プラグインによっては UI がフリーズすることがあります。

VST3 のクラス ID は内部プラグインの class ID / CLAP ID と表示名から生成
するため、設定の異なる複数の `.so` を同じホストへ読み込んでも衝突せず、
内部プラグインを移動してもホストのセッションから同じクラスとして解決
できます。安定 ID を持たない内部プラグインだけはパスを最後のフォール
バックに使います。1 つの VST3 モジュール
から複数インスタンスを作成した場合、各 component はそれぞれ別の内部
プラグインインスタンスを持ちます。ホストが component と controller を
`IConnectionPoint` で接続すると、controller は component と同じ内部
インスタンスを共有します。

設定が見つからない場合や内部プラグインの読み込みに失敗した場合でも、
`plugwith-vst3` は 2 in / 2 out のパススルー・プラグインとして読み込まれ、
理由をログに出力します。

## ネットワーク実行形態（pwnet）

Linux ネイティブ環境でデーモン（`pwnet-daemon`）・エージェント（`pwnet-agent`）・
プラグインホスト（`pwnet-plugin-host`）・コントロールクライアント（`pwnetctl`）・
JACK ブリッジクライアント（`pwnet-jack`）を連携させる pwnet の実行手順、
自動テスト、既知の制限、任意の LAN 手動確認は `docs/network/runbook.md` を
参照してください。

現行実装は次の機能を備えています。

- **任意プラグインの読み込み**: エージェントが許可した VST2 / VST3 / CLAP を
  形式・パス・任意のプラグイン ID で 1 つ選択し、プラグインホストが実プラグインを
  読み込んで実チャネル数・MIDI ポート・latency / tail などを返します。
- **パラメータ操作**: `param.list` / `param.get` / `param.set` で正規化値
  `[0, 1]` の一覧・取得・設定・表示値を扱い、プラグイン処理中の
  `event.param_changed` を `pwnetctl` / `pwnet-jack` へ通知します。
- **連続音声ストリーム**: 入力・出力チャネル数を独立させた非対称ストリーム
  （片方向 0 チャネルを含む）を `framesPerPacket` 周期で連続処理します。
  受信側は順序入れ替え・重複・古いパケット・欠落を固定容量バッファで扱い、
  統計を保持します。ワイヤは float32 planar 固定で、double のみ対応する
  プラグインはプラグインホスト内で変換します。
- **MIDI ストリーム**: `media = midi` の UDP パケットで MIDI 1.0 の生メッセージと
  SysEx を音声と同じ `samplePos` 軸に載せ、1 インスタンスに対して音声と MIDI を
  同時に 1 本ずつ利用できます。形式ごとの変換は VST2 の MIDI / SysEx、VST3 の
  MIDI 1.0 と `IMidiMapping` 済み CC、CLAP の raw MIDI / SysEx の範囲です。
- **検証用クライアント**: `pwnetctl` は既存の疑似入出力・`ramp-pair-v1` ゴールデン
  検証を維持しつつ、任意プラグインの選択・`-format`・`-plugin-id`・`-list-params`・
  `-param`・`-log-param-changes` に対応します。`pwnet-jack` は JACK の音声/MIDI
  ポートと pwnet の音声/MIDI ストリームをブリッジし、起動時のパラメータ適用と
  変更通知ログを提供します。JACK ポートは自動接続せず、サンプルレート変換も
  行いません。

ビルド例:

```console
$ go build -o pwnet-daemon ./cmd/pwnet-daemon
$ go build -o pwnet-agent ./cmd/pwnet-agent
$ go build -o pwnet-plugin-host ./cmd/pwnet-plugin-host
$ go build -o pwnetctl ./cmd/pwnetctl
$ CGO_LDFLAGS=-L/lib go build -o pwnet-jack ./cmd/pwnet-jack
```

Wine prefix 上の Windows プラグイン、ネイティブ Windows / macOS プラグインホスト、
MIDI 2.0、CLAP の note dialect 変換、state 保存・復元、複数デーモンのフェデレーション、
複数インスタンス・グラフ・fan-out、IPC 共有グループ、GUI 表示、transport 同期は
現在の対象外です。

`pwnet-daemon`・`pwnet-agent`・`pwnet-plugin-host`・`pwnet-jack` は共通の `logging`
パッケージを使い、`-log-level` / `-log-file` とコマンド別の
`PWNET_DAEMON_LOG_*` / `PWNET_AGENT_LOG_*` / `PWNET_PLUGIN_HOST_LOG_*` /
`PWNET_JACK_LOG_*` でログを制御します（既定は `info`、コマンドライン引数が
環境変数より優先）。`pwnet-jack` は `-debug` にも対応します。コマンド別の
環境変数が未指定の項目はグループ共通の `PWNET_LOG_LEVEL` / `PWNET_LOG_FILE`、
さらに共通の `PLUGWITH_LOG_LEVEL` / `PLUGWITH_LOG_FILE` の順にフォールバック
します。`pwnet-daemon` と `pwnet-agent` の既定出力先は標準出力、
`pwnet-plugin-host` は標準出力をローカル IPC に使うため既定出力先を標準エラー
出力にします（`-log-file` 指定時はファイルへ追記）。`pwnet-daemon` では
`debug` はリクエスト受信・ハートビート・イベント転送などの詳細な動作ログ、
`info` は待ち受け・停止・接続・ノード登録・セッション / インスタンス / 接続の
作成終了などの内部イベント、`warn` はハートビートタイムアウト・不正な要求・
ロールバック・イベント転送失敗などの動作上の警告、`error` は待ち受け失敗や
サーバ異常終了などの動作上のエラーです。`pwnet-agent` では `debug` はカタログ
構築・接続・hello・ハートビート・イベント受信・プラグインホスト操作・
ストリーム要求の詳細な動作ログ、`info` はデーモンへの接続・登録・停止・
インスタンス / ストリーム / セッションの作成終了などの内部イベント、`warn` は
不正な要求・プラグインホストの起動失敗や異常終了・要求失敗・通知送信失敗などの
動作上の警告、`error` は設定エラー・接続 / 登録失敗・接続断やハートビート失敗に
よる停止などの動作上のエラーです。`pwnet-plugin-host` では `debug` は起動設定・
ローカル IPC の要求受信と応答書き込み・プラグイン読み込み・ストリーム操作・
音声パケット処理・受信ループの開始停止と処理数の詳細な動作ログ、`info` は UDP
ソケットのバインド・`ready` 通知・プラグインインスタンスの作成 / 破棄 / 終了・
ストリームの作成 / 開始 / 停止・`shutdown` 要求と停止などの内部イベント、`warn` は
不正なローカル IPC メッセージ・重複や未作成のインスタンス操作・ストリーム検証や
バインドの失敗・プラグイン読み込み / 終了の失敗・音声パケットの破棄や処理 /
送信失敗・受信ループの失敗・後始末の失敗などの動作上の警告、`error` は設定 /
起動エラー・UDP バインドや `ready` 通知の失敗・ローカル IPC の読み書きやフレーム
切り詰めの失敗・`shutdown` 時の致命的な終了失敗などの動作上のエラーです。

## 構成

```
cmd/plugwith/             スタンドアロン CLI のエントリポイント
cmd/plugwith-jack-client/ JACK クライアントのエントリポイント
cmd/plugwith-vst2/        VST2 プラグイン（c-shared）のエントリポイント
cmd/plugwith-vst3/        VST3 プラグイン（c-shared）のエントリポイント
cmd/pwnet-daemon/        ネットワーク制御デーモンのエントリポイント
cmd/pwnet-agent/         ネットワークエージェントのエントリポイント
cmd/pwnet-plugin-host/   ネットワークプラグインホストのエントリポイント
cmd/pwnetctl/            ネットワークコントロールクライアントのエントリポイント
cmd/pwnet-jack/          JACK ブリッジクライアントのエントリポイント
runtime/standalone/       スタンドアロン CLI の実装
runtime/jack/             JACK クライアントの実装
runtime/pluginhost/       VST2 / VST3 / CLAP の内部ホスト共通実装
runtime/vst2plugin/       VST2 プラグイン側の ABI と設定・state
runtime/vst3plugin/       VST3 プラグイン側の ABI（C++ shim）と設定・state
network/                 制御プロトコル、設定、ローカル IPC、音声/MIDI コーデック、デーモン/エージェント/ctl
runtime/pwnet-plugin-host/ プラグインホストの実装
runtime/pwnet-agent/     エージェントの実装
runtime/pwnet-daemon/    デーモンの実装
runtime/pwnetctl/        コントロールクライアントの実装
runtime/pwnet-jack/      JACK ブリッジクライアントの実装
gui/x11/                  X11 ウィンドウと VST2 / VST3 / CLAP エディタの実装
lib/vst2/                VST2 ホスト側ライブラリ（ローダ、AEffect、ホストコールバック）
lib/vst3/                VST3 ホスト側ライブラリ（C++ shim、ローダ、インスタンス、X11 editor）
lib/clap/                CLAP ホスト側ライブラリ（C shim、ローダ、インスタンス、params/state/gui）
format/                  全 runtime 共通の形式判定と scan 用プラグイン探索（format.Detect / format.DiscoverPlugins）
format/vst2/             lib/vst2 を使う VST2 ホスト側アダプタ
format/vst3/             lib/vst3 を使う VST3 ホスト側アダプタ（CLI 用の Info / Parameter）
format/clap/             lib/clap を使う CLAP ホスト側アダプタ（情報表示・音声処理・GUI ホスト）
host/                    プラグイン形式に依存しない共通語彙（`Kind`）
logging/                 全 runtime 共通のロギング基盤（レベル、標準出力 / ファイル出力、環境変数・フラグ設定）
lib/vst3/include/       同梱した VST3 ヘッダ（MIT）
lib/clap/include/       同梱した CLAP ヘッダ（MIT）
format/vst2/testdata/    テスト用の最小ネイティブ VST2 プラグイン（C）
format/vst3/testdata/    テスト用の最小ネイティブ VST3 プラグイン（C++）
```

`cmd` 以下の `main` は `runtime/standalone` / `runtime/jack` / `runtime/pwnet-*` の
`Main` を呼ぶか、`runtime/vst2plugin` の C シムをリンクするだけです。

`runtime/standalone` パッケージ:

- `Main` / `Run` — `plugwith` の引数解析、`info` / `scan` / `paths` /
  `version`、子プロセス probe を実装する。

`runtime/jack` パッケージ:

- `Main` / `Run` — JACK クライアントの起動、形式判定（`format.Detect`）、
  ポート構成を実装する。
- `runVST2Client` / `runVST3Client` / `runCLAPClient` — 形式ごとの音声処理と
  MIDI 変換。VST2 / VST3 / CLAP の抽象化は未実施で、実装を並置している。
  X11 エディタは VST2 / VST3 / CLAP が `gui/x11` を利用する。

`runtime/pluginhost` パッケージ:

- `Hosted` — VST2 / VST3 / CLAP の内部プラグインを同じ操作で扱う抽象。
  `inner_vst2.go` / `inner_vst3.go` / `inner_clap.go` が各形式を実装する。
- `Open` — 形式判定（`format.Detect`）、内部プラグインの読み込み、
  `Describe` によるファクトリ表示用の情報収集。
- `mainThreadHosted` — 内部 VST3 / CLAP の非オーディオ呼び出しを、
  `runtime.LockOSThread` したプロセス共有のメインスレッドへ
  ディスパッチする。`ProcessFloat` / `ProcessDouble` は呼び出し元の
  オーディオスレッドで直接実行する。パラメータ情報・名前・値・
  automation 可否・MIDI / tail 能力は open 時のキャッシュから返し、
  非メインスレッドのパラメータ書き込みは固定長リングに積んで実行器へ
  渡すため、オーディオスレッドがメインスレッドを待つことはない。
- `Null` — 未設定・読み込み失敗時の 2 in / 2 out パススルー。

`runtime/vst2plugin` パッケージ:

- `VSTPluginMain` / `AEffect` の C シム — VST2 ホストが呼ぶ
  `dispatcher` / `process` / `processReplacing` / `processDoubleReplacing` /
  `setParameter` / `getParameter` を Go へ橋渡しする。
- `Plugin` — VST2 の opcode、パラメータ、state chunk、エディタ、
  `audioMaster` コールバックを処理する。
- `config` — `PLUGWITH_VST2_*` 環境変数、sidecar 設定ファイル、
  `-ldflags -X` の既定値から内部プラグインを選ぶ。ログ設定は
  `PLUGWITH_VST2_LOG_LEVEL` / `PLUGWITH_VST2_LOG_FILE` と共通の
  `PLUGWITH_LOG_LEVEL` / `PLUGWITH_LOG_FILE` から読み取る。

`runtime/vst3plugin` パッケージ:

- `shim.cpp` — `GetPluginFactory` / `ModuleEntry` / `ModuleExit`、
  `IComponent` / `IAudioProcessor` / `IEditController` / `IUnitInfo` /
  `IConnectionPoint` / `IPlugView` を実装し、Go の bridge へ橋渡しする。
- `bridge.go` — cgo export、内部プラグインのインスタンス管理、
  パラメータ・state・MIDI・エディタ操作。
- `config` / `state` — `PLUGWITH_VST3_*`、sidecar、VST3 用の state chunk。
  ログ設定は `PLUGWITH_VST3_LOG_LEVEL` / `PLUGWITH_VST3_LOG_FILE` と共通の
  `PLUGWITH_LOG_LEVEL` / `PLUGWITH_LOG_FILE` から読み取る。

`gui/x11` パッケージ:

- `Editor` — X11 ウィンドウを作成し、VST2 の `effEditOpen` /
  `effEditIdle` / `effEditClose` を呼び出す。
- `NewEditor` / `Start` / `Close` / `Done` — VST2 エディタのライフサイクル。
- `RequestSize` — `audioMasterSizeWindow` によるサイズ変更を X11 へ反映する。
- `CLAPEditor` / `NewCLAPEditor` / `Start` / `Pump` / `Close` — `clap.gui` の
  埋め込み・フローティングウィンドウをメインスレッドで動かす。
- `VST3Editor` / `NewVST3Editor` / `Start` / `Pump` / `Close` — VST3 の
  `IPlugView` を X11 に埋め込み、`IRunLoop` の fd / timer を処理する。

`host` パッケージ:

- `Kind` — VST2 のカテゴリとフラグ、CLAP の features から決める
  プラグイン種別の共通語彙。

`logging` パッケージ:

- `Level` / `ParseLevel` — `debug` / `info` / `warn` / `error` の 4 段階。
  既定は `info`。
- `Logger` / `New` — `2026-12-25T10:20:30.123Z [INFO] message` 形式
  （RFC3339 ミリ秒のタイムスタンプ、大文字のレベル、改行）で出力する。
  既定の出力先は標準出力。`Config.File` を指定するとファイルへ追記する。
  `Config.Output` は `File` 未指定時の出力先を差し替える（テスト・埋め込み用）。
- `ConfigFromEnv` / `ConfigFromEnvFor` — `PLUGWITH_LOG_LEVEL` /
  `PLUGWITH_LOG_FILE`、または指定した接頭辞（例: `PWNET_AGENT`）の
  `<prefix>_LOG_LEVEL` / `<prefix>_LOG_FILE` を優先順に解決する。
  `RegisterFlags` は `-log-level` / `-log-file` を登録し、環境変数を既定値に
  してコマンドライン引数で上書きできる。
- `plugwith-jack-client`、`plugwith-vst2`、`plugwith-vst3`、`pwnet-daemon`、
  `pwnet-agent`、`pwnet-plugin-host`、`pwnet-jack` はこのパッケージを使ってログを出力する。
  VST2 / VST3 ラッパーはコマンドライン引数を持たないため環境変数で設定する。
  `pwnet-plugin-host` は標準出力をローカル IPC に使うため、既定のログ出力先を
  標準エラー出力にする。他のコマンド・runtime への組み込みは未実施。

`format` パッケージ:

- `Detect` — パスの形式を VST2 / VST3 / CLAP から 1 つ選び、判定根拠
  （拡張子・VST3 バンドル・ELF エントリポイント）を `Result` で返す。
  `.clap` / `.vst3` 拡張子を優先し、それ以外は VST2 → CLAP → VST3 の
  順に調べる。standalone / JACK / ラッパーはすべてこの関数を使う。
- `DiscoverPlugins` — `scan` 用にディレクトリと明示パスから VST2 / VST3 /
  CLAP の候補を集める。`.vst3` バンドルは 1 件として扱い、内部の `.so`
  は列挙しない。存在しないパスは `ScanWarning` として返し、残りの走査を
  継続する。

`format/vst2` パッケージ:

- `Host` — プラグインからのコールバック（サンプルレート、バッファサイズ、
  ベンダー名、MIDI イベント、ウィンドウサイズ変更など）に応答する実装。
- `Open` — プラグインをロードし、`Info` を収集したまま処理可能な状態で
  保持する。`Instance.Close` で終了する。
- `Probe` / `ProbeWith` — プラグインをロードして `Info` を収集し、閉じる。
- `Scan` / `PluginPaths` — ディレクトリからプラグインを探す。
- `Preflight` — ロード前にプラグインらしいファイルかを検証する。
- `Kind` / `kindOf` — カテゴリと `effFlagsIsSynth` からプラグイン種別を
  判定する。

`lib/vst3` パッケージ:

- `Open` / `Module` — `.vst3` バンドルまたはモジュールをロードし、
  `IPluginFactory2` のファクトリ情報と audio / controller クラスを列挙する。
- `Module.Probe` / `Probe` — audio module class ごとに一時インスタンスを
  開き、バス、パラメータ、プログラム一覧を含む `Info` を返す。
- `Instance` — `IComponent` / `IEditController` / `IAudioProcessor` を
  初期化し、activate / process / deactivate / close と MIDI 変換、state、
  パラメータ、X11 `IPlugView`、Linux `IRunLoop` を提供する。
- `Preflight` / `ModulePath` / `LooksLikeVST3` — ELF の `GetPluginFactory`
  シンボルを確認し、バンドル内の共有ライブラリを解決する。

`format/vst3` パッケージ:

- `Probe` / `ProbeWith` — `lib/vst3` のモジュールとインスタンスを使い、
  audio module class ごとに CLI 表示用の `Info` を返す。パラメータの
  plain 値と表示文字列もここで収集する。
- `Open` / `Instance` — `lib/vst3` のインスタンスを保持し、plugwith の
  `Info` / `Parameter` / `MIDIEvent` 語彙で activate / process / deactivate /
  close、パラメータ、エディタ操作を提供する。
- `CreateView` / `AttachView` / `ViewSize` / `OnViewSize` / `DestroyView` —
  `lib/vst3` の `IPlugView` と Linux `IRunLoop` をそのまま公開する。
- `ParameterCount` / `Parameter` / `ParameterValue` / `SetParameterValue` /
  `ParameterString` — パラメータの参照と設定。`Parameter` は lib/vst3 の
  値に plain 値・表示文字列・フラグ名を付加する。
- `ProgramLists` / `ProgramNames` / `ProgramName` / `CurrentProgram` /
  `SetProgram` — program list の参照と、program change パラメータによる
  プログラム切り替え。
- `Bus` / `Info.Buses` — audio / event bus ごとの media type、direction、
  main / aux、channel 数、名前。`Bus.IsSidechain` は aux audio 入力を判定する。
  ラッパーはこの一覧を平坦化して 1 bus として外側ホストへ公開する。
- `Preflight` / `ModulePath` / `LooksLikeVST3` — `lib/vst3` へ委譲する。
- `Info` / `Details` — CLI 表示用の共通情報と、VST3 固有の category /
  sub-category / SDK version など。

`format/clap` パッケージ:

- `Probe` / `ProbeWith` — `lib/clap.Open` で `.clap` 共有ライブラリを開き、
  ファクトリが公開するプラグインの descriptor を `Info` に写像する。
  1 ファイルに複数プラグインが入る bundled ライブラリでは `[]Info` を返す。
- `Open` / `Instance` — `lib/clap.Module.Open` / `OpenIndex` でプラグインを
  選択し、audio-ports・note-ports、activate / start_processing / process /
  destroy を `lib/clap.Instance` へ委譲する。
- `ParameterCount` / `ParameterInfo` / `ParameterValue` / `ParameterText` /
  `QueueParameter` — `lib/clap` の `clap.params` 参照と、process event と
  してのパラメータ変更の送信を公開する。
- `Preflight` — `lib/clap.Preflight` へ委譲し、ELF 共有ライブラリと
  `clap_entry` シンボルを検証する。
- `Info` / `Details` — CLI 表示用の共通情報と、CLAP 固有の descriptor
  （id、features、URL など）。`Open` 後は Inputs / Outputs / MIDI /
  NumParams も埋まる。
- `Kind` への写像 — `lib/clap.KindOf` の結果を `host.Kind` に変換する。

## 設計メモ

- **AEffect の読み取り**: `lib/vst2` が `AEffect` の Go ミラーと C レイアウトの
  一致を起動時に検証し、`Plugin.EffectHeader` で安全なコピーを返します。
  `format/vst2` はその API だけを使い、独自の `unsafe` ミラーを持ちません。
- **別プロセスでの走査**: プラグインはネイティブコードで、クラッシュや
  ハングを起こし得ます。`info` / `scan` はプラグインごとに自分自身を
  子プロセスとして起動して情報を集めるため、壊れたプラグインがあっても
  ホスト全体は落ちません（`-timeout` で打ち切り）。タイムアウト時は
  プローブ専用のプロセスグループ全体を終了し、子プロセスが残した
  stdout / stderr と fd 3 の待機にも上限を設けます。
- **VST3 の境界**: `lib/vst3` が C++ shim、モジュールキャッシュ、音声処理、
  X11 エディタを所有します。`format/vst3` は CLI / wrapper 向けの `Info` /
  `Parameter` 変換だけを行い、cgo や C++ ソースを持ちません。
  `format/vst3.MIDIEvent` は `lib/vst3.MIDIEvent` の alias です。
- **ロード前の検証**: `lib/vst2` の Linux ローダは `dlerror` の戻り値を
  `free` せず、`dlopen` / `dlsym` の失敗を `LoadError` として返します。
  `Preflight` は ELF と `VSTPluginMain` シンボルを事前に確認し、
  ディレクトリや明らかにプラグインでないファイルをローダへ渡しません
  （それでも依存解決に失敗するプラグインは子プロセス側で落ちます）。

## 既知の制限

- `plugwith` は情報表示のみで、音声処理は行いません。
- `plugwith` の CLAP 対応は `info` と `scan` です。パラメータ一覧の収集・
  GUI・state 保存は未実装です。
- CLAP の macOS バンドルは未対応です（Linux の `.clap` 共有ライブラリのみ）。
- `plugwith-jack-client` はパラメータや MIDI プログラムを切り替える独自 UI
  を持ちません。パラメータはプラグインの初期値のままです。操作はプラグイン
  自身のエディタ（VST2 / VST3 / CLAP の `-gui`）に依存します。
- VST3 は音声処理と X11 エディタに対応しています。state の保存と、JACK から
  の transport 設定にも対応しました。VST3 のエディタで変更された
  パラメータは `IComponentHandler::performEdit` から次の `process` の
  `IParameterChanges` に渡します。VST3 の MIDI CC は `IMidiMapping` が返す
  パラメータに変換し、マップされていない CC は破棄します。
- CLAP の state、パラメータ、latency / tail、transport は JACK とラッパーで
  利用できます。`plugwith info` は descriptor のみのため、これらの値を
  表示しません。CLAP の MIDI 入力は `clap_event_midi` を使うため、MIDI 方言
  のみに対応するプラグインが対象です。`clap_event_note` への変換は行いません。
- CLAP の GUI は X11 のみ対応です。`clap.gui` のリサイズヒントと、
  Wayland ネイティブのウィンドウには対応していません。Xwayland では
  フローティング GUI を既定にします。古い `clap-juce-extensions` は
  `show()` が false を返すため、子ウィンドウが存在する場合は表示を継続します。
  Xwayland の埋め込みウィンドウは、プラグインの描画方式によっては
  正しく表示できないことがあります。その場合は `-gui-floating` を
  指定してください（プラグインがフローティングに対応している必要があります）。
- CLAP の `host.request_restart` / `request_process`、parameter の
  rescan / clear / flush、state dirty、latency / tail 変更、audio / note
  port rescan は要求として記録し、JACK とラッパーのメインスレッドで処理
  します。`request_restart` は deactivate / activate、rescan はパラメータ
  一覧の再構築と `audioMasterUpdateDisplay` 相当の通知、latency / tail は
  再取得、`request_process` はログのみで処理状態は変更しません。
  `request_flush` は inactive なら main thread で `clap_plugin_params.flush`
  を呼び、active なら次の `process` が保留中の自動化を届けます。
- VST3 の `restartComponent` はフラグ別に処理します。latency 変更は
  deactivate せず再取得し、parameter values / titles / ParamID マッピング
  の変更はキャッシュと ParamID 対応表を再構築し、IO / routing / 全体
  reload は deactivate → 情報再取得 → JACK ポート再登録 → activate の
  順で反映します。MIDI CC 割り当ての変更では `IMidiMapping` を再取得
  します。VST3 SDK は latency 変更時の deactivate / activate を求めますが、
  本実装は active のまま `getLatencySamples` を再取得します。activate 時
  にしか latency を更新しないプラグインでは古い値が残る場合があります。
- JACK の process は activate 時にバッファとチャネルビューを事前確保し、
  MIDI 変換 scratch を再利用します。process callback からの警告ログは
  `runtime/jack/rtlog.go` の lock-free リングに積み、service tick で
  レベル付きで出力します。MIDI ペイロードや
  lib/clap のイベントペイロードなど、ブロックごとに残る Go の割り当ては
  あります。通常のバッファサイズでは動作しますが、厳密なリアルタイム性は
  保証しません。
- プラグイン GUI は X11 のみ対応しています。VST3 の GUI は
  `X11EmbedWindowID` のみで、フローティング表示には対応していません。
  Wayland ネイティブや macOS、Windows のエディタ表示は未対応です。
- Linux での動作を確認しています。macOS の `.vst` バンドルと Windows の
  読み込みは未検証です。
- パラメータ・プログラムの一覧は 4096 件で打ち切ります。
- `plugwith-vst2` の VST3 / CLAP state は完全 state として保存されます。
  VST3 内部のプログラム一覧と切り替え（program change パラメータ経由）に
  対応します。CLAP にはプログラムの概念がありません。
- `plugwith-vst2` の `AEffect.uniqueID` は内部プラグインの VST2 `uniqueID`、
  VST3 class ID、CLAP ID から生成し、内部プラグインのパスを変えても維持
  されます。`PLUGWITH_VST2_PLUGIN_ID` は内部プラグインの選択に使い、外側の
  VST2 ホストへ公開する unique ID を直接指定するものではありません。
- `plugwith-vst2` は内部 VST3 / CLAP の process 中オートメーションを
  `audioMasterAutomate` として VST2 ホストへ転送します。VST2 ホスト側から
  `setParameter` で設定した値は内部プラグインへ渡ります。
- `plugwith-vst2` の VST2 は `effProcessEvents` の MIDI のみ転送し、SysEx は
  破棄します。VST2 ホストと内部プラグインの float32 / float64 は相互変換
  します。
- `plugwith-vst2` は 1 つの共有ライブラリにつき 1 つの内部プラグインを
  持ちます。複数の内部プラグインを同時に使う場合は、設定ファイルを変えた
  別名の `.so`（コピーまたはシンボリックリンク）を用意してください。
- `plugwith-vst2` の内部 VST3 / CLAP は、`runtime/pluginhost` が持つ
  専用のメインスレッド 1 本に固定されます。VST2 ホストが `effOpen` /
  `effMainsChanged` / `effEditOpen` / `effClose` をどの OS スレッドから
  呼んでも、内部プラグインの生成から破棄までは同じスレッドで実行されます。
  オーディオ処理だけは VST2 ホストのオーディオスレッドで行います。
  この専用スレッドは DAW 自身の GUI スレッドとは別物です。内部 VST3 /
  CLAP から VST2 ホストへの `audioMaster` 相当のコールバックも、この
  専用スレッドから発行されます。
- `plugwith-vst3` の VST3 / CLAP state は完全 state として保存されます。
  内部 VST3 の program list と program change パラメータを `IUnitInfo` と
  パラメータとして VST3 ホストへ公開します。内部 VST2 の program list も
  `IUnitInfo` に公開します。CLAP にはプログラムの概念がありません。
  VST3 が複数の program list を持つ場合は先頭のリストだけを公開します。
- `plugwith-vst3` の内部 VST3 / CLAP は、factory probe で作られる template
  インスタンスを含め、`runtime/pluginhost` の専用メインスレッド 1 本に固定
  されます。VST3 ホストが component / controller / GUI の操作をどの OS
  スレッドから呼んでも、内部プラグインは同じスレッドでライフサイクル
  コールバックを受け取ります。オーディオ処理だけは VST3 ホストの
  オーディオスレッドで行います。
- `plugwith-vst3` の VST3 / CLAP エディタ上でのパラメータ変更は、VST3
  ホストへのオートメーション通知にまだ反映されません（VST2 内部プラグイン
  の変更は転送します）。ホスト側から送られたパラメータ変更は内部
  プラグインへ渡ります。
- `plugwith-vst3` の VST3 event bus は note on / note off / poly pressure /
  DataEvent (SysEx) / LegacyMIDICCOutEvent を MIDI 1.0 に変換します。
  note expression、chord、scale イベントは破棄します。
- `plugwith-vst3` は X11 のみ対応です。`IPlugViewContentScaleSupport` と
  フローティング表示には未対応です。ホストが Linux の `IRunLoop` を
  提供しない場合、内部エディタの idle は既定で無効です。
  `PLUGWITH_VST3_IDLE_THREAD=1` を指定すると補助スレッドで動かしますが、
  CLAP / JUCE プラグインではメインスレッド規約違反により UI がフリーズ
  することがあります。
- `plugwith-vst3` は 1 つの共有ライブラリにつき 1 つの内部プラグインを
  持ちます。複数の内部プラグインを同時に使う場合は、設定ファイルを変えた
  別名の `.so` を用意してください。VST3 のクラス ID は内部プラグインの
  class ID / CLAP ID と設定内容から生成されるため、別名の `.so` は別クラス
  として登録され、内部プラグインのパスを変えても同じクラスとして扱われます。
- `plugwith-vst3` でホストが `IConnectionPoint` を接続しない場合、
  component と edit controller は別々の内部プラグインインスタンスを
  持ちます。この場合、エディタの変更はホスト経由のパラメータ変更として
  component に伝わります。

## 今後の予定

1. VST2 / VST3 / CLAP の処理インターフェースの共通化
2. パラメータ一覧の収集
3. プリセット管理とパラメータ操作 UI
4. MIDI プログラム・ベンド情報の扱い
5. VST3 と CLAP GUI のスケーリング・リサイズヒント対応
6. 複数プラグインのチェイン
7. オフラインレンダリング（WAV 入出力）

## ライセンス

CLAP の C ヘッダは MIT ライセンスで `lib/clap/include` に、VST3 の C++ ヘッダは
MIT ライセンスで `lib/vst3/include` に同梱しています。全文と著作権表示は
`lib/clap/include/clap/LICENSE` と `lib/vst3/include/LICENSE` にあります。
