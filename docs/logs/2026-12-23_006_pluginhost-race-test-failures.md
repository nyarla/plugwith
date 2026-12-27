# `go test -race ./...` の pluginhost 停止処理とパラメータキャッシュテストを修正

- 日付: 2026-12-23
- ブランチ: `fix-failed-tests`
- 対応項目: `go test -race ./...` 失敗修正
- スコープ: `runtime/pluginhost/inner_clap.go`、
  `runtime/pluginhost/mainthread_param_cache_test.go`

## 目的

`CGO_LDFLAGS=-L/lib go test -race ./... -count=1` で `runtime/pluginhost` の
2 テストが失敗するため修正する。

- `TestMainThreadHostedDeferredRingReportsLatestValue`:
  periodic main-thread service が `EditorIdle` を呼ぶため、テスト用ホストの
  `EditorIdle` がパラメータ値を `0.9` に上書きし、deferred ring の最新値へ
  収束する前に観測値が変わっていた。
- `TestCLAPHostedSuspendStopsOnTheProcessThread`:
  periodic service が先にプラグインの restart request を処理し、
  `reconfigureLocked` が audio thread の process callback を待たずに
  `RunOnAudioThread` のフォールバックスレッドで `stop_processing` を
  実行していた。その後 `Suspend` はすでに processing が止まっている状態を
  受け取り、process スレッド上の `stop_processing` を検証できなかった。

## 実装

- `runtime/pluginhost/inner_clap.go`
  - `Suspend` にあった audio thread の停止待ち合わせを `stopAudioLocked` へ
    切り出した。
  - `stopAudioLocked` は `a.mu` を保持したまま `Handshake.Begin` で
    `stop_processing` を要求し、待機中だけ `a.mu` を解放して process callback
    が `stop_processing` を実行できるようにする。タイムアウト後は従来どおり
    audio-thread 印を付けた専用 OS スレッドで補完し、`a.mu` を保持した状態で
    戻る。
  - `reconfigureLocked` も `stopProcessingLocked` を直接呼ばず
    `stopAudioLocked` を使うようにし、restart request の処理でも active
    中の audio thread に `stop_processing` を先に実行させるようにした。
- `runtime/pluginhost/mainthread_param_cache_test.go`
  - `cacheTestHosted.EditorIdle` のパラメータ更新を `mutateOnIdle` が真の
    ときだけ行うようにした。
  - `TestMainThreadHostedRefreshesCachedParameterValues` の明示的な
    `EditorIdle` 検証直前にだけ `mutateOnIdle` を有効化し、periodic service
    が他のキャッシュテストの値や deferred ring の収束検証を上書きしない
    ようにした。

## テスト

- `CGO_LDFLAGS=-L/lib go test -race ./runtime/pluginhost -run 'TestMainThreadHostedDeferredRingReportsLatestValue|TestCLAPHostedSuspendStopsOnTheProcessThread' -count=30`: 成功
- `CGO_LDFLAGS=-L/lib go test -race ./runtime/pluginhost -count=3`: 成功
- `CGO_LDFLAGS=-L/lib go test -race ./... -count=1`: 全パッケージ成功
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功

## 動作

- periodic main-thread service がプラグインの restart request を処理する
  場合でも、処理中の audio thread がいる間は process callback に
  `stop_processing` を実行させてから deactivate / activate する。process
  callback が来ない場合だけ従来どおり専用スレッドで補完する。
- `clapHosted.Suspend` の停止処理は従来どおり process callback 優先で、
  `reconfigureLocked` と共通の待ち合わせを使う。
- パラメータキャッシュテストの fake host は明示的に有効化したときだけ
  `EditorIdle` で値を変更し、periodic service と競合しない。

## 残スコープ

- 実 JACK サーバ・実 X11 サーバ・実 DAW での結合確認は未実施（既存タスクと
  同じ）。

## 変更ファイル

- `runtime/pluginhost/inner_clap.go`
- `runtime/pluginhost/mainthread_param_cache_test.go`
- `docs/logs/2026-12-23_006_pluginhost-race-test-failures.md`（本ファイル）

## コミット

本ログを含むコミット:

```
fix(pluginhost): stabilize CLAP suspend and cache tests under race

- share the CLAP audio-thread stop handshake between Suspend and reconfigure
- make the cache test fixture mutate values only for the explicit EditorIdle check
- add the work log
```
