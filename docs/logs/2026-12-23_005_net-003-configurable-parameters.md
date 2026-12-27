# NET-003 固定パラメータの configurable 化

- 日付: 2026-12-23
- ブランチ: `network-poc-003`
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-003 フォローアップ
- スコープ: `network/audio`、`docs/network/spec.md`、`docs/tasks/done/2026-12-24_001_network.md`

## 目的

NET-003 で固定値として決めたサンプルレート、チャンネル数、
`framesPerPacket`、UDP パケット上限、パケット形式バージョン、マジックを
後から差し替えられるようにし、デフォルト値として従来の固定パラメータを
使うようにする。

## 実装

- `network/audio/packet.go`
  - 従来の `Format` を `Config` に置き換え、`SampleRate` / `Channels` /
    `FramesPerPacket` / `MaxPacketSize` / `Version` / `Magic` を設定可能に
    した。デフォルト値は従来どおり 48000 Hz / 2 ch / 128 frames /
    1200 bytes / version 1 / `"PWDP"`。
  - `DefaultConfig()` を追加し、既存の定数（`PacketVersion`、`Magic`、
    `SampleRate`、`Channels`、`FramesPerPacket`、`MaxPacketSize` など）を
    デフォルト値として維持した。
  - `Config.Validate()` で正のサンプルレート・チャンネル数・フレーム数・
    バージョン、4 バイトのマジック、`HeaderSize < MaxPacketSize <=
    HeaderSize + 65535`、設定ペイロードが `MaxPayloadSize()` 以下である
    ことを検証する。ペイロード計算は uint64 でオーバーフローを避ける。
  - 派生サイズ取得の `PayloadSize()` / `PacketSize()` / `MaxPayloadSize()` と
    `Config` の設定コピーを返す `Codec.Config()` を追加した。32 バイトの
    ヘッダ配置と float32 planar LE のサンプル形式は固定ワイヤ形式のまま。
- `network/audio/codec.go`
  - `NewCodec(config)` と `Codec` のメソッド（`ValidateHeader` /
    `EncodeHeader` / `DecodeHeader` / `EncodeAudio` / `AppendAudio` /
    `DecodeAudio` / `DecodeAudioInto`）を追加した。
  - `DefaultCodec()` を追加し、既存のパッケージ関数（`EncodeHeader` /
    `DecodeHeader` / `EncodeAudio` / `AppendAudio` / `DecodeAudio` /
    `DecodeAudioInto`）は `DefaultCodec()` を使うデフォルトラッパーにした。
  - エンコード／デコードは設定された magic、version、チャンネル数、
    `framesPerPacket`、最大パケットサイズを検証・反映する。nil や
    zero-value の `Codec` のエラーを返すメソッドは `ErrInvalidConfig` を
    返す。
- `network/audio/packet_test.go`
  - `TestFixedParameters` を `DefaultConfig()` / 派生サイズ /
    `DefaultCodec().Config()` が従来固定値と一致する検証へ更新した。
  - `TestConfigValidation` で不正な `Config` と `NewCodec` の
    `ErrInvalidConfig` を検証し、`TestCodecInvalidState` で nil /
    zero-value `Codec` と期待 stream ID 0 を検証した。
  - `TestCodecCustomConfig` を追加し、カスタムのサンプルレート・
    チャンネル数・`framesPerPacket`・`MaxPacketSize`・version・magic が
    エンコード／デコード／ヘッダ検証へ反映されること、デフォルト
    `Codec` ではカスタム magic / version を拒否することを確認した。
  - 既存のゴールデン、planar 配置、ビットパターン、バッファ再利用、
    不正パケット、境界値、fuzz テストをデフォルトラッパー／`Codec` API へ
    更新し、`MaxPacketSize` 超過の有効ヘッダ付き入力ケースを追加した。
- ドキュメント
  - `docs/network/spec.md` の「UDP 音声パケット仕様」をデフォルト
    パラメータと `Config` / `Codec` による差し替え可能な仕様へ更新し、
    API、派生サイズ、検証上限、エラー条件、最大サンプル割り当てを追記した。
  - `docs/tasks/done/2026-12-24_001_network.md` の NET-003 状態に `Config` で差し替え可能で
    デフォルトは PoC 値である旨を追記した。

## テスト

テスト実行はすべて Caster に委譲し、手元ではテストを実行しなかった。

- Caster 1 回目: 合格（PASS）。
  - `gofmt -l network/audio` と全 Go ファイルの gofmt が出力なし、
    `git diff --check` 成功。
  - `CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./network/audio -count=1 -race -v` が
    全 15 テスト＋サブテスト PASS。`-count=10 -race` と
    `-count=10 -race -shuffle=on` も成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` と通常全体
    `-count=1`（c-shared 含む）が全パッケージ成功。
  - `/tmp` のモジュールコピーで `FuzzDecodeAudio` を 15 秒・10 秒・20 秒
    実行し、各回約 62 万 exec でクラッシュ・ハングなし。
  - `/tmp` の追加境界テストで最大 `MaxPacketSize =
    HeaderSize + 65535`・`FramesPerPacket = 16383` の成功、
    `16384` と `HeaderSize + 65536` の `ErrInvalidConfig`、非 ASCII 4 バイト
    magic、nil / zero Codec の残メソッドを確認した。
  - デフォルト値が従来の固定値と一致し、カスタム `Config` の全項目が
    エンコード・デコード・検証に反映されることを確認した。
  - 非ブロッカーの所見として、タスク一覧・完了条件に残る「固定パラメータ」
    の語の用語統一、仕様書の「nil/zero-value Codec のメソッド」が
    `Config()` を除くエラーを返すメソッドを指す旨の明確化、32-bit `int`
    環境での `Config.PayloadSize()` のオーバーフロー可能性、ヘッダ単体の
    `ValidateHeader` が `FramesPerPacket` 一致を見ない点が挙げられた。

## 動作

- `DefaultConfig()` / `DefaultCodec()` / パッケージ関数は従来の固定
  パラメータ（48000 Hz / 2ch / 128 frames / 1200-byte max / version 1 /
  `"PWDP"`）をデフォルトとして動作する。既存のゴールデン音声パケットは
  そのまま一致する。
- `Config` を変更して `NewCodec` を作れば、サンプルレート・チャンネル数・
  `framesPerPacket`・最大パケットサイズ・magic・version を差し替えた
  エンコード／デコード／検証ができる。
- 不正な `Config` や nil / zero-value `Codec` はパニックせず
  `ErrInvalidConfig` を返し、不正パケットは従来どおり構造化エラーで破棄
  できる。

## 残スコープ

- UDP ソケット、ストリーム受信バッファ、送受信ループは NET-008 / NET-015
  以降。
- 非ブロッカーの改善余地: 用語統一、仕様の nil Codec 記述の限定、
  `Config.PayloadSize()` の 32-bit 環境向け防御、ヘッダ単体検証の仕様確認。

## 変更ファイル

- `network/audio/packet.go`
- `network/audio/codec.go`
- `network/audio/packet_test.go`
- `docs/network/spec.md`
- `docs/tasks/done/2026-12-24_001_network.md`
- `docs/logs/2026-12-23_005_net-003-configurable-parameters.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(network): make UDP audio codec parameters configurable

- add Config and Codec with default PoC values and package-level default wrappers
- validate custom packet parameters and apply magic, version, format, and size limits
- add custom config, invalid state, and boundary tests; update spec and work log
```
