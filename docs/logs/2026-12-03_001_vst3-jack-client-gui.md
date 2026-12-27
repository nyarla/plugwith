# VST3 プラグインの GUI を JACK クライアントで表示する

- 日付: 2026-12-03
- ブランチ: `add-vst3-support`
- コミット: `5d452f3 feat(vst3): add X11 editor support`

## 目的

`plugwith-jack-client -gui` から VST3 プラグインのエディタを X11 ウィンドウに
表示できるようにする。VST2 / CLAP の GUI 対応と同じく、今回も X11 のみを
対象にする。

スコープ:

- `IEditController::createView` / `IPlugView` のライフサイクル
- `IPlugFrame` のリサイズ要求
- `X11EmbedWindowID` への埋め込み
- Linux `IRunLoop` のファイルディスクリプタとタイマー
- XEmbed の子ウィンドウ表示とフォーカス処理
- プラグイン GUI からのパラメータ変更を音声処理へ反映する基本経路
- JACK クライアントのメインスレッドでの GUI 駆動

非スコープ:

- Wayland ネイティブ、Windows、macOS の GUI
- VST3 のフローティングウィンドウ
- state の保存・復元、プリセット管理
- ホスト側のパラメータ操作 UI、オートメーション記録
- 高 DPI スケーリングと詳細なリサイズヒント

## 成果物

```
format/vst3/gui.go                IPlugView / IPlugFrame / IRunLoop の Go API
format/vst3/shim.cpp              VST3 GUI ホスト側の C++ 実装
format/vst3/shim.h                GUI 用 C API
format/vst3/testdata/minimal.cpp  IPlugView と IRunLoop を持つテストフィクスチャ
format/vst3/inspect_test.go       view / run loop の回帰テスト
gui/x11/vst3.go                   VST3Editor と X11 埋め込み
runtime/jack/vst3.go              -gui 指定時の VST3 エディタ起動
runtime/jack/run.go               ヘルプとパッケージ説明の更新
README.md                         使い方、実装説明、既知の制限の更新
```

## 実装内容

### `format/vst3`

C++ shim に VST3 のエディタ関連インターフェースを追加した。

- `IEditController::createView(ViewType::kEditor)` で view を作成する
- `IPlugView::isPlatformTypeSupported("X11EmbedWindowID")` を確認する
- `IPlugView::setFrame` にホスト側の `IPlugFrame` を渡す
- `IPlugViewContentScaleSupport` があれば content scale 1.0 を通知する
- `IPlugView::attached` には X11 Window ID（XID）を `void*` として渡す
- `IPlugView::removed` → `setFrame(nullptr)` → `release` の順で破棄する
- `Instance::close` では view を先に破棄してから deactivate / terminate する

`IPlugFrame` は `resizeView` の要求を保存し、次の Pump で X11 ウィンドウの
リサイズと `IPlugView::onSize` に反映する。プラグインの `attached` 中に
リサイズ要求が来る場合があるため、attach 直後にも保留中の要求を適用する。

Linux の `IRunLoop` も `IPlugFrame` と同じオブジェクトで実装した。

- `registerEventHandler` / `unregisterEventHandler`
- `registerTimer` / `unregisterTimer`
- 登録された fd の一覧取得と、読み取り可能になった fd の dispatch
- 期限が来たタイマーの dispatch

`IRunLoop` のハンドラは参照カウントを保持し、コールバック中に
unregister されても安全なようにスナップショットを取ってから呼ぶ。
VSTGUI や DPF/DGL はこの run loop を使って X11 イベント処理と再描画を行う。

GUI からのパラメータ変更は `IComponentHandler::performEdit` で受け取る。
ホストは変更を `ParamID` ごとに保持し、次の `process` で
`inputParameterChanges` にサンプルオフセット 0 の点として追加する。
これにより、プラグイン側のエディタで変更した値が音声処理にも反映される。

Go 側には以下の API を追加した。

- `HasEditor`
- `CreateView` / `DestroyView`
- `ViewSize` / `ViewCanResize` / `CheckViewSize`
- `AttachView` / `DetachView` / `OnViewSize` / `SetViewFocus`
- `TakeViewResize`
- `RunLoopFDs` / `DispatchRunLoopFD` / `PumpRunLoopTimers`

従来の probe はクラッシュ回避のため `createView` を呼ばない。このため
`plugwith info` の VST3 `Editor:` は引き続き `no` となる。実際に
`plugwith-jack-client -gui` で開くインスタンスでは、edit controller の
有無を確認してから view を作成する。

### `gui/x11`

`VST3Editor` を追加した。CLAP の `CLAPEditor` と同じく、独自 goroutine を
作らず `Start` / `Pump` / `Close` を JACK クライアントのメインスレッドで
実行する。VST3 の view と `IRunLoop` のコールバックもプラグインを
作成したスレッドで扱うため。

- プラグインの view を作成し、`getSize` から初期サイズを決める
- 640x480 を既定値として、取得できない場合に使う
- X11 の親ウィンドウを作成し、`WM_NAME` / `WM_CLASS` / `WM_PROTOCOLS` /
  `WM_HINTS` / `WM_NORMAL_HINTS` を設定する
- 親ウィンドウを map し、WM が viewable にするまで待ってから `attached` する
- `resizeView` の保留要求を X11 の ConfigureWindow と `onSize` に反映する
- ユーザーによるウィンドウリサイズは `canResize` を確認し、
  `checkSizeConstraint` で補正してから `onSize` する
- 固定サイズのプラグインには WM_NORMAL_HINTS で最小・最大サイズを設定する
- 子ウィンドウを検出したら `_XEMBED_INFO` を確認し、
  `XEMBED_EMBEDDED_NOTIFY` を送って map する
- 子ウィンドウの PropertyNotify / ReparentNotify でも再試行する
- ホストまたは子ウィンドウのクリック、FocusIn / FocusOut で
  `XSetInputFocus` と XEMBED のフォーカスメッセージを送る
- `Pump` で X11 イベント、`IRunLoop` の fd、タイマーを処理する
- fd は `select(2)` で読み取り可能なものだけ dispatch する
- WM_DELETE_WINDOW / DestroyNotify で GUI を終了する
- 終了時は view を破棄してから X11 ウィンドウを破棄する

`-debug` では子ウィンドウのサイズ、マップ状態、XEmbed 情報を出力する。
子ウィンドウが 500ms 経っても表示されない場合は警告を出す。

### `runtime/jack`

`runVST3Client` の `-gui` 対応を追加した。

- `-gui` 指定時は edit controller の有無を確認する
- JACK クライアントを開始した後に `VST3Editor` を開始する
- 16ms 間隔のメインループで `r.service()` と `editor.Pump()` を呼ぶ
- エディタを閉じた場合は JACK クライアントも終了する
- エディタはプラグインの deactivate / close より先に閉じる
- 起動時のログに `Editor: X11 window opened` を追加する

`-gui-floating` / `-gui-embedded` は従来どおり CLAP 専用で、VST3 では
使用しない。VST3 は `X11EmbedWindowID` の埋め込みのみ対応する。

## 設計判断と根拠

### `IRunLoop` を `IPlugFrame` で提供する

Surge は `IPlugFrame::queryInterface` で Linux の `IRunLoop` を取得し、
DPF/DGL もホスト run loop が無い場合に警告または assert する。VSTGUI は
X11 の fd と再描画タイマーをこの run loop に登録するため、GUI を表示する
だけでは描画・入力が動かない。そこで `IPlugFrame` と `IRunLoop` を同じ
ホストオブジェクトで実装した。

### リサイズ要求をすぐに `onSize` しない

プラグインの `resizeView` は GUI スレッドから呼ばれるが、X11 ウィンドウの
リサイズはホストのメインスレッドで行う。要求を保存し、次の Pump で
X11 のリサイズ後に `onSize` を呼ぶことで、X11 の操作を一箇所に集約する。
`attached` 中に来た要求は attach 直後に適用する。

### XEmbed の子ウィンドウをホスト側でも map する

VSTGUI は `_XEMBED_INFO` を設定し、`XEMBED_EMBEDDED_NOTIFY` を受けるまで
子ウィンドウを map しない。DPF/pugl のように `_XEMBED_INFO` を設定しない
ツールキットもあるため、通知が不要な場合も子ウィンドウを map する。
CLAP GUI と同じ処理を VST3 側にも実装した。

### `plugwith info` では view を作成しない

以前の VST3 probe で `createView` を呼ぶと、GUI スレッドやタイマーを起動した
プラグインが view の解放後にクラッシュする問題があった。情報表示だけの
probe では view を作成せず、`Editor: no` のままにする。GUI を実際に開く
JACK クライアントだけが view を作成する。

### パラメータ変更は次の `process` にまとめる

`performEdit` は GUI スレッドから呼ばれる。音声スレッドの `process` と
競合しないよう、変更を mutex で保護した map に保存し、次のブロックの
`inputParameterChanges` にまとめて渡す。ブロック内の細かいオートメーション
時刻は保持しない。

## テスト

```console
$ CGO_CFLAGS=-I/include CGO_LDFLAGS=-L/lib go test ./... -count=1
$ CGO_CFLAGS=-I/include CGO_LDFLAGS=-L/lib go vet ./...
$ CGO_CFLAGS=-I/include CGO_LDFLAGS=-L/lib go build ./cmd/plugwith
$ CGO_CFLAGS=-I/include CGO_LDFLAGS=-L/lib go build ./cmd/plugwith-jack-client
```

`format/vst3` のテストフィクスチャに最小の X11 `IPlugView` を追加し、
以下を検証した。

- `Info.HasEditor` と `Instance.HasEditor`
- `CreateView` / `ViewSize` / `ViewCanResize`
- `CheckViewSize` によるサイズ補正
- `AttachView` と `IPlugFrame::resizeView` の保留要求
- `OnViewSize` 後の `ViewSize`
- `IRunLoop` の fd 登録・dispatch・timer
- `DestroyView` 後の view / run loop の解放

Xvfb 上でテストフィクスチャの `VST3Editor.Start` / `Pump` / `Close` を実行し、
X11 ウィンドウの作成、初期サイズ 320x240、attach 時の 400x300 への
リサイズ、終了までを確認した。

この環境では JACK サーバを起動できず、実際の Surge / Ildaeil を使った
JACK 経由の GUI 表示は未検証。Surge と Ildaeil のソース上では、
それぞれ `IPlugFrame` から `IRunLoop` を取得することを確認している。

## 既知の制限

- X11 のみ対応。Wayland ネイティブ、Windows、macOS の GUI は未対応。
- VST3 は `X11EmbedWindowID` のみ対応で、フローティングウィンドウは無い。
- `plugwith info` の VST3 `Editor:` は probe の安全性を優先して常に `no`。
- content scale は 1.0 固定。高 DPI 環境のスケーリングは未対応。
- `IRunLoop` は `IPlugFrame` 経由でのみ提供し、`IHostApplication` の
  host context 経由では提供しない。
- `Pump` は 16ms 間隔のため、それより短い周期の GUI タイマーは
  正確な周期では呼ばれない。
- ホストは `IPlugView::onKeyDown` / `onWheel` を転送しない。埋め込み先の
  X11 子ウィンドウが受け取る入力に依存する。
- GUI からのパラメータ変更は次の `process` のオフセット 0 に適用される。
  ブロック内オートメーション、state 保存、プリセット管理は未対応。
- Wayland セッションでは Xwayland の埋め込み描画が正しく表示されない
  プラグインがある。VST3 には CLAP のようなフローティングへの
  フォールバックが無い。
- `DISPLAY` が設定されていない場合は GUI を開けない。
- 実際の Surge / Ildaeil での GUI 表示は未検証。

## 次回の作業

1. Surge / Ildaeil を実際の JACK 環境で起動し、GUI 表示・入力・
   `IRunLoop` の動作を確認する。
2. content scale とリサイズヒントの改善。
3. VST3 の state 保存・復元とプリセット対応。
4. `IHostApplication` の host context 経由でも `IRunLoop` を提供する。
5. Xwayland での VST3 GUI 表示の検証と、必要なら代替表示方法の検討。
6. JACK の実環境での end-to-end テスト。
