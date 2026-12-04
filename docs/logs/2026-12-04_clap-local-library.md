# `lib/clap` のホスト側 CLAP ライブラリ実装

- 日付: 2026-12-04
- ブランチ: 作業ブランチ（`lib/clap` は未追跡）
- スコープ: ホスト側 CLAP ライブラリの新規実装

## 目的

CLAP の C ABI を扱うコードを `lib/clap` に集約し、このプロジェクト専用の
独立したホスト側 CLAP ライブラリを作る。

既存の `format/clap` と `runtime/pluginhost`、`runtime/jack`、
`runtime/standalone` からの移行は今回の対象外。どのパッケージも変更せず、
`lib/clap` 単体でビルド・テストできる状態にする。

## 構成

```
lib/clap/
  doc.go                 パッケージ方針、スレッド、ライフタイム、cgo 要件
  clap.go                Format、Version、cgo 補助
  kind.go                Kind と descriptor features からの分類
  errors.go              Err*、Error、withPath
  preflight.go           Preflight、LooksLikeCLAP
  module.go              Module、Options、Open、Probe、plugin 選択
  info.go                Info、AudioPort、NotePort、FileNameOf
  instance.go            Instance、ライフサイクル、音声処理、host requests
  events.go              Event、ProcessContext、event list、C 変換
  params.go              Parameter、clap.params、SetParameterValue、flush
  state.go               clap.state、サイズ制限
  gui.go                 clap.gui（X11 / floating）
  shim.h / shim.c        C ブリッジ（`pwclap_` prefix）
  include/clap/          同梱 CLAP ヘッダ（MIT、1.2.10）
  testdata/              ネイティブ CLAP フィクスチャ（C）
  *_test.go              単体・結合テスト
```

## 実装内容

### 独立した C ブリッジ

`include/clap` に CLAP 1.2.10 のヘッダを同梱し、`shim.h` / `shim.c`
だけで CLAP の関数ポインタテーブルを扱う。Go 側は C 構造体と固定長
文字列だけを受け取り、C の関数ポインタを直接呼ばない。

C シンボルはすべて `pwclap_` prefix を付けた。`format/clap` が使う
`pw_` prefix のシムと同じプロセスにリンクしても衝突しない。ヘッダは
移行まではルートの `include/clap` と重複するが、`lib/clap` 単体で
ビルドできることを優先した。

### モジュールとプラグイン選択

- `Module` は `.clap` 共有ライブラリを `dlopen` し、`clap_entry` を
  `dlsym` して `init` / ファクトリ取得 / descriptor 列挙を行う。
- `Preflight` は Linux で ELF の `ET_DYN` と `clap_entry` の dynamic
  symbol を確認してから `dlopen` する。ディレクトリ（macOS バンドル）は
  明示的に拒否する。
- `Open` は descriptor をスナップショットする。壊れた descriptor があっても
  正常なものが 1 件以上あればモジュールを開き、全滅した場合だけエラーに
  する。
- `Module.Open` は plugin ID で選択する。空 ID は 1 件だけのライブラリの
  場合だけ成功し、複数なら `ErrMultiplePlugins` を返す。`Module.OpenIndex`
  は bundled ライブラリ用のインデックス選択。
- `Probe` は各プラグインを一時インスタンスで開き、ポート・パラメータ・
  latency / tail・エディタ有無まで含む `Info` を返す。一部のプラグインが
  開けなくても成功分を返す。
- `Instance` はモジュールとは別にライブラリを `dlopen` / `init` する。
  そのため `Module.Close` 後もインスタンスは動作する。`KeepModuleLoaded`
  を指定した場合は `deinit` / `dlclose` を行わない。
- `Module.Close`、`Instance.Close` は冪等。Close 後の操作は `ErrClosed`
  またはゼロ値を返す。

### 音声処理とイベント

- `Activate` はサンプルレートと min/max frames を検証し、32-bit と
  64-bit のチャンネルバッファを確保して `clap_plugin.activate` を呼ぶ。
  最大ブロックは `MaxBlockFrames`（1,048,576 フレーム）で制限する。
- `ProcessFloat` / `ProcessDouble` はプラグインのポート順にフラットな
  チャンネル配列を渡す。max frames を超えるブロックは分割し、分割後の
  出力を元の位置へ書き戻す。
- `ProcessDouble` は全 audio port が `CLAP_AUDIO_PORT_SUPPORTS_64BITS` を
  持つ場合だけ許可し、それ以外は `ErrUnsupportedSampleFormat` を返す。
- `Event` は note on/off/choke/end、note expression、param value/mod/
  gesture、transport、MIDI 1.0、SysEx、MIDI2 を扱う。入力イベントは
  sample offset でソートし、ブロック分割時は各チャンクの相対時刻へ
  変換する。出力イベントは元のブロック先頭からの時刻に戻してソートする。
- `ProcessContext` は `clap_process.transport` として渡す。位置は CLAP の
  fixed-point をそのまま保持し、ホストがブロックごとに進める。
- `EnterAudioThread` は `clap.thread-check` 用に呼び出しスレッドを
  audio-thread としてマークする。

### パラメータ・state

- `clap.params` の count / get_info / get_value / value_to_text /
  text_to_value を公開する。値は正規化せず plain 値で扱う。
- `SetParameterValue` は範囲外を clamp し、stepped は丸める。read-only、
  未知 ID、NaN/Inf は拒否する。CLAP に main-thread の set_value はないため、
  値は次の `Process` または `FlushParameters` の param event として送る。
- `FlushParameters` は `clap_plugin_params.flush` を呼び、保留中の
  `SetParameterValue` も含めて送信する。
- `clap.state` はメモリストリームで save / load する。上限は 64 MiB。
  拡張を持たないプラグインは `ErrUnsupported` を返す。

### GUI・タイマー・host requests

- `clap.gui` の preferred API、X11 埋め込み / floating、create / destroy、
  scale、size、resize hints、adjust_size、set_parent / set_transient、
  suggest_title、show / hide、`closed` 要求を公開する。
- `clap.timer-support` をホスト拡張として実装する。最大 16 タイマー、
  最小周期 8ms。`FireTimers` が due のタイマーを `on_timer` へ配送する。
- host 拡張として `clap.params`、`clap.state`、`clap.latency`、`clap.tail`、
  `clap.gui`、`clap.timer-support`、`clap.thread-check`、`clap.audio-ports`、
  `clap.note-ports`、`clap.log` を公開する。
- `TakeRequests` は restart / process / callback、params の rescan / clear /
  flush、state の mark_dirty、latency / tail changed、audio-ports /
  note-ports の rescan をまとめて返す。
- `TakeGUIRequests` は resize、resize hints、show / hide、closed を返す。

## テスト

ネイティブフィクスチャをテスト時に `cc` でビルドする。
`testing.Short()` または Linux 以外ではフィクスチャ系テストを skip する。

- `gain`: 10 パラメータ（automatable / stepped / enum / readonly / bypass /
  hidden）、state、latency / tail、X11 GUI、タイマー、音声処理、イベント
  echo、入力 param の反映、出力 param event、host requests。
- `gain-bundled` / `gain-bundled-fail` / `gain-bundled-broken`: 複数
  descriptor、2 件目の create 失敗、2 件目の descriptor 破損。
- `gain-multi`: audio input 2 ポート（stereo + mono）、output 2 ポート。
- `gain-noaudio`: audio-ports 拡張なし。
- `gain-noparams` / `gain-nostate` / `gain-nogui` / `gain-no64` /
  `gain-notimer`: 各拡張の欠如。
- `gain-badinit` / `gain-badentry` / `gain-statefail` / `gain-guifail` /
  `gain-guifloat` / `gain-guiclosed` / `gain-guidestroyed` /
  `gain-longnames`: エラー経路と境界、GUI の closed 要求。
- `gain-process-error` / `gain-process-notquiet` / `gain-process-tail` /
  `gain-process-sleep`: `clap_process_status` の各値。
- `badfactory` / `nullcreate` / `noentry`: entry / factory / create の失敗。

テストは preflight、モジュール列挙、plugin 選択、Probe、インスタンス
生成、float / double 処理、複数ポート、in-place（入出力に同一スライス）、
ブロック分割、イベント変換（note / expression / param / transport /
MIDI / SysEx / MIDI2）、`clap_process_status` の各値、パラメータ、state、
GUI、タイマー、host requests、スレッドマーカー、`Module.Close` 後の
インスタンス継続利用、閉じたインスタンス、nil レシーバ、並行 Process、
イベント数上限、呼び出し側スライスの非破壊、エラー型をカバーする。

指定コマンド:

```
go test ./lib/clap -count=1
go test ./lib/clap -race -count=1
go vet ./lib/clap
cc -std=c11 -fsyntax-only -Wall -Wextra -Werror -Ilib/clap/include lib/clap/shim.c
gofmt -l lib/clap
```

## Caster による検証

初回の Caster 検証で、`FlushParameters` が呼び出し側 `events` の余剰容量を
`append` で再利用し、同じ backing array の隣接要素を上書きする不具合が
見つかった。`make([]Event, 0, len(events)+len(pending))` へコピーしてから
連結するよう修正し、`TestFlushParametersDoesNotAliasCallerSlice` を追加した。
あわせて event 数上限超過時に保留中 param を失わないよう修正し、`Module.Close`
後の Instance 継続利用、`clap_process_status` の各値、GUI の show / hide /
closed 要求、in-place、NaN/Inf の GUI scale、X11 以外の window API の拒否を
テストした。

再検証は合格。結果はテスト 93 件 PASS / SKIP 0 / FAIL 0、
`go test ./lib/clap -race` と `-race -count=3` が PASS、カバレッジ 89.4%。
指定コマンドは上記に加えて `go test ./lib/clap -short`、`go vet ./lib/clap`、
`CGO_LDFLAGS='-L/lib' go build ./...`、`CGO_LDFLAGS='-L/lib' go test ./...`。
残件は非ブロッキングの in-place テストを非単位ゲインで強化する提案のみ。

## 非スコープ

- `format/clap`、`runtime/jack`、`runtime/pluginhost`、
  `runtime/standalone` の `lib/clap` への移行
- プラグイン側 CLAP ABI（`clap_entry` / `clap_plugin` の実装）
- macOS バンドル / Windows DLL のローダ
- 実 X11 サーバー上での描画検証
- `clap.audio-ports-config`、`clap.audio-ports-activation`、
  `clap.configurable-audio-ports`、`clap.render`、`clap.surround`、
  `clap.ambisonic`、`clap.remote-controls`、`clap.voice-info`、
  `clap.track-info`、`clap.tuner` などの追加拡張
- 実在する第三者 CLAP プラグインでの検証
