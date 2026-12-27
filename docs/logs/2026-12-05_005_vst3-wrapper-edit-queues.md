# VST3 ラッパーの編集キューを用途別に分離

- 日付: 2026-12-05
- ブランチ: `fix-safety-issues`
- 対応項目: `docs/tasks/done/2026-12-27_001_current-tasks.md` V2-11
- スコープ: `runtime/vst3plugin` の Go bridge と C++ shim

## 目的

VST3 ラッパーは、内部プラグインが上げる `Automate` / `BeginEdit` /
`EndEdit` / `UpdateDisplay` を 1 本のキューへ入れていた。このキューを
`Component::process`（オーディオスレッド）と `Controller::flushEdits`
（エディタ idle）の両方が取り出すため、次の問題があった。

- `process` が先に取り出すと `beginEdit` / `endEdit` / `updateDisplay` は
  `kind != 1` として捨てられる。
- `Automate` が output parameter changes として出るか、controller の
  `performEdit` として出るかがタイミング次第になる。
- `takeEdit` は先頭を取り出すたびに残りを `copy` するため、編集が多いと
  O(n²) になる。
- `outputParameterChanges` が NULL の process でもキューを空にして
  イベントを捨てていた。

V2-11 の対応方針は、編集イベントを発生源・用途別に分け、少なくとも
gesture を捨てず、どちらか一方の consumer に固定すること。

## 変更内容

### `runtime/vst3plugin/edits.go`

- 容量 4096 件の固定長リングバッファ `editQueue` を追加した。
  `push` / `pop` は head と count だけを更新する O(1) 実装で、pop は
  取り出したスロットをゼロ値に戻す。
- キューが満杯のときは、既存のイベントを残して新規イベントだけを捨てる。
  未読の `beginEdit` を上書きすると、controller がまだホストへ渡していない
  gesture が失われるため。破棄数は `stats()` で取得でき、Bridge はキュー
  ごとに最初の破棄だけをログへ出す。
- `reset()` は保留イベントと破棄数を消す。`Bridge.Close` と、照合に通り
  パラメータと内部 chunk の適用に成功した `SetState` の末尾で呼ぶ。拒否
  された state や `SetChunk` が失敗した state は保留イベントを保持する。

### `runtime/vst3plugin/edits.go` / `bridge.go`

- `Bridge` のキューを 2 本に分けた。
  - `automationEdits`: `Automate` 専用。`Component::process` が
    `goVST3TakeAutomateEvent` で消費し、`outputParameterChanges` へ積む。
    エディタがなく controller の flush timer が動かない場合でも、音声
    ブロックがあれば必ずホストへ届く経路を維持する。
  - `controlEdits`: `BeginEdit` / `EndEdit` / `UpdateDisplay` 専用。
    `Controller::flushEdits` が `goVST3TakeControlEvent` で消費し、
    `IComponentHandler::beginEdit` / `endEdit` /
    `restartComponent(kParamValuesChanged)` を呼ぶ。
- consumer は互いのキューを触らないため、`process` が gesture を奪う経路が
  なくなった。controller は automation を `performEdit` として二重に
  通知しない。
- resize 用の mutex は編集キューと無関係なので `resizeMu` に改名した。

### `runtime/vst3plugin/shim.cpp`

- `Component::flushParameterEdits` は `goVST3TakeAutomateEvent` だけを
  呼ぶ。`outputParameterChanges` が NULL のときはキューを消費せずに戻る。
- `Controller::flushEdits` は `goVST3TakeControlEvent` だけを呼ぶ。
  automation を control キューから読む `case 1` は削除した。
- 旧 `goVST3TakeEditEvent` を `goVST3TakeAutomateEvent` と
  `goVST3TakeControlEvent` に置き換えた。export 数は 40 から 41 になる。

## 回帰テスト

- `runtime/vst3plugin/edits_test.go`
  - リングバッファの FIFO、head の wrap、部分的に wrap した状態での順序。
  - 容量超過時に既存イベントを保持し、新規だけを拒否すること。
  - 複数 producer と consumer の並行実行（`-race` 用）。
  - `Bridge` のコールバックが automation と control を別キューへ入れること。
  - process 側の consumer が gesture を奪わないこと、controller 側の
    consumer が automation を読まないこと。
  - process を繰り返しても `beginEdit` / `endEdit` が残ること。
  - キューごとの overflow ログが 1 回だけで、片方の overflow がもう片方の
    イベントを壊さないこと。
  - `Close` / `SetState` の後始末と、拒否された `SetState` が保留イベントを
    保持すること。
- `runtime/vst3plugin/edits_integration_test.go`
  - c-shared の `plugwith-vst3.so` を `lib/vst3` でロードする。
  - `runtime/vst3plugin/testdata/edit_events.c` は、process ごとに
    `audioMasterBeginEdit` / `audioMasterAutomate` /
    `audioMasterEndEdit` / `audioMasterUpdateDisplay` を出す VST2 プラグイン。
  - `OutputParameterChanges` が automate 1 件だけを返し、
    `TakeParameterChanges`（controller の performEdit）が空であることを
    5 ブロックと 128 ブロックで確認する。
  - このテストは component / process 経路のみを対象とする。gesture の
    controller 配信はエディタ attach が必要なため、キュー分離を直接検証する
    `edits_test.go` で担保する。旧実装でも output changes の観測値は同じに
    なるので、このテスト単体を gesture 消費の回帰テストとはみなさない。
- `runtime/vst3plugin/panic_test.go` / `export_guard_test.go`
  - 新しい export も panic guard を通ること、export 数が 41 であること。

## 確認

- `CGO_LDFLAGS=-L/lib go test ./runtime/vst3plugin -count=1`
- `go test -race ./runtime/vst3plugin -short -count=1`
- `go test ./... -short -count=1`
