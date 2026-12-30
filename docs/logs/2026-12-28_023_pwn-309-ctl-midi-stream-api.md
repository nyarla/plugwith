# PWN-309 ctl の MIDI ストリーム API

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-309
- スコープ: `network/ctl`、関連テストと `docs/`
- テスト担当: Caster（subagent）

## 目的

`network/ctl` の汎用ストリーム API を音声・MIDI のメディア種別に対応させ、
固定容量リングを使った非ブロッキングな MIDI イベント送受信 APIを追加した。
MIDI 入力イベントをサンプル位置順に並べて `framesPerPacket` ブロックごとに
パケット化し、受信側では送信元・`streamId`・`sequence`・`samplePos`・
`frameOffset`・`length` を検証して順序入れ替え・重複・古いパケット・欠落・
キュー溢れを扱う。音声と MIDI のストリームを同時に保持し、片方の接続だけを
削除できるライフサイクルと、最後のストリームを閉じた際の UDP ソケット・
goroutine 解放を実装している。

## 変更内容

### MIDI イベントリング（`network/ctl/midi_ring.go`）

- 送信用の `midiInputRing` を追加した。各スロットが固定容量のデータバッファを
  持ち、絶対 `SamplePos` で安定ソート挿入する。挿入・先頭削除時はスロットの
  データバッファを移動せず内容をコピーし、スライス共有による破損を防いでいる。
  満杯時は新規イベントを受け付けず、溢れ件数を呼び出し元の統計へ記録する。
- 受信用の `midiOutputRing` を追加した。リングが満杯の場合は最古のイベントを
  上書きして破棄し、`ReadMIDI` へ渡す際に呼び出し側の `Data` バッファ容量が
  足りていれば再利用する。

### MIDI ストリーム API とエンジン（`network/ctl/midi_stream.go`）

- `MIDIEvent`（`SamplePos` / `FrameOffset` / `Data`）、`MIDIStreamStats`、
  `ErrMIDIStreamNotActive` / `ErrInvalidMIDIEvents` /
  `ErrMIDIEventOutOfRange` / `ErrMIDIPacketTooLarge` を追加した。
- `StreamConfig` に `MIDIInputEvents` / `MIDIOutputEvents` /
  `MIDIReorderPackets` を追加し、`Media = midi` では音声チャネル 0、正の
  `framesPerPacket`、セッションと一致するサンプルレート、MIDI コーデックの
  MTU を検証する。
- `Client.WriteMIDI` は入力を変更せず、全イベントの MIDI 1.0 メッセージ、
  `FrameOffset < framesPerPacket`、ストリーム開始位置・未送信ブロックとの
  前後関係、同一ブロックの合計ペイロード上限を検証してからリングへ入れる。
  送信 goroutine は単調時計で `framesPerPacket` ごとのブロックを進め、入力
  リングから該当ブロックのイベントだけを取り出して `sequence` を送信パケット
  ごとに進め、イベントのないブロックは送信しない。SysEx・送信エラー・送信
  イベント数を統計へ記録する。
- 受信側は共有 UDP ディスパッチャからパケットを受け取り、コーデックで
  `streamId` / `frames` / `payloadLen` / `frameOffset` / `length` / MIDI データを
  検証する。固定容量のパケット再配置バッファで順序入れ替えを吸収し、パケット
  内イベントを `frameOffset` 順に安定ソートして出力リングへ渡す。重複・古い
  パケット・欠落（再配置タイムアウト）・キュー溢れ・出力リング溢れ・SysEx を
  統計化し、欠落には合成イベントを入れない。
- `Client.ReadMIDI` / `Client.MIDIStreamStats` を追加した。停止・切断後は
  `ReadMIDI` / `WriteMIDI` が `ErrStreamClosed` を返し、`MIDIStreamStats` は
  終了時スナップショットを返す。

### 共有 UDP 受信ディスパッチャと同時ストリーム管理

- `network/ctl/udp_dispatch.go` を追加し、1 つの UDP ソケットを音声と MIDI の
  ストリームで共有する受信ループを実装した。`streamId` 一致を優先し、未知の
  ストリームは media で該当ストリームへ、判別できないパケットは全アクティブ
  ストリームへ渡して各エンジンの検証統計へ反映する。最後のストリームを閉じた
  ときにソケットと受信 goroutine の終了を待つ。
- `network/ctl/ctl.go` / `stream.go` を単一 `connection` / `stream` から
  `connections` / `streams` のマップへ変更し、音声と MIDI を 1 本ずつ同時に
  保持できるようにした。`ConnectionForMedia` / `Connections` /
  `ActiveStreamIDForMedia` / `RemoveConnectionForMedia` /
  `RemoveConnectionByID` を追加し、既存の `Connection` / `ActiveStreamID` /
  `RemoveConnection` / `CreateConnection` の後方互換を維持した。
- `CreateConnection` は `ConnectMu` で直列化し、メディア単位の競合・pending
  設定・失敗時ロールバックを管理する。`handleStreamOpen` / `handleStreamStart`
  / `handleStreamClose` を MIDI ストリームにも対応させ、`stream.open` の MIDI
  検証と同時オープンを扱う。
- `DestroyInstance` / `CloseSession` / `Cleanup` / `monitor` と `removeStreamAndStop`
  で音声・MIDI 両エンジンとハンドラを停止し、最後のストリームが消えた場合だけ
  UDP ソケットを解放するよう統一した。
- `network/ctl/stream_io.go` / `audio.go` の音声エンジンは受信 goroutine を
  持たず、共有ディスパッチャから `handleUDPPacket` を受け取る構成へ変更した。
  疑似入出力・汎用音声ストリームのリング・統計・ゴールデン挙動は維持している。

### テストとドキュメント

- `network/ctl/midi_stream_test.go` を追加した:
  - 送信イベントのサンプル位置ソート・同一位置の安定順・`framesPerPacket`
    ブロックのパケット化・空ブロック非送信・`sequence` の進み方・SysEx・
    `FrameOffset` 境界・開始位置前後・ペイロード上限・不正 MIDI・入力リング
    溢れ・送信エラー統計を検証。
  - 受信の順序入れ替え・パケット内イベント順・重複・古いパケット・欠落
    タイムアウト・再配置キュー溢れ・出力リング溢れ・送信元不一致・
    `frameOffset` 範囲外・切り詰め・SysEx・出力バッファ再利用を検証。
  - `stream.open` の MIDI と音声の同時オープン、重複拒否、片方クローズを検証。
- `network/ctl/pwn309_test.go` を追加した:
  - 実デーモン・fake agent・UDP ピアで MIDI ストリームの送受信・統計・
    `RemoveConnectionForMedia` 後の `ErrStreamClosed` と UDP 解放を検証。
  - 音声と MIDI を同時接続して両方の送受信・混在パケットの振り分け・音声だけの
    削除後も MIDI と UDP が維持されること・最後の削除で両 API が閉じて UDP が
    解放されることを検証。
  - MIDI 設定の境界・異常系、MIDI ポートなしの `port_not_found`、両ストリーム
    を開いた状態での `CloseSession` クリーンアップを検証。
- PWN-304 の既存テストのうち「MIDI 未対応」を前提としていた箇所を、MIDI の
  音声チャネル違反など新しい検証内容へ更新した。
- `docs/tasks/plugin-with-network.md` の PWN-309 を完了に更新し、
  `docs/network/spec.md` と `docs/network/features.md` に PWN-309 の実装範囲を
  追記した。

## Caster によるテスト

### 1 回目: 合格

- 指定コマンドはすべて成功:
  - `CGO_LDFLAGS=-L/lib go test ./network/ctl ./network/daemon ./network/agent ./network/pluginhost ./network/audio ./network/proto -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go test -race ./network/ctl ./network/daemon ./network/agent -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go test ./network/loopback -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go vet ./...`
  - `gofmt -l network runtime`、`git diff --check`
- 追加確認も成功:
  - `CGO_LDFLAGS=-L/lib go test ./network/ctl -run TestPWN309 -v -count=5` で
    8 関数すべて 5 回 PASS。
  - `CGO_LDFLAGS=-L/lib go test -race ./network/ctl -run TestPWN309 -count=3 -timeout 300s`
    が成功。
- コードレビューでも、メディア設定検証、送信ソート・パケット化・エラー・統計、
  受信再配置・重複/古い/欠落/溢れ、音声/MIDI 同時ライフサイクル、既存疑似入出力・
  音声 API の非回帰を確認。必須修正点なし。判定: 合格。

非ブロッキング観察（必須修正ではない）:

- `WriteMIDI` の `FrameOffset` は範囲検証のみで配置は絶対 `SamplePos` から導出
  する。PWN-402 の JACK ブリッジでは絶対 `SamplePos` を渡す必要がある。
- 送信側は壁時計で未送信ブロックを進めるため、ブロックより前の `SamplePos` は
  `ErrMIDIEventOutOfRange` になる。リアルタイム経路では先行して書き込む前提。
- 最後のストリームを閉じると UDP ソケットを閉じるため、同セッションでの再ストリーム
  開始はできない（既存 PWN-304 の挙動を踏襲）。

## 変更ファイル

- `network/ctl/midi_ring.go`
- `network/ctl/midi_stream.go`
- `network/ctl/udp_dispatch.go`
- `network/ctl/stream_io.go`
- `network/ctl/stream.go`
- `network/ctl/ctl.go`
- `network/ctl/audio.go`
- `network/ctl/midi_stream_test.go`
- `network/ctl/pwn309_test.go`
- `network/ctl/pwn304_test.go`
- `network/ctl/stream_io_test.go`
- `network/ctl/stream_test.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/spec.md`
- `docs/network/features.md`
- `docs/logs/2026-12-28_023_pwn-309-ctl-midi-stream-api.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(ctl): complete PWN-309 MIDI stream API

- add media-aware StreamConfig, preallocated MIDI event rings, WriteMIDI/ReadMIDI and MIDIStreamStats
- sort events by sample position, packetize per framesPerPacket, skip empty blocks, and validate SysEx, payload limits and frame offsets
- add a shared UDP dispatcher with MIDI receive reorder, duplicate/stale/lost/overflow stats and safe cleanup
- manage simultaneous audio and MIDI connections/streams per media and release the UDP socket only after the last stream closes
- add PWN-309 unit and integration coverage, update MIDI validation expectations, and document the implementation and test results
```
