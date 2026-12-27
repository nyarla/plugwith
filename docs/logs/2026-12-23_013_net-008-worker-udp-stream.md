# NET-008 ワーカーの UDP 音声ストリーム

- 日付: 2026-12-23
- ブランチ: `network-poc-008`
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-008
- スコープ: `runtime/network-worker`、`network/worker`、`docs/network/spec.md`、`docs/tasks/done/2026-12-24_001_network.md`

## 目的

NET-008 として、ワーカーが設定された UDP ポート範囲からソケットを開いて
スーパーバイザへエンドポイントを報告し、`stream.open` / `stream.start` /
`stream.close` に対応するローカル制御 IPC と音声処理を実装する。テスト用
UDP ピアから音声パケットを送ると、CLAP `gain` フィクスチャの処理結果が
正しいストリーム ID・順序・フレーム数で返り、ストリーム停止やワーカー終了後に
UDP ソケットと受信 goroutine が解放されることを確認する。

## 実装

### ローカル IPC とスーパーバイザヘルパー

- `network/worker/protocol.go`
  - `UDPEndpoint` 型と検証を追加し、`ready` の必須フィールド
    `udpEndpoint`、`instance.create` 結果の任意フィールド `udpEndpoint` を
    追加した。
  - `stream.open` / `stream.start` / `stream.close` のメッセージ種別、要求型
    `StreamOpen` / `StreamStart` / `StreamClose`、成功結果型
    `StreamOpenResult` / `StreamStartResult` / `StreamCloseResult` を追加した。
  - `streamId`、`media`、状態（`created` / `started` / `stopped`）、
    `stream.open` 結果の `udpEndpoint` を検証対象に追加し、round-trip・
    未知フィールド無視・構造化エラーの既存方針を維持した。
- `network/worker/process.go`
  - `Process.UDPEndpoint()` と `StreamOpen` / `StreamStart` / `StreamClose` の
    型付きヘルパーを追加した。
  - `Ready` と `UDPEndpoint` の返却時にエンドポイントをコピーするようにした。

### ワーカーの UDP ソケットとストリーム処理

- `runtime/network-worker/stream.go`（新規）
  - `WorkerConfig.UDP` の `PortMin`〜`PortMax` を昇順に試し、最初に空いている
    ポートへ `BindHost` でバインドする `bindWorkerUDP` を追加した。使用中
    （`EADDRINUSE`）のポートはスキップし、空きが無ければエラーにする。
  - `runtimeState` にコーデック・UDP ソケット・エンドポイント・アクティブ
    ストリームを保持する処理を追加した。
  - `stream.open` はアクティブなインスタンスを要求し、同時 1 ストリームに
    制限する。`streamId` は必須、`media` は空または `"audio"`、音声項目は
    0 なら設定値を使用し、非 0 ならワーカー設定との一致を要求する。
    サンプルレート不一致は `sample_rate_mismatch`、その他は
    `invalid_message`、ストリーム重複は `connection_conflict`、
    インスタンス無しは `unknown_instance` を返す。
  - `stream.open` で受信・入出力サンプル・送信パケットの各バッファを事前確保し、
    `stream.start` で受信 goroutine を開始する。`stream.close` は停止要求と
    UDP ソケットクローズの後、受信 goroutine の終了を待ってから `stopped` を
    返す。次回の `stream.open` では新しいソケットを再バインドしてエンドポイントを
    報告する。
  - 受信データグラムは `MaxPacketSize + 1` バイトのバッファで読み、
    `network/audio` の `DecodeAudioInto` で検証・デコードする。magic /
    version / media / flags / streamId / frames / payloadLen / 長さ不正や
    超過パケットは返送せず破棄し、受信ループを継続する。
  - 受理パケットは事前確保した float32 planar バッファで
    `PluginInstance.ProcessFloat` に渡し、同じ `streamId` / `sequence` /
    `samplePos` / `frames` / `flags` のパケットへ詰めて受信元へ返送する。
    受信は 1 goroutine で 1 パケットずつ順番に処理し、追加バッファ割り当てを
    行わない。
  - `instance.destroy` はアクティブストリームを先に閉じ、`shutdown` と
    stdin EOF はストリーム・UDP ソケット・プラグインインスタンスをすべて
    解放する。
- `runtime/network-worker/worker.go`
  - 起動時にコーデックを構築し、`ready` 通知前に UDP ソケットをバインドして
    `udpEndpoint` を報告する。
  - `instance.create` 成功結果へ現在のエンドポイントを含める。
  - `stream.open` / `stream.start` / `stream.close` 要求を処理し、
    `shutdown` / EOF でストリームとソケットも閉じるようにした。
  - `destroyInstance` でアクティブストリームを先に閉じるようにした。
- `runtime/network-worker/plugin.go`
  - `NewPluginInstance` の `Resume` 直後に `host.EditorIdle()` を呼び、
    `gain` フィクスチャが activate 中に要求する restart をインスタンス返却前に
    適用・drain する修正を入れた。周期メインスレッドサービスが音声処理中に
    suspend handshake を開始し、出力バッファが未更新のまま古い値や 0 を
    返送する不具合を防ぐ。

### テスト

- `runtime/network-worker/stream_test.go`（新規）
  - `TestWorkerUDPStreamProcessesGainAndClosesSocket`: ready のエンドポイントが
    設定範囲内であること、インスタンス作成、`stream.open` / `stream.start` /
    `stream.close`、各種不正パケット（切り詰め・未知ストリーム・magic・
    version・media・flags・frames・payloadLen・末尾データ・サイズ超過）を
    混在させた後の 4 ブロック音声処理が golden と一致すること、応答の
    `streamId` / `sequence` / `samplePos` / `frames` / `flags` と送信元ポート、
    停止後のポート再バインドによるソケットクローズ、再オープン後の処理を
    検証した。
  - `TestWorkerStreamLifecycleErrors`: インスタンス無しの open、設定不一致、
    未オープンの start/close、start 前 close、二重 open/start/close、
    `instance.destroy` によるアクティブストリームのソケット解放を検証した。
  - `TestWorkerShutdownClosesActiveStreamSocket`: アクティブストリーム保持中の
    shutdown 後にポートを再バインドしてソケット解放を検証した。
  - `TestWorkerBindUDPSelectsFreePortInRange`: 使用中ポートのスキップと空きが
    無い場合の失敗を検証した。
  - `TestWorkerStreamReceiveDoesNotHangOnConcurrentClose`: パケット未送信の
    アイドル状態でも `stream.close` が受信 goroutine を終了して応答することを
    検証した。
- `runtime/network-worker/plugin_test.go`
  - `TestPluginInstanceDrainsActivateRestart`: インスタンス作成直後の thread
    trace に `activate` 2 回以上・`deactivate` 1 回以上があることで、activate
    由来の restart が返却前に drain されることを検証し、続けて gain golden を
    処理する。
- `network/worker/protocol_test.go`
  - `ready` の `udpEndpoint`、`stream.open` / `stream.start` / `stream.close`
    の要求・成功応答 round-trip、欠落・型・状態・エンドポイント検証を追加した。
- `network/worker/process_test.go`
  - 実ワーカーバイナリの `Ready().UDPEndpoint` と設定範囲を検証し、
    `StreamOpen` / `StreamStart` / `StreamClose` ヘルパーの lifecycle と
    `InstanceInfo.UDPEndpoint` を確認した。
- `runtime/network-worker/worker_test.go`
  - 更新した `ready` ペイロード（`udpEndpoint` 必須）に合わせた。

### ドキュメント

- `docs/network/spec.md`
  - NET-006 の worker メッセージ表へ `udpEndpoint` と `stream.open` /
    `stream.start` / `stream.close` を追加した。
  - NET-007 節へ activate 直後の `EditorIdle` による restart drain を追記した。
  - 「ワーカーの UDP 音声ストリーム（NET-008 で確定）」を追加し、UDP ソケット
    割り当て、エンドポイント報告、ストリーム状態遷移、パケット検証・処理・
    返送、停止・終了時の解放、エラーコード、非ゴール（損失・順序補正なし）を
    記載した。
  - 未確定事項の前置きへ NET-008 確定済みを追記した。
- `docs/tasks/done/2026-12-24_001_network.md`
  - ステータスを NET-008 完了まで更新し、NET-008 に完了状態を追記した。

## テスト

テスト実行はすべて Caster に委譲し、手元ではテストを実行しなかった。

- Caster 1 回目: 不合格（FAIL）。
  - 必須指摘: `runtime/network-worker/stream_test.go` の `fixture.Channels` /
    `fixture.FramesPerPacket` の `uint16` 変換漏れ 4 箇所でコンパイル不能、
    および `*worker.UDPEndpoint` を `%s` で出力していた `go vet` 不備 1 箇所。
  - 対応: `uint16(...)` 変換と `%v` へ修正した。
- Caster 2 回目: 不合格（FAIL）。
  - 必須指摘: `TestWorkerUDPStreamProcessesGainAndClosesSocket` の反復実行で、
    gain フィクスチャの activate 由来 restart が周期メインスレッドサービスに
    より処理中に実行され、suspend handshake 中の `ProcessFloat` が出力を更新
    せずに `nil` を返すため、前ブロックの出力や 0 が返送される不安定不具合が
    再現した。
  - 対応: `NewPluginInstance` の `Resume` 直後に `host.EditorIdle()` を呼び、
    activate 由来の restart 要求を返却前に適用・drain する修正を入れた。
    再現テストを安定化するため `TestPluginInstanceDrainsActivateRestart` と
    不正パケット種別・start 前 close・`instance.destroy` 中の active stream
    解放のテストを追加した。
- Caster 3 回目: 合格（PASS）。修正必須の指摘なし。
  - `gofmt -l network runtime cmd` 出力なし、`git diff --check` 成功、
    `CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` とフル全体が成功。
  - 再現していた `TestWorkerUDPStreamProcessesGainAndClosesSocket -count=100`、
    対象テスト `-count=20`、新規系テスト `-count=100` がすべて成功。
  - `network/worker` と `runtime/network-worker` の `-race -count=5` が成功。
  - 追加テストが restart drain、各種不正パケット破棄、socket 解放、
    start 前 close、destroy 中のストリーム解放を検証していることを確認した。
  - 非ブロッカー提案として、`closeStream` の Close エラー時の状態扱いの
    コメント化、shutdown テストの `time.Sleep` の必要性、`EditorIdle` の
    エラーが返らない設計への依存が挙げられた（合否には影響なし）。

## 動作

- ワーカー起動時に設定済み UDP 範囲の空きポートへバインドし、`ready` で
  `udpEndpoint` を報告する。`instance.create` / `stream.open` の成功結果にも
  現在のエンドポイントが含まれる。
- `stream.open` → `stream.start` 後の UDP 音声パケットは、設定済みコーデックで
  検証・デコードされ、CLAP `gain` フィクスチャで処理されて同じストリーム ID・
  シーケンス・サンプル位置・フレーム数・flags で返送される。
- 不正パケットは破棄され、受信ループは継続する。`stream.close` は受信
  goroutine の終了を待ってソケットを閉じ、再オープン時は新しいソケットを
  割り当てる。`instance.destroy`・`shutdown`・stdin EOF でもソケットと
  バッファ・プラグインを解放する。
- activate 時の restart 要求はインスタンス返却前に drain され、周期メイン
  スレッドサービスによる処理中の suspend handshake と出力欠落を防ぐ。
- 既存のプラグイン読み込み・JACK・ラッパー・制御プレーン挙動には影響しない。

## 残スコープ

- 実行ノードの WebSocket 登録とカタログ公開は NET-009。
- 実行ノードのワーカー起動監視とローカル IPC 中継は NET-010。
- 中央ノードのセッション・インスタンス・接続・ストリーム管理とクライアント
  CLI / 疑似入出力 / 結合テストは NET-011 以降。
- 非ブロッカーの改善余地: `closeStream` の Close エラー時の状態・再試行方針の
  明文化、shutdown テストの待機方法の見直し、`EditorIdle` の将来のエラー
  インターフェース変更への追従。

## 変更ファイル

- `network/worker/protocol.go`
- `network/worker/protocol_test.go`
- `network/worker/process.go`
- `network/worker/process_test.go`
- `runtime/network-worker/plugin.go`
- `runtime/network-worker/plugin_test.go`
- `runtime/network-worker/stream.go`
- `runtime/network-worker/stream_test.go`
- `runtime/network-worker/worker.go`
- `runtime/network-worker/worker_test.go`
- `docs/network/spec.md`
- `docs/tasks/done/2026-12-24_001_network.md`
- `docs/logs/2026-12-23_013_net-008-worker-udp-stream.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(network): add worker UDP audio stream

- open a UDP socket in the configured range and report its endpoint in ready and instance info
- add local IPC stream.open, stream.start, stream.close messages with validation and supervisor helpers
- validate and decode UDP audio packets, process them through the CLAP gain instance, and return matching stream metadata
- release the socket, buffers, and receive goroutine on stream close, instance destroy, shutdown, and EOF
- drain activate-time restart requests before instance use to avoid stale output during suspend handshake
- add UDP stream, lifecycle, invalid packet, restart drain, and process integration tests
- document NET-008 worker UDP stream contract and mark the task complete
- add NET-008 work log
```
