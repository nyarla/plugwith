# NET-010 実行ノードのワーカー起動・監視とローカル IPC 中継

- 日付: 2026-12-24
- ブランチ: `network-poc-010`
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-010
- スコープ: `network/exec`、`docs/network/spec.md`、`docs/tasks/done/2026-12-24_001_network.md`

## 目的

NET-010 として、実行ノードのスーパーバイザが中央ノードからの
`instance.create` / `instance.destroy` / `stream.open` / `stream.start` /
`stream.close`（および `session.close`）を受けて、設定済みワーカー実行ファイルを
子プロセスとして起動・監視し、ローカル制御 IPC を中継できるようにする。
ワーカーが報告する UDP エンドポイントをインスタンス情報として返し、クラッシュ時は
インスタンス・ストリームを破棄して中央ノードへ通知し、`instance.destroy`・
セッション終了・スーパーバイザ終了でワーカーを正常終了させて子プロセス・ソケットを
残さないことを自動テストで確認する。

ハング時のタイムアウト強制終了は NET-010 の着手時に PoC に含めることを決定し、
起動待ち・ローカル IPC 要求・`instance.create`・停止の各タイムアウト超過時に
ワーカーを強制終了して後始末する実装とした。

## 実装

### `network/exec/catalog.go`

- `Options` にワーカー管理用の項目を追加した。
  - `WorkerStartTimeout`（既定 5 秒）、`WorkerRequestTimeout`（既定 5 秒）、
    `InstanceCreateTimeout`（既定 10 秒）、`WorkerShutdownTimeout`（既定 5 秒）、
    `InstanceIDPrefix`（既定 `inst-`）、`WorkerStderr`。
  - 各タイムアウトの負値は `ErrInvalidOptions` で拒否し、0 値は既定値に解決する。
- `Options.Handler` の説明を「組み込みのインスタンス・ストリーム・
  セッション終了処理以外の中央ノード起点要求を扱う」に更新した。

### `network/exec/supervisor.go`

- スーパーバイザにインスタンス・ストリーム・登録状態の管理フィールドと
  `stateMu`、ワーカー監視 goroutine 用の `workerWG` を追加した。
- `transport.Dial` の要求ハンドラを `Supervisor.handleRequest` に変更し、
  登録完了後に `registered` を立てるようにした。
- 終了監視で接続を閉じた後、`shutdownInstances` でアクティブなワーカーを
  正常終了（タイムアウト時は強制終了）させ、ワーカー監視 goroutine の終了を待つ。

### `network/exec/instance.go`（新規）

- 中央ノード起点要求の組み込み処理を追加した。
  - `instance.create`: 設定 `PluginPaths` のカタログと `format` / `path` / `id` を
    照合して許可済みプラグインだけを選択（不一致は `plugin_not_found`）。
    `sampleRate` 不一致は `sample_rate_mismatch`、チャンネル数不一致・MIDI は
    `invalid_message`、対象ノード不一致は `node_unavailable`、
    `target.environment` は `environment_unavailable`、多重インスタンスは
    `connection_conflict` とする。
  - `worker.StartProcess` で `ExecConfig.WorkerPath` を起動し、
    `WorkerConfig`（選択した許可パス・UDP 範囲・音声設定）で `ready` を待って
    `Process.CreateInstance` を中継する。成功時は生成した `instanceId`、
    登録後の `nodeId`、ワーカーの `udpEndpoint`、入出力チャンネル数、状態
    `created` を `InstanceInfo` として返す。起動失敗・読み込み失敗は
    `plugin_load_failed`、タイムアウトは `timeout` としてエラー応答し、
    ワーカーを停止・回収する。
  - `stream.open` / `stream.start` / `stream.close`: アクティブなインスタンスと
    `sessionId` を照合し、ローカル IPC へ中継して状態を管理する。未接続は
    `unknown_instance`、セッション不一致は `unknown_session`、重複ストリームは
    `connection_conflict`、不正な遷移は `invalid_message` を返す。ワーカーが返す
    構造化エラーはそのまま透過し、応答の `StreamID` 不一致はプロトコル違反として
    ワーカーを破棄する。`stream.close` が `udp_unreachable` を返した場合は
    ワーカー側でストリームが破棄済みのため管理マップからも削除する。
  - `instance.destroy`: `instanceId` / `sessionId` を照合し、ワーカーへ
    `instance.destroy` を中継した後 `shutdown` で正常終了させ、プロセス終了を
    待って `stopped` を返す。存在しない・破棄済みは `unknown_instance`、
    セッション不一致は `unknown_session` とする。
  - `session.close`: 対象セッションのアクティブなインスタンスを同様に破棄・
    ワーカー終了し、`stopped` を返す。対象がない場合も成功として `stopped` を返す。
  - それ以外の要求は `Options.Handler` へ委譲し、未指定なら
    `unsupported_message` を返す。
- ワーカー監視を追加した。期待しない終了を検知するとインスタンスと関連
  ストリームを破棄し、自動再起動せず、中央ノードへ `event.stream_state`
  （`failed`、各ストリーム）と `event.instance_lost`（`node_unavailable`）を
  通知する。破棄後は `instance.destroy` が `unknown_instance` となり、明示的な
  `instance.create` は再実行できる。
- 要求中にワーカーのタイムアウト・異常終了・プロトコル違反が発生した場合は、
  ワーカーを強制終了してインスタンス・ストリームを破棄し、要求元へ
  `timeout` / `node_unavailable` を返して `event.instance_lost` も通知する。
- 回収経路では `Process.Shutdown` 成功後も必ず `Process.Close` を呼び、
  親プロセス側の stdin パイプ FD を明示的に閉じるようにした
  （`shutdownWorkerLocked`、`terminateWorkerLocked`、`watchInstance`）。

### テスト

- `network/exec/supervisor_worker_test.go`（新規）
  - `TestMain` とテスト用ワーカーバイナリのビルドヘルパー、CLAP `gain`
    フィクスチャのビルドヘルパー、空き UDP 単一ポート範囲、PID を記録する
    ラッパースクリプトを追加した。
  - `TestSupervisorInstanceLifecycleStreamRelayAndCleanup`: `instance.create` で
    ワーカー起動・`InstanceInfo`・UDP エンドポイント・ポート占有を確認し、
    `stream.open`（サンプルレート不一致の構造化エラー後もインスタンス維持）・
    `stream.start`・`stream.close`（UDP ポート解放）・`instance.destroy` で
    ワーカー終了とポート解放を確認した。再作成後は `session.close` でワーカーが
    正常終了することを確認した。
  - `TestSupervisorWorkerCrashNotifiesAndCleansUp`: ストリーム動作中にワーカーを
    `SIGKILL` し、`event.stream_state`（`failed`）と `event.instance_lost`
    （`node_unavailable`）の通知、プロセス・UDP ポート解放、破棄後の
    `unknown_instance`、自動再起動がないこと（明示的な再作成が `inst-2` になること）
    を確認した。
  - `TestSupervisorLoadAndWorkerStartFailuresCleanUp`: プラグイン読み込み失敗、
    ワーカー実行ファイル不在、`ready` 前終了（stderr 内容を含む）で
    `plugin_load_failed` が返り、起動途中のワーカーが回収されることを確認した。
  - `TestSupervisorHungWorkerTimeoutsForceKillAndNotify`: `ready` 前タイムアウト、
    `instance.create` タイムアウト、`stream.open` 要求タイムアウトで `timeout` が
    返り、ハングしたワーカーが強制終了され、ストリーム要求時は
    `event.instance_lost` も通知されることを確認した。
  - `TestSupervisorShutdownStopsActiveWorker`: アクティブなワーカーがある状態で
    `Supervisor.Close` するとワーカーが終了し UDP ポートが解放されることを確認した。
  - `TestSupervisorRejectsInvalidWorkerRequests`: 未許可プラグイン、形式不一致、
    サンプルレート・チャンネル数・MIDI・対象ノード・環境の不正、インスタンス無しの
    ストリーム操作・破棄、空のセッション終了を確認した。
- `network/exec/supervisor_test.go`
  - `Options` の新しいタイムアウト 4 項目の負値が `ErrInvalidOptions` になる
    ケースを追加した。

### ドキュメント

- `docs/network/spec.md`
  - 「実行ノードのワーカー起動・監視とローカル IPC 中継（NET-010 で確定）」を
    追加し、プラグイン選択・`InstanceInfo`・ストリーム中継・破棄・監視・
    クラッシュ通知・タイムアウト強制終了・`Options` を記載した。
  - 未確定事項の前置きに NET-010 確定済みを追記し、ハングしたワーカーの
    タイムアウト強制終了の未確定行を削除した。
  - 例外と失敗時の扱い表のハング時の行を NET-010 の実装内容へ更新した。
- `docs/tasks/done/2026-12-24_001_network.md`
  - ステータスを NET-001〜NET-010 完了に更新し、NET-010 に完了状態を追記した。
  - NET-010 内容節と NET-017 内容節・タスク外・保留のハング時タイムアウト記述を
    決定内容（PoC に含め NET-010 で実装済み）へ更新した。

## テスト

テスト実行とレビューはすべて subagent Caster に委譲し、手元ではテストを
実行しなかった。

- Caster 1 回目: 不合格（FAIL）。
  - 必須指摘: ワーカーの正常終了・クラッシュ・ロード失敗の各回収経路で、親側の
    stdin パイプ FD が `Process.Close` 未呼び出しのため GC まで残留する。
    `GOGC=off` でプラグイン読み込み失敗を 200 回反復した実測で FD が
    10 → 210 と単調増加した。
  - 非ブロッカー: `docs/tasks/done/2026-12-24_001_network.md` に旧未確定記述が残る、ワーカー応答の
    `StreamID` 未照合、`stream.close` の `udp_unreachable` 時の中間状態、
    追加テスト観点。
  - 対応: `shutdownWorkerLocked`・`terminateWorkerLocked` の成功経路と
    `watchInstance` で必ず `Process.Close` を実行するよう修正した。あわせて
    `docs/tasks/done/2026-12-24_001_network.md` の記述更新、`StreamID` 照合と `udp_unreachable` 時の
    管理マップ削除、テスト追加（`stream.close` 後の UDP 解放、構造化エラー後の
    継続、クラッシュ後の明示再作成）を実施した。
- Caster 2 回目: 合格（PASS）。必須指摘なし。
  - `gofmt -l network/exec runtime/network-exec cmd/plugwith-net-exec` 出力なし、
    `git diff --check` 成功、`CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./network/exec ./runtime/network-exec -count=1 -race -v`
    全件成功、`./network/exec -count=10 -race` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` と全件 `-count=1` が
    全パッケージ成功。
  - FD 残留再検証: `GOGC=off` でプラグイン読み込み失敗テストを 1000 回反復して
    FD 最大 18・増加なし、同テスト全 3 サブテストを 200 回反復して最大 18、
    クラッシュテスト 30 回で最大 18、ライフサイクルテスト 10 回で最大 13。
    テスト終了後の `plugwith-net-worker` 残存プロセスなし。
  - `docs/network/spec.md` と `docs/tasks/done/2026-12-24_001_network.md` の NET-010 記述・状態の
    整合を確認した。非ブロッカーとして異常系分岐の直接テストや仕様文面の
    軽微な明確化余地が挙げられたが、必須指摘はなかった。

## 動作

- 中央ノードから `instance.create` を受けた実行ノードは、許可済みカタログと
  照合したプラグインで設定済みワーカーを子プロセス起動し、`InstanceInfo` と
  UDP エンドポイントを返す。
- `stream.open` / `stream.start` / `stream.close` と `instance.destroy` は
  セッションを照合して該当ワーカーへ中継される。`instance.destroy`、
  `session.close`、スーパーバイザ終了でワーカーは正常終了する。
- ワーカーがクラッシュすると、実行ノードはインスタンス・ストリームを破棄して
  `event.stream_state` / `event.instance_lost` を通知し、自動再起動せず、
  子プロセス・UDP ソケット・親側パイプ FD を残さない。
- ロード失敗・起動失敗・各種タイムアウトではエラーを返し、ワーカーを強制終了・
  回収する。実行ノードの既存の登録・ハートビート・イベント処理と、他の
  ネットワーク機能・既存プラグインホスト機能には影響しない。

## 残スコープ

- 中央ノードの WebSocket サーバとノード登録・死活監視は NET-011。
- 中央ノードのセッション・インスタンス管理と接続・ストリーム管理は NET-012 以降。
- 非ブロッカーの改善余地: 異常系分岐（`StreamID` 応答不一致・
  `udp_unreachable`）の直接テスト、仕様のエラー透過・表現の軽微な明確化。

## 変更ファイル

- `network/exec/catalog.go`
- `network/exec/supervisor.go`
- `network/exec/instance.go`
- `network/exec/supervisor_test.go`
- `network/exec/supervisor_worker_test.go`
- `docs/network/spec.md`
- `docs/tasks/done/2026-12-24_001_network.md`
- `docs/logs/2026-12-24_002_net-010-exec-worker-lifecycle.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(network): add exec node worker lifecycle and IPC relay

- add supervisor handling for instance.create/destroy, session.close, and stream.open/start/close with allowlisted plugin selection and worker UDP endpoint reporting
- add worker process launching, monitoring, clean shutdown, crash events, timeout force-kill cleanup, explicit stdin pipe closing, and worker response StreamID validation
- add instance lifecycle, stream relay, crash notification, load/start failure, timeout, shutdown, and invalid request tests
- document the NET-010 exec worker contract and timeout decision, and mark NET-010 complete
- add NET-010 work log
```
