# 内部 CLAP GUI のライフサイクル修正

- 日付: 2026-12-05
- ブランチ: `fix-safety-issues`
- 対応項目: `docs/tasks/done/2026-12-27_001_current-tasks.md` CL-06
- スコープ: `runtime/pluginhost` の内部 CLAP アダプタ、
  `format/clap` の GUI 公開 API、`lib/clap` のネイティブフィクスチャと
  回帰テスト
- コミット: このログを含むコミット
  （`fix(pluginhost): stabilize inner CLAP GUI lifecycle`）

## 目的

ラッパー（`plugwith-vst2` / `plugwith-vst3`）は、外側ホストから
`OpenEditor` / `CloseEditor` / `CheckEditorSize` / `EditorIdle` を呼ばれる。
CLAP の `clap.gui` は一部のコールバックを `create()` 後だけ許可し、
`destroy()` 後や `closed(was_destroyed=true)` 後には呼んではならない。

従来の `clapHosted` は次の点で仕様から外れていた。

- `CheckEditorSize` が GUI 未作成でも `adjust_size` を呼び得た。
- `closed(was_destroyed=true)` でも `editorOpen` を false にせず、
  `CloseEditor` / `Close` が destroy 済み GUI へ `hide` を呼び得た。
- `request_hide` / `request_show` を状態として扱っておらず、show 要求は
  `editorOpen` が true の間は実質処理されなかった。
- `CloseEditor` 後に旧 GUI 宛の要求が残り、直後の `OpenEditor` で作った
  新しい GUI に適用され得た。

これらは `clap: host-misbehaving`、プラグインの assert、GUI の誤表示、
クラッシュにつながる。本作業では内部 CLAP GUI の状態遷移を 1 つの状態機械
として整理し、create 前・destroy 後・`closed` の各条件を回帰テストで固定した。

## 方針

- `editorOpen`（create 済みで外側ホストの editor が開いている）と
  `editorShown`（`show()` 済みで可視）を分離する。
- `create` 前のサイズ問い合わせはキャッシュ値だけを返し、プラグインの
  `adjust_size` / `can_resize` / `get_size` / `set_size` を呼ばない。
- `closed(was_destroyed=true)` はプラグインが自らウィンドウを破棄済みなので、
  `hide` を呼ばず `destroy` だけで応答する。
  `was_destroyed=false` は表示中なら `hide` してから `destroy` する。
  未表示なら `hide` は不要なので省略する。
- `request_hide` / `request_show` は `EditorIdle` で内側プラグインの GUI に
  反映する。外側 VST2 / VST3 ホストのウィンドウを直接操作する API は両 ABI
  にないため、外側ホストへの可視性通知は行わない。
- `Close` / `CloseEditor`、`closed` の処理後、`OpenEditor` の create 直前に
  保留 GUI 要求を破棄し、旧 GUI の要求を新しい GUI に持ち越さない。
- show 失敗時の 50ms 後 retry は維持し、成功・失敗の両方をテストする。

## 変更内容

### `runtime/pluginhost/inner_clap.go`

- `editorShown` を追加し、`showEditorLocked` / `hideEditorLocked` /
  `retryShowLocked` / `finishEditorLocked` / `closeEditorLocked` を追加した。
- `CheckEditorSize` は不正なサイズを拒否し、`editorOpen=false` では
  `a.width` / `a.height` のキャッシュを返すようにした。
- `SetEditorSize` は create 前ならプラグインを呼ばず、非正のサイズは
  エラーにした。
- `OpenEditor` は既に open なら既存 GUI を show するだけにし、create 前に
  残存 GUI と保留要求を破棄する。`SetGUIParent` 失敗時は create した GUI を
  destroy して状態を残さない。
- `EditorIdle` は `closed` を最優先で処理し、`hide` → `show` → `resize` の
  順で要求を適用する。resize は `set_size` が成功した場合だけキャッシュと
  `SizeWindow` コールバックを更新する。editor が閉じている間は要求を破棄する。
- `Close` / `CloseEditor` は `editorShown` のときだけ `hide` し、その後
  `destroy` する。destroy 済み GUI には触れない。

### `format/clap/gui.go` / `format/clap/gui_test.go`

- `lib/clap.Instance.GUIIsCreated` を `format/clap` から公開した。
- `TestGUIEmbedded` で create 前 false、create 後 true、destroy 後 false を
  検証するようにした。

### `lib/clap/testdata/gain.c`

- GUI の `get_size` / `can_resize` / `adjust_size` / `set_size` をスレッド
  トレースへ追加した。
- `PWCLAP_GUI_CLOSED_ON_SHOW` を追加し、`show()` から
  `closed(was_destroyed)` を発火できるようにした。
- `PWCLAP_GUI_SHOW_FAIL_TIMES` を追加し、最初の N 回だけ `show()` を失敗
  させて retry 成功経路を作れるようにした。
- 既存の `PWCLAP_GUI_CLOSED_ON_HIDE` / `PWCLAP_GUI_CLOSED_DESTROYED` と
  組み合わせて、close 後の保留要求を再現できるようにした。

### `runtime/pluginhost/clap_gui_test.go`（新規）

次の回帰テストを追加した。

- `TestCLAPHostedEditorQueriesBeforeCreateUseCache`
  - create 前の `CheckEditorSize` / `EditorRect` / `EditorCanResize` /
    `SetEditorSize` が GUI コールバックを呼ばないこと。
- `TestCLAPHostedEditorSizeAndHideShowRequests`
  - create 後の resize、hide 要求、show 要求、`SizeWindow` 通知、
    `AdjustGUISize`、`SetEditorSize`、CloseEditor の順序。
- `TestCLAPHostedEditorClosedByPlugin`
  - `closed(was_destroyed=true)` は hide なしで destroy、
    `false` は hide → destroy になること。
  - closed 後のサイズ問い合わせがキャッシュだけを返し、`EditorIdle` の
    繰り返しでプラグインコールバックが増えないこと。
  - closed 後に再 `OpenEditor` できること。
- `TestCLAPHostedEditorShowRetry`
  - show が常に失敗する場合と、初回だけ失敗して retry で成功する場合。
- `TestCLAPHostedEditorReopenDiscardsClosedRequests`
  - `CloseEditor` 時に発生した `closed` を破棄し、再 `OpenEditor` した
    GUI が旧ウィンドウの要求で壊れないこと。
- `TestCLAPHostedEditorReopenWhileOpenReshows`
  - 既に open で非表示のとき、再 `OpenEditor` が create せず show だけを
    行うこと。
- `TestCLAPHostedEditorHideAndShowInOneIdle`
  - 同じ `EditorIdle` に hide と show が載る場合、hide → show の順で
    最終的に表示されること。
- `TestCLAPHostedEditorWithoutGUI`
  - `clap.gui` を持たないプラグインで `OpenEditor` が失敗し、状態が
    残らないこと。
- `TestCLAPHostedEditorAttachFailureRecovers`
  - `SetGUIParent` 失敗後に GUI を destroy し、次の `OpenEditor` が成功
    すること。
- `TestCLAPHostedEditorCloseWhileHiddenSkipsHide`
  - 非表示状態からの `Close` が余分な `hide` を呼ばないこと。
- `TestCLAPHostedEditorCloseWhileOpenHidesThenDestroys`
  - 表示中の `Close` が hide → destroy の順で終わり、最後にプラグインの
    `destroy` が走ること。

### `runtime/pluginhost/mainthread_native_test.go`

- `buildTracedCLAPFixture` を可変長の追加コンパイルフラグを受け取れるように
  した。既存呼び出しは変更なしで互換。

### `docs/tasks/done/2026-12-27_001_current-tasks.md`

- CL-06 のチェックボックスと優先順位を完了にした。
- 3.4 の完了済みに、状態機械・`closed` の分岐・保留要求の破棄・外側ホストへ
  可視性通知をしない理由を追記した。
- 3.1 の CL-06 を「対応済み」にし、対応案の外側ホストに関する記述を現状に
  合わせた。

## テスト

実行したコマンド:

```console
CGO_LDFLAGS=-L/lib go test ./... -count=1
CGO_LDFLAGS=-L/lib go test ./runtime/pluginhost \
  -run 'TestCLAPHostedEditor' -count=1 -v
go test -race ./runtime/pluginhost ./format/clap ./lib/clap -count=1
gofmt -l runtime/pluginhost/inner_clap.go \
  runtime/pluginhost/clap_gui_test.go \
  runtime/pluginhost/mainthread_native_test.go \
  format/clap/gui.go format/clap/gui_test.go
go vet ./...
CGO_LDFLAGS=-L/lib go test ./runtime/pluginhost \
  -run 'TestCLAPHostedEditor' -count=5
```

結果:

- `go test ./... -count=1` は全 15 テストパッケージが成功。
- CL-06 の新規テストは 11 本体 + 4 サブテストがすべて成功。
- `-race` は `runtime/pluginhost` / `format/clap` / `lib/clap` の
  3 パッケージが成功し、データレース報告なし。
- `gofmt -l` は出力なし、`go vet ./...` も指摘なし。
- `-count=5`、`-race -shuffle=on` でもフレークなし。

### Caster による独立検証

subagent Caster に 3 回の読み取り専用検証を委譲し、いずれも **合格** を
得た。Caster は `/app` を変更せず、必要に応じて `/tmp` の複製で変異テストを
行った。

1 回目:

- 全パッケージ、CL-06 個別テスト、`-race`、`gofmt`、`go vet` が成功。
- 非ブロッキング指摘として、`CloseEditor` → `OpenEditor` 間の保留 GUI 要求、
  show retry 成功経路の未テスト、既 open の再 `OpenEditor` の未テスト、
  GUI 非対応プラグインのテスト不足が挙がった。

1 回目の指摘を受けて、次を追加した。

- `closeEditorLocked` / `finishEditorLocked` / `OpenEditor` で保留 GUI 要求を
  破棄。
- `PWCLAP_GUI_SHOW_FAIL_TIMES` と retry 成功のテスト。
- 再 `OpenEditor`、hide + show 同時要求、GUI 非対応プラグインのテスト。

2 回目:

- 追加したテストが変異テストで実際に回帰を検出することを確認。
- 非ブロッキング指摘として、`OpenEditor` create 直前の要求破棄、docs の
  記述精度、非表示 `Close` の明示テストが挙がった。

2 回目の指摘を受けて、次を追加した。

- `OpenEditor` create 直前の `TakeGUIRequests`。
- `TestCLAPHostedEditorCloseWhileHiddenSkipsHide`。
- closed 後の `EditorIdle` を 3 回繰り返す検証。
- docs の外側ホスト可視性に関する記述修正。

3 回目（最終）:

- 全パッケージ、CL-06 11 テスト + 4 サブテスト、`-race`、`gofmt`、
  `go vet -a`、`-count=5`、`-race -shuffle=on` がすべて成功。
- 変異テストで、非表示 `Close` の余分な hide、closed 後の `EditorIdle`、
  `was_destroyed` の分岐、Close 後の要求破棄が回帰テストで検出されることを
  確認。
- 判定は **合格**。ブロッキングな変更要求はなかった。

## 既知の制限

- 実 X11 サーバ上のウィンドウ map / unmap / 描画は未検証。テストは偽の
  X11 window ID を使ったロジック検証に留まる。
- VST2 / VST3 ラッパーを実 DAW にロードしてのエンドツーエンド GUI 検証は
  未実施。`mainThreadHosted` のディスパッチは既存の CLAP メインスレッド
  テストで担保している。
- 外側 VST2 / VST3 ホストのウィンドウ可視性は操作しない。両 ABI に該当
  API がないため、`request_hide` / `request_show` は内側 CLAP GUI にだけ
  反映する。
- `closed(was_destroyed=false)` かつ未表示の場合に `hide` を省略する分岐は、
  現行フィクスチャでは直接再現しにくいため専用テストがない。表示中の
  `false` 分岐は `TestCLAPHostedEditorClosedByPlugin` で検証している。
- `OpenEditor` の `GUIIsCreated()` 防御分岐は通常の状態遷移では到達しない。
  失敗した attach などで状態機械の不変条件が破れた場合の防御として残した。
- `clapHosted` は `a.mu` を保持したまま `callbacks.SizeWindow` を呼ぶ。
  VST2 の `audioMaster` が外側ホストへ同期コールバックするため、外側ホストが
  再入するとデッドロックし得る。これは CL-06 以前からの既存経路で、今回の
  差分では新規に生じていない。

## 参照

- `runtime/pluginhost/inner_clap.go`
- `runtime/pluginhost/clap_gui_test.go`
- `runtime/pluginhost/mainthread_native_test.go`
- `format/clap/gui.go`
- `format/clap/gui_test.go`
- `lib/clap/testdata/gain.c`
- `docs/tasks/done/2026-12-27_001_current-tasks.md`
