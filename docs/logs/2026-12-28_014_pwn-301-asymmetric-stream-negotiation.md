# PWN-301 非対称チャネル・ストリーム設定交渉

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-301
- スコープ: `network/audio`、`network/proto`、`network/agent`、`network/daemon`、`runtime/pwnet-plugin-host`、関連テストと `docs/`
- テスト担当: Caster（subagent）

## 目的

非対称チャネル（1 in / 2 out、2 in / 1 out など）と片方向 0 チャネル
（0 in / 2 out、2 in / 0 out）を含む音声ストリームについて、デーモン・
エージェント・プラグインホスト・UDP コーデックのチャネル決定と検証を
設定値固定からインスタンスの実ポート基準へ移行した。ストリームごとの
`framesPerPacket` と MTU 上限を設定時点で検証し、既存の対称 `channels`
クライアントとの互換性を維持した。

## 変更内容

### 音声コーデック（`network/audio`）

- `Config` に `SendChannels` / `ReceiveChannels` を追加し、送受信方向の
  チャネル数を独立に扱えるようにした。両方が 0 の場合は従来の `Channels`
  対称設定を使い、どちらかが非 0 の場合は方向別設定を優先する。
  片方向のみ 0 チャネルを許可し、両方向 0 は拒否する。
- `SendChannelCount` / `ReceiveChannelCount`、`SendPayloadSize` /
  `ReceivePayloadSize`、`SendPacketSize` / `ReceivePacketSize` を追加した。
  `PayloadSize` / `PacketSize` は送信方向のサイズを返し、既存の対称設定では
  従来と同じ値を保つ。
- `Validate` は方向ごとに MTU を検証する。`EncodeAudio` は送信方向、
  `DecodeAudioInto` は受信方向のチャネル数で `samples` / `frames` /
  `payloadLen` / パケット長を検証し、方向が 0 の操作は `ErrInvalidConfig`
  を返す。

### プロトコル（`network/proto`）

- `connection.create` で音声チャネル指定が完全に省略された場合は、デーモンが
  対象インスタンスの実ポートから解決するため、プロトコル段階の既定 2ch に
  よる MTU 事前拒否を行わないようにした。明示チャネル指定時は従来どおり
  プロトコル段階で MTU を検証する。デーモンは解決後のチャネルと
  `framesPerPacket` で必ず再検証する。
- `proto_test.go` に省略チャネル + `framesPerPacket=292` の有効ケースを追加した。

### デーモン（`network/daemon`）

- `handleConnectionCreate` で接続先（なければ接続元）インスタンスの実音声
  ポートから `AudioIn` / `AudioOut` を解決するようにした。明示指定がある
  場合は実ポートと照合し、不一致は `invalid_message`、音声ポートなしは
  `port_not_found` とする。既存の `channels` 対称指定とデーモン既定値への
  フォールバックはインスタンスが特定できない場合に維持した。
- 接続元・接続先の両方にインスタンスがある場合は双方のサンプルレートと実
  ポートを検証する。解決後のチャネルと `framesPerPacket` をデーモンの
  音声設定（MTU・version・magic）で検証し、超過は設定時点で
  `invalid_message` にする。
- 0 in / 2 out、2 in / 0 out、0 in / 1 out + frames 292 などを含め、片方向
  0 チャネルでも接続作成・開始・停止が成立するようにした。
- `validateConnectionAudioConfig` の送受信方向ラベルをプラグインホスト側
  （`SendChannels=audioOut`, `ReceiveChannels=audioIn`）と統一した。

### エージェント（`network/agent`）

- `validateStreamOpenChannels` は常にインスタンスの実音声ポートと要求値を
  照合し、音声ポート 0/0 のインスタンスへの音声ストリームは
  `port_not_found` を返すようにした。省略時は実ポート、明示時は
  `audioIn` / `audioOut` または互換 `channels` を照合する。
- 非対称・片方向 0 チャネルでも `audioIn` / `audioOut` をローカル IPC へ
  明示転送し、対称時のみ互換 `channels` を設定する。ログへ入力/出力両方の
  チャネル数を出力する。

### プラグインホスト（`runtime/pwnet-plugin-host`）

- `openStream` のチャネル検証をインスタンスの実ポートと要求値の整合性で
  行い、音声ポートのないインスタンスには `port_not_found` を返す。
  方向別コーデック設定（プラグイン出力 = send、プラグイン入力 = receive）
  を構築し、片方向 0 チャネルでも `stream.open` できるようにした。
- `framesPerPacket` はインスタンス既定値との一致を要求せず、ストリーム
  設定値を使用する。省略時のみインスタンス値を使い、MTU 超過は
  `stream.open` 時点の設定検証で `invalid_message` にする。
- `pluginHostStream` を入力チャネル数と出力チャネル数が独立したバッファ・
  スライス構成へ変更した。入力なしストリームは受信パケットを破棄し、
  出力なしストリームは処理のみ行って送信しない。非対称ストリームでは
  受信コーデックと送信コーデックのチャネル数を個別に使う。
- `NewPluginInstance` の `MaxBlockFrames` をパケット MTU から算出した最大
  フレーム数（インスタンス既定フレーム数以上）にし、`BlockSize` も同じ値に
  揃えてストリーム側の独立した `framesPerPacket` を VST2 / VST3 / CLAP で
  扱えるようにした。
- 従来 `FramesPerPacket=129` を不一致として拒否していた既存テストを、
  独立フレーム設定は受理し MTU 超過（147）を拒否する期待へ更新した。

### テストとドキュメント

- `network/audio/pwn301_test.go`: 方向別設定の検証、MTU 方向別境界、
  非対称送受信ラウンドトリップ、`frames` / `samplePos` / `payloadLen`
  検証、0 チャネル方向のエラーを追加した。
- `network/daemon/pwn301_test.go`: 実ポートからの 2/2、1/2、2/1、0/2、
  2/0、0/1 解決、対称互換、明示非対称、チャネル不一致・0/0・サンプル
  レート不一致・解決後 MTU 超過・音声ポートなし拒否を追加した。
- `network/agent/pwn301_test.go`: 実ポートに対する方向別 `stream.open`
  転送、チャネル不一致・サンプルレート不一致・MTU 超過・音声ポートなし
  拒否、省略時実ポート解決を追加した。
- `network/agent/pwn301_integration_test.go`: 実デーモン・実エージェント・
  実プラグインホストで CLAP の 2in/2out、1in/2out、2in/1out、0in/2out、
  2in/0out の接続・ストリーム開始・停止・削除を検証した。
- `runtime/pwnet-plugin-host/pwn301_test.go`: CLAP の各非対称・片方向
  0 チャネル構成でストリーム開始・処理・停止・UDP ソケット解放を検証し、
  1in/2out・2in/1out ではサンプル値・チャネル順・余剰チャネル無音まで
  確認した。ストリーム `framesPerPacket` がインスタンス既定より大きい
  ケースと、無効チャネル・サンプルレート・MTU・音声ポートなし拒否も追加した。
- `docs/tasks/plugin-with-network.md` の PWN-301 を完了に更新し、
  `docs/network/spec.md` と `docs/network/features.md` を実装に合わせた。

## Caster によるテスト

### 1 回目: 合格（非ブロッキング観察あり）

- `CGO_LDFLAGS=-L/lib go test ./network/audio ./network/daemon ./network/agent ./runtime/pwnet-plugin-host -count=1 -v`: 成功
- `CGO_LDFLAGS=-L/lib go test -race ./network/audio ./network/daemon ./network/agent ./runtime/pwnet-plugin-host -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功
- `gofmt -l .` / `git diff --check`: 成功
- `/tmp/pwn301-probe` の一時プローブで CLAP / VST2 / VST3 の非対称実データ、
  0 チャネル方向のライフサイクルとソケット解放、MTU 境界、独立
  `framesPerPacket`、no-audio エラーを確認。

非ブロッキング観察への対応:

- デーモンの音声設定検証で送受信方向ラベルがプラグインホスト側と逆だった
  ため `SendChannels=audioOut`, `ReceiveChannels=audioIn` に統一した。
- `connection.create` のチャネル省略時にプロトコル段階の既定 2ch で MTU を
  事前拒否していたため、実ポート解決後にデーモンで検証する方式へ変更し、
  省略チャネル + `framesPerPacket=292` の有効ケースを追加した。
- VST2 のホスト提示 `BlockSize` も `MaxBlockFrames` に揃えた。
- プラグインホストの非対称処理テストへサンプル値・チャネル順・余剰チャネル
  無音の検証を追加した。
- 0in/1out + frames 292 のデーモン解決ケースを追加した。

### 2 回目: 合格

- `CGO_LDFLAGS=-L/lib go test ./network/audio ./network/daemon ./network/agent ./runtime/pwnet-plugin-host -count=1 -v`: 成功（444 PASS、0 FAIL、0 SKIP）
- `CGO_LDFLAGS=-L/lib go test -race ./network/audio ./network/daemon ./network/agent ./runtime/pwnet-plugin-host -count=1`: 成功、データレースなし
- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功（出力なし）
- `gofmt -l .`: 出力なし、`git diff --check`: 成功
- 省略チャネル + `framesPerPacket=292` が proto / daemon の双方で有効、
  解決後 MTU 超過は daemon で `invalid_message` になることを確認。
- 方向ラベルがプラグインホスト側と一致していることを確認。
- 必須修正点なし。判定: 合格。

残課題（PWN-301 の範囲外）:

- 受信バッファ・順序入れ替え・欠落補完は PWN-302、連続処理ポンプと
  パケット分割/結合は PWN-303、ctl の実ストリーム API は PWN-304 で扱う。
- 現行プラグインホストの 0 入力ストリームは受信を待たず出力を生成する
  連続ポンプ未実装のため、PWN-301 では開始・停止・ソケット解放までを
  検証している。

## 変更ファイル

- `network/audio/packet.go`
- `network/audio/codec.go`
- `network/audio/pwn301_test.go`
- `network/proto/payloads.go`
- `network/proto/proto_test.go`
- `network/daemon/connection.go`
- `network/daemon/pwn301_test.go`
- `network/agent/instance.go`
- `network/agent/pwn301_test.go`
- `network/agent/pwn301_integration_test.go`
- `runtime/pwnet-plugin-host/plugin.go`
- `runtime/pwnet-plugin-host/stream.go`
- `runtime/pwnet-plugin-host/stream_test.go`
- `runtime/pwnet-plugin-host/pwn301_test.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/spec.md`
- `docs/network/features.md`
- `docs/logs/2026-12-28_014_pwn-301-asymmetric-stream-negotiation.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(network): complete PWN-301 asymmetric stream negotiation

- add directional send/receive channel configuration and MTU validation to the audio codec
- resolve audio channels from instance real ports in daemon, agent, and plugin host stream handling
- support one-directional zero-channel streams and per-stream framesPerPacket with independent codec directions
- defer connection.create omitted-channel MTU validation until real-port resolution
- add PWN-301 unit, integration, and asymmetric processing tests with Caster verification
- update task status, network spec/features, and work log
```
