# PWN-306 `network/audio` の MIDI パケットコーデック

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-306
- スコープ: `network/audio`、関連テストと `docs/`
- テスト担当: Caster（subagent）

## 目的

`network/audio` に `media = midi` の UDP パケット型とエンコード・デコード API を
追加した。`docs/network/draft.md` のペイロード形式（`u16 frameOffset`、
`u16 length`、`u8 data[length]` の繰り返し）を実装し、32 バイトの既存ヘッダ、
MTU 上限、MIDI 1.0 の生メッセージ検証、SysEx の非フラグメント化、受信側の
バッファ再利用を仕様どおりに扱う。既存の音声パケット API・ゴールデン形式は
変更していない。

## 変更内容

### MIDI パケット型とコーデック設定（`network/audio/packet.go`）

- `Config.Media` を追加し、音声と MIDI のコーデック設定を区別できるように
  した。ゼロ値は既存の音声 `Config` リテラルとの互換のため `MediaAudio` と
  して扱う。`DefaultConfig` は `MediaAudio` を明示し、`DefaultMIDIConfig` は
  音声チャネルを持たない MIDI 用既定設定を返す。
- `Config.Validate` は未知の media を `ErrInvalidConfig` で拒否し、MIDI では
  音声チャネル数や音声固定ペイロードの MTU 計算を適用しない。
- `MIDIPacket` / `MIDIEvent` と `MIDIEventHeaderSize` を追加した。
  `MIDIEvent.FrameOffset` はブロック内のサンプルオフセット、`Data` は
  MIDI 1.0 の生メッセージ 1 件を表す。

### MIDI エンコード・デコード（`network/audio/codec.go`）

- `DefaultMIDICodec`、`Codec.EncodeMIDI` / `AppendMIDI` / `DecodeMIDI` /
  `DecodeMIDIInto` と対応するパッケージ関数を追加した。
- 既存の音声 `EncodeAudio` / `AppendAudio` / `DecodeAudio` /
  `DecodeAudioInto` は `MediaAudio` 設定のコーデックだけを受け付け、MIDI 設定の
  コーデックでは `ErrInvalidConfig` を返す。逆に MIDI 操作も `MediaMIDI` 設定を
  要求する。
- エンコードはイベントを入力順のまま `u16 frameOffset`、`u16 length`、
  `u8 data[length]` としてリトルエンディアンで書き出す。空パケット、イベントなし、
  `frameOffset >= frames`、空データ、`payloadLen` または 1 イベントの上限超過は
  `ErrInvalidPacket` で拒否し、`AppendMIDI` はエラー時に出力先を変更しない。
  上限超過の SysEx は分割せずエラーにする。
- デコードはヘッダ（media / flags / streamId / frames / sequence / payloadLen /
  samplePos）、`payloadLen` と実データ長の完全一致、イベントヘッダとデータの
  境界、`length > 0`、`frameOffset < frames`、MTU 上限を先に検証する。
  `DecodeMIDIInto` は検証完了後に呼び出し側のイベントスライスと既存 `Data`
  バッファを再利用してコピーし、不足する容量だけ有界に確保する。エラー時は
  出力先を変更せず、未初期化の `MIDIPacket` を返す。
- MIDI メッセージ検証として、ステータスバイト `0x80`〜`0xFF`、データバイトの
  7 ビット範囲、ステータスごとの標準長（`0x80`〜`0xBF` / `0xE0`〜`0xEF` /
  `0xF2` は 3 バイト、`0xC0`〜`0xDF` / `0xF1` / `0xF3` は 2 バイト、
  `0xF6` / `0xF8`〜`0xFF` は 1 バイト）、未定義 `0xF4` / `0xF5` と単独 `0xF7`
  の拒否、SysEx の `0xF0`〜`0xF7` 2 バイト以上・内部 7 ビットデータを実装した。

### テストとドキュメント

- `network/audio/midi_test.go` を追加した:
  - `DefaultMIDIConfig` / `DefaultMIDICodec`、Media による音声/MIDI 操作の分離、
    旧音声 `Config` リテラル互換、MIDI での大きな `framesPerPacket` を検証。
  - 固定バイト列のワイヤゴールデン（ヘッダ、media=2、LE の frameOffset /
    length / データ、SysEx）とエンコード→デコードのラウンドトリップを検証。
  - 最小 1 イベントパケット、既定 MTU とカスタム MTU の最大 SysEx 境界、
    上限超過 SysEx と複数イベント合計超過、MIDI 1.0 正常メッセージ全系統と
    不正ステータス・長さ・データ・SysEx の拒否を検証。
  - 不正ヘッダ、不正 length、境界外 frameOffset、切り詰め、末尾余分、
    未知ストリーム、MTU 超過、途中で切れたイベント列の拒否と、エラー時に
    部分結果や出力先を変更しないことを検証。
  - `DecodeMIDIInto` のイベント・Data バッファ再利用、入力バッファからのコピー、
    容量不足時の非破壊動作、`AppendMIDI` のバッファ再利用とエラー時不変を検証。
  - `FuzzDecodeMIDI` を追加し、不正入力で panic・部分結果返却がないことを確認。
- `network/audio/packet_test.go` の `DefaultConfig` 期待値へ `MediaAudio` を
  追加し、音声デコーダが MIDI media を拒否する既存テストを新仕様が分かる名前へ
  更新した。音声ゴールデンと既存音声 API のテストは維持した。
- `docs/tasks/plugin-with-network.md` の PWN-306 を完了に更新し、冒頭ステータスを
  PWN-306 まで完了へ変更した。
- `docs/network/spec.md` と `docs/network/features.md` に MIDI コーデックの
  実装済み範囲と、音声/MIDI デコーダの media 検証を追記した。

## Caster によるテスト

### 1 回目: 合格

- 指定コマンドはすべて成功:
  - `CGO_LDFLAGS=-L/lib go test ./network/audio -count=1`
  - `CGO_LDFLAGS=-L/lib go test -race ./network/audio -count=1`
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go vet ./...`
  - `gofmt -l network/audio`、`git diff --check`
- 追加確認も成功:
  - `CGO_LDFLAGS=-L/lib go test ./network/audio -race -count=5 -shuffle=on`
  - `FuzzDecodeMIDI` 8 秒（約 383 万 exec）で失敗なし
  - 割り当てプローブで `DecodeMIDIInto`（バッファ十分）と `AppendMIDI`
    （dst 容量十分）が 0 allocs/op、`DecodeMIDI` は有界な 4 allocs/op
  - 極小 MTU（`MaxPacketSize = HeaderSize+1..+8`）でも panic なし
- 仕様とのコードレビューで必須修正点なし。判定: 合格。

非ブロッキング観察（必須修正ではない）:

- `docs/network/spec.md` の既存 `Config` 概要リストに `SendChannels` /
  `ReceiveChannels` / `Media` が未反映（後段の PWN-306 記載は実装と一致）。
- 極小 MTU 設定でイベント長超過エラーの上限値表示が負値になる場合があるが、
  拒否自体は正しく panic もない。
- 0 allocs/op は Caster の外部プローブで確認され、ユニットテストには
  `testing.AllocsPerRun` のアサーションはない。

## 変更ファイル

- `network/audio/packet.go`
- `network/audio/codec.go`
- `network/audio/midi_test.go`
- `network/audio/packet_test.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/spec.md`
- `docs/network/features.md`
- `docs/logs/2026-12-28_020_pwn-306-midi-packet-codec.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(audio): complete PWN-306 MIDI packet codec

- add MIDI packet/event types and Media-aware Config validation with DefaultMIDIConfig/DefaultMIDICodec
- implement EncodeMIDI/AppendMIDI and DecodeMIDI/DecodeMIDIInto for u16 frameOffset/length event payloads
- validate 32-byte header, exact payloadLen, event boundaries, MTU limits and raw MIDI 1.0 messages including unfragmented SysEx
- reuse caller event/data buffers in DecodeMIDIInto without modifying outputs on validation errors
- add golden wire-format, boundary, malformed-packet, round-trip, fuzz and buffer-reuse tests while preserving audio golden behavior
- mark PWN-306 complete and update network spec/features documentation
```
