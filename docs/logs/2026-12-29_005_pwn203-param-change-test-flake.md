# PWN-203 パラメータ変更イベントテストのフレーク修正

- 日付: 2026-12-29
- ブランチ: `network-plugin-support`
- 対応: `runtime/pwnet-plugin-host/pwn203_test.go` の `TestPluginHostLocalIPCDeliversParamChangeEvent` 失敗
- スコープ: `runtime/pwnet-plugin-host` のテスト

## 原因

`TestPluginHostLocalIPCDeliversParamChangeEvent` は実時間の連続処理ポンプで
`gain-param-step` フィクスチャを動かし、最初の 2 ブロックの変更値
`0.5` → `1.0` がそのまま 2 件の `event.param_changed` として届く前提だった。

一方、PWN-001 で確定した仕様では、同じ `parameterId` の変更が送信キュー内に
ある場合は最新値へまとめる（coalesce）。並列テストや高負荷環境では pump が
2 ブロック進んでから dispatcher goroutine がキューを読むことがあり、
`0.5` が `1.0` にまとめられて最初のイベント値が `1` になり、
`event value 0 = 1, want 0.5` で失敗していた。

## 修正内容

- テストのプラグインホストセッションに既存の `fakeStreamClock` を
  `startPluginHostTestSessionWithOptions` 経由で注入した。
- pump を 1 ブロックずつ `fakeStreamClock.advanceToNextTimer` で進め、
  対象パラメータのイベントを受け取ってから次のブロックを進めるようにした。
  これにより dispatcher のスケジューリングに依存せず、キュー内で
  `0.5` と `1.0` が結合されない。
- 検証内容（`id:2`、index `1`、最初の 2 値が `0.5` / `1.0`）は維持した。

## テスト

以下を実行し、すべて成功した:

- `CGO_LDFLAGS=-L/lib go test ./runtime/pwnet-plugin-host -run TestPluginHostLocalIPCDeliversParamChangeEvent -count=100 -timeout 120s`
- `CGO_LDFLAGS=-L/lib go test -race ./runtime/pwnet-plugin-host ./runtime/pluginhost ./network/agent ./network/daemon ./network/ctl -count=1 -timeout 300s`
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1 -timeout 300s`
- `CGO_LDFLAGS=-L/lib go vet ./...`
- `gofmt -l runtime/pwnet-plugin-host`
- `git diff --check`

## 変更ファイル

- `runtime/pwnet-plugin-host/pwn203_test.go`
- `docs/logs/2026-12-29_005_pwn203-param-change-test-flake.md`（本ファイル）

## コミット

コミットメッセージ:

```
test(pwnet-plugin-host): stabilize PWN-203 param change event test

- inject the deterministic stream clock into the local IPC param-change test
- advance one pump block per tick before reading the event to avoid allowed queue coalescing
- keep verification of the first two stepped values (0.5 and 1.0)
```
