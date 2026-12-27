# NET-015 クライアントの疑似入出力と UDP 音声送受信

- 日付: 2026-12-24
- ブランチ: `network-poc-015`
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-015
- スコープ: `network/client`、`runtime/network-client`、`docs/network/spec.md`、`docs/tasks/done/2026-12-24_001_network.md`

## 目的

NET-015 として、クライアントが自分の UDP ソケットで固定の既知波形を
`framesPerPacket` 単位に送信し、テスト用 UDP ピア／ワーカーからの返送音声を
検証・順序どおり蓄積して呼び出し元やテストハーネスへ返せるようにする。
受信パケットの検証、ストリーム停止時の UDP ソケットと受信 goroutine の解放を
実装する。実時間 60 秒の連続再生やジッタ対策は扱わない。

## 実装

### `network/client/audio.go`（新規）

- `PseudoOutput` スナップショット型を追加した。
  - `StreamID` / `SampleRate` / `Channels` / `FramesPerPacket` / `Packets` /
    `Frames` / `Samples` / `Sent` / `SendErrors` / `Dropped` を持つ。
  - `Samples` はチャンネル優先 planar（`Samples[ch*Frames+frame]`）。
- `Client.PseudoOutput()` と `Client.WaitPseudoOutput(ctx, frames)` を追加した。
  - 返却する `Samples` は常にコピーで、内部蓄積を変更しない。
  - 負のフレーム数は `ErrInvalidPseudoFrames`、クライアント終了までに
    目標フレームへ達しない場合は `ErrPseudoOutputIncomplete` を返す。
  - ストリーム停止後も最終スナップショットを次のストリーム開始まで保持する。
- 設定 `ClientConfig.Audio`（任意の `MaxPacketSize` / `Version` / `Magic` を
  含む）から `network/audio` の `Config` / `Codec` を構築する。
- ストリーム開始時にアクティブなクライアント UDP ソケットとアクティブな
  インスタンスの `udpEndpoint` がある場合、疑似入出力を 1 つ開始する。
  - 疑似入力は `network/fixture` の固定波形 `ramp-pair-v1`（48000 Hz、2 ch、
    128 frames、4 ブロック = 512 frames）を 1 回だけ 4 パケット送信する。
  - `sequence` は `0`〜`3`、`samplePos` は `0` / `128` / `256` / `384`、
    `flags` は `0`、サンプルは `fixture.InputBlock(block)` とする。
  - 固定パラメータと一致しない音声設定では疑似入力パケットを送信しない。
  - 送信失敗は制御接続を失敗させず `SendErrors` に記録する。
- 受信処理は送信元 IP・ポートがインスタンスの `udpEndpoint` と一致すること、
  アクティブな `streamId` で `network/audio` がデコードできること、`frames` が
  設定値と一致すること、`sequence` と `samplePos` が期待される連続値であることを
  検証する。
  - 不正パケット、送信元不一致、未知ストリーム、重複・順序外れ・`samplePos`
    不一致は `Dropped` に数えて破棄し、受信ループを継続する。
  - 受理したパケットはチャンネルごとに事前確保したバッファへ追加し、パニックや
    過大な割り当てを起こさない。
- 停止時は送信・受信 goroutine を止め、クライアント UDP ソケットを閉じ、
  受信 goroutine の終了を待ってから最終スナップショットを保存する。停止は冪等。

### `network/client/client.go` / `network/client/stream.go`

- `Client` に音声コーデック、音声設定、疑似入出力状態、最終スナップショット、
  更新通知チャネルを追加した。
- `Start` で `ClientConfig.Audio` を検証・コーデック化し、既存どおり
  `ClientConfig.UDP` の範囲からクライアント UDP ソケットをバインドして
  `hello.udpEndpoint` に報告する。
- `stream.start` 受理時にストリーム状態を更新した後、疑似入出力を開始する。
  失敗時はストリーム状態を元へ戻して構造化エラーを返す。
- `stream.close`、`connection.remove` 成功、`instance.destroy` 成功、
  `session.close` 成功、クライアント終了・接続断の監視終了で疑似入出力を止め、
  UDP ソケットを解放する。
- 既存の制御シーケンス、オプション検証、ハートビート、イベント処理の挙動は
  維持した。

### `runtime/network-client`

- CLI のフラグ・制御順序は変更せず、ストリーム開始後の `-duration` 維持中に
  `network/client` の疑似入出力が動作する。
- テスト用 fake exec に UDP エンドポイント差し替えを追加し、CLI から固定波形が
  送信され、テスト用 UDP ピアが `gain` 期待値風の応答を返す結合テストを追加した。

### ドキュメント

- `docs/network/spec.md`
  - 「クライアントの疑似入出力と UDP 音声送受信（NET-015 で確定）」を追加し、
    ソケット・疑似入出力の開始／終了、固定疑似入力、受信検証、疑似出力と取得 API、
    CLI の扱いを記載した。
  - 未確定事項の前置きに NET-015 確定済みを追記した。
- `docs/tasks/done/2026-12-24_001_network.md`
  - ステータスを NET-001〜NET-015 完了に更新し、NET-015 に完了状態を追記した。

### テスト

- `network/client/audio_test.go`（新規）
  - テスト用 UDP ピアへ 4 パケットの既知波形が正しい `sequence` / `samplePos` /
    `frames` / `flags` / planar サンプルで送られ、ピアが返した期待出力を
    `WaitPseudoOutput` と `PseudoOutput` でフレーム数・チャンネル数・順序を保って
    回収できることを `fixture.CompareSamples` で確認。
  - 切り詰め、マジック不一致、未知バージョン、未知ストリーム、送信元不一致、
    順序外れ、重複、`samplePos` 不一致を破棄して正常出力のみ蓄積することを確認。
  - `RemoveConnection` 後にクライアント UDP ポートを再バインドでき、受信
    goroutine の終了とソケット解放が完了していること、停止後スナップショットと
    コピー性を確認。
  - `WaitPseudoOutput` の負値、タイムアウト、クライアント終了時
    `ErrPseudoOutputIncomplete` を確認。
- `runtime/network-client/main_test.go`
  - CLI が `-duration` 中に固定波形 4 パケットを送信し、テスト用 UDP ピアから
    返送を受けても正常終了することを確認。
- `network/client/client_test.go`
  - fake exec の UDP エンドポイント差し替えヘルパーを追加した。

## テスト

最終的なテスト実行とレビューは subagent Caster に委譲した。

- Caster 1 回目: 合格（PASS）。必須指摘なし。
  - `gofmt -l network/client runtime/network-client` 出力なし、
    `git diff --check` 異常なし。
  - `CGO_LDFLAGS=-L/lib go vet ./network/client ./runtime/network-client` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./network/client ./runtime/network-client -race -count=5 -shuffle=on`
    全件成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` 全パッケージ成功。
  - 追加で疑似入出力・待機 API テストを `-race -count=20 -shuffle=on`、
    CLI 疑似音声往復テストを `-race -count=20 -shuffle=on` で実行し、flaky なし。
  - NET-015 の完了条件、固定疑似入力、受信検証と破棄、疑似出力 API、
    停止時のソケット・goroutine 解放、仕様との整合を確認。

## 動作

- クライアントは登録時に UDP ソケットを確保し、`stream.start` 受理後、
  インスタンスの UDP エンドポイントへ固定波形 4 パケットを送る。
- 返送パケットは送信元・ストリーム ID・フレーム数・連番・サンプル位置を検証して
  順にチャンネル優先 planar の疑似出力へ蓄積され、`PseudoOutput` /
  `WaitPseudoOutput` で取得できる。
- 不正・重複・順序外れ・送信元不一致のパケットは破棄され、受信ループは継続する。
- ストリーム停止・接続削除・インスタンス破棄・セッション終了・クライアント終了で
  受信 goroutine と UDP ソケットが解放され、最終疑似出力は取得可能なまま残る。

## 残スコープ

- PoC loopback 結合テスト（4 プロセス起動と実ワーカー音声往復）は NET-016。
- 異常系・終了処理の結合テストは NET-017。
- PoC 実行手順と任意の LAN 手動確認は NET-018。
- UDP パケットの損失・順序入れ替えの補正や再送、実時間 60 秒の連続再生、
  ジッタ対策は PoC 対象外。

## 変更ファイル

- `network/client/audio.go`（新規）
- `network/client/audio_test.go`（新規）
- `network/client/client.go`
- `network/client/stream.go`
- `network/client/client_test.go`
- `runtime/network-client/main_test.go`
- `docs/network/spec.md`
- `docs/tasks/done/2026-12-24_001_network.md`
- `docs/logs/2026-12-24_007_net-015-client-pseudo-io.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(network): add client pseudo audio I/O over UDP

- add fixed ramp-pair pseudo input sender and source-checked UDP receiver with ordered planar output accumulation
- add PseudoOutput and WaitPseudoOutput API with copied snapshots, statistics, timeout, and incomplete-output errors
- stop pseudo I/O and close the client UDP socket on stream stop, connection removal, instance destroy, session close, cleanup, and client close
- add UDP peer round-trip, packet validation, snapshot, wait, and CLI pseudo audio tests
- document the NET-015 client pseudo I/O and UDP audio contract and mark NET-015 complete
- add NET-015 work log
```
