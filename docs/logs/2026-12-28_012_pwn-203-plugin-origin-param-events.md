# PWN-203 プラグイン起点パラメータ変更イベントの伝搬

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-203
- スコープ: `runtime/pwnet-plugin-host`、`runtime/pluginhost`、`network/agent`、`network/daemon`、`network/ctl` テスト、`docs/`
- テスト担当: Caster（subagent）

## 目的

プラグインの処理中に `Hosted.TakeOutputParameterChanges()` が返したパラメータ変更を、
安定した `parameterId` と値へ変換してプラグインホスト → エージェント → デーモン → ctl まで
配送する。オーディオ処理スレッドからローカル IPC へ直接書き込まず、固定容量キューと専用の
非オーディオ goroutine で送信し、同一 ID の最新値へのまとめ・キュー満杯時の最古破棄・
同一値通知の抑止・送信失敗時の継続を実装した。

## 変更内容

### `runtime/pwnet-plugin-host`

- `changes.go` を追加した:
  - 既定容量 64 の固定容量 `paramChangeQueue` を実装し、同一 `parameterId` の変更は
    最新値に置き換えて 1 件にまとめ、異なる ID で満杯の場合は最古の要素を落として
    統計を更新する。
  - プラグイン処理後の `TakeOutputParameterChanges()` を `parameterId` / 正規化値へ
    変換し、未知 index・ID 不一致・`Index == -1`・不正な値（NaN/Inf/範囲外）を破棄して
    `Invalid` 統計を更新する。
  - パラメータごとの最終既知値（float32 ビット一致）を保持し、同一値の変更を抑止する。
    `param.set` 後も実際に反映された値を最終既知値へ更新する。
  - 専用の非オーディオ goroutine がキューを読み、`event.param_changed` を
    `evt-` 連番 ID でローカル IPC へ書き出す。停止・破棄時は残りを捨てて統計とログに残し、
    送信失敗時はキューを無効化して音声処理を継続する。
- `plugin.go` / `params.go` / `pluginhost.go`:
  - `PluginInstance.ProcessFloat` 後に出力パラメータ変更を回収し、パラメータテーブルの
    スナップショットと最終既知値を管理する。
  - `param.list` / `param.get` / `param.set` 時にテーブルを更新し、`param.set` の結果を
    抑止用の最終既知値へ反映する。テーブル更新時は安定 ID が同じパラメータの既知値を
    引き継ぐ。
  - `runtimeState` のインスタンス作成で dispatcher を起動し、破棄・終了で停止を待つ。

### `runtime/pluginhost`

- `inner_vst2.go` の VST2 アダプタで、`Callbacks.Automate` が未設定の場合は
  `audioMasterAutomate` を `outputChanges` に記録して `TakeOutputParameterChanges()` で
  返すようにした。`Callbacks.Automate` が設定されている場合は従来どおりコールバックのみへ
  通知し、既存ラッパーとの二重通知を避ける。

### `network/agent`

- `instance.go` で `pluginhost.ProcessOptions.EventHandler` を設定し、プラグインホストからの
  `EventParamChanged` をアクティブインスタンスとプラグインホスト照合のうえ、エージェント側
  `instanceId` を付けた `event.param_changed` としてデーモンへ転送するようにした。
  送信失敗はログに留め、制御ループや音声処理をブロックしない。

### `network/daemon`

- `session.go` の `handleNodeEvent` に `event.param_changed` の処理を追加した。
  送信ノードとエージェント側 `nodeInstanceID` を照合し、停止済み・失敗済みのセッション・
  インスタンス、および別ノードのインスタンスを破棄する。一致した場合はデーモン割り当ての
  `instanceId` に置き換え、そのインスタンスが属するセッションの所有者だけへ転送する。

### テストとドキュメント

- `runtime/pwnet-plugin-host/pwn203_test.go` を追加し、キュー結合・最古破棄・無効化、
  3 形式の変換/検証/抑止、`param.set` 後の同一値抑止、VST2/VST3/CLAP の param-step
  フィクスチャ、ローカル IPC のイベント配送、送信失敗時の非ブロッキング処理、
  `param.set` がイベントを出さないことを検証した。
- `runtime/pluginhost/pwn203_test.go` を追加し、VST2 automation のコールバックなし取得と
  コールバックあり時の非重複を検証した。
- `network/agent/pwn203_test.go` と `network/agent/pwn203_integration_test.go` を追加し、
  エージェントのイベント転送と、実フィクスチャのイベントがプラグインホスト → エージェント
  → デーモン → ctl まで届くことを VST2 / VST3 / CLAP で検証した。
- `network/daemon/pwn203_test.go` を追加し、デーモンのインスタンス ID 置換、未知インスタンス、
  別ノード、非所有者、停止済みインスタンス・セッションの破棄を検証した。
- `network/ctl/pwn202_test.go` のイベントテストを、エージェントが node-local インスタンス ID を
  送りデーモンが置換する PWN-203 仕様に合わせて更新した。
- `docs/tasks/plugin-with-network.md` の PWN-203 を完了に更新し、`docs/network/spec.md` と
  `docs/network/features.md` のイベント実装状況を更新した。

## Caster によるテスト

### 1 回目: 合格

- `CGO_LDFLAGS=-L/lib go test ./runtime/pwnet-plugin-host ./runtime/pluginhost ./network/agent ./network/daemon ./network/ctl ./network/proto ./network/pluginhost -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test -race ./runtime/pwnet-plugin-host ./network/agent ./network/daemon ./network/ctl -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 成功（loopback と c-shared ビルドを含む）
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功
- `gofmt -l .`、`git diff --check`: 出力なし
- PWN-203 関連テストの反復実行、`-race` 反復、非 skip 実行を確認
- 必須修正点なし。判定: 合格。
- 非ブロッキングの改善余地として、固定キューの `sync.Mutex` と VST2 の `append` 初回割り当て、
  並行 `param.set` と処理の狭い競合窓、処理外 VST2 automation の契約、実パイプ切断・
  イベント残存状態での destroy の直接模擬が補足されたが、合否には影響しない既知の余地と判断。

## 変更ファイル

- `runtime/pwnet-plugin-host/changes.go`
- `runtime/pwnet-plugin-host/plugin.go`
- `runtime/pwnet-plugin-host/params.go`
- `runtime/pwnet-plugin-host/pluginhost.go`
- `runtime/pwnet-plugin-host/pwn203_test.go`
- `runtime/pluginhost/inner_vst2.go`
- `runtime/pluginhost/pwn203_test.go`
- `network/agent/instance.go`
- `network/agent/pwn203_test.go`
- `network/agent/pwn203_integration_test.go`
- `network/daemon/session.go`
- `network/daemon/pwn203_test.go`
- `network/ctl/pwn202_test.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/spec.md`
- `docs/network/features.md`
- `docs/logs/2026-12-28_012_pwn-203-plugin-origin-param-events.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(network): complete PWN-203 plugin-originated parameter change events

- collect Hosted output parameter changes after processing and convert them to stable parameter IDs
- queue changes with a fixed-capacity coalescing queue that drops oldest entries and suppresses unchanged values
- dispatch event.param_changed from a dedicated non-audio goroutine with send-failure handling and stats
- forward pluginHost events through the agent and map validated instance IDs in the daemon to session owners
- expose VST2 automation through TakeOutputParameterChanges when no callback is installed
- add three-format unit and end-to-end tests, update docs, and record the Caster test log
```
