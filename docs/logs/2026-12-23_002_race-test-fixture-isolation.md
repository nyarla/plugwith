# `go test -race ./...` の VST2 フィクスチャ共有状態と nil デコード防御を修正

- 日付: 2026-12-23
- ブランチ: `network-poc-001`
- 対応項目: NET-001 検証のフォローアップ（`go test -race ./...` の失敗修正）
- スコープ: `lib/vst2/testdata/plugin.c`、`network/proto/message.go`、`network/proto/proto_test.go`

## 目的

`go test -race ./...` で失敗せず、テストの実行順序や反復実行にも影響されない
ようにする。調査中に `-count=2` および `-shuffle=on` で
`lib/vst2.TestPluginLifecycleAndMetadata` が `main calls = N, want 1` で失敗し、
出力に VST2 コールバックの panic ログが現れる再現があったため修正する。

あわせて `network/proto` の `Message.UnmarshalJSON` が nil レシーバで panic
しないよう防御し、回帰テストを追加する。

## 実装

- `lib/vst2/testdata/plugin.c`
  - パッケージ内で共有していた静的変数 `mainCalls` /
    `mainHostVersion` / `mainHostSampleRate` を `TestState` へ移し、
    プラグインインスタンスごとに保持するようにした。
  - `TestOpenWithKeepLoaded` がライブラリをマップしたままにすると、
    後続テストの VSTPluginMain 呼び出し回数が累積し、
    `TestPluginLifecycleAndMetadata` の期待値 1 と衝突していた。
  - インスタンスごとの状態にすることで、ロード回数・テスト順序・
    反復実行に依存せず `VSTPluginMain` の呼び出し回数とホスト情報を
    検証できるようにした。
- `network/proto/message.go`
  - `(*Message).UnmarshalJSON` で nil レシーバを `invalid_message` の
    構造化エラーとして返すようにした。
- `network/proto/proto_test.go`
  - `TestNilMessageJSONMethods` を追加し、nil レシーバの
    `UnmarshalJSON` / `MarshalJSON` が panic せず構造化エラーに
    なることを検証した。

## テスト

- Caster による独立検証: 合格（PASS）。
  - `gofmt -l /app/network/proto`、`git diff --check`、`go vet ./...` が成功。
  - `go test -race ./... -count=1` が `CGO_LDFLAGS` なし・`-L/lib` ありの
    双方で全パッケージ成功し、panic ログが出ないことを確認。
  - `go test -race ./lib/vst2 -count=5`、`-shuffle=1..5`、
    `-shuffle=on -count=5`、再現テストを直接 `-shuffle=on -count=10` で
    実行してすべて成功。
  - `go test -race ./... -count=2` が全パッケージ成功。
  - `go test ./network/proto -count=1 -race` が成功。
- 手元の事前確認でも `-count=5`、`-shuffle=on`、`network/proto` の
  race テストが成功。

## 動作

- VST2 テストフィクスチャはインスタンスごとに `VSTPluginMain` の
  呼び出し回数とホスト情報を保持し、テストの反復・順序変更でも
  期待どおりの値を返す。
- `network/proto` の nil レシーバに対する JSON 操作は panic せず
  `invalid_message` を返す。
- 既存のプラグイン・JACK・ラッパー動作への影響はない。

## 残スコープ

- 実 JACK サーバ・実 X11 サーバ・実 DAW での確認は未実施（既存タスクと同じ）。

## 変更ファイル

- `lib/vst2/testdata/plugin.c`
- `network/proto/message.go`
- `network/proto/proto_test.go`
- `docs/logs/2026-12-23_002_race-test-fixture-isolation.md`（本ファイル）

## コミット

本ログを含むコミット:

```
fix(vst2): isolate fixture main-call state per plugin instance

- move fixture mainCalls and main host info into per-instance TestState
- guard nil Message.UnmarshalJSON receivers and add regression tests
- verify race tests pass with repeated and shuffled execution
```
