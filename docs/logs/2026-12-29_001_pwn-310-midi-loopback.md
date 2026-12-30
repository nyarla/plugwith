# PWN-310 MIDI ストリームのフィクスチャ・ループバック結合テスト・異常系

- 日付: 2026-12-29
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-310
- スコープ: `network/loopback`、`network/ctl`、`network/daemon`、`network/proto`、関連テストと `docs/`
- テスト担当: Caster（subagent）

## 目的

PWN-105 で追加した VST2 / VST3 / CLAP の MIDI フィクスチャと、PWN-308 /
PWN-309 のプラグインホスト MIDI 処理・ctl MIDI ストリーム API を使い、
実デーモン・実エージェント・実プラグインホストの loopback 環境で MIDI の
入力から出力までを検証した。音声 + MIDI の同時ストリーム、MIDI 専用・
MIDI ポートなしプラグイン、不正 MIDI ペイロード、順序入れ替え・重複・欠落、
途中停止・クラッシュ・クライアント切断後の後始末、音声と MIDI の共通
サンプル位置軸を確認している。

検証の過程で、既に処理ポンプが動作中のインスタンスへ音声または MIDI の
2 本目のストリームを追加した際、デーモンが受信側の `startSamplePos` を
送信側の ctl へ伝搬しておらず、また ctl 送信側の初回パケットが受信側ポンプの
次ティックより遅れて到着し得ることが分かったため、開始位置の伝搬と先行送信を
実装してタイムラインを揃えた。

## 変更内容

### 開始位置の伝搬（`network/proto`、`network/daemon`、`network/ctl`）

- `proto.StreamStart` に任意の `startSamplePos`（`*uint64`）を追加し、
  `proto.ConnectionInfo` に `startSamplePos`（uint64、省略可能）を追加した。
- デーモンの `connection.create` は受信側（プラグインホスト）の
  `stream.start` 結果から `startSamplePos` を取得し、送信側への
  `stream.start` 要求に渡す。同じ値を `ConnectionInfo` とデーモンの接続
  スナップショットへ保持し、ログにも出力する。
- ctl の `stream.start` ハンドラは要求に `startSamplePos` が含まれる場合、
  pending / 既存ストリーム設定の `StartSamplePos` を上書きして音声・MIDI
  エンジンをその位置で開始し、結果にも同じ値を返す。これにより音声と MIDI を
  どちらの順序で開始しても同じインスタンス共通サンプル位置軸に揃う。

### 途中参加ストリームの先行送信（`network/ctl`）

- `startSamplePos > 0` の音声（`audioStreamIO.runGenericSender`）と MIDI
  （`midiStreamIO.runSender`）は、開始直後に 2 ブロックを即時送信し、以降を
  1 ブロック先行したスケジュールで送る。受信側ポンプが既に動作中でも入力が
  次ティックより前に届き、開始ブロックが stale として破棄されないようにした。
- `startSamplePos == 0` の既存ストリーム送信スケジュールは変更せず、既存の
  PWN-304 / PWN-305 / PWN-309 の送信順序・テスト挙動を維持した。

### loopback 結合テスト（`network/loopback/pwn310_test.go`）

- `TestPWN310LoopbackMIDIPassthroughAllFormats`: CLAP `gain`、VST3
  `gain-midi-cc`（`IMidiMapping` 経由の CC 7 変換を含む）、VST2 `plugin` で
  ノートオン/オフ・CC・SysEx のパススルー、`samplePos` / `frameOffset`、
  MIDI 送受信統計、ストリーム途中の `connection.remove` 後の API エラー・
  UDP ポート解放・プラグインホスト生存・セッション後始末を確認。
- `TestPWN310LoopbackAudioAndMIDISimultaneousTimeline`: 音声を先に開始して
  ポンプを進めた後、異なる `framesPerPacket` の MIDI を開始し、非 0 の
  `startSamplePos`、将来ブロックへの絶対 `samplePos` 一致、巨大 SysEx の
  `ErrMIDIPacketTooLarge`、音声と MIDI の同時継続、MIDI だけの削除で音声と
  共有 UDP ソケットが維持されること、最後の削除後の解放を確認。
- `TestPWN310LoopbackAudioAndMIDISharedSamplePosRaw`: raw ctl で同じ絶対
  `samplePos` の音声入力パケットと MIDI 入力パケットをプラグインホストへ
  送り、同じブロックの音声出力と MIDI 出力イベントの `samplePos` /
  `frameOffset` が一致することを確認。
- `TestPWN310LoopbackMIDIOnlyAllFormats`: CLAP / VST3 / VST2 の MIDI 専用
  フィクスチャで音声ポート 0/0、MIDI 接続と入出力、音声接続の
  `port_not_found` 拒否を確認。
- `TestPWN310LoopbackAudioOnlyWithoutMIDIPorts`: MIDI ポートを持たない
  `format/vst2` `gain` フィクスチャで MIDI 接続が `port_not_found` になり、
  既存音声ストリームが動作することを確認。
- `TestPWN310LoopbackInvalidMIDIPayloadsAndRecovery`: 切り詰め、末尾余剰、
  `frameOffset` 範囲外、`length` 不一致、未知ストリーム、MTU 超過ヘッダ、
  過大データグラム、別送信元パケットを破棄した後も有効パケットが処理され、
  不正パケットから出力が生成されないことを確認。
- `TestPWN310LoopbackMIDIReorderDuplicateMissingAndRecovery`: 先読み・順序
  入れ替え（seq 2→0→1）、重複、欠落ブロック（seq 3）を送り、出力パケットの
  `sequence` / `samplePos` / `frameOffset` と、処理後の古い重複破棄・
  後続パケットの継続を確認。
- `TestPWN310LoopbackMIDIClientDisconnectCleansUp` と
  `TestPWN310LoopbackMIDIPluginHostCrash`: 有効な MIDI ストリーム中の突然の
  クライアント切断、プラグインホスト `SIGKILL` 時の `event.stream_state`
  （failed）・`event.instance_lost`・`Failures()`・ストリームクリア・
  プラグインホスト/UDP ポート/エージェント子プロセス/TCP 待ち受けの後始末を
  確認。
- `TestPWN310LoopbackMIDIPortNotFoundValidation`: `midi_in` の方向指定
  接続と同一メディア二重接続の `connection_conflict`、削除後の後始末を確認。
- 既存の音声 `gain` ゴールデン、`-short` の skip、実 JACK / 実 X11 不要の
  性質は維持した。

### ドキュメント

- `docs/tasks/plugin-with-network.md` の PWN-310 を完了に更新し、ステータスを
  PWN-310 完了・PWN-401 以降未着手へ更新した。
- `docs/network/spec.md` に `StreamStart` / `ConnectionInfo` の開始位置伝搬と
  途中参加ストリームの先行送信、PWN-310 loopback 検証範囲を追記した。
- `docs/network/features.md` の MIDI・異常系検証の実装状況を PWN-310 完了へ
  更新した。

## Caster によるテスト

### 1 回目: 合格

- 指定コマンドはすべて成功:
  - `CGO_LDFLAGS=-L/lib go test ./network/... ./runtime/pwnet-... ./cmd/pwnet-... -count=1 -timeout 600s`
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go vet ./...`
  - `CGO_LDFLAGS=-L/lib go test ./network/loopback -count=1 -timeout 600s`
  - `CGO_LDFLAGS=-L/lib go test ./network/loopback -run 'TestPWN310' -count=5 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go test -race ./network/loopback -run 'TestPWN310' -count=1 -timeout 300s`
  - `git diff --check`、`gofmt -l network`
- 追加確認: `TestPWN310` 全 9 関数（VST2 / VST3 / CLAP を含む）が skip なしで
  PASS。VST3 の CC 変換経路、daemon→source の `StartSamplePos` 伝搬、ctl の
  音声/MIDI 先行送信、`ConnectionInfo.StartSamplePos` 返却をコードレビューで
  確認。必須修正点なし。判定: 合格。

非必須の観察（必須修正ではない）:

- 音声の `startSamplePos > 0` 先行送信分岐は PWN-310 の loopback テストでは
  直接実行されていない（MIDI 側は途中参加テストで確認済み）。
- 途中参加ストリームは開始直後に 2 ブロック送るため、クライアント復帰直後の
  最初の 2 ブロック分の入力は `WriteMIDI` で供給できない。PWN-401/402 の
  JACK ブリッジ実装時に考慮する。
- 2 ブロック先行はタイミング依存の余裕策であり、高負荷環境での余裕は
  PWN-401 以降で再評価する価値がある。
- `network/proto` の単体テストに新フィールドの JSON 往復テストは未追加だが、
  loopback の E2E で伝搬を確認している。
- goroutine 残留は既存 PWN-305 と同様に `Close` の待ち合わせ・ソケット解放・
  プロセス終了で間接的に確認している。

## 変更ファイル

- `network/loopback/pwn310_test.go`
- `network/proto/payloads.go`
- `network/daemon/connection.go`
- `network/ctl/stream.go`
- `network/ctl/stream_io.go`
- `network/ctl/midi_stream.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/spec.md`
- `docs/network/features.md`
- `docs/logs/2026-12-29_001_pwn-310-midi-loopback.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
test(network): complete PWN-310 MIDI loopback integration

- add loopback tests for VST2/VST3/CLAP MIDI passthrough, simultaneous audio/MIDI, MIDI-only and audio-only plugins
- cover invalid MIDI payloads, reordered/duplicate/missing packets, mid-stream stop, client disconnect and plugin host crash cleanup
- propagate destination startSamplePos through stream.start and ConnectionInfo to the source control client
- lead the destination pump by one block when joining an already running instance from ctl audio/MIDI senders
- update PWN-310 task status, network spec/features, and Caster verification log
```
