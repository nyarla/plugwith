# PWN-310 同時音声/MIDI タイムラインのポンプ猶予修正

- 日付: 2026-12-29
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-310（追加修正）
- スコープ: `runtime/pwnet-plugin-host`、`network/ctl`、`docs/network/spec.md`
- テスト担当: Caster（subagent）

## 原因

PWN-310 の `TestPWN310LoopbackAudioAndMIDISimultaneousTimeline` が
`timed out waiting for 2 MIDI events; got 0` で稀に失敗した。

前回実装では、既に処理ポンプが動作しているインスタンスへ途中参加する ctl の
音声/MIDI 送信側が、開始直後に 2 ブロックを即時送信して以降を 1 ブロック先行
させていた。しかし先行余裕は MIDI 137 frames / 48kHz で約 2.85ms しかなく、
負荷などで送信 goroutine や受信側ポンプのスケジューリングがずれると、送信
パケットが該当ブロックの処理ティックより遅れて到着した。プラグインホストの
MIDI 受信バッファは処理済みブロックへ遅れたパケットを stale として破棄する
ため、出力イベントが生成されず ctl の受信イベントが 0 件になっていた。

## 修正内容

### 共有処理ポンプの猶予（`runtime/pwnet-plugin-host`）

- ctl の「先頭 2 ブロック即時送信」を音声・MIDI とも削除し、既存の
  `framesPerPacket` 周期送信スケジュールへ戻した。途中参加ストリームでも
  最初のブロック入力は従来どおり供給可能になる。
- `runtimeState` にポンプのタイミング制御（`pumpTimingMu`、`pumpReset`、
  `pumpHoldUntil`、`pumpTicks`）を追加した。
- `stream.start` でストリームを開始する際、既にポンプが 1 ティック以上動作して
  いれば、`holdPump` で次の処理ティックを「そのストリームの
  `framesPerPacket` 間隔 + reorder delay」以降まで遅らせる。これにより送信側の
  最初のパケットが処理ポンプに追い越される前に到着する約 20ms の猶予が生まれ、
  以後もサンプルレートが同じ限り余裕が維持される。
- ポンプループは `pumpReset` チャネルで待機中でも猶予期限を再計算して
  `ResetAt` し直す。`processPumpTick` 内でも `pumpOpMu` 取得後に猶予期限を
  再確認し、すでに起動処理と競合して待っていたティックが猶予を無視して進まない
  ようにした。
- `recordPumpTick` は `processPumpTick` 内の `frameClock.Advance` 直後、
  `pumpOpMu` 保持中に実行する。`startStream` が新しい `startSamplePos` を取得
  してから `holdPump` を呼ぶまでにティック記録が遅れる競合窓をなくした。
- ポンプ停止時にタイミング状態を初期化し、次回 `ensurePump` で再初期化する。

### ctl 送信側と仕様

- `network/ctl/stream_io.go` と `network/ctl/midi_stream.go` の途中参加向け
  先行送信分岐を削除し、`startSamplePos` を起点とする通常の周期送信へ戻した。
- `docs/network/spec.md` の PWN-310 追記を、ctl 先行送信ではなくプラグインホスト
  ポンプの猶予方式へ更新した。

## Caster によるテスト

### 修正後の初回検証: 合格

- 指定コマンドはすべて成功:
  - `CGO_LDFLAGS=-L/lib go test ./network/... ./runtime/pwnet-... ./cmd/pwnet-... -count=1 -timeout 600s`
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go vet ./...`
  - `CGO_LDFLAGS=-L/lib go test ./network/loopback -run 'TestPWN310' -count=10 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go test -race ./network/loopback -run 'TestPWN310' -count=3 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go test -race ./runtime/pwnet-plugin-host -count=3 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go test ./network/loopback -count=1 -timeout 600s`
  - `gofmt -l network runtime`、`git diff --check`
- 追加確認:
  - 同時タイムラインテスト単体 `-count=20` 成功
  - 32 本の busy loop 負荷下で同時タイムラインテスト `-count=10` 成功
  - 当初のタイムアウトは再現せず、PWN-303 / PWN-307 / PWN-308 回帰なし

### ティック記録位置の追加修正後: 合格

- 非必須観察だった `recordPumpTick` の競合窓を解消するため、
  `recordPumpTick` を `processPumpTick` 内の `pumpOpMu` 保持中へ移動した。
- 再検証コマンドはすべて成功:
  - `CGO_LDFLAGS=-L/lib go test ./runtime/pwnet-plugin-host -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go test -race ./runtime/pwnet-plugin-host -count=2 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go test ./network/loopback -run 'TestPWN310' -count=5 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go test ./network/loopback -count=1 -timeout 600s`
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go vet ./...`
  - `gofmt -l network runtime`、`git diff --check`
- 必須修正点なし。判定: 合格。

非必須の観察（必須修正ではない）:

- 初回ティック前に 2 本目のストリームが参加するケースでは `pumpTicks == 0` の
  ため `holdPump` は no-op となる。この場合は `startSamplePos == 0` の同時起動で、
  初回ポンプ開始時の `interval + reorderDelay` 猶予を使う。
- 参加ストリームが猶予期限内に close された場合も猶予は満了まで維持される。
- 負荷でポンプが遅延した場合は `next += interval` の追いつき処理が猶予を
  消費し得るが、Caster の負荷反復では再現しなかった。

## 変更ファイル

- `runtime/pwnet-plugin-host/pluginhost.go`
- `runtime/pwnet-plugin-host/pump.go`
- `runtime/pwnet-plugin-host/stream.go`
- `network/ctl/stream_io.go`
- `network/ctl/midi_stream.go`
- `docs/network/spec.md`
- `docs/logs/2026-12-29_002_pwn-310-timeline-pump-hold.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
fix(pluginhost): delay pump for newly joined streams

- remove ctl first-two-block lead scheduling from audio and MIDI senders
- hold the shared pump for a newly joined stream's interval plus reorder delay before its next tick
- record pump ticks under pumpOpMu to close the hold/start race window
- update the PWN-310 specification and record Caster verification results
```
