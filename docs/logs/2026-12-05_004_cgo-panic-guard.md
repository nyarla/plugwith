# cgo export の panic recover とラッパーのエラー値化

- 日付: 2026-12-05
- 対応項目: `docs/tasks/done/2026-12-27_001_current-tasks.md` X-21
- スコープ: `plugwith-vst2` / `plugwith-vst3` の cgo export と `lib/vst2` の host callback

## 目的

VST2 / VST3 ラッパーの cgo export から Go の panic が C 側へ抜けると、
cgo ランタイムがホストプロセス全体を終了させる。VST2 の process callback
だけにあった recovery を全 export へ広げ、panic をゼロ値（0 / false / nil）
とログへ変換する。

CLAP ラッパーは現行ツリーにない。`lib/clap` のホストコールバックは
`shim.c` の C 実装で、C から Go への export を持たないため対象外とした。
将来 CLAP ラッパーを追加する場合は同じ helper を使う。

## 変更内容

### `internal/panicguard`

- `panicguard.Value[T]` は callback の戻り値をそのまま返し、panic 時は
  export 名・panic 値・スタックトレースをレポートして `T` のゼロ値を返す。
- `panicguard.Void` は戻り値のない export 用。
- レポート関数自身が panic しても、それが cgo 境界へ抜けないようにした。
- 通常の return と panic を `completed` フラグで区別する。`GODEBUG=panicnil=1`
  では `recover()` が nil を返すが、その場合でもゼロ値へ変換し、
  スタックトレース付きのレポートを残す。

### `runtime/vst2plugin`

- `plugwithVST2Main`、`goVST2Dispatch`、`goVST2ProcessFloat` /
  `ProcessDouble`、`goVST2SetParameter` / `GetParameter` を `panicguard`
  経由にした。
- 回復ロジックを `dispatchWithRecovery`、`processFloatWithRecovery`、
  `processDoubleWithRecovery`、`setParameterWithRecovery`、
  `getParameterWithRecovery` に切り出した。cgo 型を含まないため、テストから
  cgo なしで呼べる。
- レポートは `Plugin.reportError` へ送る。logger が未設定の場合は
  stderr の既定 logger へフォールバックする。

### `runtime/vst3plugin`

- 40 個の `goVST3*` export を `bridgeValue` / `bridgeVoid` /
  `panicguard.Value` で包んだ。
- `bridgePanicReport` はブリッジの logger を捕捉する。panic 中に
  `bridgeRegistry` のロックを取り直さないため、回復処理がデッドロックしない。
- `goVST3ProcessFloat` / `ProcessDouble` は `b.mu.Unlock()` を `defer` に
  変更した。panic 時にブリッジの mutex が残らない。
- `goVST3CreateBridge` と `goVST3Description` はブリッジを持たないため、
  既定 logger を使う。

### `lib/vst2`

- `plugwithHostCallbackBridge` は従来も panic を 0 に変換していたが、
  `panicguard` と `log.Print` を使い、スタックトレースを残すようにした。

## テスト

- `internal/panicguard/panicguard_test.go`
  - 戻り値のゼロ値、スタックトレース、`panic(nil)`、nil レポータ、
    レポータ自身の panic、deferred code の実行。
- `runtime/vst2plugin/panic_test.go`
  - dispatch / set / get / process の panic 回復、ログ内容、mutex の解放、
    nil プラグイン、logger 未設定時の stderr フォールバック。
- `runtime/vst2plugin/export_guard_test.go`
  - `bridge.go` の全 `//export` が panic guard を呼ぶことを AST で検査する。
- `runtime/vst3plugin/panic_test.go`
  - `bridgeValue` / `bridgeVoid` のゼロ値、全 `Hosted` メソッド由来の
    panic 回復、`ProcessFloat` / `ProcessDouble` の mutex 解放、未知 ID・
    nil logger の扱い、同一ブリッジでの連続 panic、ブリッジの
    create / retain / release。
- `runtime/vst3plugin/export_guard_test.go`
  - 40 個の `//export` が `bridgeValue` / `bridgeVoid` / `panicguard` を
    呼ぶことを AST で検査する。
- `lib/vst2/export_guard_test.go`
  - `plugwithHostCallbackBridge` が `panicguard` を呼ぶことを検査する。

確認したコマンド:

```sh
CGO_LDFLAGS=-L/lib go test ./... -count=1
CGO_LDFLAGS=-L/lib go test -race ./internal/panicguard ./lib/vst2 ./runtime/vst2plugin ./runtime/vst3plugin
go build -buildmode=c-shared -o /tmp/plugwith-vst2.so ./cmd/plugwith-vst2
go build -buildmode=c-shared -o /tmp/plugwith-vst3.so ./cmd/plugwith-vst3
go vet ./...
gofmt -l .
```

## 残課題

- panic のレポートは毎回スタックトレースを含むため、同じ panic が
  オーディオスレッドで繰り返されるとログが増える。ホストを停止する仕組みは
  別途必要（CL-10 / V2-12 と同じ方向）。
- CLAP ラッパーを追加するときは、`clap_entry` とホストコールバックの
  Go export を `internal/panicguard` で包む必要がある。
