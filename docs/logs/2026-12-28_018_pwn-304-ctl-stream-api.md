# PWN-304 ctl の実ストリーム API とパケット I/O

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-304
- スコープ: `network/ctl`、関連テストと `docs/`
- テスト担当: Caster（subagent）

## 目的

`network/ctl` の疑似入出力を、固定容量リングを使う汎用の音声ストリーム I/O と
テスト用の疑似ソース/シンクへ分離した。`ctl.Client` に `StreamConfig`
（非対称な入力/出力チャネル数、`framesPerPacket`、送受信エンドポイント、リング容量、
順序待ち時間、開始サンプル位置）と、非ブロッキングの音声フレーム読み書き API
（`WriteAudio` / `ReadAudio` とチャネル配列版）を追加した。既存の `pwnetctl` 疑似
入出力・`PseudoOutput`・`-output`・loopback ゴールデンは維持する。

## 変更内容

### 汎用音声ストリーム I/O（`network/ctl/stream_io.go`、`network/ctl/audio_ring.go`）

- 固定容量の planar フレームリング `audioRing` を追加した。任意フレーム数の
  分割・結合、ラップアラウンド、上書き時の最古フレーム破棄、無音充填に対応し、
  バッキングストアは構築時に事前確保する。
- `StreamConfig` と `AudioStreamStats`、`WriteAudio` / `WriteAudioChannels` /
  `ReadAudio` / `ReadAudioChannels` / `AudioStreamStats` を追加した。通常の
  読み書き経路では割り当てを行わず、停止・切断後は `ErrStreamClosed`、
  未開始時は `ErrStreamNotActive`、片方向 0 チャネルでは専用エラーを返す。
- 送信 goroutine は単調時計に基づき `framesPerPacket` 周期でパケットを組み立て、
  `sequence` / `samplePos` を連続させる。入力リング不足時は残りを無音で埋めて
  `FlagSilence` を付け、送信を止めず継続する。
- 受信 goroutine は送信元エンドポイント、`streamId`、ヘッダ・ペイロード長、
  `sequence` / `samplePos` を検証する。重複・古い・順序外パケットを破棄して統計を
  更新し、一定時間（`ReorderTimeout`）を超えた整列済みの欠落は無音で補完して
  再同期する。受信フレームは出力リングへ渡し、溢れた場合は最古フレームを落とす。
- 統計として送受信パケット数、送信エラー、不正・送信元不一致・順序外・重複・
  古いパケット、欠落パケット/フレーム、無音/不連続フラグ、入出力リングの
  オーバーフロー/アンダーフロー、書き込み/読み出しフレーム数、バッファ量を保持する。

### 疑似入出力の分離と互換維持（`network/ctl/audio.go`）

- 疑似入出力を既存の固定波形ソースと蓄積シンク（`pseudoAudioSink`）に整理し、
  汎用エンジンを共有する構成にした。疑似モードでは従来どおり
  `ramp-pair-v1` の 4 パケットを 1 回送信し、厳密な順序で疑似出力を蓄積する。
- `PseudoOutput` / `WaitPseudoOutput` / 通知チャネルと、停止後の最終スナップショット、
  コピー返却の挙動を維持した。

### 制御シーケンス・ストリームライフサイクル（`network/ctl/ctl.go`、`network/ctl/stream.go`）

- `CreateConnection(ctx, configs ...StreamConfig)` に拡張し、設定なしは従来の
  疑似入出力、設定ありは汎用音声ストリームとして `connection.create` に
  `audioIn` / `audioOut` / `media` / `framesPerPacket` を渡すようにした。
- `stream.open` / `stream.start` を非対称チャネルと設定済みストリームに対応させ、
  `stream.close`・`connection.remove`・インスタンス破棄・セッション終了・クライアント
  終了時に疑似/汎用のどちらか一方だけを停止し、UDP ソケットと goroutine を解放する。
- `CreateConnection` 失敗時は pending ストリーム設定をクリアし、source 側の
  `stream.start` が成功済みだった場合は開始した汎用ストリームもロールバックする。
  `handleStreamStart` の失敗時復元は元の pending ポインタを保持する。
- `CreateInstance` のチャネル固定指定を外し、プラグインの実ポートを取得できるようにした。

### テストとドキュメント

- `network/ctl/audio_ring_test.go`: リングの分割/結合、ラップ、上書き、無音充填、
  チャネル配列 API を検証した。
- `network/ctl/stream_io_test.go`: リングの入出力アンダーフロー/オーバーフロー、
  重複・古い・順序外パケット、欠落補完、片方向チャネル、形状エラー、停止後エラー、
  `StreamConfig` バリデーションを検証した。
- `network/ctl/pwn304_test.go`: 実デーモン・fake agent・UDP ピアで非対称 1in/2out、
  入力のみ 1in/0out、出力のみ 0in/1out を検証し、送信 `sequence`/`samplePos` 連続性、
  `FlagSilence`、任意フレーム読み出し、重複/古い/順序外/欠落補完、出力リング溢れ、
  停止後エラー、UDP ソケット解放、`CreateConnection` 失敗後の pending クリアと
  レガシー疑似入出力の非汚染を確認した。
- `docs/tasks/plugin-with-network.md` の PWN-304 を完了に更新し、
  `docs/network/features.md` に汎用音声ストリーム I/O を追記した。

## Caster によるテスト

### 1 回目: 不合格（`CreateConnection` 失敗時の pending 残留）

- 指定コマンド一式は成功:
  - `CGO_LDFLAGS=-L/lib go test ./network/ctl ./runtime/pwnetctl ./network/loopback -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go test -race ./network/ctl -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go vet ./...`
  - `gofmt -l network/ctl`、`git diff --check`
  - 追加の `-count=5` / `-race -count=3` / 全テスト非 `-short` も成功
- コードレビューで不合格:
  - `handleStreamStart` が失敗時に複製ポインタを `pendingStream` へ戻すため、
    `CreateConnection` のポインタ同一性によるクリアが効かず、汎用ストリーム開始失敗後も
    pending が残留して以後の `CreateConnection` が `connection_conflict` になった。
  - `CreateConnection` 失敗時に source 側で開始済みのストリームが残留し得た。
  - 防御分岐 `audioRing.writeFlatOverwrite` で `srcStride` を上書きしていた。

### 1 回目を受けた修正

- `network/ctl/stream.go`: `restorePending` に元の `c.pendingStream` ポインタを保存する。
- `network/ctl/ctl.go`: `CreateConnection` 失敗時の `abortPending` で pending をクリアし、
  この呼び出しで開始された汎用ストリームを停止・クリアして UDP を閉じる。
- `network/ctl/audio_ring.go`: `frames > capacity` の防御分岐で `srcStride` を保持する。
- `network/ctl/pwn304_test.go`: UDP ソケットクローズ後の汎用接続失敗を 2 回連続で
  確認し、`connection_conflict` が残留しないこと、その後のレガシー疑似接続が
  汚染されないことを検証する回帰テストを追加した。

### 2 回目: 合格

- 指定コマンド一式、追加の反復実行、`-race`、全テスト非 `-short`、
  `go vet ./...`、`gofmt -l network/ctl`、`git diff --check` がすべて成功した。
- 新規回帰テスト `TestPWN304CtlCreateConnectionFailureClearsPendingAndPreservesLegacy`
  を含む PWN-304 テストが `-count=5` / `-race -count=3` で成功した。
- 既存の疑似入出力、`PseudoOutput`、`-output`、loopback ゴールデン、`-short` に
  回帰なし。前回指摘の解消を確認し、追加の必須修正点なし。判定: 合格。

## 変更ファイル

- `network/ctl/audio.go`
- `network/ctl/audio_ring.go`
- `network/ctl/audio_ring_test.go`
- `network/ctl/stream_io.go`
- `network/ctl/stream_io_test.go`
- `network/ctl/pwn304_test.go`
- `network/ctl/stream.go`
- `network/ctl/ctl.go`
- `network/ctl/ctl_test.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/features.md`
- `docs/logs/2026-12-28_018_pwn-304-ctl-stream-api.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(ctl): complete PWN-304 generic audio stream API

- add fixed-capacity planar audio rings and non-blocking ReadAudio/WriteAudio APIs
- add StreamConfig with asymmetric channels, per-stream framesPerPacket, endpoints, ring sizing and reorder timeout
- send continuous sequence/samplePos packets with silence underflow packets and validate/drop/stat incoming packets
- separate pseudo source/sink while preserving PseudoOutput, pwnetctl and loopback golden behavior
- integrate generic/pseudo stream lifecycle with connection create/remove, stream open/start/close and shutdown cleanup
- roll back pending and started streams on CreateConnection failure and add regression coverage
- mark PWN-304 complete and document generic ctl audio stream I/O
```
