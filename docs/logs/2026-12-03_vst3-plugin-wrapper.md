# VST3 プラグインとして読み込める VST2 / VST3 / CLAP ホスト

- 日付: 2026-12-03
- ブランチ: `vst3-bridge-plugin`
- コミット: 未コミット（作業時点）

## 目的

VST3 プラグイン（共有ライブラリ）として VST3 ホストから読み込まれ、内部で
VST2 / VST3 / CLAP のいずれか 1 つをホストする `plugwith-vst3` を追加する。
VST3 しか読み込めない DAW から VST2 や CLAP を使えるようにすることが目的。

スコープ:

- `-buildmode=c-shared` で VST3 `.so` を作る `cmd/plugwith-vst3`
- `GetPluginFactory` / `ModuleEntry` / `ModuleExit` のエクスポート
- `IComponent` / `IAudioProcessor` / `IEditController` / `IUnitInfo` /
  `IConnectionPoint` / `IPlugView` の実装
- 内部 VST2 / VST3 / CLAP のロード、音声処理、float32 / float64 相互変換
- VST3 の event bus と MIDI 1.0 の相互変換
- パラメータ、プログラム一覧、state の保存・復元
- X11 エディタの転送と、ホストの Linux `IRunLoop` による idle
- 環境変数、sidecar 設定ファイル、`-ldflags -X` による内部プラグイン選択
- Carla の VST3 ホストで発生したハング・クラッシュの修正

非スコープ:

- VST3 / CLAP の完全な state と modulation
- VST3 / CLAP GUI からのパラメータ変更のオートメーション通知
- note expression / chord / scale イベント
- Wayland、Windows、macOS
- 複数内部プラグインを 1 つの `.so` に同梱する機能
- `IRunLoop` を持たないホストでの CLAP / JUCE GUI の完全なサポート

## 成果物

```
cmd/plugwith-vst3/                    c-shared のエントリポイントとビルドテスト
runtime/pluginhost/                   VST2 / VST3 / CLAP の内部ホスト共通実装
runtime/pluginhost/pluginhost.go      Hosted 抽象、形式判定、設定、probe
runtime/pluginhost/inner_vst2.go      VST2 内部ホスト
runtime/pluginhost/inner_vst3.go      VST3 内部ホスト
runtime/pluginhost/inner_clap.go      CLAP 内部ホスト
runtime/pluginhost/null.go            未設定・ロード失敗時のパススルー
runtime/vst3plugin/shim.[ch]          VST3 ABI と Go へのコールバック橋渡し
runtime/vst3plugin/bridge.go          cgo export、内部プラグインの操作
runtime/vst3plugin/config.go          PLUGWITH_VST3_* と sidecar
runtime/vst3plugin/state.go           VST3 用の state chunk
runtime/vst3plugin/*_test.go          状態・設定・VST3 ホスト経由の結合テスト
runtime/vst2plugin/                   VST2 ラッパー側は共通ホストを使う形へ移行
default.nix                           VST3 バンドルのビルドと lib/vst3 への配置
README.md                             使い方、構成、制限の更新
```

## 実装内容

### `runtime/pluginhost` への共通化

VST2 ラッパーにあった `hosted` インターフェースと VST2 / VST3 / CLAP の
内部ホスト実装を `runtime/pluginhost` へ移した。`plugwith-vst2` と
`plugwith-vst3` は同じ実装を使う。

- `Hosted` は名前、入出力、パラメータ、プログラム、MIDI、state、
  activate / deactivate、音声処理、エディタ操作を提供する。
- `Callbacks` は内部 VST2 プラグイン向けの `TimeInfo` / `Automate` /
  `BeginEdit` / `EndEdit` / `UpdateDisplay` / `NeedIdle` / `Idle` /
  `SizeWindow` / `ForwardHost` を持つ。
- `SetCallbacks` は、factory 参照時に開いた内部プラグインを最初の
  component / controller が引き継ぐときにホストコールバックを差し替える。
- `Open` / `OpenVST2` / `OpenVST3` / `OpenCLAP` は形式ごとの内部ホストを
  開く。`NewNull` は未設定・読み込み失敗時の 2 in / 2 out パススルーを返す。
- `ProbeDescription` は各形式の `Probe` から表示用情報を集める。VST3
  ラッパーの factory はこれを直接使わず、実際に使うインスタンスから情報を
  取得する。

VST2 ラッパー側の `Plugin` は `pluginhost.Open` に設定とコールバックを渡す
だけになり、state chunk と VST2 opcode の処理は従来どおり `vst2plugin` に
残した。`runtime/vst2plugin` の inner 実装ファイルは削除し、共通実装へ移した。

### VST3 の C++ shim

VST3 は C++ の COM インターフェースなので、`runtime/vst3plugin/shim.cpp` が
プラグイン側の ABI を所有する。Go とは `uint64_t` の bridge id でやり取りし、
Go ポインタを C++ 側へ渡さない。

- `Factory` は `IPluginFactory2` を実装し、processor と controller の
  2 クラスを公開する。factory flags には Go の c-shared を安全に保持するため
  `kComponentNonDiscardable` を付ける。
- `Component` は `IComponent` / `IAudioProcessor` / `IConnectionPoint` /
  内部用の `IPWCorePeer` を実装する。
- `Controller` は `IEditController` / `IUnitInfo` / `IConnectionPoint` /
  `IPWCorePeer` を実装する。
- `View` は `IPlugView` と Linux の `ITimerHandler` を実装し、内部
  プラグインの X11 ビューをホストの親ウィンドウへそのまま埋め込む。
- `IConnectionPoint::connect` で controller が component の bridge id を
  adopt し、音声処理とエディタが同じ内部インスタンスを共有する。
- `GetPluginFactory` / `ModuleEntry` / `ModuleExit` は `SMTG_EXPORT_SYMBOL`
  で公開する。

Go 側は `bridge.go` で bridge id ごとの `Bridge` を管理する。C++ の
component / controller は `retain` / `release` で参照カウントし、最後の
参照が消えたときに内部プラグインを閉じる。

### 音声処理

- audio bus は入力・出力それぞれ 1 本。内部プラグインのチャンネル数を
  `getBusInfo` の `channelCount` に写像する。
- event bus は内部プラグインの MIDI 入力・出力の有無から作る。
- `setupProcessing` でサンプルレートと最大ブロックサイズを内部プラグインへ
  渡し、`setActive` で内部プラグインを activate / deactivate する。
- float32 / float64 の両方を広告し、内部プラグインが片方だけに対応する
  場合は `pluginhost` が変換する。
- VST3 の note on / note off / poly pressure / DataEvent (SysEx) /
  LegacyMIDICCOutEvent を MIDI 1.0 に変換して内部プラグインへ渡す。
- 内部プラグインの MIDI 出力は VST3 の note / poly pressure /
  LegacyMIDICCOutEvent / DataEvent に戻す。
- VST3 の `inputParameterChanges` は最新値を内部プラグインへ適用する。
  内部 VST2 プラグインの `audioMasterAutomate` は
  `outputParameterChanges` に変換する。

### パラメータ・プログラム・state

- VST3 の ParamID は内部パラメータのインデックス (0..N-1) を使う。
  内部 VST2 の ID がすべて 0 でも衝突しない。
- `getParameterInfo` は名前、短縮名、単位、ステップ数、既定値、
  オートメーション可否を内部プラグインから写像する。
- `getParamStringByValue` は VST3 / CLAP 内部では任意の値の表示文字列を
  取得する。VST2 内部では現在値の表示を使う。
- VST2 内部プラグインのプログラム一覧は `IUnitInfo` の program list として
  公開する。`setUnitProgramData` は内部プラグインのプログラムを切り替える。
- state chunk は `PWV3STA\0` マジック、ラッパー設定、内部プラグインの
  chunk、正規化パラメータ値を含む。`IComponent` と `IEditController` の
  `getState` / `setState` の両方で同じ形式を使う。

### エディタと CLAP GUI

- `IEditController::createView` は内部プラグインが X11 エディタを持つ場合だけ
  `View` を返す。
- `View::attached` はホストから渡された X11 Window ID を内部プラグインの
  `OpenEditor` へそのまま渡す。
- `View::onSize` / `checkSizeConstraint` / `canResize` は内部プラグインの
  VST3 / CLAP のサイズ API へ転送する。VST2 エディタは親ウィンドウに追従
  するため、サイズ転送は行わない。
- 内部プラグインからの `SizeWindow` 要求はキューに積み、`View` のタイマーで
  `IPlugFrame::resizeView` に反映する。同じサイズの要求は重複して送らない。
- ホストが Linux の `IRunLoop` を提供する場合は 16ms の timer を登録し、
  内部 VST3 の run loop と CLAP の timer / `on_main_thread` をメインスレッドで
  回す。
- `IPlugFrame` が `attached` の時点で未設定の場合は補助スレッドを起動せず、
  後から `setFrame` が来た時点で `IRunLoop` を再確認する。
- `IRunLoop` の無いホストでは idle を既定で無効にする。補助スレッドは
  `PLUGWITH_VST3_IDLE_THREAD=1` を明示した場合だけ使う。
- 古い clap-juce-extensions（Odin2 など）が `set_parent` 後に `show()` で
  false を返す場合、GUI を破棄せず維持し、50ms 後に一度だけ `show()` を
  再試行する。
- `clap_plugin_gui.can_resize()` は `create()` 前に呼ばない。

### 設定と配置

`plugwith-vst2` と同じ優先順位で内部プラグインを選ぶ。

1. `PLUGWITH_VST3_PLUGIN` / `PLUGWITH_VST3_PLUGIN_ID`
2. `PLUGWITH_VST3_CONFIG` の設定ファイル
3. `.so` の隣の sidecar 設定ファイル
4. `-ldflags -X` の `defaultPluginPath` など

sidecar は `<plugwith-vst3.so>.conf`、次に `<plugwith-vst3>.conf` を探す。
`PLUGWITH_VST3_NAME` / `VENDOR` / `PRODUCT`、`PLUGWITH_VST3_DEBUG`、
`PLUGWITH_VST3_IDLE_THREAD` も使用できる。設定が無い場合やロードに失敗した
場合は 2 in / 2 out のパススルーとして読み込まれ、理由を stderr に出す。

環境変数は `os.Getenv` ではなく libc の `getenv` で読む。Go の c-shared
ライブラリが既に Go ランタイムを持つホストプロセスへロードされた場合、
`os.Setenv` の変更がキャッシュされた環境へ反映されないことがあるため。

Nix では `$out/lib/vst3/plugwith-vst3.vst3/Contents/x86_64-linux/` に共有
ライブラリを置く最小の VST3 バンドルを作る。

## 設計判断と根拠

### VST3 の ABI は C++ shim に閉じる

VST3 の仮想関数テーブルを Go の構造体で再現するより、SDK の純粋な
インターフェースヘッダを使って C++ で実装し、Go へは単純な C 関数と
数値 ID だけを渡す方が安全で読みやすい。`format/vst3` のホスト側 shim と
同じ方針にした。

### component と controller は接続時に同じ bridge を共有する

VST3 ホストは component と controller を別々に生成する。内部プラグインを
二重にロードしたままにすると、エディタの変更と音声処理の状態がずれる。
そこでモジュール内部専用の `IPWCorePeer` を実装し、ホストが
`IConnectionPoint::connect` を呼んだ時点で controller が component の
bridge を adopt する。ホストが接続しない場合でも、ホスト経由の
パラメータ変更で音声側へ反映できる。

### factory 参照時のインスタンスを最初の component が再利用する

VST3 の factory は component 作成前にクラス名や種別を返す必要がある。
以前は `ProbeDescription` で内部プラグインを開いて破棄し、その後 component
の `initialize` でもう一度開いていた。`terminate` や二重初期化に弱い
プラグインでは、これがホストごとクラッシュする原因になる。

現在は factory 参照時に内部プラグインを 1 つ開き、その説明をクラス情報に
使い、最初の component / controller が同じインスタンスを引き継ぐ。二重
ロードを避け、Carla のような実ホスト内での factory probe を安全にする。

### クラス ID を設定内容から生成する

VST3 ホストはクラス ID でプラグインを識別する。固定 ID だと、設定の異なる
複数の `.so` を同じホストへ読み込んだときに衝突する。内部プラグインの
パス・ID・表示名・バージョンから SHA-256 で processor / controller の UID
を作り、sidecar を変えた別名の `.so` を別クラスとして扱えるようにした。

### エディタは内部プラグインの X11 ビューを直接ホストへ埋め込む

ラッパー用に新しいトップレベルウィンドウを作ると、ホストのウィンドウ管理
から外れる。`IPlugView::attached` の親 Window ID を内部プラグインの
VST2 `effEditOpen` / VST3 `AttachView` / CLAP `SetGUIParent` へ渡し、
ホストのウィンドウ内に直接埋め込む方針にした。

### idle はホストの IRunLoop を優先し、補助スレッドを既定にしない

VST3 には VST2 の `effEditIdle` に相当するコールバックがない。VSTGUI や
DPF/DGL、JUCE ベースの CLAP は Linux の `IRunLoop` を要求するため、ホストが
提供する場合はその timer を使う。

メインスレッドを持たないホスト向けに補助スレッドのフォールバックを用意
していたが、CLAP の `on_main_thread` / `on_timer` を別スレッドから呼ぶと
JUCE プラグインがデッドロックし、ホスト UI ごとフリーズする。そのため
補助スレッドは既定で無効にし、`PLUGWITH_VST3_IDLE_THREAD=1` の明示指定時
だけ使う。

## テスト

```console
$ CGO_CFLAGS=-I/include CGO_LDFLAGS=-L/lib go test ./... -count=1
$ CGO_CFLAGS=-I/include CGO_LDFLAGS=-L/lib go vet ./...
$ go build -buildmode=c-shared -o plugwith-vst3.so ./cmd/plugwith-vst3
```

追加したテスト:

- `cmd/plugwith-vst3`: c-shared ビルドで `GetPluginFactory` が
  エクスポートされること
- `runtime/vst3plugin`: state の round-trip、設定の優先順位
- `runtime/vst3plugin/integration_test.go`: リポジトリの VST3 ホスト実装で
  c-shared ラッパーをロードし、名前・入出力・パラメータ・float32 /
  float64 の音声処理を確認
- 手動: `plugwith info` で VST2 / VST3 / CLAP 内部プラグインを表示
- 手動: `Xvfb` 上で VST3 fixture のエディタを `gui/x11.VST3Editor` から
  開き、wrapper の `IPlugView` 経由で attach / resize できること

Carla の VST3 ホスト実装（`CarlaPluginVST3.cpp`）をビルドし、ダミー
エンジンで以下を確認した。

- VST3 バンドルの discovery
- plugin add
- activate / process
- state save / load（active 中も含む）
- X11 への UI embed
- 内部プラグインの GUI resize
- plugin remove
- VST2 / VST3 / CLAP の各内部プラグイン

CLAP UI では次のログを確認し、`on_main_thread` / `on_timer` の
wrong-thread 警告が出ないことを確認した。

```text
plugwith-vst3: registered editor timer with the host IRunLoop
```

## 既知の制限

- VST3 / CLAP 内部の完全な state、modulation、内蔵シーケンスは保存しない。
- VST3 / CLAP エディタからのパラメータ変更は VST3 ホストへ通知しない
  （VST2 内部の変更は通知する）。
- note expression / chord / scale イベントは破棄する。
- X11 のみ。`IPlugViewContentScaleSupport` とフローティング表示は未対応。
- ホストが `IRunLoop` を提供しない場合の idle は既定で無効。
  `PLUGWITH_VST3_IDLE_THREAD=1` を指定した場合だけ補助スレッドを使うが、
  CLAP / JUCE ではメインスレッド規約違反により UI がフリーズすることがある。
- 内部プラグインの複数 audio bus は平坦化される。
- 1 つの `.so` につき 1 つの内部プラグイン。複数使う場合は sidecar を
  変えた別名の `.so` を用意する。
- VST3 / CLAP 内部プラグインの読み込み失敗時はパススルーになるが、
  ホストが要求した入出力数と異なる場合はホスト側の再設定が必要になる。

## 今後の作業

1. VST3 / CLAP の完全な state とパラメータ変更通知
2. note expression / chord / scale の変換
3. `IRunLoop` を持たないホスト向けの安全な GUI idle 方式
4. VST3 のフローティング UI と content scale 対応
5. 複数内部プラグインのチェイン
