# PWN-202 制御プレーンのパラメータ API と ctl クライアント

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-202
- スコープ: `network/agent`、`network/daemon`、`network/ctl`、`docs/`
- テスト担当: Caster（subagent）

## 目的

PWN-201 で実装したプラグインホストのローカル IPC パラメータ API を、制御プレーン
（エージェント・デーモン・ctl）から利用できるようにした。`param.list` /
`param.get` / `param.set` の所有者検査・インスタンス ID 変換・結果検証・
エラー/タイムアウト処理を追加し、`ctl.Client` にコンテキスト付きパラメータ API と
`event.param_changed` のコールバック/チャネル通知を追加した。

## 変更内容

### `network/agent/instance.go`

- `param.list` / `param.get` の要求ハンドラを追加し、既存の `param.set` と合わせて
  セッション・インスタンスを照合してローカル IPC の `ListParams` / `GetParam` /
  `SetParam` へ中継するようにした。
- 応答の `instanceId` をエージェント側インスタンス ID に置き換え、構造化エラーは
  そのまま返し、タイムアウトやプラグインホスト異常終了は既存の失敗処理経路で
  プラグインホストを破棄して通知するようにした。

### `network/daemon`

- `network/daemon/daemon.go` で `param.list` / `param.get` / `param.set` を振り分ける
  ようにした。
- `network/daemon/session.go` にパラメータ要求の共通処理を追加し、セッション所有者
  検査、停止済みセッション・インスタンスの拒否、デーモン割り当てインスタンス ID
  からエージェント側インスタンス ID への変換、対象エージェントへの転送、
  エージェント応答の instance/index/parameterId 検証、エラーとタイムアウトの
  変換、デーモン側インスタンス ID への戻しを行った。

### `network/ctl`

- `network/ctl/params.go` に `ListParams` / `GetParam` を追加し、既存の `SetParam` と
  合わせてコンテキスト付き API、要求前のアクティブセッション・インスタンス検証、
  応答の型・instanceId・parameterId・index・値の検証、結果のコピーを実装した。
- `network/ctl/ctl.go` に `Options.ParamChanged` コールバックと
  `Client.ParamChanges()` チャネルを追加し、`event.param_changed` をアクティブ
  セッション・インスタンスに照合して通知するようにした。既存の `Events` オプション
  には従来どおり生イベントが渡り、チャネルは満杯時に制御接続をブロックせず破棄する。

### テスト

- `network/agent/pwn202_test.go` を追加し、CLAP フィクスチャでの一覧・取得・設定・
  再取得、読み取り専用・未知 ID、セッション/インスタンス不一致、タイムアウト、
  プラグインホスト異常終了を検証した。
- `network/agent/pwn202_integration_test.go` を追加し、daemon・agent・プラグインホスト・
  ctl を通した VST2 / VST3 / CLAP 3 形式の一覧取得・値設定・再取得を検証した。
- `network/daemon/pwn202_test.go` と `network/daemon/session_test.go` に、別ノード
  インスタンスへのルーティングとインスタンス ID 変換、他人のセッション・
  他セッションのインスタンス・未知インスタンスの拒否、結果検証、エラー透過、
  タイムアウトのテストを追加した。
- `network/ctl/pwn202_test.go` と `network/ctl/params_internal_test.go` に、
  コンテキスト付き API、結果検証とコピー、並行要求、タイムアウト、
  `event.param_changed` のコールバック/チャネル通知、既存 `Events` との併用、
  イベント洪水時の非ブロック性を追加した。

### ドキュメント

- `docs/tasks/plugin-with-network.md` の PWN-202 を完了に更新し、冒頭ステータスを
  PWN-202 まで完了へ変更した。
- `docs/network/features.md` のパラメータ行を PWN-202 の実装状況に合わせて更新した。

## Caster によるテスト

### 1 回目: 合格

- `CGO_LDFLAGS=-L/lib go test ./network/agent ./network/daemon ./network/ctl ./network/proto ./network/pluginhost -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./network/agent ./network/daemon ./network/ctl -count=1 -race`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功
- `gofmt -l .`、`git diff --check`、未追跡ファイルの空白検査: 出力なし
- 3 形式の結合テスト、別ノード、所有権、未知インスタンス、タイムアウト、
  プラグインホスト異常終了、並行要求、イベント通知を確認。必須修正点なし。

### 2 回目（最終確認）: 合格

- 1 回目の合格後に、他セッションのインスタンス参照を自セッション経由で
  `unknown_instance` にする daemon テストとドキュメント更新を追加して再確認。
- `CGO_LDFLAGS=-L/lib go test ./network/daemon -run 'TestPWN202' -count=1 -v`: 成功
- `CGO_LDFLAGS=-L/lib go test ./network/agent ./network/daemon ./network/ctl ./network/proto ./network/pluginhost -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功
- `gofmt -l .`、`git diff --check`、未追跡ファイルの空白検査: 出力なし
- 必須修正点なし。判定: 合格。

## 変更ファイル

- `network/agent/instance.go`
- `network/agent/pwn202_test.go`
- `network/agent/pwn202_integration_test.go`
- `network/daemon/daemon.go`
- `network/daemon/session.go`
- `network/daemon/session_test.go`
- `network/daemon/pwn202_test.go`
- `network/ctl/ctl.go`
- `network/ctl/params.go`
- `network/ctl/ctl_test.go`
- `network/ctl/pwn202_test.go`
- `network/ctl/params_internal_test.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/features.md`
- `docs/logs/2026-12-28_011_pwn-202-control-plane-param-api.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(network): complete PWN-202 control-plane parameter API

- relay param.list, param.get, and param.set between agent and local plugin host IPC
- forward parameter requests in the daemon with ownership checks, instance ID mapping, validation, and timeout handling
- add context-aware ListParams, GetParam, and SetParam with validated copies to ctl.Client
- deliver event.param_changed through ctl callbacks and a non-blocking channel while preserving Events
- add three-format integration tests plus error, timeout, crash, concurrency, and event tests
- update task status, feature docs, and record the Caster test log
```
