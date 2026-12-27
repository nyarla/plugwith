# ネットワーク PoC 最終改名とドメイン用語改訂

- 日付: 2026-12-24
- ブランチ: `finalize-network-poc`
- 対応項目: network PoC 最終処理（コマンド名の決定・ドメイン用語改訂・内部実装の追従）
- スコープ: `cmd/`、`runtime/`、`network/`、`docs/network/`、`docs/tasks/done/2026-12-24_001_network.md`、`README.md`

## 目的

network PoC の最終処理として、実行ファイル名を確定し、ドメイン用語と
内部実装の名前を新しい役割名へ揃える。実行ファイル名は次のとおりに決定した。

| 旧実行ファイル | 新実行ファイル | 役割 |
| --- | --- | --- |
| `plugwith-net-central` | `pwnet-daemon` | 中央ノード（デーモン） |
| `plugwith-net-exec` | `pwnet-agent` | 実行ノードのスーパーバイザ（エージェント） |
| `plugwith-net-worker` | `pwnet-plugin-host` | プラグインをホストする別プロセス（プラグインホスト） |
| `plugwith-net-client` | `pwnetctl` | 制御用 CLI（コントロールクライアント） |

ドメイン用語は「デーモン」「エージェント」「プラグインホスト」
「コントロールクライアント」に統一した。

## 実装

### コマンドとパッケージ

- `cmd/plugwith-net-*` を `cmd/pwnet-daemon`、`cmd/pwnet-agent`、
  `cmd/pwnet-plugin-host`、`cmd/pwnetctl` に改名した。
- `runtime/network-central`、`runtime/network-exec`、
  `runtime/network-worker`、`runtime/network-client` をそれぞれ
  `runtime/pwnet-daemon`（パッケージ `pwnetdaemon`）、
  `runtime/pwnet-agent`（`pwnetagent`）、
  `runtime/pwnet-plugin-host`（`pwnetpluginhost`）、
  `runtime/pwnetctl` に改名した。
- `network/central`、`network/exec`、`network/worker`、`network/client` を
  それぞれ `network/daemon`、`network/agent`、`network/pluginhost`、
  `network/ctl` に改名し、パッケージ名とインポートパスを揃えた。
- `network/daemon/central.go` → `daemon.go`、`network/ctl/client.go` →
  `ctl.go`、`runtime/pwnet-plugin-host/worker.go` → `pluginhost.go`、
  `network/agent/supervisor_worker_test.go` →
  `supervisor_pluginhost_test.go` など、旧役割名を含むファイル名を改名した。

### 設定・フラグ・プロトコル

- `network/config` の型・解析関数を改名した。
  - `CentralConfig` / `DefaultCentralConfig` / `ParseCentral` →
    `DaemonConfig` / `DefaultDaemonConfig` / `ParseDaemon`
  - `ExecConfig` / `DefaultExecConfig` / `ParseExec` →
    `AgentConfig` / `DefaultAgentConfig` / `ParseAgent`
  - `WorkerConfig` / `DefaultWorkerConfig` / `ParseWorker` →
    `PluginHostConfig` / `DefaultPluginHostConfig` / `ParsePluginHost`
  - `ClientConfig` / `DefaultClientConfig` / `ParseClient` →
    `CtlConfig` / `DefaultCtlConfig` / `ParseCtl`
- フィールドと定数を改名した。
  - `CentralURL` → `DaemonURL`、`WorkerPath` → `PluginHostPath`
  - `DefaultCentralURL` → `DefaultDaemonURL`、
    `DefaultExecNodeID` → `DefaultAgentNodeID`、
    `DefaultClientNodeID` → `DefaultCtlNodeID`、
    `DefaultWorkerPath` → `DefaultPluginHostPath`
  - `DefaultWorkerUDPConfig` → `DefaultPluginHostUDPConfig`、
    `DefaultClientUDPConfig` → `DefaultCtlUDPConfig`
- CLI フラグを改名した。
  - `-central-url` → `-daemon-url`
  - `-worker` → `-plugin-host`
- 既定値を更新した。
  - エージェントのノード ID: `agent-1`
  - コントロールクライアントのノード ID: `ctl-1`
  - プラグインホスト実行ファイル: `pwnet-plugin-host`
- `network/proto` のノード役割を `ctl` / `agent` に変更し、
  `welcome` の `centralId` を `daemonId` に改名した。
- 各プロセスのメッセージ ID 接頭辞を `daemon-`、`agent-`、
  `plugin-host-`、`ctl-` に揃え、CLI のエラー接頭辞を
  `pwnet-daemon:`、`pwnet-agent:`、`pwnet-plugin-host:`、`pwnetctl:` にした。
- `network/agent` のプラグインホスト関連の設定・関数・テスト名を
  `PluginHost` / `pluginHost` に揃えた。
- `network/pluginhost` のエラー接頭辞と内部識別子を `pluginHost` 系に揃えた。
- `network/loopback` のハーネスとテストを新しい実行ファイル名・
  `Binaries` のフィールド名（`Daemon` / `Agent` / `PluginHost` / `Ctl`）・
  フラグ・プロセス名に追従させた。

### ドキュメントとドメイン用語

- `docs/network/0000-poc.md`、`docs/network/spec.md`、
  `docs/network/draft.md`、`docs/network/runbook.md`、
  `docs/tasks/done/2026-12-24_001_network.md`、`README.md` のコマンド名・設定名・フラグ名・
  プロトコル例を更新した。
- 日本語のドメイン用語を統一した。
  - 中央ノード → デーモン
  - 実行ノードのスーパーバイザ / 実行ノード → エージェント
  - ワーカー / ワーカーノード → プラグインホスト
  - クライアント → コントロールクライアント
- `docs/network/runbook.md` のビルド例・起動例・LAN 確認例を新しい
  実行ファイル名、`-daemon-url`、`-plugin-host`、ノード ID に更新した。
- `docs/logs/` の過去ログは履歴文書のため旧名称のまま残した。

## テスト

実装変更時のテストは subagent Caster に委譲した。

- Caster 1 回目: 合格（PASS）。ブロッカーなし。
  - `git diff --check`、`gofmt -l .`、`CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -count=1` 全パッケージ成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` 全パッケージ成功。
  - `CGO_LDFLAGS=-L/lib go test ./network/loopback -count=1 -v` で
    5 テストすべて PASS。
  - `CGO_LDFLAGS=-L/lib go test ./network/... -race -count=1` 全 10 パッケージ成功。
  - 4 実行ファイル（`pwnet-daemon` / `pwnet-agent` /
    `pwnet-plugin-host` / `pwnetctl`）のビルド成功。
  - 非ブロッカーとして、コメント・テスト内に旧用語
    `execution node` や `workerArgs` / `worker*` 変数が残っているとの指摘。
- 指摘対応: `network/pluginhost`、`network/daemon`、`network/config`、
  `network/proto`、`network/loopback`、`docs/` の旧用語残留を修正し、
  `workerArgs` を `pluginHostArgs`、`worker*` テスト変数を
  `pluginHost*` に改名した。
- Caster 2 回目: 合格（PASS）。変更要求なし。
  - `git diff --check`、`gofmt -l .`、`CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -count=1` 全パッケージ成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` 全パッケージ成功。
  - `CGO_LDFLAGS=-L/lib go test ./network/loopback -count=1 -v` で 5 テスト
    （`TestPoCLoopbackPluginLoadFailureAndCleanup`、
    `TestPoCLoopbackInvalidControlMessagesAndSurvival`、
    `TestPoCLoopbackPluginHostCrashNotifiesCtlAndCleansUp`、
    `TestPoCLoopbackControlTimeoutAndCleanup`、
    `TestPoCLoopbackAudioRoundTripAndCleanup`）がすべて PASS。
  - 追加行に旧コマンド名・旧パッケージ名・旧用語の残留なしを確認。
    `docs/logs/` の過去ログと差分対象外の既存コードのみ旧名称が残る。

## 変更ファイル

- `cmd/pwnet-daemon/`、`cmd/pwnet-agent/`、`cmd/pwnet-plugin-host/`、
  `cmd/pwnetctl/`（旧 `cmd/plugwith-net-*` から改名）
- `runtime/pwnet-daemon/`、`runtime/pwnet-agent/`、
  `runtime/pwnet-plugin-host/`、`runtime/pwnetctl/`
  （旧 `runtime/network-*` から改名）
- `network/daemon/`、`network/agent/`、`network/pluginhost/`、
  `network/ctl/`（旧 `network/central` / `exec` / `worker` / `client` から改名）
- `network/config/config.go`、`network/config/parse.go`、
  `network/config/config_test.go`
- `network/proto/protocol.go`、`network/proto/payloads.go`、
  `network/proto/proto_test.go`
- `network/audio/packet.go`、`network/transport/errors.go`
- `network/loopback/harness.go`、`network/loopback/loopback_test.go`、
  `network/loopback/failure_test.go`
- `docs/network/0000-poc.md`、`docs/network/spec.md`、
  `docs/network/draft.md`、`docs/network/runbook.md`
- `docs/tasks/done/2026-12-24_001_network.md`、`README.md`
- `docs/logs/2026-12-24_011_network-finalize-rename.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
refactor(network): rename PoC commands and align domain terminology

- rename commands to pwnet-daemon, pwnet-agent, pwnet-plugin-host, and pwnetctl
- rename runtime and network packages, config types, flags, protocol roles, and defaults
- update network docs, task records, runbook, and README terminology
- add final network PoC rename work log
```
