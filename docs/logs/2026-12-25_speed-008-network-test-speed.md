# SPEED-008 ネットワーク系テストの固定待ち時間・重複フィクスチャビルドの削減

- 日付: 2026-12-25
- ブランチ: `speed-up-tests`
- 対応項目: SPEED-008（ネットワーク系テストの固定待ち時間・重複フィクスチャビルドの削減）
- スコープ: `network/loopback/*_test.go`、`network/loopback/harness.go`、`network/agent/supervisor_pluginhost_test.go`、`network/daemon/{daemon,session,connection}_test.go`
- テスト担当: Caster（subagent）

## 目的

ネットワーク系結合テストの固定 duration・ハング待ち・heartbeat timeout・ポーリング待ちを短縮し、同じ gain フィクスチャをテストごとに再取得していた重複をなくす。テスト期待値・スキップ条件・異常系で確認するエラー種別は維持する。

## 変更内容

### `network/loopback`

- `ctlArgs` が `-duration` を呼び出し元から受け取るようにし、`loopbackTestDuration = 100ms`（従来 500ms）をテストから指定するようにした。
- `TestPoCLoopbackControlTimeoutAndCleanup` の `RequestTimeout` を 200ms から 100ms へ短縮し、下限の経過時間判定は固定値ではなく `controlTimeout/2` に連動させた（上限 2 秒は維持）。
- PID ファイル・カタログ登録・再試行などのポーリング間隔を短縮した（20ms → 2〜5ms、5ms → 2ms）。
- `network/loopback/harness.go` の待機ポーリングを短縮した（`WaitFor` 5ms → 2ms、`WaitTCPReady` 10ms → 5ms、`WaitProcessGone` 10ms → 5ms）。
- `BuildBinaries` の 4 つの Go バイナリビルド（daemon / agent / plugin-host / ctl）を goroutine で並列化した。出力先は従来どおり呼び出し元の一時ディレクトリで、エラーはターゲット順に返す。
- `nativeGainFixture` をパッケージスコープの `sync.Once` で `fixture.BuildGainCLAP` 1 回に集約した。`-short` / Linux 以外 / コンパイラ未検出の skip 判定は呼び出しごとに従来どおり行う。

### `network/agent`

- `supervisor_pluginhost_test.go` の `nativeGainFixture` を `sync.Once` で 1 回に集約した。skip 判定は従来どおり維持する。
- `TestSupervisorHungPluginHostTimeoutsForceKillAndNotify` の注入タイムアウトを短縮した。
  - `PluginHostStartTimeout`、`PluginHostRequestTimeout`、`InstanceCreateTimeout`: 150ms → 100ms
  - `PluginHostShutdownTimeout`: 200ms → 100ms
- PID ファイル・プロセス終了・UDP ポート解放待ちのポーリング間隔を 10ms → 2ms に短縮した。

### `network/daemon`

- `TestHeartbeatTimeoutAndKeepAlive`: `HeartbeatTimeout` 250ms → 100ms、heartbeat ticker 40ms → 20ms、継続確認の固定待機 600ms → `2 * heartbeatTimeout`（200ms）に変更した。
- `TestHeartbeatTimeoutSessionCleanup`: `HeartbeatTimeout` 250ms → 100ms、heartbeat ticker 40ms → 20ms に短縮した（両サブテスト）。
- `TestConnectionInstanceLostAndUnregisteredEvent` の agent heartbeat timeout: `HeartbeatTimeout` 200ms → 100ms、ticker 40ms → 20ms に短縮した。
- 意図的にタイムアウトさせる `RequestTimeout` を 150ms → 80ms に短縮した（`TestConnectionCreateFailureAndRollback` の open/start timeout、`TestInstanceCreateFailureAndTimeoutCleanup` の timeout、`TestInstanceDestroyFailureStatesAndSessionCloseRetry` の destroy timeout）。

## 検証結果

Caster が最終作業ツリーに対して実行し、すべて合格した。追加修正・再テストループは不要だった。

| コマンド | 結果 | wall time |
| --- | --- | ---: |
| `CGO_LDFLAGS=-L/lib go test ./network/loopback ./network/agent ./network/daemon -count=1` | PASS | 3.3 s |
| `CGO_LDFLAGS=-L/lib go test -race ./network/loopback ./network/agent ./network/daemon -count=3` | PASS（DATA RACE なし） | 7.2 s |
| `CGO_LDFLAGS=-L/lib go test ./... -count=1` | PASS | 4.2 s |
| `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` | PASS | 3.2 s |
| `CGO_LDFLAGS=-L/lib go test -race ./... -count=1` | PASS（DATA RACE なし） | 5.9 s |
| `CGO_LDFLAGS=-L/lib go test -race ./... -short -count=1` | PASS（DATA RACE なし） | 5.8 s |
| `CGO_LDFLAGS=-L/lib go vet ./...`（一時 `GOCACHE` でも再実行） | PASS | — |
| `gofmt -l`（変更 7 ファイル）/ `git diff --check` | 差分なし | — |
| `CGO_LDFLAGS=-L/lib go build ./...` | PASS | — |
| `-race ./network/loopback ./network/agent ./network/daemon -count=10` | PASS（DATA RACE なし） | 17.9 s |
| `GOMAXPROCS=1 go test -race ... -count=3 -p 1` | PASS | 17.5 s |
| 32 CPU ホッグ負荷下で `-race ... -count=3` | PASS | — |

### パッケージ実行時間（`go test -json`、通常 `-count=1`）

| パッケージ | 変更前 | 変更後 | 短縮 |
| --- | ---: | ---: | ---: |
| `network/loopback` | 4.039 s | 1.72 s | -57% |
| `network/agent` | 3.001 s | 2.26 s | -25% |
| `network/daemon` | 2.716 s | 1.37 s | -50% |

- 変更前は同一作業環境で `CGO_LDFLAGS=-L/lib go test ./network/... -count=1 -json` を実行した着手直前値。変更後は Caster の計測値。
- 変更後の `-race -count=1` パッケージ時間は loopback 2.97 s、agent 3.62 s、daemon 2.71 s。
- 変更後のテスト別の主な値（通常）: loopback 最長は `TestPoCLoopbackPluginLoadFailureAndCleanup` 1.39 s、`TestPoCLoopbackAudioRoundTripAndCleanup` 0.14 s、`TestPoCLoopbackControlTimeoutAndCleanup` 0.13 s。agent 最長は `TestSupervisorInstanceLifecycleStreamRelayAndCleanup` 1.07 s、`TestSupervisorHungPluginHostTimeoutsForceKillAndNotify` 0.94 s（サブテスト各 0.10〜0.31 s）。daemon 最長は `TestHeartbeatTimeoutAndKeepAlive` 0.33 s、`TestHeartbeatTimeoutSessionCleanup` 0.26 s。
- `-short` は既存の設計どおり loopback の PoC 5 テストが skip、agent は 7 skip / 33 pass、daemon は 81 pass で、テスト検出力・スキップ条件は変更していない。

### 安定性・注意点

- 短縮したタイムアウトでも `-race -count=10`、`GOMAXPROCS=1 -race -count=3`、32 CPU ホッグ負荷下の `-race -count=3` がすべて成功し、flaky・データ競合は検出されなかった。
- Caster から、loopback の 100ms duration は 4 パケット往復の完了を前提とし、80ms の `RequestTimeout` は同一デーモン上のセットアップ RPC にも適用されるため、極端に遅い環境では余裕が小さいという参考指摘があった。今回の追加負荷検証では再現せず、変更要求はなし。
- 共有 gain フィクスチャは `internal/fixturecache` の内容アドレスキャッシュに置かれ、`sync.Once` はテストプロセス内の再取得のみを省略する。`-short` / 非 Linux / コンパイラ未検出時の skip は維持した。

## 追記: SIGSTOP 直後の競合による `stream_close_timeout` 失敗の修正

- ユーザー実行で `TestSupervisorHungPluginHostTimeoutsForceKillAndNotify/stream_close_timeout` が `request stream.close succeeded, want error` で失敗した。
- 原因: `SIGSTOP` を送った直後は対象プロセスの停止完了を待たずに次のリクエストを送っていたため、停止が反映される前に pluginHost が `stream.close` を処理して成功応答を返す競合があった。タイムアウト値の長さではなく、テスト側の信号同期の問題。
- 修正:
  - `network/agent/supervisor_pluginhost_test.go` に `stopProcess` を追加し、`SIGSTOP` 後に `/proc/<pid>/status` の `State:` が `T`（または `t`）になるまで最大 3 秒待ってからリクエストを送るようにした。`stream_close_timeout`、`instance_destroy_timeout`、`supervisor_shutdown_timeout` の 3 箇所に適用した。
  - 同種の競合が残っていた `network/loopback/failure_test.go` の `TestPoCLoopbackControlTimeoutAndCleanup` にも `stopLoopbackProcess` を追加し、agent プロセスの停止完了を待ってから `instance.create` を送るようにした。
- Caster 再検証（すべて成功）:
  - `network/agent -run TestSupervisorHungPluginHostTimeoutsForceKillAndNotify/stream_close_timeout -count=20`: PASS
  - `network/agent -run TestSupervisorHungPluginHostTimeoutsForceKillAndNotify -count=10`: PASS
  - `-race network/agent -run TestSupervisorHungPluginHostTimeoutsForceKillAndNotify -count=10`: PASS（DATA RACE なし）
  - `network/loopback -run TestPoCLoopbackControlTimeoutAndCleanup -count=20`: PASS
  - `-race ./network/loopback ./network/agent ./network/daemon -count=3`: PASS（DATA RACE なし）
  - `go test ./... -count=1` / `-short` / `-race` / `-race -short`: すべて PASS
  - `go vet ./...` / `gofmt -l` / `git diff --check`: すべて成功
