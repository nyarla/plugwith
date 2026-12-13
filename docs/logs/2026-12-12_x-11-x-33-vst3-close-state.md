# X-11 + X-33 VST3 ラッパーの Close 状態と lib/vst3.SetState の失敗時 pending

- 日付: 2026-12-12
- ブランチ: `tasks-p0`
- 対応項目: `docs/current-tasks.md` X-11 / X-33
- スコープ: `runtime/vst3plugin`、`lib/vst3`、`runtime/pluginhost`、
  `runtime/vst2plugin`、`README.md`、`docs/current-tasks.md`

## 目的

X-11 は、VST3 ラッパーの `Bridge.Close` が `closed` を設定しないため、
close 直前に参照を取得した export が `ensureHostLocked` から内部プラグインを
再生成し得る問題と、残っていたデッドコードの整理。X-33 は、
`lib/vst3.SetState` が component / controller の復元に失敗したとき、復元前の
保留オートメーションを残し、次の process で component と controller state が
食い違う問題。

調査時点では次の状態だった。

- `Bridge.Close` は `closed` を true にしなかった。`closed` を読むガードは
  一部のメソッドにしかなく、`ensureHostLocked` は閉じたブリッジからでも
  `pluginhost.Open` / template host の採用を行えた。
- `Bridge` の `initialized` は `Initialize` で設定されるだけで読まれなかった。
- `runtime/pluginhost.ProbeDescription` と `selectVST3Info` / `selectCLAPInfo`
  は呼び出し元がなく、`CopyASCII` も未使用だった。
- `runtime/vst2plugin` の `versionNumber` / `vst2Category` / `debugf` は
  VST3 側の `pluginhost` 実装と重複した未使用コードだった。
- `runtime/vst2plugin/vst2defs.go` の `hostIOChanged` はテストだけが参照した。
- `lib/vst3.SetState` は成功経路でだけ `ClearPendingParameters()` を呼び、
  失敗時は保留値を残していた。`format/vst3.SetState` は `defer` で回避済み
  だったが、`lib/vst3` を直接使う経路には同じ罠が残っていた。

## 実装

### `runtime/vst3plugin/bridge.go`

- `Bridge.closed` を `atomic.Bool` にした。`Close` は `closed.Swap(true)` で
  冪等にし、以降の `ensureHostLocked` はホストを再生成しない。
- `Close` で次を破棄する。
  - automation / control の編集キュー
  - `lastEvents` / `lastParamChanges`
  - 保留中の editor resize
  - editor / active 状態（`host == nil` の早期 return 経路も含む）
- `bridgeValue` / `bridgeVoid`、`retainBridge`、`takeEditorResize`、
  output parameter changes、`takeAutomateEvent` / `takeControlEvent` を
  closed bridge で拒否するようにした。
- `queueAutomationEdit` / `queueControlEdit` / `queueResize` は closed 後の
  late callback を捨てる。closed 判定とキューロックの間の窓は、take / export
  側の closed ガードで観測不能になる旨をコメントに残した。
- `Bridge.initialized` と代入を削除した。

### デッドコード整理

- `runtime/pluginhost` から `ProbeDescription`、`selectVST3Info`、
  `selectCLAPInfo`、`CopyASCII` を削除した。
- `runtime/vst2plugin` から `versionNumber`、`vst2Category`、`debugf` を
  削除した。`copyASCII`、`uniqueIDFor`、`maxInt`、`fnv32` は現役のため残した。
- `runtime/vst2plugin/vst2defs.go` の `hostIOChanged` と、それだけを参照して
  いた `vst2defs_test.go` の行を削除した。上流一致テスト自体は残した。
- README の `runtime/pluginhost` API 説明を `Open` + `Describe` に更新した。

### `lib/vst3/state.go`

- `Instance.SetState` の冒頭で `defer i.ClearPendingParameters()` を実行する。
  component / controller のどちらの復元が失敗しても、復元前の保留値を破棄する。
- 成功経路に残っていた重複 `ClearPendingParameters()` を削除し、`defer` 一本に
  整理した。controller がない early return も同じ経路でクリアされる。
- `SetComponentState` / `SetControllerState`（half setter）は従来どおり保留を
  消さない。`format/vst3.SetState` の `defer` はそのまま維持する。

### テスト

- `runtime/vst3plugin/close_test.go`（新規）
  - `TestBridgeCloseMarksClosedAndRejectsExports`: Close の冪等性、host の
    1 回だけの解放、キュー / output events / 保留 resize の破棄、late callback
    拒否、Close 後の全 export / Bridge メソッド拒否、ホスト再生成なし。
  - `TestBridgeCloseResetsStateWithoutHost`: `host == nil` 経路で `active` /
    `editorOpen` が false になること。
  - `TestBridgeValueRejectsClosedBridge`: `bridgeValue` / `bridgeVoid` /
    `retainBridge` が closed bridge を拒否すること。
- `lib/vst3/clear_test.go`
  - `TestSetStateFailureClearsPendingParameters`: component 失敗 / controller
    失敗の両方で pending 0.9 が process に適用されず、入力 2 が初期 gain 0.5
    で 1 になること。
  - `TestHalfSettersKeepPendingParameters`: `SetComponentState` /
    `SetControllerState` が pending を保持し、入力 2 が 1.8 になること。
- `runtime/vst3plugin/panic_test.go`: `TakeEditorResize` のテストを実経路の
  `takeEditorResize` に変更し、open かつ pending resize ありの正常系をカバー。
- `runtime/vst3plugin/state_selection_test.go`: `closed` の直接代入を
  `closed.Store(true)` に更新。

### ドキュメント

- `docs/current-tasks.md`
  - X-11 / X-33 を全箇所 `[x]` にし、P0 の項目から外して番号を繰り上げた。
  - 解決済み課題に X-11 / X-33 の実装・検証を追加した。
  - X-10 / X-12 / X-25 / CL-18 / T-02 から、削除済み API や重複実装を前提に
    した古い記述を除いた。
- `README.md`: `ProbeDescription` の記述を削除し、`Open` + `Describe` にした。

## 検証

- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 全パッケージ成功。
- `CGO_LDFLAGS=-L/lib go test -race ./runtime/vst3plugin ./lib/vst3 ./runtime/pluginhost ./runtime/vst2plugin -count=1`:
  成功。
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功。
- `gofmt -l .`: 出力なし。
- `CGO_LDFLAGS=-L/lib go build -buildmode=c-shared -o /tmp/plugwith-vst2.so ./cmd/plugwith-vst2` /
  `.../plugwith-vst3.so ./cmd/plugwith-vst3`: 成功。
- Caster による独立検証:
  - 1 回目: 合格。変異テストで `closed` 未設定、`ensureHostLocked` のガード、
    retain、キュー破棄、`defer ClearPendingParameters` の検出力を確認。重複
    `ClearPendingParameters`、テストメッセージ、half setter の固定、 resize
    直接アサートを非ブロッカーとして指摘。
  - 2 回目: 合格。重複削除、half setter テスト、pending resize アサート、
    `debugf` 削除、docs 更新を確認。`host == nil` の active/editorOpen、
    `takeEditorResize` 正常系のカバレッジを非ブロッカーとして指摘。
  - 3 回目: 合格。追加テストとコメントを確認し、ブロッカーなし。`takeEditorResize`
    は関数カバレッジ 100%、`Close` は host の成功経路を確認。
- 追加の非ブロッカー所見（未対応）:
  - `Close` の `b.host.Close()` がエラーを返す分岐は未カバー。
  - `Close` と export / late callback の競合窓そのものを決定的に再現するテストは
    ない。atomic 化と take / export 側ガードで観測不能にしている。
  - `takeResize` は `takeEditorResize` からのみ呼ばれるヘルパになった。

## 残スコープ

- 実 JACK サーバ / 実 DAW での VST3 ラッパーの close / state 復元は未検証。
- X-15 / X-16 / V3-12 の state / ParamID 安定性、V3-11 / CL-15 / CL-19 の
  restart / rescan は引き続き未解決。
- X-25 の `pluginhost.vst2Category` の default、CL-18 の CLAP ID の
  大小文字は未修正（ドキュメントに未解決として残した）。
