# CLAP プラグインを JACK クライアントとして動かす

- 日付: 2026-12-02
- ブランチ: `clap-jack-client`
- コミット: `feat(jack): add CLAP plugin support to plugwith-jack-client`

## 目的

`plugwith-jack-client` から CLAP プラグインを VST2 と同じように起動し、
JACK クライアントとして音声処理できる状態にする。

今回のスコープは次のとおり。

- `.clap` の自動判定（拡張子と `clap_entry` シンボル）
- プラグインの create / init / activate / start_processing / process / destroy
- `clap.audio-ports` / `clap.note-ports` から JACK のポート構成を決める
- JACK MIDI（raw MIDI）と CLAP イベントの相互変換
- bundled ライブラリ向けの `-plugin-id`
- サンプルレート変更時の再 activate、バッファサイズ拡大時の分割処理

VST2 と CLAP のホスト API を共通インターフェースにまとめる作業は行わない。
処理経路は `runVST2Client` と `runCLAPClient` に並置し、双方を同時に
サポートできる状態に留める。

非スコープ:

- CLAP の GUI（`clap.gui`）、パラメータ、state、レイテンシ
- `plugwith`（`info` / `scan`）側の CLAP 音声ポート収集
- CLAP の macOS バンドル

## 成果物

```
format/clap/instance.go       Open / Instance / process / port 列挙
format/clap/events.go         イベントリストと MIDI 変換の Go 側ラッパ
format/clap/shim.h            host / lifecycle / process / events の C 宣言
format/clap/shim.c            clap_host_t、プラグイン呼び出し、イベントリスト
format/clap/instance_test.go  create / port / process / 分割処理のテスト
format/clap/testdata/gain.c   音声処理と note-ports を持つ C フィクスチャ
runtime/jack/clap.go          CLAP 用 JACK ランタイム
runtime/jack/clap_plan_test.go ポート計画のテスト
runtime/jack/run.go           形式判定と VST2 / CLAP の振り分け、-plugin-id
README.md                     使い方、構成、制限の更新
```

## 実装内容

### `format/clap` の処理 API

- `Open(path, OpenOptions)` は entry の init、ファクトリの取得、
  `create_plugin`、`plugin->init` まで行う。`PluginID` か `PluginIndex` で
  bundled ライブラリ内のプラグインを選ぶ。
- `Instance` は audio-ports / note-ports を init 直後（deactivate 状態）に
  列挙する。`Info.Inputs` / `Info.Outputs` もこの時点で埋める。
- `Activate` / `Deactivate` / `StartProcessing` / `StopProcessing` /
  `Process` / `OnMainThread` / `Close` を提供する。CLAP のスレッド規約に
  合わせ、create / activate / destroy は呼び出し側のメインスレッドで行う。
- `Process` は audio port ごとの `channel_count` を平坦化したチャネル配列を
  受け取る。activate 時の最大フレーム数を超えるブロックは、イベントの
  サンプル位置を補正しながら複数回の `process` に分割する。
- 出力イベントは `clap_event_midi` / `clap_event_midi_sysex` /
  `clap_event_note` から MIDI 1.0 バイト列に変換して返す。

### ホストの実装

- `clap_host_t` は C 側の `pw_host` に持たせる。`name` / `vendor` / `url` /
  `version` を設定し、`request_restart` / `request_process` /
  `request_callback` は atomic なフラグとして記録する。
- `get_extension` は `clap.log` だけを公開する。`clap.thread-check` など
  正直に答えられない拡張は公開しない（未実装の「常に true」を避ける）。
- `request_callback` は JACK クライアントのメインループが 20ms 間隔で
  確認し、`plugin->on_main_thread` を呼ぶ。
- `request_restart` はメインスレッドで deactivate / activate をやり直す。
  `request_process` はログのみ（処理状態は変更しない）。

### イベントとオーディオの境界

- CLAP の関数ポインタテーブルとイベントリストは C 側のシムで扱う。
  Go から C へ戻るコールバックは作らず、`clap_input_events_t` /
  `clap_output_events_t` は C の固定長リストで実装した。
- 入力イベントは Go 側で `clap_event_midi` / `clap_event_midi_sysex` を作り、
  C のリストにコピーする。出力イベントは C のリストに deep copy してから
  Go で MIDI に変換する。sysex のバッファは `try_push` の間にコピーする。
- オーディオバッファは C 側で確保し、`clap_audio_buffer_t` の
  `data32` に C のチャネルポインタを並べる。JACK のバッファと CLAP の
  バッファはコピーで橋渡しする（cgo のポインタ規則を避けるため）。

### JACK ランタイム

- 形式判定は `.clap` 拡張子、次に VST2 の `VSTPluginMain`、最後に
  `clap_entry` の順で行う。`.clap` で Preflight に失敗した場合は VST2 に
  フォールバックせず CLAP のエラーとして返す。VST2 を先に見るのは、
  ELF 非対応プラットフォームで `clap.Preflight` が実質何も検証しないため。
- CLAP のポート計画は audio-ports の `channel_count` の合計と、
  note-ports の有無から作る。VST2 と同じ `audio_in_*` / `audio_out_*` /
  `midi_in` / `midi_out` の名前を使う。
- activate の最大ブロックサイズは「JACK のバッファサイズ以上、最低 8192」。
  JACK 側でバッファが大きくなっても deactivate せず、`Instance.Process`
  が分割する。
- サンプルレート変更は JACK のコールバックでは実行せず、メインスレッドで
  deactivate / activate する。バッファサイズ変更は最大ブロックに収まる
  限り何もしない。
- `-gui` は VST2 のみ。CLAP で指定した場合は明示的にエラーにする。

## テスト

`format/clap/testdata/gain.c` は 1 ステレオ入力・1 ステレオ出力の
CLAP エフェクトで、入力を出力へコピーし、入力イベントを出力イベントへ
転送する。`-DPLUGWITH_NOTE_PORTS` で note-ports 拡張も公開する。

`go test ./...` で次を検証する。

- `Open` が descriptor、audio-ports、note-ports を読む
- 不正な `PluginID` を拒否する
- `Process` が音声をコピーし、MIDI イベントを往復させる
- activate の最大フレーム数を超えるブロックが分割される
- activate 前の `Process` がエラーになる
- CLAP のポート計画（audio + MIDI、MIDI のみ、ポートなし）

JACK サーバを必要とする結合テストは追加していない。`jackd` が無い環境でも
`go test ./...` が通ることを優先した。

## 既知の制限

- CLAP のパラメータ、state、レイテンシ、GUI は未対応。
- MIDI 入力は `clap_event_midi` 固定。`CLAP_NOTE_DIALECT_CLAP` しか
  サポートしないプラグインには note イベントを送らない。
- `clap_host_thread_check` を公開していないため、スレッド種別を
  問い合わせるプラグインには「不明」として扱われる。
- バッファサイズが activate 時の最大値を超えた場合の分割処理は、
  イベント位置の補正のみを行う。プラグインによっては 1 回の `process` と
  同じ結果にならない可能性がある。
- `request_process` は処理状態を変えない。
- `plugwith info` の CLAP 入出力数は引き続き `unknown`（`Probe` は
  プラグインを create しない）。

## 次回の作業

1. VST2 / CLAP の処理インターフェースを `host` 側で共通化する。
2. CLAP のパラメータ、state、レイテンシ、GUI を実装する。
3. `clap.note-ports` の方言に応じた `clap_event_note` 変換。
4. `plugwith info` で audio-ports / note-ports を表示する。

## 追記

CLAP の GUI（`clap.gui`）は `docs/logs/2026-12-02_005_clap-jack-client-gui.md`
で対応した。この文書の「GUI 未対応」は初回コミット時点の制限である。
