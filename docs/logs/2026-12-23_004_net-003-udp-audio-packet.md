# NET-003 UDP 音声パケット仕様の確定とコーデック

- 日付: 2026-12-23
- ブランチ: `network-poc-003`
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-003
- スコープ: `network/audio`、`docs/network/spec.md`、`docs/tasks/done/2026-12-24_001_network.md`

## 目的

NET-003 として、クライアントとワーカーが共有する UDP 音声パケット形式を
確定し、`network/audio` にヘッダと音声ペイロードのエンコード／デコード、
パケット検証を実装する。固定パラメータと検証規則を
`docs/network/spec.md` に反映し、ゴールデン・不正入力・境界値の単体
テストで確認する。

## 実装

### 確定したパケット仕様

- PoC の固定パラメータを次のとおり決定した。
  - サンプルレート: 48000 Hz
  - チャンネル数: 2
  - `framesPerPacket`: 128
  - サンプル形式: float32 planar（リトルエンディアン）
  - ヘッダ長: 32 バイト
  - 音声ペイロード長: 1024 バイト（128 × 2 × 4）
  - 1 パケット長: 1056 バイト
  - UDP パケット上限: 1200 バイト（IP フラグメント回避）
  - パケット形式バージョン: 1、マジック: `PWDP`
- ヘッダは 32 バイト固定で、全数値はリトルエンディアン。
  - オフセット 0/4/5/6/8/16/20/22/24 に
    `magic` / `version` / `media` / `flags` / `streamId` / `sequence` /
    `frames` / `payloadLen` / `samplePos` を配置する。
  - `media = 1` を音声、`media = 2` を MIDI の予約値とし、PoC の音声
    コーデックは音声のみ受理する。
  - `flags` は bit0 を discontinuity、bit1 を silence とし、他のビットは
    不正とする。
  - `streamId` は 0 を不正とし、`sequence` は uint32 でラップ、
    `samplePos` はペイロード先頭フレームのソース位置とする。
  - サンプルレートとチャンネル数はヘッダに含めず、制御プレーンの
    ストリーム設定から `Format` として渡す。`frames` は `Format` の
    `framesPerPacket` と一致させる。
  - 音声ペイロードはチャンネル優先の planar 配置とし、
    `payloadLen == frames * channels * 4` を要求する。

### `network/audio`

- `packet.go`（新規）
  - 固定パラメータの定数、`DefaultFormat()`、`Format.Validate()`、
    `Media` / `Flags`、`Header` と `Header.Validate()`、`AudioPacket`、
    `ErrInvalidConfig` / `ErrInvalidPacket` / `ErrUnsupportedVersion` /
    `ErrUnknownStream` を追加した。
  - `Format.Validate` は uint64 でペイロードサイズを計算し、正の値と
    1168 バイト以下を検証する。`Header.Validate` は media、flags、
    streamId、frames、payloadLen 上限を検証する。
- `codec.go`（新規）
  - `EncodeHeader` / `DecodeHeader` と、ヘッダ＋float32 planar ペイロードを
    扱う `EncodeAudio` / `AppendAudio` / `DecodeAudio` /
    `DecodeAudioInto` を実装した。
  - `DecodeAudio` は期待 `streamID` を受け取り、`version != 1` を
    `ErrUnsupportedVersion`、期待と異なる `streamId` を `ErrUnknownStream`、
    その他の不正を `ErrInvalidPacket`、不正な `Format` や期待 `streamID = 0`
    を `ErrInvalidConfig` として返す。
  - 切り詰めヘッダ／ペイロード、マジック不一致、未知 media、未知 flags、
    streamId 0、frames 0、frames 不一致、payloadLen 不一致、余分な末尾
    バイト、上限超過を拒否する。全検証と長さ確認の後にだけサンプル領域を
    確保し、受理時の最大割り当ては 292 要素に収まる。
  - `AppendAudio` は既存の出力先を再利用し、失敗時は dst を変更しない。
    `DecodeAudioInto` は十分な容量の呼び出し側スライスを再利用する。
- `packet_test.go`（新規）
  - 固定パラメータと `DefaultFormat`、32 バイトヘッダのゴールデン、
    1056 バイト音声パケットのゴールデン hex と planar 並び・再エンコード
    一致を検証するテストを追加した。
  - flags（discontinuity / silence）、NaN・±Inf・-0・非正規数などの
    float32 ビットパターン往復、Format と Header の検証、1200 バイト境界、
    エンコードエラー、`AppendAudio` / `DecodeAudioInto` の再利用と再確保を
    検証した。
  - 長さ不正、未知バージョン、未知ストリーム（期待 streamId 不一致）、
    切り詰め、末尾余分バイト、過大 payloadLen、不正 media / flags などの
    不正パケット表と、デコード設定エラーのテストを追加した。
  - `FuzzDecodeAudio` を追加し、任意入力でパニックせず、エラー時は未初期化
    パケットを返し、成功時のサンプル数が固定長に収まることを確認できる
    ようにした。

### ドキュメント

- `docs/network/spec.md`
  - 「UDP 音声パケット仕様（NET-003 で確定）」を追加し、固定パラメータ、
    32 バイトヘッダのバイト配置、float32 planar ペイロード、
    `streamId` / `sequence` / `samplePos` の扱い、検証規則、エラー種別、
    最大割り当てとバッファ再利用、MIDI media の予約扱いを記録した。
  - 未確定事項から UDP の固定パラメータ行を削除し、NET-003 確定済みの注記
    と `docs/network/0000-poc.md` との共通未確定事項 6 件への更新を行った。
- `docs/tasks/done/2026-12-24_001_network.md`
  - ステータスを NET-001〜NET-003 完了に更新し、NET-003 の状態を追記した。

## テスト

テスト実行はすべて Caster に委譲し、手元ではテストを実行しなかった。

- Caster 1 回目: 不合格。
  - `network/audio/packet_test.go` で `PayloadSize`（int 型定数）を uint16
    フィールド／引数へ変換していない 3 箇所のコンパイルエラーを指摘された
    （`PayloadLen: PayloadSize`、`setU16(22, PayloadSize-1)`、
    `setU16(22, PayloadSize+1)`）。
  - 非ブロッカーとして、float32 ビットパターン、`AppendAudio` /
    `DecodeAudioInto` の再確保経路、Format 極端値、`DecodeHeader` の余剰
    バイト無視、fuzz 範囲の追加提案があった。
  - 対応: テスト側 3 箇所を `uint16(...)` へ修正し、ビットパターン往復、
    バッファ再確保、Format 極端値の追加テストを実装した。
- Caster 2 回目: 合格（PASS）。
  - `gofmt -l network/audio` が出力なし、未追跡 Go ファイルの gofmt も
    出力なし、`git diff --check` が成功。
  - `CGO_LDFLAGS=-L/lib go vet ./...`、`go build ./...` が成功。
  - `CGO_LDFLAGS=-L/lib go test ./network/audio -count=1 -race -v` が
    66 RUN / 66 PASS、`-count=10 -race` と `-race -shuffle=on` が成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` と `-short` なしの
    全件テストが全パッケージ成功。
  - 独立コピーでの `FuzzDecodeAudio` 実走（通常 40 秒・race 25 秒、累計
    約 480 万 exec）がクラッシュ・ハングなしで完了した。
  - `/tmp` の独立プローブ 7 テストで、仕様書からのヘッダ配置再導出、
    ゴールデン planar 配置、1200 バイト境界、過大割り当て防止、入力非破壊、
    バッファ容量境界を確認した。
  - 非ブロッカーの改善余地として、全ゼロの上限超過バッファテストが実際に
    はマジック不一致で落ちている点、fuzz 対象を `AppendAudio` /
    `DecodeAudioInto` や境界フォーマットへ広げられる点、検証順序
    （ヘッダ長 → マジック → バージョン → …）の仕様明記、歴史的文書
    `docs/network/0000-poc.md` の未確定行との対応注記が挙げられた。

## 動作

- 固定パラメータの UDP 音声パケットを `EncodeAudio` で 1056 バイトの
  リトルエンディアン planar パケットへエンコードでき、`DecodeAudio` で
  ヘッダとサンプルを復元できる。
- ゴールデン hex と再エンコード結果が一致し、チャンネル優先の planar
  並び（`ch*frames + frame`）が保持される。
- 不正パケットは panic や過大割り当てを起こさず、構造化されたエラー種別と
  未初期化パケットを返して破棄できる。
- 既存のプラグイン読み込み・JACK・ラッパー・制御プレーン挙動には影響しない
  （`network/audio` は標準ライブラリのみに依存する新規パッケージ）。

## 残スコープ

- UDP ソケット、ストリーム受信バッファ、ジッタ処理、送受信ループは
  NET-008 / NET-015 以降。
- MIDI のパケットコーデックは PoC 対象外。
- 非ブロッカーの改善余地: 1200 バイト超の正当パケットに余分を足した直接
  テスト、`AppendAudio` / `DecodeAudioInto` を含む fuzz、検証順序の仕様
  明記、`docs/network/0000-poc.md` の未確定行との対応注記。

## 変更ファイル

- `network/audio/packet.go`
- `network/audio/codec.go`
- `network/audio/packet_test.go`
- `docs/network/spec.md`
- `docs/tasks/done/2026-12-24_001_network.md`
- `docs/logs/2026-12-23_004_net-003-udp-audio-packet.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(network): add UDP audio packet codec

- add network/audio with fixed PoC format, 32-byte header, float32 planar payload codec, and validation
- add golden, invalid-input, boundary, buffer-reuse, and fuzz tests
- document UDP packet parameters and validation in network spec and mark NET-003 complete
- add NET-003 work log
```
