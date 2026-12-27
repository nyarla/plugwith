# CLAP プラグインの GUI を JACK クライアントで表示する

- 日付: 2026-12-02
- ブランチ: `clap-jack-client`
- コミット: `feat(jack): add CLAP plugin GUI support`

## 目的

`plugwith-jack-client -gui` から CLAP プラグインの GUI を X11 ウィンドウに
表示できるようにする。VST2 の GUI 対応と同じく X11 のみを対象にする。

スコープ:

- `clap.gui` 拡張の X11 API（埋め込みとフローティング）
- `clap_host_gui` の `request_resize` / `request_show` / `request_hide` /
  `closed`
- プラグインからのリサイズ要求、ホストウィンドウのリサイズへの追従
- GUI のライフサイクルを JACK クライアントのメインスレッドで実行する

非スコープ:

- Wayland、Windows、macOS の GUI
- `get_resize_hints` によるリサイズヒントの利用
- GUI 状態の保存・復元

## 実装内容

### `format/clap`

`gui.go` を追加し、`clap_plugin_gui_t` を Go から扱えるようにした。

- `HasGUI` / `GUISupported` / `CreateGUI` / `DestroyGUI`
- `GUISize` / `CanResizeGUI` / `AdjustGUISize` / `SetGUISize`
- `SetGUIParent` / `SetGUITransient` / `ShowGUI` / `HideGUI`
- `TakeGUIRequests` でホストへの GUI 要求を取り出す
- `Open` 時に `Info.HasEditor` を埋める
- `Instance.Close` は GUI が残っていれば `clap_plugin_gui->destroy` を呼ぶ

`shim.c` のホストに `clap_host_gui_t` を追加した。コールバックは atomic な
フラグに要求を記録するだけで、実際の処理はメインスレッドで行う。

- `request_resize` はサイズを保存して true を返す（適用は次の Pump）
- `request_show` / `request_hide` はフラグを立てて true を返す
- `closed` は `was_destroyed` とともに記録する

プラグインへ渡すウィンドウ API 文字列は、プラグインが保持しても安全な
ように C 側の `CLAP_WINDOW_API_X11` 定数を使う。

### `gui/x11`

`CLAPEditor` を追加した。VST2 の `Editor` と違い、独自 goroutine を作らず
`Start` / `Pump` / `Close` を呼び出し側のメインスレッドで実行する。
CLAP は create / activate / GUI 操作をプラグインを作成したスレッドで行う
ことを前提にしているため。

- `get_preferred_api` があればその API / モードに従う
- 指定がなければ埋め込み（`is_floating=false`）を試し、非対応ならフローティング
- 埋め込みではホスト用 X11 ウィンドウを作成し、WM が実際に map するまで
  待ってから `set_parent` → `show`（Xwayland の非同期 map 対策）
- `can_resize` が true の場合は WM のリサイズに追従し、`adjust_size` →
  `set_size` → X11 の ConfigureWindow の順で反映する
- `can_resize` が false の場合は固定サイズの size hints を設定する
- `request_resize` は次の Pump で適用する
- WM_DELETE_WINDOW / DestroyNotify / `clap_host_gui.closed` で終了する
- Xwayland では埋め込みウィンドウが直後に閉じられる・子ウィンドウが
  表示されないことがあるため、Wayland セッションではフローティングを
  既定にする。埋め込みが失敗した場合も一度だけフローティングで再試行する
- `-gui-floating` で最初からフローティングを選べる
- フローティングでは非表示の transient を作らず、プラグイン自身の
  ウィンドウに任せる
- `-debug` では 500ms 後にホストウィンドウの子ウィンドウ（サイズ・
  マップ状態・XEmbed 情報）をログに出す
- 子ウィンドウが見つかったら `XEMBED_EMBEDDED_NOTIFY` /
  `XEMBED_WINDOW_ACTIVATE` / `XEMBED_FOCUS_IN` を送り、必要なら map する

### `runtime/jack`

- `-gui` 指定時に `clap.gui` の有無を確認し、`CLAPEditor` を開始する
- JACK クライアントのメインループを 16ms 間隔にし、`service` と
  `editor.Pump` を同じスレッドで呼ぶ
- GUI を閉じると JACK クライアントも終了する

## テスト

- `format/clap`: `-DPLUGWITH_GUI` でビルドした C フィクスチャを使い、
  GUI 拡張の検出、create / size / parent / show、`request_resize` の取得を
  検証する。
- X11 を必要とする `CLAPEditor` の結合テストは追加していない
  （`DISPLAY` のない環境でも `go test ./...` を通すため）。

## 既知の制限

- X11 のみ。Wayland ネイティブ、Windows、macOS の GUI は未対応。
- `get_resize_hints` によるサイズヒントの適用には対応しない。
  `set_scale` は埋め込み時に 1.0 を通知し、`resize_hints_changed` は
  呼び出し可能な no-op として受ける。
- フローティングウィンドウの transient は設定しない。
- GUI のサイズ・位置は保存しない。
- 埋め込み・フローティングの判定は X11 API のみを問い合わせる。
- Wayland セッションではフローティングを優先する。フローティング非対応の
  プラグインは埋め込みを使う。
- `XAUTHORITY` が無い場合、xgb は警告を出して認証なしで接続を試みる。
  Xwayland ではそのまま接続できることが多いが、警告は stderr に出る。

## 次の作業

1. CLAP GUI のスケーリングと `get_resize_hints` への対応。
2. Wayland フローティングウィンドウの検討。
3. CLAP の state / パラメータ / レイテンシ対応。

## 追記: Odin2 の GUI が表示されない問題

`Odin2.log` では `show` が失敗して `clap plugin could not show its GUI` に
なっていた。Odin2 が使っている古い `clap-juce-extensions` は
`clap_plugin_gui.show` を実装しておらず、`clap-helpers` の既定値である
`false` を返す。一方、GUI の X11 子ウィンドウは `set_parent` の中で
`addToDesktop` と `XReparentWindow` によって作成・表示済みだった。

このため、埋め込み GUI では `show` が false を返しても、ホストウィンドウの
下に X11 子ウィンドウが作られていれば表示を継続するようにした。子ウィンドウが
見つからない場合だけ従来どおりエラーにする。`Dexed` のように `show` が
true を返すプラグインの動作は変わらない。

## 追記: 黒画面・入力不能・ウィンドウが出ない問題

GUI 表示後に以下の症状が出ていた。

- ほとんどの CLAP プラグインでウィンドウ内が真っ黒になる
- 一部のプラグインは描画されるが、クリックしても反応しない
- 一部の商用プラグインでウィンドウが出ない

原因は複数あった。

1. `clap.timer-support` を公開していなかった。`clap-juce-extensions` は
   Linux で `clap.timer-support` の `on_timer` から JUCE のメッセージキューを
   処理し、DPF/DGL も同じタイマーで GUI のイベントループを回す。この拡張が
   無いと `show()` 後もアイドル処理・再描画・マウス処理が動かず、黒画面の
   まま操作できない状態になっていた。
2. ホストがプラグインの子ウィンドウに対して `ClearArea` を繰り返して
   いた。プラグインが自前のタイマーでのみ描画する場合、ホストが消去した
   内容が戻らず黒い矩形になる。クライアントウィンドウの消去はやめた。
3. ホストが X11 の入力フォーカスをプラグインへ移していなかった。
   XEmbed の `XEMBED_FOCUS_IN` / `XEMBED_WINDOW_ACTIVATE` も送っておらず、
   JUCE や DPF のウィンドウはフォーカスを得られなかった。ホストの
   FocusIn とプラグインウィンドウのクリックでフォーカスを移すようにした。
4. `_XEMBED_INFO` の mapped フラグが 0 のままのツールキットがあり、
   そのままでは子ウィンドウをマップしなかった。mapped フラグは表示判定に
   使わず、クライアントウィンドウは常にマップするようにした。
5. 埋め込み GUI の作成に失敗した場合、フローティングへのフォールバックが
   なかった。`Start` 失敗時と子ウィンドウが表示されない場合の両方で、
   プラグインが対応していれば反対のモードを一度だけ試すようにした。

あわせて `clap.thread-check` を実装した。メインスレッドは `pw_host_new` を
呼んだスレッド、オーディオスレッドは `pw_plugin_process` 実行中の
スレッドとして正直に答える。古い `clap-helpers` は `clap.params` /
`clap.state` / `clap.latency` のホストコールバックを無条件で呼ぶことが
あるため、これらの通知も受け取れるようにした（ホスト側のパラメータ一覧・
state 保存・レイテンシ補償は未実装のまま）。

現在の GUI 処理:

- ホストウィンドウをマップしてから `set_parent` を呼ぶ
- 子ウィンドウを検出して `XEMBED_EMBEDDED_NOTIFY` を送り、マップする
- 子ウィンドウの `_XEMBED_INFO` とクリックを監視する
- ホストの FocusIn / プラグインウィンドウのクリックで
  `XSetInputFocus` と XEMBED のフォーカスメッセージを送る
- メインループで `clap.timer-support` の期限が来たタイマーを
  `on_timer` に配送する

Xwayland の埋め込み描画自体に問題があるプラグインは、引き続き
`-gui-floating`（プラグインがフローティング対応の場合）を使う必要がある。

## 追記: Ildaeil / Odin2 の panic

`Ildaeil-Sync.log` ではフローティング GUI の `show()` 中に `PC=0` で
SIGSEGV していた。Ildaeil が使う DPF は UI を作る際に
`clap_host_gui.resize_hints_changed` を無条件で呼ぶが、ホスト側の
コールバックが NULL だった。ホストはリサイズヒントを使わないが、
呼び出し可能な no-op コールバックを実装した。

`Odin2.log` では `clap_plugin.start_processing()` をメインスレッドから
呼んだとして `clap: host-misbehaving` で終了していた。CLAP では
`start_processing` / `stop_processing` はオーディオスレッドで呼ぶ必要が
ある。そこで以下を変更した。

- プラグインの `start_processing` は、最初の JACK process コールバック内で
  自動的に呼ぶ。
- 停止時はメインスレッドから停止要求を立て、JACK process コールバックに
  `stop_processing` を実行させる。メインスレッドは完了を待ってから
  `deactivate` する。
- サンプルレート変更時の再アクティベートも同じ手順を使う。
- JACK が既に停止していて process コールバックが来ない場合は、期限付きで
  待機した上で `stop_processing` を呼ばずに `deactivate` する。
- `clap.thread-check` のオーディオスレッド判定は JACK process コールバック
  全体を対象にし、`start_processing` / `stop_processing` / `process` が
  同じスレッドで実行されるようにした。
