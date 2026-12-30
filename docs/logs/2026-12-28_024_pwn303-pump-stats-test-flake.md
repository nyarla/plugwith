# PWN-303 ポンプ統計テストの `-race` フレーク修正

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対象: `runtime/pwnet-plugin-host/pwn303_test.go`
- テスト担当: Caster（subagent）

## 原因

`go test -race ./...` で `TestPWN303SendErrorsDoNotStopPump` が
`processed=3 send-errors=1 output=1`（期待 `output=2`）で失敗することがあった。

`processBlockWithMIDI` はプラグイン処理後に `Processed` を加算し、その後に
エンコードと送信を行って成功時は `OutputPackets`、失敗時は `SendErrors` を
加算する。一方テストは送信フックがキャプチャチャネルへ送信した時点、または
`Processed >= 3` になった時点で統計をスナップショットしていたため、フック復帰後
の `OutputPackets` 更新前に読む競合があった。`-race` や負荷の高い実行では
この間隔が広がり失敗する。

`TestPWN303ContinuousPumpClockOutputAndSilence` も最終パケットのキャプチャ後に
同様に統計を即時参照しており、同じ同期不備があった。

## 修正内容

- `pwn303WaitStats` ヘルパーを追加し、対象テストが最終期待値
  （`Processed` / `OutputPackets` / `Lost` / `Accepted` / `SendErrors`）を
  満たすまで統計を待ってから検証するようにした。
- `TestPWN303SendErrorsDoNotStopPump` は `Processed >= 3 && SendErrors >= 1 &&
  OutputPackets >= 2` を待ってから厳密な期待値を検証する。
- `TestPWN303ContinuousPumpClockOutputAndSilence` は `Processed >= 3 &&
  OutputPackets >= 3 && Lost >= 2 && Accepted >= 1` を待ってから検証する。
- 実装側の処理・統計更新順序は変更していない。

## Caster によるテスト

### 1 回目: 合格

- `CGO_LDFLAGS=-L/lib go test -race ./runtime/pwnet-plugin-host -run 'TestPWN303(ContinuousPumpClockOutputAndSilence|SendErrorsDoNotStopPump)$' -count=300 -timeout 300s`: 成功
- `CGO_LDFLAGS=-L/lib go test -race ./runtime/pwnet-plugin-host -count=10 -timeout 300s`: 成功
- `CGO_LDFLAGS=-L/lib go test -race ./... -count=1 -timeout 300s`: 全パッケージ成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1 -timeout 300s`: 全パッケージ成功
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功
- `gofmt -l runtime network` / `git diff --check`: 出力なし
- 必須修正点なし。判定: 合格。

## 変更ファイル

- `runtime/pwnet-plugin-host/pwn303_test.go`
- `docs/logs/2026-12-28_024_pwn303-pump-stats-test-flake.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
test(pluginhost): stabilize PWN-303 pump statistics tests

- wait for final Processed, OutputPackets, SendErrors, Lost and Accepted statistics before asserting
- cover both the send-error continuation test and the continuous pump test against hook/stat update ordering
- record repeated -race and full-suite verification results
```
