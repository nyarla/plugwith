# ラッパー内部 VST3 / CLAP のメインスレッド固定

- 日付: 2026-12-05
- ブランチ: `fix-safety-issues`
- 対応項目: `docs/tasks/done/2026-12-27_001_current-tasks.md` X-17
- スコープ: `runtime/pluginhost` / `runtime/vst2plugin` /
  `runtime/vst3plugin` の内部 VST3 / CLAP ライフサイクルとスレッド契約
- コミット:
  - `d14db78` `fix(pluginhost): pin inner VST3 and CLAP plugins to one main thread`
  - `d7364e7` `test(pluginhost): verify every Hosted method uses the main thread`

## 目的

ラッパー（`plugwith-vst2` / `plugwith-vst3`）は DAW の cgo コールバックから
内部プラグインを操作する。Go の goroutine は OS スレッドに固定されないため、
`clap.Open` / `vst3host.Open` とその後の `Activate` / `OnMainThread` / timer /
`Close` が別々の OS スレッドで実行され得た。

CLAP の `clap.thread-check` は `pw_host_new` 時に記録した `pthread_self()` と
比較する。VST3 も component / controller / GUI のメインスレッド契約を持つ。
この契約が破れると、`clap: host-misbehaving` / `plugin-misbehaving`、UI
フリーズ、プラグイン内部 assert、クラッシュにつながる。

今回の目的は、内部 VST3 / CLAP のインスタンス生成から破棄までを 1 本の OS
スレッドに固定すること。オーディオ処理は従来どおりホストのオーディオスレッド
に残す。

## 方針

- ラッパーは外側ホストのメインスレッドを借用できない。外側ホストは cgo
  エクスポートを任意の OS スレッドから呼ぶため、専用の OS スレッドを用意する。
- プロセス共有のメインスレッド実行器を 1 本だけ起動し、`runtime.LockOSThread`
  で固定する。
- 内部 VST3 / CLAP の非オーディオ `Hosted` 呼び出しはすべて実行器へ
  ディスパッチする。`ProcessFloat` / `ProcessDouble` だけは呼び出し元の
  オーディオスレッドで直接実行する。
- factory probe の template インスタンス、複数インスタンス、VST3 と CLAP の
  混在も同じメインスレッドを見る。
- 実行器自身からの再入は同じスレッド上で inline 実行し、キューによる
  セルフデッドロックを避ける。
- タスクの panic は実行器の境界で捕捉し、呼び出し元へエラーを返して実行器は
  継続する。

## 変更内容

### `runtime/pluginhost/mainthread.go`（新規）

- `mainThread` は `runtime.LockOSThread` した goroutine とタスクチャネルを
  持つ。`startMainThread` はスレッド固定が完了してから戻る。
- `run` は呼び出し元 OS スレッド ID を `syscall.Gettid()` と比較し、実行器
  自身からの呼び出しなら inline 実行する。それ以外はタスクを送り、完了を待つ。
- `executeMainThreadTask` は `recover` で panic を捕捉し、スタック付きの
  エラーへ変換する。
- `shutdown` はテスト用。停止後は `errMainThreadStopped` を返し、タスクを
  実行しない。
- `sharedMainThread` は `sync.OnceValue` によるプロセス共有インスタンス。
- `mainThreadHosted` は `Hosted` を包み、`Describe`、パラメータ、state、
  サンプルレート / ブロックサイズ、activate / deactivate、GUI、idle、
  `Close` を実行器へディスパッチする。
- `ProcessFloat` / `ProcessDouble` は意図的に素通しする。
- ディスパッチ失敗のログは同一メッセージを 1000 回まで抑制する。

### `runtime/pluginhost/threadid_linux.go` / `threadid_other.go`（新規）

- Linux は `syscall.Gettid()` で実行器の OS スレッドを識別する。
- 非 Linux は 0 を返し、inline 再入検出を無効化する。ラッパーと内部プラグイン
  の実機対応は現状 Linux のみ。

### `runtime/pluginhost/inner_clap.go` / `inner_vst3.go`

- `openCLAPHosted` / `openVST3Hosted` の戻り値を `Hosted` に変更した。
- `clap.Open` / `vst3host.Open` 自体を `main.run` の中で実行する。
- オープン後の `Hosted` を `newMainThreadHosted` で包み、以降の操作を同じ
  スレッドへ固定する。
- オープン処理本体は `newCLAPHosted` / `newVST3Hosted` に分離した。
- VST2 内部プラグインはメインスレッド契約がないため、従来どおり直接呼ぶ。

### `runtime/pluginhost/pluginhost.go`

- パッケージ doc にスレッドモデルを追記した。外側ホストのスレッドを借用
  できない理由、プロセス共有メインスレッド、オーディオ処理の例外を明記した。

### テスト用フィクスチャ

- `lib/clap/testdata/gain.c`
  - `PWCLAP_THREAD_TRACE`（既定 0）を追加。
  - `create` / `init` / `activate` / `deactivate` / `destroy` /
    `start_processing` / `stop_processing` / `process` / `main_thread` /
    `timer` / GUI コールバックの実行スレッドと `clap.thread-check` の結果を
    ファイルへ追記する。
- `format/vst3/testdata/minimal.cpp`
  - `PW_VST3_THREAD_TRACE`（既定 0）を追加。
  - component / controller の initialize / terminate、setActive、
    setupProcessing、setProcessing、process、createView、view の attached /
    removed をファイルへ追記する。
- どちらもテスト時だけ有効で、通常のフィクスチャビルドには影響しない。

### ドキュメント

- `docs/tasks/done/2026-12-27_001_current-tasks.md`
  - X-17 のチェックボックス（2.1、2.3.4、2.3.5、2.4.4、2.4.5）を完了にした。
  - 1.2 のサポート表、1.4 のスレッドモデル、1.6 の優先順位、3.3 の X-17、
    3.4 の完了済み、3.5 の実装順序を現状に合わせた。
  - 回帰テストの一覧を追記した。
- `README.md`
  - ラッパーの内部 VST3 / CLAP が専用メインスレッド 1 本に固定されること、
    オーディオ処理だけは外側ホストのオーディオスレッドで行うことを追記した。
  - 専用スレッドが DAW の GUI スレッドとは別であること、内部 VST3 / CLAP
    からの `audioMaster` 相当コールバックも専用スレッドから発行されることを
    追記した。
  - `runtime/pluginhost` の構成説明に `mainThreadHosted` を追加した。

## テスト

追加したテスト:

- `runtime/pluginhost/mainthread_test.go`
  - `TestMainThreadRunsOnOneOSThread`: 32 タスクが同じ OS スレッドで実行され、
    実行器の tid と一致すること。
  - `TestMainThreadSerializesConcurrentRuns`: 4 goroutine × 16 タスクで
    同時実行数が 1、実行スレッドが 1 本であること。
  - `TestMainThreadRecoversPanicAndKeepsRunning`: panic がエラーになり、
    実行器が継続すること。
  - `TestMainThreadNestedRunExecutesInline`: 実行器自身からの再入が
    deadlock せず、同じスレッドで順序どおり実行されること。
  - `TestMainThreadRejectsRunsAfterShutdown`: shutdown 後のタスクが実行されず
    `errMainThreadStopped` を返すこと。
  - `TestPluginMainThreadIsShared`: `pluginMainThread()` が同一インスタンスを
    返すこと。
- `runtime/pluginhost/mainthread_dispatch_test.go`
  - `TestMainThreadHostedDispatchesEveryMethod`: `recordingHosted` が
    `Hosted` の全 37 メソッドを上書きし、`ProcessFloat` / `ProcessDouble`
    以外が実行器の OS スレッド、プロセス系だけが呼び出し元スレッドで動くこと
    をテーブル駆動で検証する。
  - `TestMainThreadHostedRecoversInnerPanic`: inner の panic が `Resume` の
    エラーとして返り、その後の `Describe` が実行できること。
  - `TestMainThreadHostedWithoutExecutorRunsInline`: nil 実行器では呼び出し元
    スレッドで inline 実行されること。
  - 既存の `TestMainThreadHostedReturnsNestedErrors` は `Resume` / `Close` の
    inner エラーが失われないことを確認する。
- `runtime/pluginhost/mainthread_native_test.go`
  - `TestCLAPHostedKeepsMainThread`: 実 CLAP フィクスチャで `create` / `init` /
    `activate` / `deactivate` / `destroy` が同一スレッド、`process` /
    `start_processing` がオーディオスレッドであること、再 activate と
    `EditorIdle` 経由の restart も同じメインスレッドであることを確認する。
  - `TestVST3HostedKeepsMainThread`: 実 VST3 フィクスチャで component /
    controller の initialize / terminate、setActive、setupProcessing、
    setProcessing、process のスレッドを検証する。
  - `TestPluginMainThreadIsSharedBetweenFormats`: CLAP と VST3 を 2 本の
    `LockOSThread` 済み goroutine から同時に開き、同じメインスレッドを共有
    することを確認する。
  - 呼び出し側は `runtime.LockOSThread` でテスト goroutine の OS スレッドを
    占有し、`callOffMain` で別 goroutine から呼ぶ。ディスパッチがなければ
    必ず TID が食い違う構造にした。
- `runtime/vst2plugin/mainthread_integration_test.go`
  - `plugwith-vst2` を c-shared でビルドして実際にロードし、内部 CLAP の
    create / init / activate / deactivate / process / destroy を検証する。
  - VST2 ホスト側の呼び出しはメインスレッドをロックしたうえで別 goroutine
    から行う。
  - VST2 ラッパーの設定は、c-shared 内の Go ランタイムがホストの
    `os.Setenv` を拾わない場合があるため sidecar ファイルで渡す（X-28 の
    既知問題を回避）。
- `runtime/vst3plugin/mainthread_integration_test.go`
  - `plugwith-vst3` を c-shared でビルドし、factory probe の template
    インスタンスを含めて内部 VST3 の initialize / setActive /
    setupProcessing / setProcessing / process / terminate を検証する。

## 検証

実行したコマンド:

```console
gofmt -l .
CGO_LDFLAGS=-L/lib go vet ./...
CGO_LDFLAGS=-L/lib go build ./...
CGO_LDFLAGS=-L/lib go test ./... -count=1
CGO_LDFLAGS=-L/lib go test ./runtime/pluginhost -short -count=1 \
  -run 'TestMainThread|TestMainThreadHosted'
CGO_LDFLAGS=-L/lib go test ./runtime/pluginhost -count=1 -v \
  -run 'TestCLAPHostedKeepsMainThread|TestVST3HostedKeepsMainThread|TestPluginMainThreadIsSharedBetweenFormats'
CGO_LDFLAGS=-L/lib go test ./runtime/vst2plugin -count=1 -v \
  -run TestVST2WrapperKeepsCLAPMainThread
CGO_LDFLAGS=-L/lib go test ./runtime/vst3plugin -count=1 -v \
  -run TestVST3WrapperKeepsVST3MainThread
CGO_LDFLAGS=-L/lib go test -race ./runtime/pluginhost -short -count=1
CGO_LDFLAGS=-L/lib go test -race ./runtime/pluginhost -count=1 \
  -run 'TestCLAPHostedKeepsMainThread|TestVST3HostedKeepsMainThread|TestPluginMainThreadIsSharedBetweenFormats'
CGO_LDFLAGS=-L/lib go test -race ./runtime/vst2plugin -count=1 \
  -run TestVST2WrapperKeepsCLAPMainThread
CGO_LDFLAGS=-L/lib go test -race ./runtime/vst3plugin -count=1 \
  -run TestVST3WrapperKeepsVST3MainThread
```

結果:

- `gofmt` 差分なし、`go vet ./...` / `go build ./...` 成功。
- `go test ./... -count=1`（`-short` なし、ネイティブフィクスチャと c-shared
  結合テスト込み）が全 14 パッケージ成功。
- 新規の CLAP / VST3 ネイティブテスト、共有メインスレッドテスト、
  `plugwith-vst2` / `plugwith-vst3` の c-shared 結合テストがすべて成功。
- 対象パッケージの `-race` も競合報告なしで成功。
- Caster の最終検証では `go test ./... -count=1` が
  **686 PASS / 0 SKIP / 0 FAIL**。`-race`、`-count=3`、`GOMAXPROCS=1`、
  `-shuffle=on` でも成功した。

### Caster による独立検証

subagent Caster に 2 回の独立検証を実施させ、最終判定 **合格** を得た。
Caster は `/app` を変更せず、`/tmp` の複製で変異テストを行った。

1 回目（`d14db78`）:

- 必須コマンド（gofmt / vet / build / 非 short の全テスト / 新規テスト
  `-v` / `-race`）がすべて成功。492 PASS / SKIP 0 / FAIL 0。
- `Hosted` の 37 メソッドすべてが `mainThreadHosted` に明示実装され、
  `ProcessFloat` / `ProcessDouble` だけが素通しであることを AST で照合。
- 修正前コードでは新規 trace テストが失敗することを、`mainThread` を迂回
  した状態で実測。修正後は成功。
- 判定は合格。指摘はドキュメントの「全 `Hosted` 呼び出し」という表現の
  不正確さ、全メソッドのディスパッチテスト不足、エディタ X11 実測不可など
  非ブロッキングな改善提案のみ。

1 回目の指摘を受けて、次を追加した。

- `runtime/pluginhost/mainthread_dispatch_test.go` を追加し、`Hosted` の全
  37 メソッドのディスパッチ先を検証した。
- inner panic の回復と nil 実行器の inline 実行をテストした。
- `docs/tasks/done/2026-12-27_001_current-tasks.md` の表現を「オーディオ処理以外の全 `Hosted`
  呼び出し」に修正した。
- README に `audioMaster` 相当コールバックのスレッドを追記した。

2 回目（`d7364e7`、最終ツリー）:

- 必須コマンドと全テストが成功。686 PASS / SKIP 0 / FAIL 0。
- `TestMainThreadHostedDispatchesEveryMethod` のサブテスト 37 件が実走。
- AST 照合で `Hosted`(37) ⇔ `recordingHosted` 上書き(37) ⇔ テストテーブル
  (37) ⇔ `mainThreadHosted` 上書き(37) が完全一致し、`nullHosted` への
  素通りが 0 件であることを確認。
- 変異テストで、`SetSampleRate` のディスパッチ削除、`ParamLabel` の記録
  漏れ、`ProcessFloat` の誤ディスパッチをそれぞれ新テストが FAIL させること
  を確認。
- 判定は合格。ブロッキングな変更要求なし。

## 既知の制限と残課題

- **エディタ X11 を開いた状態の `on_main_thread` / timer は実測していない**。
  テスト環境に X サーバがなく `DISPLAY` 未設定のため。`EditorIdle` 自体は
  実行器へディスパッチされるが、`clapHosted.EditorIdle` はエディタが開いて
  いる場合だけ `OnMainThread()` / `FireTimers()` を呼ぶ。この経路の実機確認と
  エディタなしでの main-thread サービスは X-20 / CL-06 / X-19 の範囲。
- **ラッパー `.so` 自体は `-race` でビルドしていない**。`-race` は外側の
  テストバイナリのみを計測し、テストが `go build -buildmode=c-shared` で
  作る `.so` には付かない。
- **リアルタイム経路の待ち合わせが増えた**。内部 VST3 / CLAP を持つラッパー
  では `getParameter` / `ParamValue` なども実行器へのチャネル往復になる。
  VST2 ホストがこれらをオーディオスレッドから呼ぶ場合、実行器が長い操作中
  だと 1 ブロック待たされる。X-06 と併せたキャッシュ等の対策が必要。
- **ホストコールバックの発信元スレッドが変わった**。内部 VST3 / CLAP からの
  `audioMaster` / 編集通知は、呼び出し元スレッドではなく専用メインスレッド
  から発行される。README に明記したが、外側ホスト実装によっては影響し得る。
- **再入時の inner mutex**。実行器自身からの再入は inline 実行でキュー
  デッドロックを避けるが、再入先が `clapHosted` / `vst3Hosted` の `a.mu` を
  保持中の場合は inner mutex でデッドロックし得る。現状のコールバック経路は
  `editMu` のみで、`Hosted` を再入呼び出ししないため実害はない。将来
  コールバックから `Hosted` を呼ぶ実装を足す際の注意点。
- **非 Linux では inline 再入検出が無効**。`threadid_other.go` は
  `currentThreadID()` が 0 を返すため、実行器自身からの再入があるとキューで
  デッドロックし得る。ラッパーと内部プラグインの実機対応は現状 Linux のみ。
- **実行器はプロセス終了まで停止しない**。factory probe の template
  インスタンスを保持する設計に合わせた意図的な動作。c-shared の `dlclose`
  時にロック済みスレッドが残る点は Go の c-shared 一般の制約で、X-17 固有
  ではない。
- **`mainthread_dispatch_test.go` の将来拡張性**。現在の 37 メソッドは
  機械照合済みだが、`recordingHosted` は `nullHosted` を埋め込むため、将来
  `Hosted` にメソッドを追加してもコンパイルエラーにはならない。
  `reflect.TypeOf((*Hosted)(nil)).Elem()` からメソッド集合を取り、テスト
  テーブルと比較するガードを足すと将来の追加漏れを検出できる（Caster の
  非ブロッキング提案）。
- `Close` 後の二重呼び出しを明示的に検証するテストは未追加。ネイティブテスト
  の `defer host.Close()` と明示 `Close()` で間接的には通っている。
- `arion-compose.nix`、`.tmp-arion-docker-compose*.yaml`、`AGENTS.md` は
  今回の作業前から存在した無関係な差分・未追跡ファイルのため、コミット
  対象外。
