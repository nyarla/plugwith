# PWN-308 プラグインホストの MIDI 入力処理・出力イベント生成

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-308
- スコープ: `runtime/pwnet-plugin-host`、関連テストと `docs/`
- テスト担当: Caster（subagent）

## 目的

PWN-306 の MIDI パケットコーデックと PWN-307 の音声・MIDI 同時ストリーム管理を
使い、プラグインホストの共有処理ポンプで MIDI 入力イベントを `Hosted` へ渡し、
プラグインが生成した出力 MIDI イベントを対応する `samplePos` / `frameOffset` の
UDP  MIDI パケットへ変換して送信できるようにした。音声ストリームとのサンプル
位置軸共有、MIDI 専用プラグインのポンプ動作、順序入れ替え・重複・古いイベント・
欠落・キュー溢れの統計、非ブロッキングな出力送信と停止時クリーンアップを
実装している。

## 変更内容

### プラグイン処理 API（`runtime/pwnet-plugin-host/plugin.go`）

- `PluginInstance.ProcessFloatWithMIDI(frames, inputs, outputs, events)` を追加し、
  `Hosted.ProcessFloat` の入力・出力 `[]pluginhost.MIDIEvent` を扱えるように
  した。既存の `ProcessFloat` はこのメソッドへ委譲して後方互換を維持している。
- 入力イベントはブロック範囲へクランプし、空データを破棄する。通常の有効な
  イベント列では追加割り当てを行わずそのまま渡す。バッファ検証・インスタンス
  ロック・出力パラメータ変更の回収は既存 `ProcessFloat` と同じ境界を維持した。

### 共有処理ポンプ（`runtime/pwnet-plugin-host/pump.go`）

- インスタンス単位で 1 つの処理ポンプとサンプル位置軸を共有するよう、
  `runtimeState` にポンプ lifecycle と `pumpOpMu` を追加した。音声ストリームが
  動作中なら音声の `framesPerPacket` 境界、MIDI のみなら MIDI ストリームの
  `framesPerPacket` 境界で `ProcessFloatWithMIDI` を呼ぶ。
- 音声 0 in / 0 out の MIDI 専用プラグインでは空の音声チャネルで処理し、音声
  チャネルを持つプラグインに MIDI ストリームだけを開いた場合も事前確保した
  無音バッファで処理する。MIDI 入力を絶対サンプル位置で処理ブロックへ割り付け、
  出力は各 MIDI ストリームのパケット境界へまとめる。
- 音声・MIDI の異なる `framesPerPacket`、プラグインの処理ブロック分割、
  音声 1 本と MIDI 1 本の同時 start/stop/失敗を扱う。音声処理エラー・MIDI 処理
  エラー時は対象ストリームを `failed` にして `event.stream_state` を通知し、
  停止時の待ち合わせを維持する。既存の音声のみ連続ポンプ（PWN-303）の
  ゴールデン・送信エラー継続・フレームクロック挙動を維持した。

### MIDI 受信バッファと出力送信（`runtime/pwnet-plugin-host/midi_stream.go`）

- `midiReceiveBuffer` を追加し、`network/audio` の MIDI デコーダで検証済みの
  パケットを固定容量スロットへコピーする。`streamId`・送信元・`sequence`・
  `samplePos` の整列・`frames` を検証し、順序入れ替えを保持して絶対サンプル
  位置順に処理ブロックへイベントを渡す。重複・古いパケット/イベント・欠落
  シーケンス・受信キュー溢れを統計へ記録し、欠落には合成イベントを入れない。
- 受信パケットは `samplePos` と `sequence`/`samplePos` の順序整合を検証し、
  空ブロックを送らない送信側の連番規則（送信パケットごとに `sequence` を進める）
  に対応する。イベントは `frameOffset` を含むMIDI メッセージ単位で検証し、
  固定容量バッファで再利用する。
- 出力イベントは検証後に MIDI ストリームのパケット境界へまとめ、イベントが
  あるブロックだけを `sequence` / `samplePos` / `frameOffset` 付きでエンコード
  する。出力は事前確保した固定容量リングキューへ入れ、専用 sender goroutine が
  非同期送信する。溢れ時は最古のパケットを落とし、送信エラーは統計を更新して
  ポンプを継続する。停止・破棄時は未送信パケット・未フラッシュイベントを破棄
  して統計へ記録し、sender goroutine を待ち合わせて終了する。
- 出力 MIDI のないブロックではパケットを送らない。SysEx を含むイベントは既存
  コーデックの上限検証に従い、上限超過や不正データは致命的エラーにせず個別
  イベント破棄として統計化する。
- `StreamStats` に MIDI 固有カウンタ（`MIDIInputEvents` / `MIDIOutputEvents` /
  `MIDIDroppedEvents`）を追加し、終了統計ログへ出力する。MIDI ストリーム開始
  ログに形式ごとの変換範囲（VST2: `midi+sysex`、VST3:
  `midi1+imidi-mapped-cc`、CLAP: `raw-midi+sysex`）を出すようにした。

### 音声ストリーム・ランタイム統合

- `pluginHostStream` の個別処理ポンプを廃止し、`runtimeState` の共有ポンプから
  `processBlockWithMIDI` を呼ぶ構成へ変更した。音声パケットの分割・結合・送信
  エラー継続・統計更新・終了ログの互換性は維持している。直接 `processBlock` を
  呼ぶ既存テスト用 API も維持した。
- `midiStream` 取得ヘルパー、`frameClockRef` の初期化排他、`startStream` /
  `closeStreamByID` / `closeStream` のポンプ開始・停止、`instance.destroy` /
  `shutdown` 時の全ストリーム停止を統合した。
- 共有 UDP ディスパッチャ、既存の `stream.stats` ログ形式、パラメータ変更
  イベント、PWN-307 の音声・MIDI 同時ストリーム管理とソケット解放は維持した。

### テストとドキュメント

- `runtime/pwnet-plugin-host/pwn308_test.go` を追加した:
  - 音声+MIDI 同時ストリームで MIDI 入力イベントが正しいフレームオフセットで
    プラグインへ渡り、出力 MIDI パケットが対応する `samplePos` / `frameOffset`
    になること（CLAP `gain`）。
  - CLAP / VST3 / VST2 の MIDI 専用フィクスチャで MIDI 入力→プラグイン→MIDI
    出力（ノート・SysEx）を確認し、連続パケットの `samplePos` / `sequence` と
    統計を検証。
  - 音声 128 / MIDI 256、プラグイン処理ブロック 64 分割、音声 128 / MIDI 64 の
    複数出力パケット、音声チャネルを持つプラグインへの MIDI のみストリームを
    検証。
  - MIDI 受信バッファの順序入れ替え・重複・古いパケット・シーケンス欠落・
    受信キュー溢れ（最古破棄）と統計を検証。
  - 送信エラー継続、sender ブロック中の出力キュー溢れ（最古パケット破棄）と
    ポンプ非ブロック、送信順・`sequence` を検証。
  - MIDI のみの処理エラーで `event.stream_state`（failed）が通知され、
    `closeStream` が待ち続けないことを検証。
- `docs/tasks/plugin-with-network.md` の PWN-308 を完了に更新し、ステータスを
  PWN-308 まで完了へ変更した。
- `docs/network/spec.md` と `docs/network/features.md` に PWN-308 の実装範囲
  （共有ポンプ、MIDI 入力バッファ・統計、出力パケット化、非同期送信キュー、
  停止時破棄、形式別 capability ログ）を追記した。

## Caster によるテスト

### 1 回目: 合格

- 指定コマンドはすべて成功:
  - `CGO_LDFLAGS=-L/lib go test ./network/proto ./network/pluginhost ./network/agent ./network/daemon ./runtime/pwnet-plugin-host ./network/audio -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go test -race ./runtime/pwnet-plugin-host ./network/agent ./network/daemon ./network/pluginhost -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go test ./network/loopback -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go vet ./...`
  - `gofmt -l network runtime`、`git diff --check`
- 追加確認も成功:
  - `CGO_LDFLAGS=-L/lib go test ./runtime/pwnet-plugin-host -run TestPWN308 -v -count=1` で
    skip なし、CLAP / VST3 / VST2 を含む全 PWN-308 テストが成功。
  - `CGO_LDFLAGS=-L/lib go test -race ./runtime/pwnet-plugin-host -run TestPWN308 -count=5`
    が成功。
  - PWN-301 / PWN-302 / PWN-303 / PWN-307 の回帰テストを `-v` で確認し、
    音声のみストリーム・送信エラー継続・ブロック分割・処理エラー通知・
    音声+MIDI 同時管理がすべて成功。
- コードレビュー上の必須修正点なし。判定: 合格。

非ブロッキング観察（必須修正ではない）:

- `closeStreamByID` の `remaining == 0` 後の `stopPump()` と `startStream` の
  `ensurePump()` は、現在の逐次 IPC ループでは問題ないが、将来並行呼び出しを
  許す場合は停止判定の一本化が望ましい。
- 全ストリームが `failed` になった後も、`closeStream` までポンプ goroutine が
  空 Tick を続ける。動作上の害は小さい。
- 受信キュー溢れの `Dropped` はパケット単位で加算し、`MIDIDroppedEvents` は
  個別イベント破棄時に加算する現在の区別を仕様として維持している。
- MIDI パケットがポンプブロックより長く遅延到着する境界や、停止時未フラッシュ
  出力の統計記録はコード上実装済みだが直接テストは未追加。

## 変更ファイル

- `runtime/pwnet-plugin-host/plugin.go`
- `runtime/pwnet-plugin-host/pluginhost.go`
- `runtime/pwnet-plugin-host/stream.go`
- `runtime/pwnet-plugin-host/stream_buffer.go`
- `runtime/pwnet-plugin-host/midi_stream.go`
- `runtime/pwnet-plugin-host/pump.go`
- `runtime/pwnet-plugin-host/pwn308_test.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/spec.md`
- `docs/network/features.md`
- `docs/logs/2026-12-28_022_pwn-308-midi-plugin-processing.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(pluginhost): complete PWN-308 MIDI plugin processing

- add ProcessFloatWithMIDI and shared audio/MIDI processing pump with per-instance frame clock
- add fixed-capacity MIDI receive reorder buffer with sequence/sample/source validation and duplicate/stale/missing/overflow stats
- map input events to correct processing block offsets and group plugin output events into MIDI packets only for non-empty blocks
- send MIDI output asynchronously through a bounded queue, preserving pump progress on send errors and queue overflow
- support MIDI-only plugins, mixed framesPerPacket streams, format capability logging, and clean shutdown statistics
- add multi-format fixture and buffer/queue/error tests, update task status and network docs
```
