# PWN-204 並行パラメータ設定テストのフレーク修正

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対象: `runtime/pwnet-plugin-host/pwn204_test.go`
- テスト担当: Caster（subagent）

## 原因

`TestPWN204ParameterSetDuringProcessingAllFormats` は音声処理 goroutine と
パラメータ設定 goroutine を並行実行し、設定側が 30 回の set / get / list を
終えると即 `stop` を閉じていた。単一 CPU や負荷の高い CI では設定側が先に
完了し、処理側が 1 ブロックも処理しないまま停止して
`no audio blocks processed` で失敗することがあった。

## 修正内容

- 処理側が最低 1 ブロックの `ProcessFloat` を完了したことを `started` チャネルで
  通知するようにした。`sync.Once` で close し、処理側が初回ブロック前にエラー終了
  した場合も `defer signalStarted()` で設定側を起床させる。
- パラメータ設定側は `<-started` を待ってからループを開始するようにした。
  これにより処理側が 0 ブロックのまま停止する競合をなくした。
- パラメータ設定側がエラーを返す場合も `stop` を閉じて処理 goroutine を終了させる
  ようにした。

## Caster によるテスト

### 1 回目: 合格

- `GOMAXPROCS=1 CGO_LDFLAGS=-L/lib go test ./runtime/pwnet-plugin-host -run TestPWN204ParameterSetDuringProcessingAllFormats -count=50 -timeout 240s`: 成功
- `GOMAXPROCS=1 CGO_LDFLAGS=-L/lib go test -race ./runtime/pwnet-plugin-host -run TestPWN204ParameterSetDuringProcessingAllFormats -count=20 -timeout 240s`: 成功
- `CGO_LDFLAGS=-L/lib go test ./runtime/pwnet-plugin-host -count=1 -timeout 180s`: 成功
- `CGO_LDFLAGS=-L/lib go test -race ./runtime/pwnet-plugin-host -count=1 -timeout 240s`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功
- `gofmt -l runtime/pwnet-plugin-host` / `git diff --check`: 出力なし
- 必須修正点なし。判定: 合格。

## 変更ファイル

- `runtime/pwnet-plugin-host/pwn204_test.go`
- `docs/logs/2026-12-28_016_pwn204-processing-test-flake.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
test(pluginhost): stabilize PWN-204 concurrent processing test

- wait until the processing goroutine completes at least one audio block before stopping
- wake the parameter goroutine when processing exits early with an error
- close the stop channel on parameter-loop errors to terminate the processing goroutine
- record Caster verification under GOMAXPROCS=1 and race stress runs
```
