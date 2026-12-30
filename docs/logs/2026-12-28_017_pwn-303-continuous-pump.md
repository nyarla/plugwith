# PWN-303 プラグインホスト連続処理ポンプと出力パケット化

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-303
- スコープ: `runtime/pwnet-plugin-host`、`network/pluginhost`、`network/agent`、関連テストと `docs/`
- テスト担当: Caster（subagent）

## 目的

プラグインホストの音声ストリームを、受信パケット駆動の処理から単調時計に
基づく連続処理ポンプへ移行した。ストリーム開始後に `framesPerPacket` 周期で
プラグインを呼び出し、入力不足時は無音を補って `sequence` / `samplePos` を
連続させた出力パケットを送信する。インスタンス共有フレームクロックと
`startSamplePos`、プラグイン設定ブロック単位への分割・結合、送信エラー継続、
致命的なプラグイン処理エラーの通知までを実装した。

## 変更内容

### 連続処理ポンプとフレームクロック（`runtime/pwnet-plugin-host/frame_clock.go`、`stream.go`）

- インスタンス共有の `instanceFrameClock` を追加し、最初のストリームは 0 から、
  以降のストリームは処理済みフレーム位置を `stream.start` の
  `startSamplePos` として返すようにした。`stream.start` 後に処理したブロック数に
  応じてクロックを進める。
- テスト用に注入可能な `streamClock` / `streamTimer` と、絶対期限で再武装する
  `ResetAt(deadline)` を追加した。ポンプは `framesPerPacket / sampleRate` 周期を
  単調時計で待ち、遅延時は次ブロックへ追いつく。
- 受信バッファへ `startSamplePos` / `sequence=0` 起点を設定し、ポンプは
  `nextOrMissing` で期待位置のパケットを取り出す。無ければ無音入力と
  `FlagSilence|FlagDiscontinuity` を生成して欠落統計を更新し、処理を止めない。
- 出力チャネルがある場合は受信の有無にかかわらず毎ブロック、連続した
  `sequence` / `samplePos` / `frames` で出力パケットを送信する。出力なしは処理のみ、
  入力なしは無音入力を自走処理する。
- ストリームの `framesPerPacket` がインスタンス設定の処理ブロックより大きい場合は
  事前確保したチャネルスライスで分割呼び出しし、1 出力パケットへ結合する。
  各ブロック前に出力バッファをクリアし、通常経路のバッファは再利用する。
- 送信エラーは `send-errors` を増やしてログ summary に残し、ポンプを継続する。
  プラグイン処理エラーはストリームを停止し、受信ループ・共用 UDP ソケットを
  閉じてローカル IPC の `event.stream_state`（`state=failed`）を送出する。
- 処理経路から直接ログ出力せず、受信統計・エラー統計・警告はストリーム終了時の
  非オーディオ経路でまとめて出力する。
- 停止時は `stopCh` とソケットクローズで受信・処理 goroutine を待ち、テスト用
  クロックが進まない状態でもタイムアウトせず終了する。

### 受信バッファ・テストフック（`runtime/pwnet-plugin-host/stream_buffer.go`、`pluginhost.go`）

- `newStreamReceiveBufferWithOrigin` / `setOrigin` と `nextOrMissing` を追加し、
  既存の PWN-302 デッドライン駆動 `next` はバッファ単体テスト用に維持した。
- `StreamStats` に `ProcessErrors` / `EncodeErrors` を追加し、`destination()` は
  送信先ポインタを割り当てなしで返すようにした。
- `Options` にテスト用の `streamClock` / `streamReorderDelay` / `streamSendHook`
  を追加し、`runtimeState` からポンプへ渡す。イベント ID 採番を排他化し、
  ストリーム失敗時の `handleStreamFailure` を追加した。

### ローカル IPC・エージェント中継（`network/pluginhost`、`network/agent`）

- ローカル IPC に `event.stream_state`（`streamId` / `state` / 任意の `error`）を
  追加し、プロトコル検証・エンコード・デコードと `Process` の非同期イベント配送
  （`StreamEvents` / `StreamEventHandler` / `DroppedStreamEvents`）を実装した。
- エージェントはプラグインホストの致命的なストリーム失敗イベントを、セッション
  所有者向けの制御プレーン `event.stream_state` へ変換して転送する。インスタンス
  自体は存続し、`stream.close` / `instance.destroy` を通常どおり処理できる。
- エージェントの `stream.start` 応答で `startSamplePos` を保持して制御プレーンへ
  引き継ぐようにした。

### テストとドキュメント

- `runtime/pwnet-plugin-host/pwn303_test.go` を追加した:
  - テスト用クロックと送信フックで gain フィクスチャの連続処理、入力ブロックの
    ゴールデン一致、入力途絶後の無音パケット、`sequence` / `samplePos` /
    `frames` の連続性、停止時の即時終了、統計を検証した。
  - 送信エラー後もポンプが継続し `send-errors` / `output` 統計が正しいことを
    検証した。
  - インスタンス処理ブロック 64 / ストリーム 128 の分割・結合、非対称 1in/2out・
    2in/1out、0in/2out、2in/0out、float32 専用・partial 64・VST3 floatonly・
    VST2 の処理を検証した。
  - `gain-process-error-after` で処理エラー時にポンプが停止し、ローカル IPC
    `event.stream_state` が送出されること、`closeStream` がハングしないことを
    検証した。
  - インスタンス共有フレームクロックの進行を検証した。
- `network/pluginhost` に `event.stream_state` のプロトコル検証と `Process` の
  イベント配送（channel / callback）テストを追加した。
- `network/agent/pwn303_test.go` を追加し、実プラグインホストの処理エラーが
  エージェント経由で `event.stream_state`（`failed`）として届き、インスタンスを
  正常に閉じられることを検証した。
- 既存テストを連続ポンプの仕様へ更新した:
  - PWN-301 の入力パケットを `sequence=0` に変更。
  - PWN-302 の reorder / missing / source テストを、入力キューイングと
    `streamReorderDelay` テストフック、行単位の統計検証へ変更。
  - ストリームテストの gain 入力を開始前キューイングに変更し、再オープン時の
    `startSamplePos` 継続を検証。
  - 処理経路のログ削除に合わせて logging テストを更新し、PWN-203 ローカル IPC
    イベントテストを連続処理のイベント列へ対応させた。
  - loopback テストは連続ポンプで追加される後続ブロックを許容しつつ、先頭 4
    ブロックの既存 gain ゴールデン一致を維持するよう更新した。
- `docs/tasks/plugin-with-network.md` の PWN-303 を完了に更新し、
  `docs/network/features.md` と `docs/network/spec.md` に実装状況とローカル
  `event.stream_state` を追記した。

## Caster によるテスト

### 1 回目: 不合格（テスト側の実時間前提と fake clock の lost wakeup）

- `CGO_LDFLAGS=-L/lib go test ./runtime/pwnet-plugin-host -count=1 -timeout 180s`: 成功
- `CGO_LDFLAGS=-L/lib go test ./network/pluginhost ./network/agent ./network/daemon ./network/ctl ./network/audio ./network/proto -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./network/loopback -count=1`: 成功（`-count=10` / `-race -count=5` も成功）
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` / `go test ./... -count=1` / `go vet ./...` / `gofmt` / `git diff --check`: 成功
- `CGO_LDFLAGS=-L/lib go test -race ./runtime/pwnet-plugin-host -count=1`: 失敗
  - PWN-302 の「1 ブロック受信→ゴールデン検証→次ブロック送信」が `-race` 下で
    2.67ms 周期を超え、無音補完されることがあった。
  - gain ストリームテストの同様のロックステップ給餌が `-race` 下で失敗した。
  - テスト用クロックの `Now→Reset` 間に前進するとティックを取りこぼす場合があった。
- 追加境界検証（200 ブロック連続性、未来パケット待機、ホットパス 0 allocs/block、
  停止時終了、0 出力、ゴールデン）はすべて成功。

### 1 回目を受けた修正

- PWN-302 / gain ストリームテストを、開始前または開始直後のキューイングと
  `streamReorderDelay` テストフックで実時間ロックステップに依存しない形へ変更し、
  統計はストリーム ID の行から数値で検証するようにした。
- `streamTimer` を絶対期限 `ResetAt(deadline)` に変更し、ポンプと fake clock の
  lost wakeup を解消した。
- 出力バッファのブロック前クリアを追加し、前ブロックの音漏れを防止した。
- 共通フレームクロックの明示テストを追加した。

### 2 回目: 合格

- `CGO_LDFLAGS=-L/lib go test ./runtime/pwnet-plugin-host -count=1 -timeout 180s`: 成功
- `CGO_LDFLAGS=-L/lib go test -race ./runtime/pwnet-plugin-host -count=1 -timeout 240s`: 成功（2 回実行、追加 `-count=3` も成功、DATA RACE なし）
- `CGO_LDFLAGS=-L/lib go test -race ./runtime/pwnet-plugin-host -run 'TestPWN302PluginHostReorderMissingDuplicateAndStats|TestPluginHostUDPStreamProcessesGainAndClosesSocket|TestPWN303PluginProcessErrorFailsStreamAndEmitsEvent' -count=10 -timeout 300s`: 成功
- `CGO_LDFLAGS=-L/lib go test ./network/pluginhost ./network/agent ./network/daemon ./network/ctl ./network/audio ./network/proto -count=1`: すべて成功
- `CGO_LDFLAGS=-L/lib go test ./network/loopback -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` / `go test ./... -count=1` / `go vet ./...`: すべて成功
- `gofmt -l runtime/pwnet-plugin-host network/pluginhost network/agent network/loopback` / `git diff --check`: 差分なし
- 64 CPU hog + `-race` の負荷反復、32 CPU hog + `-race` の PWN-303 反復も成功
- 最新コードでの境界追加検証（200 ブロック連続、未来パケット待機、0 allocs/block、
  停止時終了、0 出力、ゴールデン）: すべて成功
- 必須修正点なし。判定: 合格。

非ブロッキング観察:

- 2× CPU 過負荷 + `-race` の極端な条件でのみ、テストが送信フック直後に
  `Stats()` を読む順序により `OutputPackets` が 1 少なく観測されることがある。
  実装不具合ではなく、必須修正点ではない。
- ポンプの遅延時キャッチアップバースト、失敗後の `stream.close` までの
  `runtimeState` 残置、致命的処理エラーを一律 `plugin_load_failed` とすること、
  複数同時ストリーム開始時の `StartStream` 非予約は PWN-307/308 以降の課題。

## 変更ファイル

- `runtime/pwnet-plugin-host/frame_clock.go`
- `runtime/pwnet-plugin-host/stream.go`
- `runtime/pwnet-plugin-host/stream_buffer.go`
- `runtime/pwnet-plugin-host/pluginhost.go`
- `runtime/pwnet-plugin-host/pwn303_test.go`
- `runtime/pwnet-plugin-host/pwn302_test.go`
- `runtime/pwnet-plugin-host/stream_test.go`
- `runtime/pwnet-plugin-host/pwn301_test.go`
- `runtime/pwnet-plugin-host/pwn203_test.go`
- `runtime/pwnet-plugin-host/logging_test.go`
- `network/pluginhost/protocol.go`
- `network/pluginhost/process.go`
- `network/pluginhost/protocol_test.go`
- `network/pluginhost/process_test.go`
- `network/agent/instance.go`
- `network/agent/pwn303_test.go`
- `network/loopback/loopback_test.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/features.md`
- `docs/network/spec.md`
- `docs/logs/2026-12-28_017_pwn-303-continuous-pump.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(pluginhost): complete PWN-303 continuous processing pump

- drive audio processing from a monotonic framesPerPacket clock with input-loss silence and continuous output packets
- share an instance frame clock and propagate startSamplePos across local IPC and agent responses
- split and combine stream blocks against the plugin processing block size with reusable buffers and cleared outputs
- stop on fatal plugin process errors, emit local event.stream_state, and relay it through the agent
- keep pumping on UDP send errors while recording statistics and summarizing warnings outside the audio path
- add injectable stream clock/timer/send hooks and deterministic pump, format, error and agent notification tests
- update existing PWN-301/PWN-302/stream/loopback tests for continuous pump behavior and preserve the gain golden
- document PWN-303 completion in task, feature and spec documents
```
