# PWN-403 `pwnetctl` の既定 stderr 出力修正

- 日付: 2026-12-29
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-403 の回帰修正
- スコープ: `network/config`、`runtime/pwnetctl`、関連テストと `docs/`
- テスト担当: Caster（subagent）

## 目的

PWN-403 で `pwnetctl` が `-duration` 中の `event.param_changed` を常に stderr へ
出力していたため、既存 loopback の `TestPoCLoopbackAudioRoundTripAndCleanup` が
成功時に stderr が空であることを期待する契約と衝突した。CLAP `gain` は Ticks
パラメータ（`id:5`）の変更を処理ごとに発生させるため、正常終了でも stderr に
`param_changed` が出ていた。

## 修正内容

- `CtlConfig` に `LogParamChanges` を追加し、`pwnetctl` に
  `-log-param-changes`（既定 false）を追加した。
- `runtime/pwnetctl` は `-log-param-changes` が指定された場合だけ
  `event.param_changed` を stderr へ表示するようにした。既定ではイベントを
  破棄して成功時の stderr を空に保つ。
- PWN-403 のイベント表示テストを `-log-param-changes` 指定時で確認するよう更新し、
  フラグ未指定時にイベントが stderr へ出ないことを検証するテストを追加した。
- `docs/network/spec.md`、`docs/network/features.md` の `pwnetctl` イベント表示を
  opt-in の説明へ更新した。

## Caster によるテスト

### 1 回目: 合格

- `CGO_LDFLAGS=-L/lib go test ./network/config ./runtime/pwnetctl ./network/loopback -run 'TestPWN403|TestCtlFormatAndListParamsFlags|TestPoCLoopbackAudioRoundTripAndCleanup' -count=1 -timeout 180s` 成功
- `CGO_LDFLAGS=-L/lib go test ./... -count=1` 成功
- `CGO_LDFLAGS=-L/lib go test -race ./... -count=1` 成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` 成功
- `CGO_LDFLAGS=-L/lib go vet ./...`、`gofmt -l`、`git diff --check` 成功

必須修正点なし。判定: 合格。

## 変更ファイル

- `network/config/config.go`
- `network/config/parse.go`
- `network/config/config_test.go`
- `runtime/pwnetctl/main.go`
- `runtime/pwnetctl/pwn403_test.go`
- `docs/network/spec.md`
- `docs/network/features.md`
- `docs/logs/2026-12-29_007_pwn-403-param-change-stderr-fix.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
fix(pwnetctl): make param change logging opt-in

- add -log-param-changes and keep successful pwnetctl stderr empty by default
- test event logging only with the flag and silence without it
- update PWN-403 parameter event documentation and record verification log
```
