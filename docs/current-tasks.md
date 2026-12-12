# plugwith 現行タスク

- 対象リビジョン: `main` (`f3fba3d3c77b914e9ac8a6e67497f3fbe8f0026b`, 2026-12-05)
- 最終更新: 2026-12-12
- 対象: `cmd/`, `format/`, `lib/`, `runtime/`, `gui/`, `host/`, `default.nix`, `flake.nix`, `.github/`, `README.md`, `docs/`
- 位置づけ: 現行実装の仕様・制約・課題・優先順位を 1 か所に集約したもの。形式ごとの機能差を埋めるためのチェックリストを中心に構成する。
- 前回文書との差異: 前回は `57396f0`（VST3 ラッパー追加直後）を対象にしていた。現在は VST2 / VST3 / CLAP のホスト実装がそれぞれ `lib/vst2`、`lib/vst3`、`lib/clap` に移行済みで、VST2 の `dlerror` バグ、VST3 のモジュールキャッシュ、CLAP の `clap_entry` 参照カウントなど、前回の前提が変わっている。本書は現行コードを読み直して作り直した。
- 検証方針: 記載内容は上記リビジョンの実装を実際に読み、コード上の根拠を確認した。実在のサードパーティプラグインでの再現確認を意味しない項目にはその旨を書く。
- 実装確認: `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` は全パッケージ成功（2026-12-05）。`-short` のためネイティブフィクスチャ、c-shared ビルド、実 JACK / X11 の結合テストは実行していない。
- 重要度:
  - **High**: クラッシュ、ハング、データ破壊、ホスト全体への影響、信頼境界の問題
  - **Medium**: 誤動作、互換性不足、主要機能の未実装、運用上の落とし穴
  - **Low**: 保守性、UX、ドキュメント、テスト・ビルドの改善

## 1. 現状

### 1.1 実行形態

`plugwith` は 3 種類のプラグインフォーマットを、次の 4 つの runtime から扱う。

| runtime | コマンド / 成果物 | 実装 | 役割 |
| --- | --- | --- | --- |
| スタンドアロン CLI | `plugwith` | `runtime/standalone` | `info` / `scan` / `paths`。プラグインごとに隠しコマンド `__probe` を子プロセス起動する |
| JACK クライアント | `plugwith-jack-client` | `runtime/jack` | 1 プラグインを JACK クライアントとして音声処理する。`-gui` で X11 エディタを表示する |
| VST2 ラッパー | `plugwith-vst2` (`.so`) | `runtime/vst2plugin` | VST2 ホストから読み込まれ、内部で VST2 / VST3 / CLAP の 1 つをホストする |
| VST3 ラッパー | `plugwith-vst3` (`.so`) | `runtime/vst3plugin` | VST3 ホストから読み込まれ、内部で VST2 / VST3 / CLAP の 1 つをホストする |

共通部分:

- `lib/vst2`: VST2 のローダ、`AEffect` ミラー、plugin / host ブリッジ、opcode 定義。上流 `pipelined.dev/audio/vst2` は主に型とバッファ型の alias に使い、ローダは置き換え済み。
- `lib/vst3`: VST3 の C++ shim、モジュールキャッシュ、インスタンス、パラメータ、state、program list、process context、output parameter changes、X11 view を所有する。
- `lib/clap`: CLAP の C shim、ヘッダ、モジュール / インスタンス、audio-ports、note-ports、params、state、gui、timer、thread-check、request 管理を所有する。
- `format/vst2`, `format/vst3`, `format/clap`: CLI / JACK / ラッパー向けの共通語彙（`Info`、`Parameter`、`Instance`）へのアダプタ。`format` 層は `lib` の一部機能しか公開していない。
- `runtime/pluginhost`: 両ラッパーが内部プラグインを扱うための `Hosted` 抽象。VST2 / VST3 / CLAP の内部アダプタを持つ。
- `gui/x11`: X11 ウィンドウ、XEmbed、VST2 / VST3 / CLAP エディタ。
- `host`: フォーマット非依存の `Kind` など最小の語彙。

### 1.2 現状のサポート状況

| 機能 | VST2 | VST3 | CLAP |
| --- | --- | --- | --- |
| `plugwith info` | インスタンスを作って能力情報を取得 | インスタンスを作って能力情報を取得 | descriptor のみ（インスタンスを作らない） |
| `plugwith scan` | 対応（`.so` の再帰探索） | 未対応（明示パスも結果に出さず捨てる） | 未対応（明示 `.clap` はエラー） |
| `plugwith paths` | VST2 の既定パスのみ | 未対応 | 未対応 |
| JACK 音声処理 | 対応 | 対応 | 対応（float32 のみ） |
| JACK float64 | 対応（プラグインが対応する場合） | 対応（プラグインが対応する場合） | 未対応（`lib/clap` は対応、JACK / `format` は未公開） |
| JACK X11 エディタ | 対応（埋め込みのみ） | 対応（埋め込みのみ） | 対応（埋め込み / フローティング） |
| JACK MIDI 入力 | 対応（SysEx 含む） | 対応（MIDI 1.0 に変換できるイベントのみ） | 生 `clap_event_midi` のみ（note dialect 変換なし） |
| JACK MIDI 出力 | 対応 | 対応（MIDI 1.0 に変換できるイベントのみ） | MIDI 1.0 に変換できるイベントのみ |
| `info` のパラメータ一覧 | 対応 | 対応 | `Open` 後は取得可能。`info` / `Probe` は不明（`unknown`） |
| プログラム一覧 | 対応 | `Probe` と `Open` 後の `Instance.ProgramLists` / `ProgramNames` で取得可能。`Info` には含まれない | 概念なし（`NumPrograms` は常に nil） |
| プログラム切り替え | VST2 ホスト / ラッパーで対応 | `format/vst3.Instance.SetProgram` と `Hosted` 経由で VST2 / VST3 ラッパーが対応。CLI / JACK に UI はない | 未対応（概念なし） |
| パラメータ操作 UI | なし | なし | なし |
| CLI / JACK の state 保存・復元 | JACK は `-state` / `-save-state` に対応。CLI はなし | JACK は `-state` / `-save-state` に対応。CLI はなし | JACK は `-state` / `-save-state` に対応。CLI はなし |
| ラッパー経由の state | VST2 内部は bank / program chunk、VST3 / CLAP 内部は完全 state | VST2 内部は bank / program chunk、VST3 / CLAP 内部は完全 state | VST2 内部は bank / program chunk、VST3 / CLAP 内部は完全 state |
| レイテンシ表示 | `Info` と `info` で表示 | `info` で表示 | `Open` 後の `Info` と `info` で表示（descriptor-only `Probe` は unknown） |
| レイテンシ補償 | JACK の出力ポート遅延と VST2 `AEffect.initialDelay` | JACK の出力ポート遅延と VST3 ラッパー `getLatencySamples` | JACK の出力ポート遅延 |
| トランスポート / time info | JACK transport を `Host.TimeInfoFunc` へ設定 | JACK transport を `ProcessContext` へ変換 | JACK transport を `ProcessContext` へ変換 |
| ラッパーのメインスレッド固定 | 対応（`pluginhost` の共通メインスレッド） | 対応（`pluginhost` の共通メインスレッド） | 対応（`pluginhost` の共通メインスレッド） |
| モジュールの保持 | `Close` でアンロード | 終了まで保持（`KeepModuleLoaded`） | `lib/clap` に `KeepModuleLoaded` があるが `format` / ラッパーは未公開 |
| macOS / Windows | 未検証。Linux 以外の VST2 ローダは未実装 | macOS / Windows バンドルは未対応 | macOS バンドルは明示的に非対応、Windows 未検証 |

補足:

- `plugwith` は情報表示専用で、音声処理は行わない。
- `plugwith-jack-client` は 1 プロセス 1 プラグイン。チェイン、複数インスタンス、オフラインレンダリングは未実装。
- `plugwith-vst2` / `plugwith-vst3` は 1 つの共有ライブラリにつき内部プラグイン 1 つ。同じ設定で複数インスタンスは作れるが、異なる内部プラグインを使うには別名の `.so` が必要。
- ラッパーは VST2 / VST3 / CLAP の内部プラグインをホストできるが、内部プラグインのフォーマットによって state・パラメータ・MIDI・エディタの対応範囲が異なる。この差を埋めるのが本書の中心課題である。

### 1.3 形式間パリティの現状

「同じ機能を 3 形式で同じように使えるか」という観点で見ると、現状は次の差が残る。

| 能力 | VST2 | VST3 | CLAP | 目標 |
| --- | --- | --- | --- | --- |
| 能力情報の取得 | `Probe` がインスタンスを作る | `Probe` がインスタンスを作る | descriptor のみ | 全形式で同じ深さの `Probe` を用意する。重い probe は opt-in にする |
| state | bank / program chunk と `Info` の latency / tail | `format/vst3.State` / `Instance.State` / `SetState` | `format/clap.State` / `SetState` / `HasState` | JACK の `-state` / `-save-state` とラッパー state で使用する |
| レイテンシ / テール | `Info.LatencySamples` / `TailSamples`、`AEffect.initialDelay`、`effGetTailSize` | `Info.LatencySamples` / `TailSamples`、ラッパーの latency / tail | `Info.LatencySamples` / `TailSamples`、JACK のポート遅延 | 全形式で `Info` と JACK / ラッパーへ伝える |
| トランスポート | JACK transport を `Host.TimeInfoFunc` へ設定 | JACK / VST3 ラッパーから `ProcessContext` を設定 | JACK から `ProcessContext` を設定 | JACK / 外側ホストの transport を各形式へ変換する |
| output parameter changes | VST3 / CLAP 内部の変更を `audioMasterAutomate` へ転送 | 内部変更を `outputParameterChanges` へ転送 | 内部変更を `ProcessResult.ParameterChanges` で受ける | ラッパーへ伝える（JACK はパラメータホストを持たない） |
| note dialect | VST2 MIDI / SysEx | MIDI 1.0 に変換できるイベントのみ | 入力は raw MIDI 固定。`lib/clap` は note event を扱える | note port の dialect を見て変換する |
| float64 | 対応 | 対応 | `lib/clap` は対応、`format` / JACK は float32 固定 | JACK / `format` でも選択可能にする |
| ラッパーの state | VST2 chunk + パラメータ | 内部 VST3 の component / controller state + パラメータ | 内部 CLAP の state + パラメータ | 内部 state を丸ごと保存・復元する |
| モジュール保持 | アンロード | 終了まで保持 | `lib/clap` の `KeepModuleLoaded` を `format` へ公開 | 共通オプションにする |

### 1.4 重要な制約

#### プラットフォーム・ビルド

- 実機検証は Linux のみ。macOS の VST2 `.vst` バンドル、Windows の `.dll`、macOS / Windows の VST3 / CLAP は未検証または非対応。
- Go 1.26 以降が必要（`go.mod` は `go 1.26.11`）。cgo が使える C / C++ コンパイラが必要。
- VST2 は cgo、VST3 は C++ shim、CLAP は `lib/clap` の C シムを使う。VST3 の C++ オブジェクトのため外部リンカが必要。
- `plugwith-jack-client` は JACK 2 の開発ファイルと `libjack` を必要とする。JACK サーバは自動起動せず（`NoStartServer`）、ポートも自動接続しない。
- `-gui` は X11 の `DISPLAY` が必要。X11 接続は pure Go の `github.com/jezek/xgb` を使う。
- CLAP / VST3 のヘッダは同梱済み。追加の SDL / JUCE 依存はない。
- VST3 のバンドル解決は Linux の `Contents/<machine>-linux/*.so` を前提とする。macOS / Windows のバンドルレイアウトには対応しない。
- CLAP の macOS バンドル（ディレクトリ）は `lib/clap.Preflight` で明示的に拒否する。Linux の `.clap` 共有ライブラリのみ対象。
- Nix の `checkPhase` は `"true"` で、`nix build` / `nix flake check` では Go テストが実行されない。

#### VST2 上流ライブラリ

- `pipelined.dev/audio/vst2` の `dlerror()` 解放バグは `lib/vst2/vst_linux.go` の自前ローダで回避した。`dlerror()` の戻り値は解放しない。
- `lib/vst2.Plugin.Close` はコールバックマップの登録キー（`*C.CPlugin`）を使って `unregisterCallback` する。上流の `Plugin.Close` リークは再発しない。
- `AEffect` ミラーは `lib/vst2/effect.go` が C 側のサイズとオフセットを起動時に照合する。一致しなければ `EffectHeader` は無効を返す。64 ビット環境で確認済み、32 ビットは未検証。
- `effEditTop` は `lib/vst2.PlugEditTop` として公開されている。
- 上流の plugin API と host API の排他は、`lib/vst2` の C シムで吸収している。上流は引き続き型 alias とバッファ型のために import している。

#### 音声処理・リアルタイム性

- JACK のリアルタイムスレッド内で、MIDI 変換、イベントリスト構築、バッファ拡張時の再確保、ログ出力など Go の割り当てやロックが発生する。
- 通常のバッファサイズでは動作するが、厳密なリアルタイム性（割り当て禁止、ロック禁止、優先度制御）は保証しない。
- VST3 / CLAP は activate 時の最大ブロックを最低 8192 フレームとし、JACK のバッファがそれを超える場合は 1 サイクルを複数の `process` に分割する。分割処理は 1 回の `process` と同じ結果になる保証はない。
- VST2 は JACK のバッファが大きくなったとき、process callback 内でプラグインのバッファを再確保する。
- VST3 の activate / deactivate と CLAP の停止待ちはメインスレッドとオーディオスレッドの同期を伴う。CLAP の停止待ちは最大 500ms。
- JACK のポート構成はプラグインの宣言に依存する。VST2 はカテゴリとフラグ、VST3 は audio bus / event bus、CLAP は audio-ports / note-ports を使う。音声 bus も event bus も持たないプラグインは起動エラーになる。複数 bus はチャンネル数へ合算して平坦化する。

#### スレッドモデル

- CLAP の create / activate / deactivate / destroy と GUI 操作は「メインスレッド」で行う必要がある。
- `format/clap.Probe` は `LockOSThread` で probe 全体を 1 本の OS スレッドに固定する。JACK の CLAP / VST3 runtime も `LockOSThread` する。
- ラッパー（`plugwith-vst2` / `plugwith-vst3`）は、内部 VST3 / CLAP のインスタンス作成から破棄までを `runtime/pluginhost` の共通メインスレッド 1 本に固定する。`pluginhost` は `runtime.LockOSThread` した専用 goroutine を持ち、非オーディオの `Hosted` 呼び出しをすべてそこへディスパッチする（`ProcessFloat` / `ProcessDouble` はオーディオスレッドに残す）。
- `lib/clap` の thread-check は `pw_host_new` 時に記録した `pthread_self()` と比較する。ラッパーの内部 CLAP はこの専用スレッドで生成されるため、`init` / `activate` / `on_main_thread` / `timer` / `destroy` はプラグインから見ても同じメインスレッドになる。VST3 も component / controller の生成から terminate まで同じスレッドで扱う。
- 外側ホスト（DAW）のメインスレッドと `pluginhost` の専用スレッドは別である。X11 やプラグインのメインスレッドコールバックは専用スレッドで直列化されるため、ホストの GUI スレッドとは一致しない。
- VST3 の `IRunLoop` は `IPlugFrame` 経由でのみ提供する。`IHostApplication` の host context 経由では提供しない。
- ホストが `IRunLoop` を提供しない場合、`plugwith-vst3` の内部エディタ idle は既定で無効。`PLUGWITH_VST3_IDLE_THREAD=1` で補助スレッドを使えるが、CLAP / JUCE ではメインスレッド規約違反により UI がフリーズすることがある。

#### GUI

- 対応プラットフォームは X11 のみ。Wayland ネイティブ、macOS、Windows のエディタ表示は未対応。
- `DISPLAY` がない場合は GUI を開けない。GUI を閉じると JACK クライアント全体が終了する。
- エディタを持たないプラグインに `-gui` を指定するとエラーになる。ただし判定は形式ごとに異なる（`HasEditor` / `HasGUI` / X11 対応）。
- 埋め込み表示はホストの X11 親ウィンドウにプラグインの子ウィンドウを入れる方式。ホストは子ウィンドウを消去・再描画しない。描画はプラグイン自身のタイマーや run loop に依存する。
- VST2 は `effFlagsHasEditor` を持つプラグインのみ対応。`effEditGetRect` がサイズを返さない場合は 640x480 を既定値に使う。エディタ idle は約 60Hz。
- VST3 は `IEditController::createView("editor")` と `IPlugView::isPlatformTypeSupported("X11EmbedWindowID")` による埋め込みのみ。フローティング表示は未対応。`IPlugViewContentScaleSupport` があっても content scale 1.0 を通知するだけ。`IPlugView::onKeyDown` / `onWheel` は転送しない。
- CLAP は `clap.gui` の X11 API を使う。`get_preferred_api` があればその API / モードに従い、なければ埋め込みを試す。Wayland セッションでは Xwayland の埋め込みが黒くなる場合があるため、フローティング対応プラグインではフローティングを既定にする。
- CLAP の `get_resize_hints` によるリサイズヒント適用は未対応。`set_scale` は埋め込み時に 1.0 を通知する。フローティングウィンドウの transient、サイズ・位置の保存は未対応。
- 古い `clap-juce-extensions` を使うプラグイン（Odin2 など）は `clap_plugin_gui.show()` が false を返すことがある。子ウィンドウが作成済みなら表示を継続し、ラッパーでは 50ms 後に一度だけ `show()` を再試行する。
- 高 DPI スケーリング、GUI のサイズ・位置の保存は未対応。

#### state・パラメータ・MIDI

- CLI には state の保存・復元、プリセット管理、セッション復元、パラメータ操作 UI がない。JACK は `-state` / `-save-state` で state を保存・復元する。
- ラッパーの state chunk は、ラッパー設定、内部プラグインの完全 state（VST2 は bank / program、VST3 は component / controller、CLAP は `clap.state`）、正規化パラメータ値を保存する。古いラッパーが保存した VST2 の生 chunk は、完全 state のデコードに失敗したときだけフォールバックとして適用する。
- ラッパーの state は内部プラグインのパス・ID を含む。復元時はこのパス・ID を設定済みの値と照合し、一致しない state はパラメータも内部 chunk も適用せず拒否する。state からの内部プラグイン切り替えはできない。
- VST3 の program list は `format/vst3.Instance.ProgramLists` / `ProgramNames` で取得し、`SetProgram` が unit の program change パラメータを設定する。program change パラメータを持たないプラグインは一覧のみで、切り替えと現在プログラムは不明になる。VST3 が複数の program list を持つ場合、ラッパーは先頭のリストだけを公開する。VST2 ラッパーは `AEffect.numPrograms` / `effSetProgram`、VST3 ラッパーは `IUnitInfo` と `kIsProgramChange` パラメータで見える。`Hosted.Program` は不明を 0 で表すため、program change パラメータを持たないプラグインをラッパー経由で見ると現在プログラムは 0 に見える。CLAP にはプログラムの概念がない。
- VST3 / CLAP のエディタで変更したパラメータは、VST3 ラッパーでは controller の `performEdit` として通知する。VST3 / CLAP 内部の process 中オートメーションは、VST2 ラッパーでは `audioMasterAutomate`、VST3 ラッパーでは `outputParameterChanges` へ転送する。ホストからのパラメータ変更は内部プラグインへ渡る。
- VST3 ラッパーは内部 VST2 の `Automate` を output parameter changes 用キューへ、`BeginEdit` / `EndEdit` / `UpdateDisplay` を controller の `IComponentHandler` 用キューへ分けて渡す。両キューは 4096 件のリングバッファで、あふれた新規イベントだけを捨てる（V2-11 対応）。control キューの配信は `Controller::flushEdits` が呼ばれるエディタ idle に依存するため、エディタを開かないホストでは配信されない（X-20）。
- VST3 の MIDI CC は `IMidiMapping` が返すパラメータに変換し、マップされていない CC は破棄する。note expression / chord / scale など MIDI 1.0 に変換できないイベントは破棄する。
- CLAP の入力は `clap_event_midi`（SysEx は `clap_event_midi_sysex`）固定。`clap_event_note` への変換は行わない。`CLAP_NOTE_DIALECT_CLAP` しか受け付けないプラグインにはノートが届かない。
- CLAP の `clap.state` / `clap.latency` / `clap.tail` / transport は `format/clap` から公開され、JACK とラッパーで使用する。`format/clap` が未公開なのは double 処理と `Requests` の一部フィールド。
- `clap.request_restart` は JACK のメインスレッドで deactivate / activate するが、ラッパーでは `EditorIdle` 経由でしか処理されない。`clap.request_process` は要求フラグを記録するだけで処理状態を変更しない。
- VST2 ラッパーの `effProcessEvents` は MIDI のみ転送し、SysEx 入力は破棄する。内部からの MIDI / SysEx 出力は VST2 ホストへ転送する。

#### その他の制約

- 1 つの VST3 モジュールが複数の audio module class を公開する場合、`info` は同じパスを持つ複数項目を表示する。`plugwith-jack-client` では `-plugin-id` で選択する必要があり、未指定で複数ある場合はエラーになる。
- 1 ファイルに複数プラグインを含む bundled CLAP では、同じ `path` を持つ JSON エントリが複数並ぶ。テキスト表示も `Path:` が複数回現れる。
- 複数の audio bus は JACK のチャンネル数へ合算して平坦化される。bus ごとの区別は JACK ポートに残らない。
- VST3 のモジュールは `ModuleExit` / `dlclose` 中の補助スレッドによるクラッシュを避けるため、probe 子プロセスと JACK クライアントではプロセス終了まで保持する。モジュールの明示的なアンロード・再ロードはできない。
- VST3 の `Info.LatencySamples` / `TailSamples` は `info` に表示し、JACK の出力ポート遅延にも使う。
- 内部 VST2 の `AEffect` 入出力数は state 復元前に確定する必要がある。初回ロード時は環境変数か設定ファイルが必要。
- ラッパー設定は環境変数（`PLUGWITH_VST2_PLUGIN` / `PLUGWITH_VST3_PLUGIN` など）、明示設定ファイル（`PLUGWITH_*_CONFIG`、なければ共有ライブラリの隣の sidecar `<so>.conf` または `<stem>.conf`）、`-ldflags -X` の既定値の順にマージする。空のフィールドだけが下位から埋まる。現状は環境変数でプラグインを指定すると sidecar が読まれない（X-18）。
- VST2 の `AEffect` とコールバック橋渡しの C シムは残る。上流の plugin API は `-tags plugin` と host 側 API が排他で、汎用 dispatcher や `audioMaster` 公開、`AEffect` アクセスもないため、完全置換できない。
- Linux のみ検証。Nix パッケージの c-shared ビルドと生成した `.so` のロードは、過去ログでは未実行。

### 1.5 上限値・固定値

| 項目 | 値 | 出典 |
| --- | --- | --- |
| スタンドアロン probe のタイムアウト | 30 秒 | `runtime/standalone/sandbox.go` |
| probe 子プロセスの出力保持 | 4096 バイト | `runtime/standalone/sandbox.go` |
| VST2 パラメータ / プログラム一覧 | 4096 件 | `format/vst2/inspect.go` |
| VST2 state chunk | 64 MiB | `lib/vst2/plugin.go` |
| VST3 パラメータ / program list | 4096 件 | `lib/vst3/shim.h` |
| VST3 unit（program list の対応付け） | 4096 件 | `lib/vst3/shim.h` |
| VST3 probe の 1 ブロック出力イベント | 256 件 | `lib/vst3/shim.h` |
| VST3 ラッパーの 1 ブロック出力イベント | 4096 件 | `runtime/vst3plugin/shim.cpp` |
| VST3 の MIDI / event data | 1024 バイト | `lib/vst3/shim.h`, `runtime/vst3plugin/shim.h` |
| VST3 の保留エディタ parameter change | 4096 件 | `lib/vst3/shim.cpp` |
| CLAP 1 ファイル内プラグイン数 | 4096 件 | `lib/clap/module.go` |
| CLAP features | 256 件 | `lib/clap/module.go` |
| CLAP 音声 / note ポート | 256 件 | `lib/clap/instance.go` |
| CLAP 1 ポートのチャンネル数 | 1024 | `lib/clap/instance.go` |
| CLAP 1 ブロックのイベント | 4096 件 | `lib/clap/events.go` |
| CLAP パラメータ | 4096 件 | `lib/clap/params.go` |
| CLAP state | 64 MiB | `lib/clap/state.go` |
| CLAP activate の最大ブロック | 1,048,576 フレーム | `lib/clap/instance.go` |
| CLAP timer | 16 個、最小 8ms | `lib/clap/instance.go` |
| VST3 / CLAP の JACK activate 最大ブロックの下限 | 8192 フレーム | `runtime/jack/vst3.go`, `runtime/jack/clap.go` |
| CLAP 停止待ち | 500ms | `runtime/jack/clap.go` |
| GUI / idle の Pump 間隔 | 16ms | `runtime/jack/clap.go`, `runtime/jack/vst3.go` |
| VST2 エディタ idle | 約 60Hz | `gui/x11/vst2.go` |
| 既定エディタサイズ | 640x480 | `gui/x11/x11.go` |
| ラッパーの state chunk | 64 MiB | `runtime/vst2plugin/state.go`, `runtime/vst3plugin/state.go` |
| ラッパーの state パラメータ数 | 65536 件 | 同上 |
| ラッパーの state 文字列 | 1 MiB | 同上 |
| ラッパーの MIDI イベント | 4096 件 | `runtime/vst2plugin/plugin.go`, `runtime/vst3plugin/bridge.go` |
| VST3 ラッパーのパラメータ / プログラム | 4096 件 | `runtime/vst3plugin/bridge.go` |
| VST3 ラッパーの編集キュー（automation / control 各） | 4096 件 | `runtime/vst3plugin/edits.go` |
| VST2 ラッパーの `effGetParamName` / `Display` / `Label` | 8 バイトで切り詰め | `runtime/vst2plugin/vst2defs.go` |

### 1.6 優先順位

1. **High の安全性・ハング**: `CL-06`（CLAP GUI ライフサイクル）、`V2-11`（VST3 ラッパーの編集キュー）、`X-02`（probe timeout）、`X-14`（state の任意パス）、`X-17`（ラッパーのメインスレッド固定）、`X-21`（cgo export の panic）は対応済み。
2. **形式パリティの中核**: `X-27`（`Hosted` の能力不足）、`V3-06`〜`V3-10`（VST3 の state / output changes / context / programs / bus）、`CL-11`〜`CL-16`（CLAP の state / latency / transport / double / requests / keep-loaded）、`V2-13`（VST2 の latency / tail、対応済み）。
3. **形式判定・scan・設定・state の整合性**: `X-01`、`X-03`〜`X-05`、`X-12`、`X-13`、`X-15`、`X-16`、`X-18`、`V3-02`、`V3-05`、`V3-12`、`CL-17`、`CL-18`。
4. **リアルタイム性・トランスポート**: `X-06`、`X-07`、`V2-05`、`CL-13`、`V3-08`。
5. **GUI の残り**: `X-08`、`X-19`、`X-20`、`CL-07`、`CL-08`、`V3-01`、`X-26`。
6. **ビルド・CI・テスト**: `X-23`、`X-24`。
7. **ドキュメント・デッドコード**: `DOC-*`、`X-09`〜`X-11`、`X-28` / `X-29`。

## 2. チェックリスト

凡例: `[ ]` は未完了、`[x]` は現行コードで完了を確認したもの。詳細な根拠と対応案は「3. 詳細な課題点」の同名 ID を参照する。同じ ID が複数の runtime / 形式に現れる場合は、その runtime / 形式にも影響するという意味。

### 2.1 横断（形式共通）

- [x] **X-00** VST2 の `dlerror` 解放バグを `lib/vst2` の自前ローダで回避する（旧 `V2-01`）。
- [x] **X-00b** VST2 の `Plugin.Close` リークと `effEditTop` の数値依存を解消する（旧 `V2-04`）。
- [ ] **X-01** 形式判定を 1 箇所に集約する。現状も standalone / JACK / pluginhost の 3 実装があり、standalone は `.so` を VST3 優先、JACK / pluginhost は VST2 優先で判定する。
- [x] **X-02** probe のタイムアウトを子プロセス・孫プロセス・fd 3 まで含めて確実にする。
- [ ] **X-03** `scan` を VST3 / CLAP に拡張するか、少なくとも「探索対象外」を結果に明示する。
- [ ] **X-04** `runInfo` / `runScan` のエラー件数、空行、`-short`、JSON 形状、不明 format を修正する。
- [ ] **X-05** 存在しないディレクトリを渡しても、他のディレクトリの走査を継続できるようにする。
- [ ] **X-06** リアルタイムスレッド内の割り当て・ロック・ログを削減する。
- [x] **X-07** JACK transport / time info / レイテンシ補償を VST2 / VST3 / CLAP に配線する。JACK の `jack_transport_query` を VST2 `TimeInfo` / VST3 `ProcessContext` / CLAP transport へ変換し、出力ポートへ latency を設定する。
- [ ] **X-08** X11 の `PollForEvent` が恒久的にエラーを返した場合に無限ループせず、エディタを終了する。
- [ ] **X-09** `Hosted` 抽象の形式固有フィールドを整理し、JACK / ラッパーの共通処理を集約する。
- [ ] **X-10** 重複している MIDI 長、バージョン、カテゴリ、設定、state、形式判定のユーティリティを統合する。
- [ ] **X-11** デッドコードを削除し、`Bridge.Close` の `closed` など未使用・未設定のフラグを整理する。
- [ ] **X-12** `Open` / `Probe` / `ModulePath` の入口でパスを絶対化・正規化し、キャッシュキーと state のパスを統一する。
- [ ] **X-13** `VersionNumber` の位取りと `UniqueIDFor` の一意性を修正し、パス変更でホストの ID が変わらないようにする。
- [x] **X-14** state chunk からの任意プラグイン・パスの再ロードを禁止し、設定済みパス / ID との照合を必須にする。state に記録された選択が設定と一致しない場合は、パラメータも内部 chunk も含めて state 全体を拒否する。
- [ ] **X-15** state のパラメータ復元を index 優先から ID 優先（VST2 は index）に変更する。
- [ ] **X-16** state 形式に前方互換性とチェックサムを追加し、`HasInner` の意味を実際の chunk の有無に合わせる。
- [x] **X-17** ラッパーの内部 VST3 / CLAP のインスタンス生成から破棄までを 1 本の OS スレッドに固定する。`runtime/pluginhost` の共通メインスレッドがオーディオ処理以外の全 `Hosted` 呼び出しをディスパッチする。
- [ ] **X-18** sidecar 設定を環境変数でプラグインを指定した場合にも読み、フィールド単位でマージする。
- [ ] **X-19** ラッパー内の CLAP / VST3 エディタに XEmbed の `EMBEDDED_NOTIFY`、子ウィンドウ map、フォーカス処理を追加する。
- [ ] **X-20** エディタの有無に関係なく、CLAP / VST3 の main-thread 要求と timer を処理するサービスを設ける。
- [x] **X-21** VST2 dispatch / VST3 export / VST2 host callback の cgo 境界で panic を recover し、エラー値に変換する。CLAP ラッパーは現行ツリーにないため対象外（`lib/clap` のホストコールバックは C 実装で Go export を持たない）。
- [ ] **X-22** VST3 / CLAP / VST2 のモジュール・プラグインのライフサイクルを統一し、`KeepLoaded` / `KeepAlive` の共通オプションを設ける。
- [ ] **X-23** Nix / CI のビルド・テスト設定を修正する（`B-01`〜`B-09`）。
- [ ] **X-24** `runtime/standalone`、`runtime/pluginhost`、JACK 結合、X11、ラッパーの回帰テストを追加する（`T-01`〜`T-08`）。
- [ ] **X-25** 形式非依存の `Kind` から VST2 カテゴリへの変換で、不明を Effect ではなく Unknown にする。
- [ ] **X-26** CLI / JACK / ラッパーで `HasEditor` の意味を統一し、「controller がある」と「X11 view を作れる」を分ける。
- [x] **X-27** `Hosted` に VST3 / CLAP の完全 state / latency / tail / transport / output parameter changes を追加し、内部状態をラッパーから扱えるようにする（新規）。
- [ ] **X-28** ラッパーの環境変数取得を `os.Getenv` と libc `getenv` で統一する（新規）。
- [ ] **X-29** 非 Linux の `Preflight` と `Open` の対応判定を一致させる（新規）。

### 2.2 VST2

#### 2.2.1 共通（`format/vst2`, `lib/vst2`）

- [x] **V2-01** VST2 の in-process ロードで `dlerror` バグを踏まない。`lib/vst2/vst_linux.go` は `dlerror()` を解放しない。
- [x] **V2-02** `Preflight` が Linux で任意のディレクトリを VST2 として許可しない。`format/vst2/preflight.go` はディレクトリを拒否する。
- [x] **V2-03** `AEffect` ミラーのレイアウトを起動時に検証する。`lib/vst2/effect.go` の `EffectAvailable` / `EffectHeader` が C 側と照合する（32 ビット実機は未検証）。
- [x] **V2-04** 上流の `Plugin.Close` リークと `effEditTop` の数値依存を解消する。`lib/vst2` がコールバックを正しいキーで解除し、`PlugEditTop` を公開する。
- [x] **V2-06** VST2 エディタと audio thread の同時呼び出しを直列化する。`lib/vst2.Plugin` の `Dispatch` と `ProcessFloat` / `ProcessDouble` は同じ mutex を共有する（GUI が audio を待たせる副作用は X-06）。
- [ ] **V2-05** JACK の VST2 ホストが `ProcessLevel` を realtime のまま固定している。process callback の前後で realtime / user を切り替える。
- [x] **V2-13** VST2 の latency / tail を `Info` とラッパーへ公開する（新規）。`format/vst2.Info` に `LatencySamples` / `TailSamples` を追加し、負値は 0、`effGetTailSize == 1` は無限テールとして正規化する。VST2 ラッパーの `initialDelay` / `effGetTailSize`、JACK の表示と出力ポート遅延へ接続した。`audioMasterGetInputLatency` / `OutputLatency` はホスト自身の遅延として `format/vst2.Host.InputLatency` / `OutputLatency` で公開し、VST2 ラッパーは外側ホストへフォワードする。
- [ ] **X-12** パス正規化と state の `Config.Plugin` の絶対化を統一する。
- [ ] **X-13** VST2 の `VersionNumber` / `UniqueIDFor` とラッパーの ID 生成を修正する。
- [ ] **X-22** VST2 のアンロード方針を VST3 / CLAP の `KeepLoaded` と統一する。
- [ ] **X-24** VST2 の 32 ビット、ローダ異常系、ラッパー state のテストを追加する。

#### 2.2.2 スタンドアロン CLI

- [ ] **X-01** 拡張子のない `.so` を standalone では VST3、JACK / pluginhost では VST2 と判定する差を解消する。
- [x] **X-02** probe のハングを修正する。
- [ ] **X-03** VST2 以外の `scan` を実装するか、対象外を明示する。
- [ ] **X-04** JSON / エラー表示を修正する。
- [ ] **X-05** `scan` の存在しないディレクトリ処理を修正する。
- [ ] **X-12** `Probe` / `Open` のパス正規化を統一する。
- [x] **V2-13** VST2 の latency / tail を `info` に表示する。

#### 2.2.3 JACK クライアント

- [ ] **V2-05** `ProcessLevel` を process callback の前後で realtime / user に切り替える。
- [ ] **X-06** リアルタイムスレッド内の割り当て・ロック・ログを削減する。
- [x] **X-07** JACK transport / time info / レイテンシ補償を追加する。
- [ ] **X-08** X11 エラー時の無限ループを修正する。
- [ ] **X-01** 形式判定の不整合を修正する。
- [x] **V2-13** `Host.TimeInfo` と latency / tail を JACK のポート遅延へ反映する。
- [x] **V2-06** エディタと audio の Plugin 呼び出しは `lib/vst2` の mutex で直列化される（リアルタイム性の副作用は X-06）。

#### 2.2.4 VST2 ラッパー（`plugwith-vst2`）

- [x] **X-14** state からの任意プラグイン再ロードを禁止する。一致しない state は丸ごと拒否する。
- [ ] **X-15** state のパラメータ復元を ID 優先にする（VST2 内部は index）。
- [ ] **X-16** state 形式の前方互換性と `HasInner` を修正する。
- [ ] **X-18** sidecar 設定のマージ条件を修正する。
- [ ] **V2-07** state / 設定変更後に表示名・vendor・product をホストへ反映する。
- [ ] **V2-08** 内部 VST2 の `effEditOpen` / `effSetChunk` の失敗を検出して返す。
- [ ] **V2-09** `ParamDisplayAt` が値を無視する問題を修正する。
- [ ] **V2-10** 内部 VST2 への time info の虚偽回答を修正する。
- [ ] **V2-12** `Resume` 失敗を外側ホストへ伝える、または無音理由を明示する。
- [x] **V2-13** `effGetTailSize` / latency を内部プラグインの値へ対応させる。`effGetTailSize` は `Hosted.Tail()`、`AEffect.initialDelay` は `Hosted.Latency()` を使う。
- [x] **X-21** VST2 dispatch / VST3 export の panic を recover する。
- [ ] **X-25** 不明カテゴリを Effect にしない。
- [ ] **X-26** `HasEditor` の意味を統一する。
- [ ] **X-28** VST2 ラッパーの環境変数取得を libc 経由に統一する。

#### 2.2.5 VST3 ラッパー（`plugwith-vst3`）

- [x] **V2-11** VST3 ラッパーの編集キューを発生源・用途別に分け、`beginEdit` / `endEdit` を捨てないようにする。
- [x] **X-14** state からの任意プラグイン再ロードを禁止する。一致しない state は丸ごと拒否する。
- [ ] **X-15** state のパラメータ復元を ID 優先にする。
- [ ] **X-16** state 形式の前方互換性と `HasInner` を修正する。
- [ ] **X-18** sidecar 設定のマージ条件を修正する。
- [ ] **V2-08 / V2-09 / V2-10** 内部 VST2 の editor / display / time info を修正する。
- [x] **V2-13** 内部 VST2 の latency / tail を VST2 / VST3 ホストへ伝える。`Hosted.Latency()` / `Tail()` は `format/vst2.Info` の正規化済みの値を使う。
- [x] **X-21** VST2 dispatch / VST3 export の panic を recover する。
- [ ] **X-25** 不明カテゴリを Effect にしない。
- [ ] **X-26** `HasEditor` の意味を統一する。
- [ ] **X-28** 環境変数取得を libc 経由に統一する。

### 2.3 VST3

#### 2.3.1 共通（`format/vst3`, `lib/vst3`）

- [ ] **V3-01** `HasEditor` を「edit controller がある」ではなく「X11 view を作れる」で判定する。
- [ ] **V3-02** `ModulePath` のアーキテクチャ・補助ライブラリ選択を修正する。現状は優先アーキテクチャの後、他アーキテクチャや任意の `.so` へフォールバックする。
- [x] **V3-03** ラッパーが内部プラグインのレイテンシ・テール・output parameter changes を伝えるようにする。VST3 ラッパーの latency / tail / output changes、VST2 ラッパーの `initialDelay` / tail / output changes を内部値へ接続した。VST3 ラッパーの未知テールは `kNoTail`、無限テールは `kInfiniteTail`、VST2 ラッパーの未知 / 無限テールは `1` として扱う。
- [ ] **V3-04** 再 activate 失敗後に無音のまま復帰しない状態を修正する。
- [x] **V3-06** `format/vst3` に component / controller state を公開する（新規）。`format/vst3.State` / `SetState` と `Hosted` 接続を追加し、ラッパー state と JACK の `-state` / `-save-state` で使用する。CLI は音声処理を行わないため state 永続化の対象外。
- [x] **V3-07** `format/vst3` に `OutputParameterChanges` を公開し、JACK / ラッパーへ伝える（新規）。`format/vst3.OutputParameterChanges` と `Hosted.TakeOutputParameterChanges` を追加し、VST2 ラッパーは `audioMasterAutomate`、VST3 ラッパーは `outputParameterChanges` へ転送する。JACK はパラメータホストを持たないため通知先がない。
- [x] **V3-08** `format/vst3` に `ProcessContext` / transport を公開し、JACK transport から設定する（新規）。JACK の transport を `ProcessContext` へ変換して process 前に設定し、VST3 ラッパーは外側 VST3 ホストの `ProcessContext` を `Hosted.SetTimeInfo` へ転送する。
- [x] **V3-09** `format/vst3.Instance` に program list / program 名 / current program / SetProgram を公開し、`Hosted` のプログラム API へ接続する（新規）。program change パラメータの unit と stepCount から index を求め、`SetProgram` は正規化値 `index / stepCount` を設定する。
- [x] **V3-10** `format/vst3` に bus 一覧を公開する。`Info.Buses` に audio / event bus の media type・direction・main / aux・channel 数・名前を追加し、JACK の `sidechain_in_*` と `plugwith info` へ反映した（新規）。
- [ ] **X-12** `Probe` / `Open` のパスを絶対化し、`Info.Path` と state のパスを統一する。
- [ ] **X-13** VST3 の `Info.Version` とラッパーの class ID をパス非依存にする。
- [ ] **X-22** VST3 の `KeepModuleLoaded` / `KeepProbeAlive` を共通オプションにする。
- [ ] **X-24** VST3 の state / output changes / context / program / bus のテストを追加する。state / output changes / context / program / bus は実フィクスチャで検証済み。JACK の sidechain ポート計画と `pluginhost` の multibus 平坦化は単体テストで検証する。X-24 全体としては JACK 結合・X11・ラッパー越しの回帰テストが残る。

#### 2.3.2 スタンドアロン CLI

- [ ] **X-03** VST3 の `scan` と明示パス対応を追加する、または結果に「未対応」を明示する。
- [ ] **X-04** JSON / エラー表示を修正する。
- [ ] **X-12** `Probe` のパスを正規化する。
- [ ] **V3-01** `info` の `Editor: no` と `Open` 後の `HasEditor` の差を仕様として明記する。
- [x] **V3-09** `info` のプログラム表示と `Open` 後の program list API の差を整理する。`info` は `Probe` のスナップショット、`Open` 後は `Instance.ProgramLists` / `ProgramNames` / `CurrentProgram` / `SetProgram` を使う。`Open` の `Info` にプログラム一覧を詰めない方針は維持する。
- [ ] **DOC-09** `HasEditor` の意味を README と `info` で統一する。

#### 2.3.3 JACK クライアント

- [ ] **V3-01** `-gui` の事前チェックと実際の `createView` の結果を一致させる。
- [ ] **V3-04** 再 activate 失敗を致命的状態として扱い、UI / ログ / クライアント停止で明示する。
- [ ] **V3-07** output parameter changes を JACK のパラメータ / ホスト通知へ反映する。JACK クライアントはパラメータホストを持たないため、現状は通知先がない。
- [x] **V3-08** JACK transport を `lib/vst3.ProcessContext` へ変換する。
- [ ] **V3-11** `restartComponent` のフラグ（IO / latency / parameter / MIDI CC など）を種類別に処理し、`RefreshInfo` を呼ぶ（新規）。
- [ ] **X-06** リアルタイムスレッド内の割り当て・ロック・ログを削減する。
- [x] **X-07** JACK transport / time info / レイテンシ補償を追加する。
- [ ] **X-08** X11 エラー時の無限ループを修正する。
- [ ] **X-12** モジュールパスの正規化を修正する。
- [ ] **X-22** モジュールのアンロード・再ロード方針を整理する。
- [x] **V3-03** JACK のレイテンシ補償に `Info.LatencySamples` を使う。

#### 2.3.4 VST2 ラッパー（`plugwith-vst2`）

- [ ] **V3-01** 内部 VST3 の `HasEditor` で VST2 ホストの editor フラグが誤らないようにする。
- [x] **V3-03** 内部 VST3 のレイテンシ・テールを VST2 ホストへ伝える。`effGetTailSize` は `Hosted.Tail()`、`AEffect.initialDelay` は `Hosted.Latency()` を使う。
- [x] **V3-06 / V3-07 / V3-08** 内部 VST3 の state / output changes / process context を `Hosted` 経由で VST2 ラッパーへ接続する。3 項目とも接続済み。
- [x] **V3-09** 内部 VST3 の program list を `Hosted` 経由で VST2 ラッパーへ接続する。`Hosted.NumPrograms` / `ProgramName` / `Program` / `SetProgram` が内部 VST3 の値を返し、VST2 の `AEffect.numPrograms` / `effSetProgram` / `effGetProgramName` から見える。
- [x] **X-14** state の任意パスを修正する。パス / ID が設定と一致しない state は拒否する。
- [ ] **X-15 / X-16** state の ID/index、前方互換性を修正する。
- [x] **X-17** 内部 VST3 のメインスレッド固定を修正する。`pluginhost` の共通メインスレッドが component / controller の生成から破棄までを扱う。
- [ ] **X-18** sidecar 設定のマージ条件を修正する。
- [ ] **X-19** 内部 VST3 エディタの XEmbed 処理を追加する。
- [ ] **X-20** エディタなしでも VST3 の restart / run loop を処理する。
- [x] **X-21** VST3 export の panic を recover する。
- [ ] **X-25** 不明カテゴリを Effect にしない。
- [ ] **X-26** `HasEditor` の意味を統一する。
- [ ] **V3-11** 内部 VST3 の restart flag をラッパー側でも処理する。

#### 2.3.5 VST3 ラッパー（`plugwith-vst3`）

- [ ] **V3-01** 内部 VST3 の `HasEditor` を X11 view の有無で判定する。
- [x] **V3-03** 内部 VST3 のレイテンシ・テール・output parameter changes を VST3 ホストへ伝える。latency / tail は内部値へ接続し、未知テールは `kNoTail`、無限テールは `kInfiniteTail` を返す。output changes は `outputParameterChanges` へ転送する。
- [ ] **V3-05** `SetState` で内部プラグインのロード失敗をパススルーで隠さない。
- [x] **V3-06 / V3-07 / V3-08** 内部 VST3 の state / output changes / process context を VST3 ホストへ伝える。3 項目とも接続済み。
- [x] **V3-09** 内部 VST3 の program list を VST3 ホストへ伝える。`Hosted` のプログラム API を `IUnitInfo` と `getProgramName` へ接続し、内部 VST3 の program change パラメータを `kIsProgramChange` として外側 VST3 ホストへ公開する。
- [ ] **V3-12** VST3 ラッパーのパラメータ ID に index ではなく内部プラグインの安定 ID を使う（新規）。
- [x] **X-14** state の任意パスを修正する。パス / ID が設定と一致しない state は拒否する。
- [ ] **X-15 / X-16** state の ID/index、前方互換性を修正する。
- [x] **X-17** 内部 VST3 のメインスレッド固定を修正する。`pluginhost` の共通メインスレッドが component / controller の生成から破棄までを扱う。
- [ ] **X-18** sidecar 設定のマージ条件を修正する。
- [ ] **X-19** 内部 VST3 エディタの XEmbed 処理を追加する。
- [ ] **X-20** エディタなしでも VST3 の restart / run loop を処理する。
- [x] **X-21** VST3 export の panic を recover する。
- [ ] **X-25** 不明カテゴリを Effect にしない。
- [ ] **X-26** `HasEditor` の意味を統一する。
- [x] **V2-11** 編集キューを用途別に分ける。
- [ ] **V3-11** 内部 VST3 の restart flag をホストへ反映する。

### 2.4 CLAP

#### 2.4.1 共通（`lib/clap`, `format/clap`）

- [x] **CL-04** `Open` 後に `Info` の MIDI / パラメータ情報を埋める。`format/clap.Open` は `infoFromInstance` で Inputs / Outputs / MIDI / NumParams / HasEditor を埋める。
- [ ] **CL-01** descriptor / port_type の NULL チェックを追加する。`describeDescriptor` は `C.GoString(d.id)` / `d.name` の前に NULL を見ず、`readAudioPortsLocked` は `info.port_type` をそのまま `C.GoString` する。
- [ ] **CL-02** `format/clap.OpenOptions` の SampleRate / MinFrames / MaxFrames を実際に使うか、フィールドを削除する。有効値は `Activate` 引数で上書きされる。
- [ ] **CL-03** process status、イベント数上限、note dialect の扱いを修正する。`lib/clap` は note event を扱えるが、`format/clap` の入力変換は raw MIDI 固定。
- [x] **CL-11** `format/clap` に `State` / `SetState` / `HasState` を公開する（新規）。ラッパー state と JACK の `-state` / `-save-state` で使用する。
- [x] **CL-12** `format/clap.Info` に latency / tail を追加し、CLI / JACK / ラッパーへ伝える（新規）。
- [x] **CL-13** `format/clap` に `ProcessContext` / transport を公開する（新規）。
- [ ] **CL-14** `format/clap` に double 処理を公開する（新規）。`lib/clap.ProcessDouble` と `SupportsDouble` はあるが、`format/clap.Process` は float32 固定。
- [ ] **CL-15** `format/clap.Requests` を `lib/clap.Requests` の全フィールドへ拡張する（新規）。現状は Restart / Process / Callback の 3 つだけを公開し、parameter rescan / clear / flush、state dirty、latency / tail changed、port rescan を捨てている。
- [ ] **CL-16** `format/clap.OpenOptions` に `KeepModuleLoaded` を公開する（新規）。`lib/clap` の `Options` / `OpenOptions` にはある。
- [ ] **CL-17** 同じ `.clap` を独立した 2 つの `lib/clap.Module` で開いた場合の `clap_entry` 共有をパス単位にする（新規）。現状の参照カウントは Module 単位。
- [ ] **CL-18** CLAP の plugin ID 選択を大文字小文字を区別しない形に統一する（新規）。`pluginhost.selectCLAPInfo` は `EqualFold`、`lib/clap.selectPlugin` は完全一致。
- [ ] **CL-19** パラメータ rescan / clear / flush を受けたときに `clapHosted.params` のキャッシュを更新する（新規）。
- [ ] **X-12** `Probe` のパスを正規化する（`Open` は絶対パス、`Probe` は入力パスを保持）。
- [ ] **X-22** CLAP の `KeepAlive` / アンロード方針を VST3 と共通化する。

#### 2.4.2 スタンドアロン CLI

- [ ] **CL-09** CLAP の `info` を descriptor のみから拡張するか、その制限を明示する。`lib/clap.Module.Probe` はインスタンスを作って能力情報を返せるが、`format/clap.Probe` は `module.Plugins()` だけを使う。
- [ ] **CL-01** NULL descriptor でクラッシュしないようにする。
- [x] **CL-12** latency / tail を `info` に表示する。
- [x] **X-02** probe のハングを修正する。
- [ ] **X-03** CLAP の `scan` を実装する、または「未対応」を明示する。
- [ ] **X-04** JSON / エラー表示を修正する。
- [ ] **X-12** `Probe` のパスを正規化する。

#### 2.4.3 JACK クライアント

- [ ] **CL-03** note dialect を見て `clap_event_note` に変換する経路を追加する。
- [ ] **CL-08** `-gui` の事前チェックを `HasGUI` ではなく X11 対応で行う。
- [ ] **CL-10** 再 activate 失敗を致命的状態として扱う。
- [x] **CL-13** JACK transport を `lib/clap.ProcessContext` へ変換する。
- [ ] **CL-14** float64 処理を JACK から選択できるようにする。
- [ ] **CL-15** parameter rescan / state dirty / latency / tail / port rescan を処理する。
- [ ] **X-06** リアルタイムスレッド内の割り当て・ロック・ログを削減する。
- [x] **X-07** JACK transport / time info / レイテンシ補償を追加する。
- [ ] **X-08** X11 エラー時の無限ループを修正する。
- [ ] **X-12** パス正規化を修正する。
- [ ] **X-22** CLAP のアンロード方針を整理する。
- [ ] **CL-05** JACK の停止時に `stop_processing` が audio thread で確実に走るようにする（現状は 500ms 待って諦める場合がある）。

#### 2.4.4 VST2 ラッパー（`plugwith-vst2`）

- [ ] **CL-05** 内部 CLAP の `Suspend` で `stop_processing` を audio thread に実行させる。
- [x] **CL-06** 内部 CLAP GUI の create 前 / destroy 後 / `closed(was_destroyed)` を正しく扱う。`CheckEditorSize` は未作成ではキャッシュだけを返し、destroy 済み GUI への `hide` を抑止する。
- [ ] **CL-07** CLAP の parameter module を Unit として扱わない。`ParamInfo.Unit` と `ParamLabel` が `info.Module` を返している。
- [ ] **CL-10** 再 activate 失敗を致命的状態として扱う。
- [ ] **CL-11 / CL-12 / CL-13 / CL-14 / CL-15** 内部 CLAP の state / latency / transport / double / requests を `Hosted` 経由で VST2 ラッパーへ接続する。
- [ ] **CL-16** 内部 CLAP を `KeepModuleLoaded` できるようにする。
- [ ] **CL-17** 同じ `.clap` の複数インスタンスを扱う場合の entry 共有を修正する。
- [x] **X-14** state の任意パスを修正する。パス / ID が設定と一致しない state は拒否する。
- [ ] **X-15 / X-16** state の ID/index、前方互換性を修正する。
- [x] **X-17** 内部 CLAP のメインスレッド固定を修正する。`pluginhost` の共通メインスレッドで `clap.Open` / activate / GUI / timer / close を実行する。
- [ ] **X-18** sidecar 設定のマージ条件を修正する。
- [ ] **X-19** 内部 CLAP エディタの XEmbed 処理を追加する。
- [ ] **X-20** エディタなしでも CLAP の main-thread 要求 / timer を処理する。
- [x] **X-21** CLAP export の panic を recover する。現行ツリーに CLAP ラッパーはないため対象外（`lib/clap` のホストコールバックは C 実装で Go export を持たない）。将来 CLAP ラッパーを追加する場合は `internal/panicguard` を同じように使う。
- [ ] **X-25 / X-26** カテゴリ不明、`HasEditor`。
- [ ] **CL-18** plugin ID の大文字小文字を統一する。
- [ ] **CL-19** parameter rescan / clear / flush を `clapHosted` に反映する。

#### 2.4.5 VST3 ラッパー（`plugwith-vst3`）

- [ ] **CL-05 / CL-07** 内部 CLAP の停止処理、parameter module を修正する。CL-06 の GUI ライフサイクルは対応済み。
- [ ] **CL-10** 再 activate 失敗を致命的状態として扱う。
- [ ] **CL-11 / CL-12 / CL-13 / CL-14 / CL-15** 内部 CLAP の state / latency / transport / double / requests を VST3 ホストへ接続する。
- [ ] **CL-16** 内部 CLAP を `KeepModuleLoaded` できるようにする。
- [ ] **CL-17** 同じ `.clap` の複数インスタンスを扱う場合の entry 共有を修正する。
- [ ] **CL-18** plugin ID の大文字小文字を統一する。
- [ ] **CL-19** parameter rescan / clear / flush を `clapHosted` に反映する。
- [x] **X-14** state の任意パスを修正する。パス / ID が設定と一致しない state は拒否する。
- [ ] **X-15 / X-16** state の ID/index、前方互換性を修正する。
- [x] **X-17** 内部 CLAP のメインスレッド固定を修正する。`pluginhost` の共通メインスレッドで `clap.Open` / activate / GUI / timer / close を実行する。
- [ ] **X-18** sidecar 設定のマージ条件を修正する。
- [ ] **X-19** 内部 CLAP エディタの XEmbed 処理を追加する。
- [ ] **X-20** エディタなしでも CLAP の main-thread 要求 / timer を処理する。
- [x] **X-21** CLAP export の panic を recover する。現行ツリーに CLAP ラッパーはないため対象外（`lib/clap` のホストコールバックは C 実装で Go export を持たない）。将来 CLAP ラッパーを追加する場合は `internal/panicguard` を同じように使う。
- [ ] **X-25 / X-26** カテゴリ不明、`HasEditor`。

### 2.5 ドキュメント

- [ ] **DOC-01** `README.md` の「既知の制限」を runtime 別に整理し、`plugwith` / `plugwith-jack-client` / `plugwith-vst2` / `plugwith-vst3` のどこを指すか明記する。
- [ ] **DOC-02** `README.md` の VST3 / CLAP の state・パラメータ・レイテンシ記述を実装と一致させる。`format/clap` にはパラメータ参照 API があるが、state / latency / double / transport の公開はこれからである。
- [ ] **DOC-03** `README.md` の「今後の予定」から実装済み項目（VST3 のパラメータ収集など）を外し、未実装項目だけにする。
- [ ] **DOC-04** `README.md` の scan 制限に、VST3 の明示パスが「結果もエラーも出さず捨てられる」こと、CLAP の明示 `.clap` がエラーになることを追記する。
- [ ] **DOC-05** `README.md` の「1 つの共有ライブラリにつき 1 つの内部プラグイン」を「1 つの `.so` は 1 つの内部プラグイン設定を持つ。同じ設定で複数インスタンスは作れる」と正確に書く。
- [ ] **DOC-06** CLAP の現状（`info` は descriptor のみ、`scan` 未対応、state / latency / プリセット未実装）を README と利用者向け文書に反映する。
- [ ] **DOC-07** `README.md` のライセンス節にプロジェクト本体の `UNLICENSE`（パブリックドメイン）を明示し、`default.nix` の `meta.license` を設定する。
- [ ] **DOC-08** README / 利用者向け文書の重複・古い記述を整理し、本書を現状把握の基準にする。
- [ ] **DOC-09** VST3 の `Editor:` が probe では常に `no`、`Open` 後は edit controller の有無で `yes` になることを README に明記する。CLAP の `HasEditor` が X11 対応を意味しない点も書く。

### 2.6 ビルド・CI・テスト

- [ ] **B-01** `default.nix` の `checkPhase = "true";` を削除するか、`go test ./...` を実行する。
- [ ] **B-02** `default.nix` の VST3 バンドルパスを `x86_64-linux` 固定からホストアーキテクチャ依存にする。
- [ ] **B-03** `default.nix` の `version` と実行時 `Version` を `-ldflags -X` で一致させる。
- [ ] **B-04** `lib.cleanSource` の対象を整理し、ログ・ビルド成果物・一時ファイルを Nix ソースに含めない。
- [ ] **B-05** CI の path filter に `**/*.cpp`、`**/*.nix`、`**/*.md` などを追加する。
- [ ] **B-06** CI に `go vet ./...`、`go test -race ./...`、`nix build` を追加する。
- [ ] **B-07** `.gitignore` に `/result`、`*.log`、`.tmp-arion-*`、`*.vst3/`、`*.clap`、`*.conf` などを追加する。
- [ ] **B-08** `flake.nix` の `description = "infolista";` をプロジェクトの説明に更新する。
- [ ] **B-09** `go.mod` の `go 1.26.11` を `go 1.26` とし、必要なら `toolchain` でパッチ版を指定する。
- [ ] **T-01** `runtime/standalone` の `reorderArgs`、`probePlugin`、timeout、子プロセス失敗、JSON 形状、不明 format のテストを追加する。現状は VST2 表示関数のテストだけ。
- [ ] **T-02** `runtime/pluginhost` の `detectFormat`、`ApplyConfig`、`VersionNumber`、`UniqueIDFor`、`selectVST3Info` / `selectCLAPInfo` の異常系テストを追加する。現状は VST2 内部アダプタのテストが中心。
- [ ] **T-03** JACK の process / buffer / sample rate / shutdown を実 JACK またはモックで検証する結合テストを追加する。
- [ ] **T-04** X11 の接続、XEmbed、フォーカス、`PollForEvent` エラー、リサイズのテストを追加する。現状はサイズ計算のテストだけ。
- [ ] **T-05** ラッパーの sidecar + 環境変数、state の ID/index、ロード失敗時の state 復元、time info の回帰テストを追加する。VST3 ラッパーの c-shared ロードテストは VST2 内部の 1 ケースだけ。
- [ ] **T-06** `cmd/plugwith-vst2` / `cmd/plugwith-vst3` の c-shared を実ホストからロードする結合テストを追加する。VST3 ラッパーは `runtime/vst3plugin/integration_test.go` で VST2 内部を 1 ケース確認するが、VST2 ラッパーと VST3 / CLAP 内部は未検証。
- [ ] **T-07** state デコーダ、CLAP descriptor、VST2 event byteSize、MIDI メッセージ長の fuzz テストを追加する。
- [ ] **T-08** `go test -race` を CI に入れ、cgo / スレッド / GUI 周りの競合を検出する。

## 3. 詳細な課題点

### 3.1 新規課題（2026-12-05 追加）

#### X-27 `Hosted` に VST3 / CLAP の完全 state / latency / tail / transport / output changes がない（High / Medium・対応済み）

- 根拠（X-27 前）:
  - `runtime/pluginhost/pluginhost.go` の `Hosted` は `GetChunk` / `SetChunk` を持つが、latency / tail / time info / process context / output parameter changes のメソッドがない。
  - `runtime/pluginhost/inner_vst3.go` の `GetChunk` / `SetChunk` は常に nil、`inner_clap.go` も同様。
  - `runtime/vst3plugin/shim.cpp` の `getLatencySamples()` は 0、`getTailSamples()` は `kNoTail`。
  - `lib/vst3` は `State` / `OutputParameterChanges` / `ProcessContext` を、`lib/clap` は `State` / latency / tail / `ProcessContext` を持つが、`Hosted` から到達できない。
- 影響: 内部が VST3 / CLAP のラッパーは state・レイテンシ・テール・トランスポート・output automation をすべて失う。形式パリティの根本的な不足。
- 対応: `Hosted` に次の共通 API を追加し、各形式のアダプタで実装した。
  - `State() ([]byte, error)` / `SetState([]byte) error`（VST2 は bank / program chunk を内包、VST3 は component / controller、CLAP は `clap.state`）
  - `Latency() (samples int, ok bool)` / `Tail() (samples int, ok bool)`（無限テールは `InfiniteTail` = -1、`ok=true`）
  - `SetTimeInfo(*vst2.TimeInfo)`（VST3 / CLAP アダプタが process context / transport へ変換する）
  - `TakeOutputParameterChanges() []ParamChange`
  - `CanSaveState() bool` / `CanRestoreState() bool`
- `vst2Hosted` / `vst3Hosted` / `clapHosted` の `GetChunk` / `SetChunk` も共通 state へ接続した。既存ラッパーの state chunk は内部 VST3 / CLAP の完全 state を保存・復元する。VST3 ラッパーの `getLatencySamples` / `getTailSamples` は内部値を使う。
- 実際の利用箇所:
  - ラッパー state は `Hosted.State` / `SetState` を優先し、旧 VST2 の生 chunk だけをフォールバックとして適用する。
  - VST3 ラッパーは `Latency` / `Tail` / `TakeOutputParameterChanges` を `getLatencySamples` / `getTailSamples` / `outputParameterChanges` へ接続し、外側 VST3 の `ProcessContext` を `SetTimeInfo` へ転送する。
  - VST2 ラッパーは `Latency` / `Tail` / `TakeOutputParameterChanges` を `AEffect.initialDelay` / `effGetTailSize` / `audioMasterAutomate` へ接続し、外側 VST2 の time info を `SetTimeInfo` へ転送する。
  - JACK は `format/vst3` / `format/clap` の state と JACK transport を使い、`-state` / `-save-state` で state を保存・復元する。VST2 は bank / program chunk を保存する。
- 検証: `runtime/pluginhost` の state envelope、transport 変換、VST2 / VST3 / CLAP の state・latency・tail・output automation、`format/vst3` / `format/clap` の state・context・parameter changes のネイティブフィクスチャテスト、JACK の state / transport 変換テスト、ラッパーの output changes / process context テストを追加した。

#### V2-13 VST2 の latency / tail が `Info` とラッパーに出ていない（Medium・対応済み）

- 根拠（V2-13 前）:
  - `lib/vst2.Plugin` は `TailSize()` を持ち、`AEffect.InitialDelay` も読めたが、`format/vst2.Info` には latency / tail のフィールドがなかった。
  - VST2 ラッパーは `AEffect.initialDelay` と `effGetTailSize` を内部プラグインの値へ接続しておらず、JACK のポート遅延にも反映していなかった。
- 対応:
  - `format/vst2.Info` に `LatencySamples` / `TailSamples` を追加した。latency は `AEffect.InitialDelay`、tail は `effGetTailSize` から収集する。
  - `format/vst2` の `normalizeLatencySamples` / `normalizeTailSamples` で負値を 0、`effGetTailSize == 1` を VST3 `kInfiniteTail` / CLAP `UINT32_MAX` と同じ `^uint32(0)` に正規化する。`^uint32(0)` を超える tail は truncate せず sentinel に clamp する（最大値そのものは sentinel と同じビットになるため区別できない）。tail は dispatch だけで取得できるため、AEffect ヘッダが読めない環境でも `Info.TailSamples` を埋める。
  - VST2 ラッパーは `AEffect.initialDelay` を `Hosted.Latency()`、`effGetTailSize` を `Hosted.Tail()` から設定する。`Hosted.Latency()` / `Tail()` は `format/vst2.Info` の正規化済みの値を返すため、`format/vst2` とラッパーで境界値の解釈が分岐しない。`AEffect.initialDelay` は int32 なので、内部 VST3 / CLAP の uint32 latency が MaxInt32 を超える場合は MaxInt32 に clamp する。32-bit の `Hosted.Latency()` / `Tail()` も uint32 を int へ変換する際に MaxInt へ clamp し、負値へのラップを防ぐ。
  - JACK は `Info.LatencySamples` を単一の情報源として起動表示と出力ポート遅延に使い、`instLatency` の重複した正規化を削除した。
  - `format/vst2.Host` に `InputLatency` / `OutputLatency` を追加し、`audioMasterGetInputLatency` / `OutputLatency` に答える。これらはホスト自身の遅延を返す API であり、内部プラグインの `InitialDelay` とは意味が異なる。JACK / standalone では既定の 0 が正しく、VST2 ラッパーは外側ホストへフォワードする。
- 影響: 内部 VST2 の遅延・テールは `Info`、JACK、VST2 / VST3 ラッパーへ一貫した値で伝わる。ホスト自身の入出力遅延はプラグインの遅延と混同せず、別 API として扱える。
- 検証: `format/vst2` の正規化テスト（負値、0、1、有限値、uint32 超、bad magic 時の tail）、`runtime/standalone` の表示テスト（有限・無限・不明）、`runtime/pluginhost` の既存フィクスチャテスト（42 / 321）と正規化テスト、`runtime/vst2plugin` の `initialDelay` clamp / `effGetTailSize` テストで確認する。

#### V3-06 `format/vst3` に state がない（High / Medium・対応済み）

- 根拠: `format/vst3.State` / `Instance.State` / `SetState` と `Hosted` の state API が接続され、ラッパー state の inner chunk に component / controller state が入る。JACK は `-state` / `-save-state` で同じ state をファイルへ保存・復元する。
- 影響: VST3 内部プラグインの modulation・内蔵シーケンス・controller 設定がラッパー state と JACK セッションに保存される。
- 対応案: `format/vst3.State`（Component / Controller）と `Instance.State` / `SetState` を公開し、`Hosted` の state API と JACK の state ファイルへ接続する。
- 検証: `format/vst3` の state round-trip / controller なし / malformed / close 後 / 復元失敗時の保留オートメーション破棄、`runtime/pluginhost` の VST3 envelope と Hosted state round-trip、`runtime/jack` の state envelope に加えて、実フィクスチャで component / controller の両 half・片 half・空 part・未知 part・ファイル経由の保存復元を確認する。未知 part は前方互換のため無視し、`component` / `controller` のどちらも持たない state と空の既知 part は拒否する。

#### V3-07 VST3 の output parameter changes が失われる（Medium・対応済み）

- 根拠: `format/vst3.OutputParameterChanges` と `Hosted.TakeOutputParameterChanges` を追加した。VST3 ラッパーの `Component::process` は内部 changes を `outputParameterChanges` へ積み、VST2 ラッパーは `audioMasterAutomate` へ転送する。
- 影響: 内部 VST3 / CLAP のオートメーション（内蔵 LFO、シーケンサ、editor 操作）が外側ホストへ伝わる。JACK クライアントはパラメータホストを持たないため、通知先はラッパーのみ。
- 対応案: `TakeOutputParameterChanges` の結果を VST3 ラッパーでは `IParameterChanges`、VST2 ラッパーでは `audioMasterAutomate` に変換する。

#### V3-08 VST3 の process context / transport が未配線（Medium・対応済み）

- 根拠: `runtime/jack/vst3.go` は process 前に JACK transport を `vst3host.ProcessContext` へ変換して設定する。VST3 ラッパーは外側ホストの `ProcessData.processContext` を `Hosted.SetTimeInfo` へ転送する。
- 影響: テンポ同期、再生位置、ループ、拍子、トランスポート停止が VST3 プラグインへ伝わる。
- 対応案: JACK transport と外側 VST3 の process context を共通の `vst2.TimeInfo` 経由で `Hosted.SetTimeInfo` / `SetProcessContext` に接続する。

#### V3-09 VST3 の program list が `Open` インスタンスから使えない（Medium・対応済み）

- 根拠（V3-09 前）: `lib/vst3.Instance.ProgramLists` / `ProgramName` / `ProgramNames` はあったが、`format/vst3.Instance` は公開していなかった。`format/vst3.Probe` だけが `ProgramLists` を `Info` に詰め、`runtime/pluginhost/inner_vst3.go` の `NumPrograms` / `Program` / `SetProgram` は 0 / no-op だった。
- 対応:
  - `lib/vst3.Parameter` に `UnitID`、`lib/vst3.ProgramList` に `UnitID` を追加した。C++ shim は `ParameterInfo::unitId` と、`IUnitInfo::getUnitInfo` から program list を参照する unit を返す。
  - `format/vst3.Instance` に `ProgramLists` / `ProgramNames` / `ProgramName` / `CurrentProgram` / `SetProgram` を追加した。`SetProgram` は list の unit に対応する `kIsProgramChange` パラメータを探し、`index / stepCount` の正規化値を設定する。program change パラメータがないプラグインは一覧のみを返し、`CurrentProgram` は unknown、`SetProgram` は false になる。空 list では `ProgramName` / `CurrentProgram` / `SetProgram` はすべて失敗する。同一 unit に複数の program change パラメータがある場合や unit 未対応で候補が複数ある場合は、誤バインドを避けるため切り替えを行わない。
  - `runtime/pluginhost/inner_vst3.go` は `Hosted` の programs API をこの実装へ接続した。`Hosted` は単一のプログラム一覧しか持たないため、複数の program list がある場合は最初の非空リストを使う。`ParamInfo.ProgramChange` を追加し、`runtime/vst3plugin` は `kIsProgramChange` を外側 VST3 ホストへ渡す。
  - VST2 ラッパーは `AEffect.numPrograms` / `effSetProgram` / `effGetProgramNameIndexed` 経路が内部 VST3 の値を使う。`effSetProgram` は VST2 の規約どおり `value` のプログラム番号を使うよう `runtime/vst2plugin/plugin.go` を修正した。
- 影響: VST2 / VST3 ラッパーから内部 VST3 の program list が見え、program change パラメータを持つプラグインは切り替えできる。CLI / JACK にはプログラム選択 UI を追加していない。
- 検証: `lib/vst3` の program list unit ID と program change パラメータ、`format/vst3` の一覧・名前・current program・切り替え・program change パラメータなし・空 list・close 後・境界値、`runtime/pluginhost` の VST3 programs（program change あり / なし、空 list はラッパーから 0）、`runtime/vst2plugin` / `runtime/vst3plugin` の c-shared ラッパー経由の program list / 選択を実フィクスチャで確認する。Caster の独立検証で VST2 `effSetProgram` の value 渡しと空 list の `CurrentProgram` を修正し、最終的に合格。

#### V3-10 VST3 の bus 一覧が `format` にない（Low / Medium・対応済み）

- 根拠（V3-10 前）: `lib/vst3.Info.Buses` は audio / event bus を持つが、`format/vst3.Info` は `Inputs` / `Outputs` の合計だけを保持していた。JACK も複数 bus を平坦化し、`plugwith info` は bus ごとの情報を表示しなかった。
- 対応:
  - `lib/vst3.Bus` に `Type`（`BusMain` / `BusAux`）を追加し、C++ shim の `pwvst3_bus_info` に `bus_type` を追加した。`kAux` の audio 入力 bus が sidechain 入力になる。
  - `format/vst3.Bus` と `format/vst3.Info.Buses` を追加した。media type・direction・bus type は probe 子プロセスの JSON 境界でも安定する文字列（`audio` / `event`、`input` / `output`、`main` / `aux`）で表す。`Bus.IsSidechain` は aux audio 入力を判定する。
  - JACK の `makeVST3PortPlan` は `Info.Buses` がある場合、audio / event bus からチャンネル合計・MIDI port・sidechain チャンネルを求める。aux audio 入力チャンネルは `sidechain_in_*`、それ以外は従来どおり `audio_in_*` として登録する。チャンネル順はプラグインへ渡す bus 順のまま変えない。`Info.Buses` が空の場合は従来の `Inputs` / `Outputs` / MIDI チャンネル数へフォールバックする。
  - `plugwith info` は `Buses:` に有効な bus（channel 数が 1 以上）の本数の要約を表示し、`-short` 以外では bus ごとの media type・direction・type・channel 数・名前を表で表示する。
  - ラッパーは `Hosted` が bus 語彙を持たないため、従来どおり合計チャンネルの 1 bus へ平坦化する。sidechain / aux / 複数 event bus の区別が外側ホストに残らないことを README と `pluginhost.Description` のコメントに明記した。
- 影響: `plugwith info` と JACK クライアントからマルチバス構成を確認でき、sidechain 入力を main 入力と区別して patchbay に表示できる。ラッパー経由では平坦化が仕様として残る。
- 検証: `format/vst3` の `multibus` フィクスチャ（`PW_VST3_FIXTURE_MULTI_BUS=1`）で `Open` / `Probe` の bus 一覧、sidechain 判定、JSON 往復、bus 変換のコピーを確認する。`lib/vst3` で `BusType` と実フィクスチャの main / aux を確認する。`runtime/jack` で bus 一覧からの channel / MIDI / sidechain 計画、bus なしのフォールバック、不正 bus、`sidechain_in_*` の命名を確認する。`runtime/standalone` で要約・詳細表示と 0 チャンネル bus の除外を確認する。`runtime/pluginhost` で multibus 内部 VST3 が 3 in / 2 out の 1 bus に平坦化されることを確認する。

#### V3-11 VST3 の `restartComponent` フラグが種類別に処理されない（Medium）

- 根拠: `runtime/jack/vst3.go` の `service` は `TakeRestartFlags` の値をログに出すだけで、`RestartLatencyChanged` / `RestartIOChanged` / `RestartParamValuesChanged` / `RestartMIDICCAssignmentChanged` などを区別しない。`lib/vst3.Instance.RefreshInfo` は呼ばれない。`inner_vst3.EditorIdle` はどのフラグでも deactivate / activate するだけ。
- 影響: プラグインが IO やレイテンシを変更しても、JACK のポート・遅延・パラメータ表示が古いままになる。
- 対応案: フラグごとに処理を分ける。IO / latency 変更は `RefreshInfo` と JACK ポート再構成、parameter 変更は `Describe` の再取得、MIDI CC 変更は `IMidiMapping` の再構築を行う。

#### V3-12 VST3 ラッパーがパラメータ ID に index を使う（High / Medium）

- 根拠: `runtime/vst3plugin/bridge.go` の `goVST3ParamInfo` は `out.id = C.uint32_t(index)` としている。`shim.cpp` の `getParameterInfo` は `param.id` をそのまま `info.id` にコピーする。`inner_vst3.ParamInfo` は `ID: parameter.ID` を持っているが、外側ホストには渡らない。
- 影響: VST3 ホストから見た ParamID が内部プラグインの安定 ID ではなくなる。パラメータの追加・削除・並べ替えでオートメーションや state が別パラメータに結び付く。`wrapperState` は `ID` と `Index` の両方を保存するが、外側ホストの ID と一致しない。
- 対応案: `goVST3ParamInfo` で `out.id = info.ID` を返す。外側の ParamID から内部 index へのマップを `Bridge` に持たせ、`SetParamValue` / `ParamValue` / `ParamDisplay` / `applyInputParameterChanges` / `flushParameterEdits` を ID ベースに変換する。VST2 内部は VST2 の仕様どおり index を使う。

#### CL-11 `format/clap` に state がない（Medium・対応済み）

- 根拠: `format/clap` の `HasState` / `State` / `SetState` を `Hosted` の state API と JACK の state ファイルへ接続した。
- 影響: CLAP 内部プラグインの内蔵シーケンスや modulation がラッパー state と JACK セッションに保存される。
- 対応案: `format/clap` の state API をラッパー state の inner chunk と JACK の `-state` / `-save-state` に使用する。

#### CL-12 `format/clap` に latency / tail がない（Medium・対応済み）

- 根拠: `format/clap.Info` に `LatencySamples` / `TailSamples` を追加し、`Hosted` と JACK の表示・出力ポート遅延へ接続した。
- 影響: CLAP の遅延・テールが `info`、ラッパー、JACK へ伝わる。
- 対応案: `format/clap.Info` の値と `Hosted.Latency` / `Tail` を共通の `InfiniteTail` 表現へ変換する。

#### CL-13 `format/clap` に transport / process context がない（Medium・対応済み）

- 根拠: `format/clap.SetProcessContext` / `ProcessContext` を公開し、JACK は process 前に transport を設定する。VST2 / VST3 ラッパーは `Hosted.SetTimeInfo` 経由で同じ変換を使う。
- 影響: テンポ同期、再生位置、ループが CLAP プラグインへ伝わる。
- 対応案: JACK transport と外側ホストの transport を共通の `vst2.TimeInfo` へ集約し、CLAP の fixed-point transport へ変換する。

#### CL-14 `format/clap` が double 処理を公開しない（Low / Medium）

- 根拠: `lib/clap.Instance.ProcessDouble` / `SupportsDouble` はあるが、`format/clap.Process` は `ProcessFloat` 固定。JACK の CLAP runtime も float32 固定。
- 影響: 64 ビット音声を要求する CLAP プラグインを JACK で使えない。ラッパーは変換で対応しているが、JACK は未対応。
- 対応案: `format/clap.ProcessFrame` に double を追加するか `ProcessDouble` を公開し、JACK の `processMode` と接続する。

#### CL-15 `format/clap.Requests` が `lib/clap` の要求を捨てる（Medium）

- 根拠: `lib/clap.Instance.TakeRequests` は `ParameterRescan` / `ParameterClear` / `ParameterFlush` / `StateDirty` / `LatencyChanged` / `TailChanged` / `AudioPortsRescan` / `NotePortsRescan` を返すが、`format/clap.Requests` は `Restart` / `Process` / `Callback` の 3 つだけ。`runtime/jack/clap.go` と `runtime/pluginhost/inner_clap.go` はこの 3 つしか見ない。
- 影響: パラメータの再スキャン、state dirty、latency / tail の変更、ポート再スキャンが無視される。GUI / ホストの表示が古くなる。
- 対応案: `format/clap.Requests` を全フィールドへ拡張し、JACK とラッパーで処理する。特に `ParameterRescan` は `clapHosted.params` の再構築、`LatencyChanged` / `TailChanged` は `Info` の更新に使う。

#### CL-16 `format/clap` が `KeepModuleLoaded` を公開しない（Low）

- 根拠: `lib/clap.Options` / `OpenOptions` には `KeepModuleLoaded` があるが、`format/clap.Options` / `OpenOptions` にはない。
- 影響: VST3 の `KeepModuleLoaded` と方針を揃えられず、ラッパーで CLAP の終了時クラッシュを避ける選択肢がない。
- 対応案: `format/clap` の `Options` / `OpenOptions` に `KeepModuleLoaded` を追加し、`pluginhost.OpenOptions` から渡す。

#### CL-17 CLAP の `clap_entry` 参照カウントが Module 単位（Medium）

- 根拠: `lib/clap/module.go` のコメントと `moduleEntry` の実装。同じ `.clap` を独立した 2 つの `Module` で開くと、それぞれが `clap_entry.init` を呼び、片方の `Close` がもう片方の使用中に `deinit` / `dlclose` し得る。
- 影響: 将来、複数インスタンスや複数プラグインを同時に扱うと use-after-unload になる。現状の 1 プロセス 1 プラグインでは表面化しにくい。
- 対応案: `.clap` の絶対パスをキーに `moduleEntry` をプロセス内で共有する。`format/clap` / `pluginhost` の複数インスタンス対応時に必須。

#### CL-18 CLAP の plugin ID 選択が大小文字で揺れる（Low）

- 根拠: `lib/clap/module.go` の `selectPlugin` は `plugin.ID == pluginID` の完全一致。VST3 の `lib/vst3.selectAudioClass` は `strings.EqualFold` を使う。`runtime/pluginhost/pluginhost.go` の `selectCLAPInfo` は `strings.EqualFold` だが、この関数は現在 `ProbeDescription` からのみ使われ、`ProbeDescription` 自体に呼び出し元がない。
- 影響: `-plugin-id` の大文字小文字を間違えると CLAP だけが失敗する。VST3 と CLAP で ID の受け入れ方が異なる。state の ID をそのまま渡す経路でも同じ差が出る。
- 対応案: `lib/clap.selectPlugin` を `EqualFold` にするか、`pluginhost` 側で正規化した ID を渡す。`ProbeDescription` を使う経路を作る場合は同じ正規化を共有する。

#### CL-19 パラメータ rescan / clear / flush がキャッシュに反映されない（Medium）

- 根拠: `runtime/pluginhost/inner_clap.go` の `clapHosted.params` は `openCLAPHosted` で一度だけ構築される。`EditorIdle` は `TakeRequests` の `Restart` だけを見て、`ParameterRescan` / `ParameterClear` / `ParameterFlush` を処理しない。`format/clap` もこれらの要求を捨てる（CL-15）。
- 影響: プラグインがパラメータを追加・削除・改名しても、ラッパーのパラメータ一覧が古いままになる。`ParamInfo` / `NumParams` が実際とずれる。
- 対応案: `ParameterRescan` / `ParameterClear` で `a.params` を再構築し、外側ホストへ再通知する。`format/clap` に再取得 API を追加する。

### 3.2 既存の未解決課題（X-28 / X-29 は今回追加した横断項目）

X-28 / X-29 は今回の調査で見付かった新しい問題だが、形式固有ではなく横断的なためこの節に置いている。

#### X-01 形式判定が 3 箇所に重複し、同じパスで結果が変わる（Medium）

- 根拠:
  - `runtime/standalone/sandbox.go` の `probeInProcess` は `isCLAPPath` → `isVST3Path` → それ以外 VST2 の順。
  - `runtime/jack/run.go` の `detectFormat` と `runtime/pluginhost/pluginhost.go` の `detectFormat` は `.clap` / `.vst3` 拡張子を優先し、それ以外は VST2 → CLAP → VST3 の `Preflight` 順。
  - `format/vst2/preflight.go` は Linux でディレクトリを拒否し、`format/vst3/preflight.go` は `LooksLikeVST3` で VST3 入口を確認する。
- 内容: 拡張子のない `.so` が VST2 と VST3 の両方の入口を持つ場合、standalone は VST3、JACK / pluginhost は VST2 と判定する。CLAP の入口を持つ `.so` も standalone は VST2 / VST3、JACK は CLAP と判定し得る。
- 影響: `plugwith info` と `plugwith-jack-client` で同じパスの扱いが変わる。誤ったローダで `dlopen` する可能性がある。
- 対応案: `format.Detect` を 1 箇所に集約し、拡張子・バンドル構造・ELF シンボル・優先順位を共通化する。

#### X-02 probe のタイムアウトが子プロセス・孫プロセス・fd 3 で破れる（High・対応済み）

- 根拠: `runtime/standalone/sandbox.go` の `probePlugin`。`exec.CommandContext` は子プロセスを kill するが、`cmd.WaitDelay` を設定していない。`cmd.Stdout` / `cmd.Stderr` は `os/exec` のパイプコピーを伴い、結果用 fd 3 は `io.Copy` で読んでいる。`runErr := cmd.Run()` の後に `<-readDone` で待つ。
- 内容:
  - 子プロセスが helper プロセスを起動し、それが stdout / stderr / fd 3 を継承すると、子プロセスを kill してもパイプが閉じず、`cmd.Run` や `readDone` が戻らない。
  - `cmd.WaitDelay` がないため、`-timeout` を指定しても `plugwith info` / `scan` がハングし得る。
  - `probeResultWriter` は fd 3 が使えない場合に stdout へフォールバックする。隠しコマンド `__probe` を直接実行した場合、プラグイン出力が JSON を壊し得る。
- 影響: 壊れたプラグインの隔離という設計目的を満たせない。CI やユーザーのシェルがハングする。
- 対応案: `Cmd.WaitDelay` を設定する。`SysProcAttr.Setpgid` とプロセスグループ kill を使う。fd 3 の読み取りに期限を付ける。隠しコマンドの stdout フォールバックを廃止するか、結果を一時ファイルに書く。
- 対応: `probePlugin` は `Cmd.WaitDelay`、`Setpgid` による専用プロセスグループ、`killProbeProcess` によるグループ kill、fd 3 の読み取り期限を実装した。隠しコマンドは `PLUGWITH_PROBE_CHILD` がない場合にエラーとし、stdout へのフォールバックを廃止した。プロセス起動すらできない場合は in-process probe に戻さず失敗する。`-timeout 0` は無制限（usage / README に明記）。回帰テストは `runtime/standalone/sandbox_test.go`、`runtime/standalone/sandbox_script_test.go`、`runtime/standalone/probe_process_unix_test.go` と `runtime/standalone/testdata/hang.c`。

#### X-03 `scan` が VST3 を黙って捨て、CLAP を実質走査しない（Medium）

- 根拠:
  - `runtime/standalone/run.go` の `runScan` は `vst2host.PluginPaths` と `vst2.ScanPaths` を使う。結果も `info.VST2 == nil` を捨てる。
  - `format/vst2/scan.go` の拡張子は `vst2.FileExtension`（Linux では `.so`）のみ。
  - 明示された `.clap` ファイルは `PluginPaths` で追加されるが、`runScan` が `CLAP scanning is not implemented yet` を返す。明示された VST3 は結果に追加されず、エラーにもならない。
- 影響: ユーザーには VST3 が存在しないように見える。VST3 バンドル内の `.so` を VST2 として探索し、probe してから捨てる無駄もある。
- 対応案: 形式ごとの `Scan` / `PluginPaths` を用意し、`scan` で形式を混在表示する。少なくとも「探索対象外」であることを結果に明示する。

#### X-04 `runInfo` / `runScan` のエラー表示と JSON が不正確（Medium）

- 根拠: `runtime/standalone/run.go` の `runInfo` / `runScan`。
  - エラー entry が先頭にあると、最初の成功 entry の前に空行が入る（`idx > 0` を entry の位置で判定している）。
  - 失敗数を `len(probeErrs)` / `len(entries)` で計算するため、bundled CLAP の複数 info があると分母が水増しされる。
  - `-short` を JSON に適用しない。JSON は 1 件ならオブジェクト、複数なら配列で形が変わる。
  - `decodeProbeResponses` は不明な `Format` を VST2 としてデコードする。
- 影響: エラーメッセージの件数が実際と合わない。JSON 利用者が単一 / 複数を事前に知らないとパースできない。`-short` の意味が text と JSON で異なる。
- 対応案: 成功 entry だけを数える。常に配列を返す（または `version` フィールドで形を明示する）。`-short` を JSON にも適用する。不明な format はエラーにする。

#### X-05 存在しないディレクトリを 1 つ渡すと `scan` 全体が失敗する（Medium）

- 根拠: `format/vst2/scan.go` の `PluginPaths` は `os.Stat` のエラーを即 return する。`runtime/standalone/run.go` の既定ディレクトリは `ExistingDirs` で除外するが、明示指定されたディレクトリは除外しない。
- 影響: `plugwith scan dir1 missing dir2` が dir1 の結果も返さず失敗する。
- 対応案: 明示指定でも存在しないパスは警告してスキップするオプションを用意する。少なくとも他のディレクトリの走査は継続する。

#### X-06 リアルタイムスレッド内の割り当て・ロック・ログが広範囲に残る（Medium）

- 根拠（例）:
  - `runtime/jack/vst2.go` の `process` はバッファ拡張時に audio thread で `allocateLocked` を呼ぶ。
  - `runtime/jack/clap.go` の `clapInputs` / `clapOutputs` は毎ブロック `[][]float32` を割り当てる。
  - `runtime/jack/vst3.go` の `processBlock` は毎ブロック `[][]float32/64` を割り当てる。
  - `lib/vst3/instance.go` の `ProcessFloat` / `ProcessDouble` は毎ブロック `C.malloc` でポインタ配列を確保する。
  - `lib/clap/instance.go` の `ProcessFloat` は入力イベントのコピーとソート、出力イベントのスライスを毎ブロック割り当てる。
  - `runtime/jack/clap.go` / `runtime/jack/vst3.go` / `runtime/jack/vst2.go` は audio thread からログ出力する。
- 影響: GC スパイク、ロック競合、ページフォールトによる xrun。README でも「厳密なリアルタイム性は保証しない」とされているが、現状は「通常サイズで動く」レベル。
- 対応案: バッファ・イベント領域を activate 時に事前確保し、audio thread では再利用する。ログは lock-free なリングバッファに積み、メインスレッドで出力する。JACK の buffer size callback で再確保する経路も、事前の最大サイズ確保に寄せる。

#### X-07 JACK に transport / time info / latency compensation がない（Medium・対応済み）

- 根拠: `runtime/jack/transport_linux.go` が `jack_transport_query` を呼び、VST2 `Host.TimeInfoFunc`、VST3 `ProcessContext`、CLAP transport へ変換する。出力ポートには `Info.LatencySamples` を設定する。
- 影響: テンポ同期、トランスポート停止、レイテンシ補償が JACK から各形式へ伝わる。
- 対応案: JACK transport の BBT / frame / tempo を共通の `vst2.TimeInfo` へ変換し、既存の VST3 / CLAP 変換関数を再利用する。JACK 以外のプラットフォームでは transport クエリを無効化する。

#### X-08 X11 の `PollForEvent` エラーで無限ループになる（Medium）

- 根拠: `gui/x11/vst2.go`、`gui/x11/vst3.go`、`gui/x11/clap.go` の `pumpEvents` は、`PollForEvent` がエラーを返すと `continue` で同じループを回り続ける。
- 内容: X11 接続が切れた場合にメインスレッドがビジー状態になる。
- 影響: JACK クライアントが CPU を 100% 使用し、GUI も終了できなくなる。
- 対応案: 同じエラーが連続したら `return true`（エディタ終了）にする。少なくとも `xgb.Err` の種別を見て致命的エラーを区別する。

#### X-09 形式ごとのホスト処理が並置され、共通抽象化がない（Low / Medium）

- 根拠: `runtime/jack/vst2.go`、`runtime/jack/vst3.go`、`runtime/jack/clap.go` が `runVST*Client` をそれぞれ実装する。`runtime/pluginhost/inner_vst2.go` / `inner_vst3.go` / `inner_clap.go` も同様。
- 影響: バグ修正（メインスレッド、停止処理、イベント変換、バッファ管理、state、レイテンシ）を 3 箇所に反映する必要がある。実際に `clapHosted` と JACK CLAP で `stop_processing` の実装が異なる。
- 対応案: `Hosted` を拡張し、共通の `ProcessHost` のような最小インターフェースを定義する。少なくともエディタの X11 埋め込み・MIDI 変換・停止処理・state・latency は共通化する。

#### X-10 同じユーティリティが複数パッケージに重複している（Low）

- 根拠（例）:
  - `midiMessageLength`: `runtime/jack/vst2_midi.go`、`runtime/pluginhost/inner_vst2.go`、`runtime/vst2plugin/util.go`、`format/clap/events.go`
  - `versionNumber` / `fnv32` / `vst2Category` / `copyASCII`: `runtime/pluginhost/pluginhost.go` と `runtime/vst2plugin/util.go`
  - `config.go` / `state.go`: `runtime/vst2plugin` と `runtime/vst3plugin` がほぼ同一
  - `allocFloats` / `allocDoubles`: `runtime/jack/clap.go` と `runtime/jack/vst3.go`
  - 形式判定: 3 箇所（X-01）
- 影響: 一方だけ修正される（`X-25` の category、`X-18` の sidecar など）。コード量とテスト対象が増える。
- 対応案: 共通パッケージ（例: `internal/midi`、`internal/wrapperstate`、`format/detect`）へ集約する。

#### X-11 デッドコード・未使用 API・未設定フラグが残っている（Low）

- 根拠（例）:
  - `runtime/pluginhost/pluginhost.go` の `ProbeDescription` は呼び出し元がない。
  - `runtime/pluginhost/pluginhost.go` の `CopyASCII` は未使用。
  - `runtime/pluginhost/pluginhost.go` の `OpenVST2` / `OpenVST3` / `OpenCLAP` はテストと `runtime/vst2plugin/hosted.go` の補助関数だけ。
  - `runtime/vst2plugin/util.go` の `versionNumber` / `vst2Category` は未使用。
  - `runtime/vst3plugin/bridge.go` の `initialized` は設定されるが読まれない。
  - `runtime/vst3plugin/bridge.go` の `Bridge.Close` は `closed` を true にしないため、`closed` ガードが実質機能しない。
- 影響: 読者が実際の経路を誤解する。変更時にデッドコードも更新してしまい、さらに分裂する。
- 対応案: 未使用 API を削除するか、実際に使う経路へ統合する。`Bridge.Close` は `closed` を必ず設定する。

#### X-12 形式判定・パスの絶対化が形式ごとに不統一（Medium）

- 根拠:
  - `format/vst2.Open` は `filepath.Abs` する。
  - `format/clap.Open` は絶対パスを `lib/clap` に渡す。`format/clap.Probe` は `lib/clap.Module.Plugins()` の `Path`（入力パス）を保持する。
  - `format/vst3.Open` / `Probe` は `lib/vst3.Open` へ渡したパスをそのまま `Info.Path` に使う。`lib/vst3.ModulePath` は絶対化するが `Module.path` は入力のまま。
  - `runtime/pluginhost.ProbeDescription` とラッパー state の `Config.Plugin` は入力パスを保持する。
- 影響: 同じプラグインを相対パスと絶対パスで指定すると、`Info.Path` が変わったり、VST3 モジュールが二重にロードされたりする。state の `Config.Plugin` も相対パスのまま保存され、後から解決できなくなる。
- 対応案: `Open` / `Probe` の入口で必ず `filepath.Abs` と `filepath.Clean` を行い、キャッシュキーと state のパスを正規化する。

#### X-13 `VersionNumber` と `UniqueIDFor` の衝突・一意性の問題（Medium）

- 根拠:
  - `runtime/pluginhost/pluginhost.go` の `VersionNumber` は `1.2.13` と `1.3.3` がどちらも 1033 になる。4 番目の要素は加算されるだけで位取りがない。
  - `UniqueIDFor` は渡された文字列（パスを含む）に依存する。
  - `runtime/vst3plugin/bridge.go` の `pluginUIDs` は `SourcePath` / `SourceID` / 表示名 / バージョンから SHA-256 でクラス ID を作る。
- 影響: VST2 の vendor version が衝突する。同じプラグインでもパスが変わるとラッパーの Unique ID / VST3 クラス ID が変わり、ホストのプリセットやセッションが引き継げない。32 ビット FNV の衝突も検出しない。
- 対応案: `VersionNumber` を VST2 の慣例に合わせて位取りを定義し直す。Unique ID はプラグイン自身の Unique ID / CLAP ID を優先し、パスは最後のフォールバックにする。衝突検出を追加する。

#### X-14 state chunk が任意のプラグイン・パスをロードする（High）

- 根拠:
  - `runtime/vst2plugin/plugin.go` の `setChunk` は `decodeWrapperState` の `Config.Plugin` / `PluginID` をそのまま `openHosted` に渡していた。
  - `runtime/vst3plugin/bridge.go` の `SetState` は `state.Config.Plugin` をそのまま再ロードに使っていた。
- 内容: state chunk は VST2 ホストや DAW のプロジェクトファイルに保存される。信頼できない state を読み込むと、任意の共有ライブラリを `dlopen` させられる。パスや ID の許可リスト、sidecar 設定との照合、ユーザー確認がない。
- 影響: state ファイルを介した任意コード実行経路になり得る。少なくとも「別のプラグインへ勝手に切り替わる」という予期しない動作になる。
- 対応: state からのプラグイン切り替えを禁止した。
  - `runtime/pluginhost/identity.go` の `SelectionMatches` が照合の唯一の実装で、両ラッパーはこれだけを使う。比較では前後の空白、`.` / `..`、相対パスと絶対パスの違い、シンボリックリンク（`EvalSymlinks`、存在しないファイルは親ディレクトリで解決）を吸収する。ID は大文字小文字を区別しない。
  - `runtime/vst2plugin` の `setChunk` は `acceptStateSelection` で照合し、一致しなければ `refusing to restore state for a different inner plugin` を stderr に出して state 全体を無視する。パラメータと内部 chunk は適用せず、表示名・ベンダー・プロダクトも更新しない。再ロード経路（`openHosted` の呼び出し、`IOChanged` 通知）は削除した。
  - `runtime/vst3plugin` の `SetState` も同じ照合を行い、一致しなければ `false` を返す。`b.cfg` を書き換える前、`ensureHostLocked` を呼ぶ前に判定するため、state が `pluginhost.Open` を誘発することはない。
  - 記録側にパスも ID もない state は、切り替えを要求していないので受け入れる。逆に、ラッパー側に設定パスがないときにパスを名指す state は照合できないため拒否する。
  - 回帰テスト: `runtime/pluginhost/identity_test.go`（正規化・照合）、`runtime/vst2plugin/state_selection_test.go`（拒否・受理・実 VST2 ローダ）、`runtime/vst3plugin/state_selection_test.go` と `state_selection_native_test.go`（拒否・受理・実 VST3 ローダ）。

#### X-15 state のパラメータ復元が ID を無視して index で行われる（Medium）

- 根拠:
  - `runtime/vst2plugin/plugin.go` / `runtime/vst3plugin/bridge.go` は `stateParam.Index` だけを使って `SetParamValue` する。
  - `runtime/vst2plugin/state.go` / `runtime/vst3plugin/state.go` は state に `ID` と `Index` の両方を保存している。
- 影響: VST3 / CLAP のパラメータは ID が安定で index が変わり得る。プラグインのバージョンアップやパラメータの追加・削除で、別のパラメータに値が復元される。ID を保存している意味がない。
- 対応案: ID が非 0 の場合は ID で復元し、見つからない場合は index にフォールバックする。VST2 は ID が 0 なので index を使う、と明示する。

#### X-16 state 形式に前方互換性・チェックサムがなく、`HasInner` の意味が曖昧（Low / Medium）

- 根拠:
  - `runtime/vst2plugin/state.go` / `runtime/vst3plugin/state.go` は `version` を持つが、未知フィールドのスキップや末尾の拡張がない。壊れた文字列長・チャンク長は検出するが、全体のチェックサムはない。
  - `runtime/vst2plugin/plugin.go` の `getChunk` と `runtime/vst3plugin/bridge.go` の `GetState` は、内部 chunk が nil でも `HasInner: true` にする。
- 影響: 将来 state にフィールドを追加すると古い実装で `trailing bytes` エラーになる。破損 state が偶然パースされ得る。`HasInner` は「内部 chunk を含む」という意味に見えるが、実際は「内部プラグインが設定されている」に近い。
- 対応案: 長さ付き TLV 形式にする、または version ごとのデコーダを用意する。CRC / hash を追加する。`HasInner` を `len(InnerChunk) > 0` に合わせるか、フィールド名を `HasInnerPlugin` に変更する。

#### X-17 ラッパーの VST3 / CLAP メインスレッド契約が守られていない（High / 対応済み）

- 根拠:
  - `format/clap` / `lib/clap` は `Open` などの呼び出し側に `runtime.LockOSThread` を要求している。`Probe` は内部で probe 全体を固定する。
  - `format/vst3` / `lib/vst3` は `Instance` の作成・破棄をメインスレッドに固定するよう要求している。
  - `runtime/pluginhost/inner_clap.go` は `clap.Open` を呼ぶが `LockOSThread` しない。
  - `runtime/pluginhost/inner_vst3.go` は `vst3host.Open` を呼ぶが `LockOSThread` しない。
  - `runtime/vst2plugin` / `runtime/vst3plugin` はホストの cgo コールバックからこれらを呼ぶ。
  - `runtime/jack/clap.go` / `runtime/jack/vst3.go` は `LockOSThread` している。
- 内容: Go の goroutine は OS スレッドに固定されないため、`Open` 時とその後の `Activate` / `OnMainThread` / `Timer` / `Close` が別の OS スレッドで実行され得る。`lib/clap` の thread-check は `pw_host_new` 時に記録した `pthread_self()` と比較するだけなので、プラグインから見ると「メインスレッドではない」状態になる。
- 影響: CLAP プラグインの `clap: host-misbehaving` / `plugin-misbehaving`、UI フリーズ、最悪はプラグイン内部の assert やクラッシュ。VST3 でもメインスレッド前提のプラグインが壊れ得る。
- 対応: `runtime/pluginhost/mainthread.go` にプロセス共有のメインスレッド実行器を追加した。
  - `startMainThread` は `runtime.LockOSThread` した goroutine を起動し、タスクを 1 本の OS スレッドで直列実行する。スレッド ID を記録し、実行器自身からの再入は同じスレッド上で inline 実行してデッドロックを避ける。
  - `mainThreadHosted` が `Hosted` を包み、`Describe`、パラメータ、state、サンプルレート / ブロックサイズ、activate / deactivate、GUI、idle、`Close` をすべてこのスレッドへディスパッチする。`ProcessFloat` / `ProcessDouble` はオーディオスレッドのまま直接呼ぶ。
  - `openCLAPHosted` / `openVST3Hosted` は `clap.Open` / `vst3host.Open` 自体をメインスレッドで実行し、以降のインスタンス操作も同じスレッドに固定する。VST2 内部プラグインはメインスレッド契約がないため従来どおり直接呼ぶ。
  - 実行器はプロセス共有なので、同じラッパー内の複数インスタンス、factory probe の template インスタンス、VST3 と CLAP の混在も同じメインスレッドを見る。タスクの panic は境界で捕捉してログに残し、実行器は継続する。
- 回帰テスト:
  - `runtime/pluginhost/mainthread_test.go` — 同一 OS スレッド、直列化、panic 回復、再入 inline、停止後の拒否。
  - `runtime/pluginhost/mainthread_dispatch_test.go` — `Hosted` の全メソッドがメインスレッドへディスパッチされ、`ProcessFloat` / `ProcessDouble` だけが呼び出し元のオーディオスレッドに残ること、inner の panic がエラーとして返り実行器が継続すること、nil 実行器では inline 実行されることを検証する。
  - `runtime/pluginhost/mainthread_native_test.go` — 実 CLAP / VST3 フィクスチャの thread trace で create / init / activate / deactivate / destroy が同一スレッド、process / start_processing がオーディオスレッドであることを確認する。VST3 と CLAP が同じメインスレッドを共有することも確認する。
  - `runtime/vst2plugin/mainthread_integration_test.go` — `plugwith-vst2` の c-shared を実際にロードし、内部 CLAP のライフサイクルが 1 本のスレッドに固定されることを確認する。
  - `runtime/vst3plugin/mainthread_integration_test.go` — `plugwith-vst3` の c-shared を実際にロードし、factory probe の template インスタンスを含めて内部 VST3 のライフサイクルが 1 本のスレッドに固定されることを確認する。
  - ネイティブフィクスチャには `PWCLAP_THREAD_TRACE` / `PW_VST3_THREAD_TRACE` を追加し、OS スレッド ID と `clap.thread-check` の結果をファイルへ記録する。既定では無効。

#### X-18 sidecar 設定が環境変数のプラグイン指定時に読まれない（Medium）

- 根拠:
  - `runtime/vst2plugin/config.go` は `PLUGWITH_VST2_CONFIG` が空かつ `cfg.Plugin == ""` のときだけ sidecar を探す。
  - `runtime/vst3plugin/config.go` も同じ。
- 内容: `PLUGWITH_VST2_PLUGIN` または `PLUGWITH_VST3_PLUGIN` を設定すると、同名の sidecar にある `name` / `vendor` / `product` がマージされない。README の「環境変数、設定ファイル、既定値の順にマージ」と実際の挙動が一致しない。
- 影響: 環境変数でプラグインだけ指定した場合、表示名やベンダーが設定ファイルどおりにならない。
- 対応案: sidecar の探索条件を「明示設定ファイルがなく、かつ環境変数で全フィールドが埋まっていない場合」に変更し、フィールド単位でマージする。テストで `PLUGWITH_*_PLUGIN` と sidecar の併用を固定する。

#### X-19 ラッパー内の CLAP / VST3 エディタに XEmbed の埋め込み処理がない（Medium）

- 根拠:
  - `runtime/pluginhost/inner_clap.go` の `OpenEditor` は `CreateGUI` → `SetGUIParent` → `ShowGUI` だけで、`gui/x11/clap.go` が行う `waitViewable` / `embedChildren` / フォーカス処理がない。
  - `runtime/pluginhost/inner_vst3.go` の `OpenEditor` は `CreateView` → `AttachView` だけで、`gui/x11/vst3.go` の `embedChildren` / `focus` / `IRunLoop` 待ちがない。
- 影響: VST2/VST3 ホストに埋め込んだ CLAP/VST3 エディタが黒いまま、またはキーボード入力を受け取れない。JACK の `-gui` 経路では対策済みだが、ラッパー経路では同じ対策がない。
- 対応案: `gui/x11` の埋め込みロジックをラッパー側でも再利用できる形に切り出す。少なくとも XEmbed `EMBEDDED_NOTIFY`、子ウィンドウの map、フォーカス移動を行う。

#### X-20 内部 CLAP / VST3 のホスト要求がエディタ idle でしか処理されない（Medium）

- 根拠:
  - `runtime/pluginhost/inner_clap.go` の `EditorIdle` は、エディタが開いていなくても `TakeRequests` を呼ぶようになったが、`EditorIdle` 自体が外側ホストの idle からしか呼ばれない。VST2 ラッパーは `effIdle` / `effEditIdle`、VST3 ラッパーは `IPlugView::onTimer` / `tick` から呼ぶ。
  - `runtime/pluginhost/inner_vst3.go` の `EditorIdle` は `TakeRestartFlags` を先に処理するが、`run loop` / resize は `editorOpen` のときだけ。
  - `runtime/vst3plugin/shim.cpp` の `View::tick` は `attached_` な view がある場合だけ `goVST3EditorIdle` を呼ぶ。`startTimer` も `attached_` 後。
- 影響: エディタを開いていない内部 CLAP / VST3 の `request_restart` / `request_callback` / timer / state dirty が遅延または失われる。特に `plugwith-vst3` は VST3 ホストに汎用 idle がなく、エディタなしでは処理されない。
- 対応案: 外側ホストの idle / timer とは独立したメインスレッドサービスを設け、エディタの有無に関係なく `OnMainThread` / `FireTimers` / `TakeRequests` / `TakeRestartFlags` を回す。

#### X-21 VST2 dispatch / VST3 Go export に panic recover がない（High・対応済み）

- 根拠:
  - `runtime/vst2plugin/bridge.go` の `goVST2Dispatch` は `plugin.dispatch` をそのまま呼んでいた。`goVST2ProcessFloat` / `goVST2ProcessDouble` には `recover` があったが、dispatch にはなかった。`goVST2SetParameter` / `goVST2GetParameter` にもなかった。
  - `runtime/vst3plugin/bridge.go` の `goVST3*` export は、呼び出し全体を `recover` で囲んでいなかった。
  - `lib/vst2/host_export.go` の `plugwithHostCallbackBridge` は recover していたが、panic の詳細をログに残していなかった。
- 影響: `unsafe` の境界チェック漏れや nil アクセスで Go の panic が cgo 境界を越えると、ホストプロセス全体が異常終了する。VST2 の process だけが保護されている状態は不統一だった。
- 対応:
  - `internal/panicguard` を追加した。`Value[T]` / `Void` が export 名・panic 値・スタックトレースを含むレポートを作り、`T` のゼロ値または void を返す。レポート自身の panic は握りつぶし、回復処理が再び cgo 境界を越えないようにした。
  - VST2 ラッパー: `plugwithVST2Main`、`goVST2Dispatch`、`goVST2ProcessFloat` / `ProcessDouble`、`goVST2SetParameter` / `GetParameter` をすべて `panicguard` 経由にした。回復ロジックは `dispatchWithRecovery` などの純 Go 関数に切り出し、テストから cgo なしで呼べるようにした。レポートは既存の `Plugin.reportError`（logger がなければ stderr）へ送る。
  - VST3 ラッパー: 41 個の `goVST3*` export を `bridgeValue` / `bridgeVoid` / `panicguard.Value` で包んだ。レポータはブリッジの logger を捕捉し、panic 中にレジストリのロックを取り直さない。`goVST3ProcessFloat` / `ProcessDouble` は `defer b.mu.Unlock()` にして、panic 時にブリッジの mutex が残らないようにした。
  - `lib/vst2.plugwithHostCallbackBridge` も `panicguard` と `log.Print` を使い、スタックトレースを残すようにした。
  - CLAP ラッパーは現行ツリーに存在しない。`lib/clap` のホストコールバックは C 実装で Go export を持たないため、cgo 境界の recover 対象はない。将来 CLAP ラッパーを追加する場合は `internal/panicguard` を使う。
- 回帰テスト:
  - `internal/panicguard/panicguard_test.go` — 戻り値のゼロ値、スタックトレース、`panic(nil)`（`GODEBUG=panicnil=1` を含む）、nil レポータ、レポータ自身の panic。
  - `runtime/vst2plugin/panic_test.go` — dispatch / set / get / process の panic 回復、ログ内容、mutex の解放、nil プラグイン、logger 未設定時の stderr フォールバック。
  - `runtime/vst2plugin/export_guard_test.go` — `bridge.go` の全 `//export` が panic guard を呼ぶことを AST で検査する。
  - `runtime/vst3plugin/panic_test.go` — `bridgeValue` / `bridgeVoid` のゼロ値と、全 `Hosted` メソッド由来の panic 回復、`ProcessFloat` / `ProcessDouble` の mutex 解放、未知 ID・nil logger の扱い、同一ブリッジでの連続 panic。
  - `runtime/vst3plugin/export_guard_test.go` — `bridge.go` の 41 個の `//export` が `bridgeValue` / `bridgeVoid` / `panicguard` を呼ぶことを AST で検査する。
  - `lib/vst2/export_guard_test.go` — `plugwithHostCallbackBridge` が `panicguard` を呼ぶことを AST で検査する。
- 確認: `CGO_LDFLAGS=-L/lib go test ./... -count=1`、`go test -race ./internal/panicguard ./lib/vst2 ./runtime/vst2plugin ./runtime/vst3plugin`、`go build -buildmode=c-shared ./cmd/plugwith-vst2` / `./cmd/plugwith-vst3` が成功。

#### X-22 モジュール・プラグインのライフサイクルが形式ごとに不統一（Low / Medium）

- 根拠:
  - VST3: `lib/vst3` のモジュールキャッシュはプロセス終了まで保持。`runtime/pluginhost/inner_vst3.go` は `KeepModuleLoaded: true`。
  - CLAP: `lib/clap.Module.Close` / `Instance.Close` が `deinit` と `dlclose` を行う。`KeepModuleLoaded` は `lib/clap` にあるが `format/clap` は公開していない。インスタンスはモジュールとは別にライブラリ参照を所有するため、`format/clap.Open` はモジュールをすぐ閉じても安全。
  - VST2: `format/vst2.Instance` は `Close` で `vst.Close`、`runtime/pluginhost/inner_vst2.go` も同様。
- 影響: VST3 は「終了まで保持」、CLAP/VST2 は「Close でアンロード」という非対称な運用になり、プラグインの補助スレッドによるクラッシュリスクが形式ごとに異なる。CLAP には `KeepAlive` 相当の公開オプションがない。
- 対応案: `Probe` / `Open` に共通の `KeepLoaded` / `KeepAlive` オプションを設け、形式ごとのデフォルトとリスクをドキュメント化する。

#### X-23 ビルド・CI・リポジトリ（Low / Medium）

- **B-01** `default.nix` の `checkPhase = "true";` により、`nix build` / `nix flake check` で Go テスト、c-shared ビルドテスト、ネイティブフィクスチャテストが実行されない。
- **B-02** `default.nix` の VST3 バンドルパスが `Contents/x86_64-linux` 固定。aarch64 などでビルドしても `lib/vst3.ModulePath` が探す `Contents/aarch64-linux` と一致しない。`meta.platforms = lib.platforms.linux` と矛盾する。
- **B-03** `default.nix` は `version = "2026.12.0"`、`runtime/standalone/run.go` と `runtime/jack/run.go` は `Version = "0.1.0-dev"`。Nix では `-ldflags -X` を設定していないため、`plugwith version` とパッケージバージョンが一致しない。
- **B-04** `lib.cleanSource ./.` は `.gitignore` を尊重しない。作業ツリーの `carla.log`、`Ildaeil.log`、`Surge.log`、`.tmp-arion-docker-compose*.yaml`、`plugwith-vst3.vst3/`、`result` などが Nix ソースに入り得る。flake の git source では追跡ファイルだけが使われるが、`nix-build default.nix` のように直接評価すると未追跡ファイルも含まれ得る。
- **B-05** `.github/workflows/test.yml` の `paths` は `**/*.c`、`**/*.h`、`**/*.go`、`go.mod`、`go.sum` のみ。`.cpp`（`lib/vst3/shim.cpp`、`runtime/vst3plugin/shim.cpp`）や `default.nix`、`flake.nix`、ドキュメントが対象外。
- **B-06** CI は `go test -v ./...` のみ。`go vet`、`go test -race`、Nix ビルドを実行しない。
- **B-07** `.gitignore` は `/plugwith`、`*.so`、`*.vst`、`*.dll` のみ。ログ、`result`、`.tmp-arion-*`、`plugwith-vst3.vst3/`、`plugwith-vst2.so.conf` などが未追跡のまま残りやすい。
- **B-08** `flake.nix` の `description = "infolista";` がプロジェクト名・説明と一致しない。
- **B-09** `go.mod` が `go 1.26.11` とパッチバージョン固定。1.26.0〜1.26.10 の環境でビルドできない。CI の `setup-go` もこのバージョンに依存する。

#### X-24 テスト・検証ギャップ（Medium）

- **T-01**: `runtime/standalone` は VST2 表示関数のテストのみ。`reorderArgs`、`probePlugin` の timeout / 子プロセス失敗 / JSON 形状 / `decodeProbeResponses` の不明 format が未検証。
- **T-02**: `runtime/pluginhost` は VST2 / VST3 / CLAP の state・latency・tail・transport・output changes と VST3 の programs を検証済み。`detectFormat`、`ApplyConfig`、`VersionNumber`、`UniqueIDFor`、`selectVST3Info` / `selectCLAPInfo` の異常系、VST2 / CLAP の programs（CLAP は概念なし）と bus が未検証。
- **T-03**: `runtime/jack` はポート計画・イベントスライス・クライアント名の単体テストに加え、VST3 の state envelope と実フィクスチャの component / controller round-trip を検証済み。実 JACK サーバを必要とする process / buffer / sample rate / shutdown と `-state` / `-save-state` の起動経路の結合テストがない。
- **T-04**: `gui/x11` はサイズ計算程度のテストのみ。X11 接続、XEmbed、フォーカス、`PollForEvent` エラー、リサイズのテストがない。
- **T-05**: ラッパーのテストは VST2 / VST3 / CLAP の正常系が中心。X-18（sidecar + 環境変数）、X-15（state の ID/index）、V3-05（ロード失敗時の state 復元）、V2-10（time info）、V3-12（ParamID）の回帰テストがない。
- **T-06**: `cmd/plugwith-vst2` / `cmd/plugwith-vst3` のテストは c-shared のシンボル存在確認のみ。`runtime/vst3plugin/integration_test.go` は VST3 ラッパー + VST2 内部の 1 ケースを実際にロードするが、VST2 ラッパー、VST3 / CLAP 内部、state、editor、複数インスタンスは未検証。
- **T-07**: fuzz テストがない。state デコーダ、CLAP descriptor、VST2 event byteSize、MIDI メッセージ長などの入力検証は手動テストのみ。
- **T-08**: `go test -race` が CI にない。cgo / スレッド / GUI 周りの競合を検出できない。
- ネイティブフィクスチャは `testing.Short` でスキップされ、C/C++ コンパイラがない環境ではテストがスキップされる。Nix の `checkPhase = "true"` と合わせると、一部環境では実質テストされない。
- 実機検証は Linux のみ。macOS / Windows のバンドル、Wayland、Xwayland の GUI は未検証。

#### X-25 不明な `Kind` が VST2 の Effect になる（Low / Medium）

- 根拠: `runtime/pluginhost/pluginhost.go` の `vst2Category` は default が `return 1`（VST2 `kPlugCategEffect`）。`runtime/vst2plugin/util.go` の未使用版は `PluginCategoryUnknown` を返しており、実装が分裂している。
- 影響: 分類できない VST3 / CLAP 内部プラグインが VST2 ホストに Effect として見える。ホストのカテゴリ別 UI や MIDI ポート判定が誤る。
- 対応案: default を `PluginCategoryUnknown`（0）にし、分類不能を明示する。重複している `vst2Category` を 1 つに統合する。

#### X-26 `HasEditor` の意味が「controller がある」と「X11 view を作れる」で揺れる（Medium）

- 根拠:
  - VST3 は `lib/vst3/shim.cpp` の `hasEditor()` が `controller_ != nullptr` を返す。`format/vst3.Instance.HasEditor` は `lib/vst3.Instance.HasEditor` へ委譲する。
  - CLAP は `lib/clap.Instance` の `Info.HasEditor`（`clap.gui` 拡張の有無）で、X11 対応は見ていない。ラッパーの `clapHosted.HasEditor` は `HasGUI() && GUISupported(X11, false)` で判定が異なる。
  - JACK の CLAP `-gui` 事前チェックは `inst.HasGUI()` のみ。
- 影響: `-gui` を付けると起動後に「editor がない」エラーになる。VST2 ホストが `effEditOpen` を呼んで失敗する。`info` の `Editor:` と実際の起動可否が一致しない。
- 対応案: 「edit controller がある」と「X11 view を作れる」を別のフィールドに分ける。`createView` / `isPlatformTypeSupported` を実際に試すか、結果をキャッシュして `HasEditor` に反映する。失敗時に `HasEditor` を false に戻す。

#### X-28 ラッパーの環境変数取得が VST2 と VST3 で異なる（Low）

- 根拠: `runtime/vst2plugin/config.go` は `os.Getenv`、`runtime/vst3plugin/bridge.go` は libc の `getenv` を使う。VST3 側は「Go の c-shared が既存の Go プロセスに読み込まれた場合、`os.Setenv` の変更を取りこぼす」ことを避けるために C の `getenv` を使っている。
- 影響: ホストが libc の `setenv` で環境変数を設定した場合、VST2 ラッパーだけが値を見ない。デバッグや設定の再現性が下がる。
- 対応案: 共通の `getenv` ヘルパ（C の `getenv`）を `runtime/vst2plugin` でも使う。あるいは両方 `os.Getenv` に統一し、制約をドキュメント化する。

#### X-29 非 Linux の `Preflight` と `Open` の判定が一致しない（Low）

- 根拠:
  - `format/vst2/preflight.go` は Linux 以外でディレクトリを含む任意のパスを許可するが、`lib/vst2.Open` は Linux 以外で `ErrUnsupported` を返す。
  - `lib/clap/preflight.go` は Linux 以外で「通常ファイルなら許可」するが、`lib/clap.openModuleEntry` は `runtime.GOOS != "linux"` で `ErrUnsupported` を返す。
  - `lib/vst3/preflight.go` は Linux 以外を `ErrUnsupported` で拒否する。
- 影響: 非 Linux で形式判定が VST2 / CLAP を選び、その後のロードで初めて未対応が分かる。エラーメッセージが不正確になる。
- 対応案: `Preflight` で `Open` と同じプラットフォーム判定を行い、非 Linux では `ErrUnsupported` を返す。形式判定の共通化（X-01）と合わせて整理する。

### 3.3 既存の形式別課題（要約）

#### V2-05 `ProcessLevel` が realtime のまま（Medium）

- 根拠: `runtime/jack/vst2.go` の `start` で `r.host.ProcessLevel = vst2.ProcessLevelRealtime` を設定し、`process` の前後で戻さない。
- 影響: プラグインが GUI / idle から `audioMasterGetCurrentProcessLevel` を問い合わせても「リアルタイム処理中」と誤認する。
- 対応案: process callback の前後で realtime / user を切り替える。`runtime/pluginhost/inner_vst2.go` の `processFloatInner` は `defer` で戻しており、同じ方式に揃える。

#### V2-07 state / 設定変更が表示名に反映されない（Medium）

- 根拠: `runtime/vst2plugin/plugin.go` の `setChunk` は `p.cfg.Name` / `Vendor` / `Product` を書き換えるが、`needReload` でない場合は `p.name` / `p.vendor` / `p.product` を再計算しない。
- 影響: state で名前を変更しても、VST2 ホストに表示される名前は古いまま。state と表示の不整合。
- 対応案: 設定変更後に `refreshIdentity` と `writeEffect` を呼ぶ。ただしホストへの `audioMasterUpdateDisplay` / `IOChanged` の扱いを決める。

#### V2-08 内部 VST2 の editor 操作の失敗が無視される（Medium）

- 根拠:
  - `runtime/pluginhost/inner_vst2.go` の `OpenEditor` / `CloseEditor` / `EditorIdle` は `Dispatch` の戻り値を無視する。`OpenEditor` は常に `nil` を返す。
  - `SetChunk` は `Dispatch` の結果を使わず、常に `nil` を返す。VST2 の `effSetChunk` は成功時も 0 を返すことが多く、戻り値だけでは失敗を検知できない。
- 影響: 内部 VST2 プラグインが editor を開けなくても、ラッパーは VST2/VST3 ホストに成功を返す。state の復元失敗も成功扱いになる。
- 対応案: `effEditOpen` の戻り値（0/1）を確認し、失敗を呼び出し元へ返す。state は `effSetChunk` の戻り値に依存せず、復元後のパラメータ・chunk の読み戻しで検証する。

#### V2-09 `ParamDisplayAt` が値を無視する（Medium）

- 根拠: `runtime/pluginhost/inner_vst2.go` の `ParamDisplayAt(index, value)` は `ParamDisplay(index)` に委譲し、渡された値を捨てる。
- 影響: `plugwith-vst3` が内部 VST2 プラグインをラップした場合、VST3 ホストの `getParamStringByValue` が「現在値の表示」を返す。オートメーション値の表示が不正になる。
- 対応案: VST2 には任意値の表示 API がないため、一時的に `SetParamValue` して `ParamValueName` を取得し、元に戻す。負荷や副作用を許容できない場合は「現在値のみ対応」と明示する。

#### V2-10 内部 VST2 に time info を「あり」と答えるが、外側ホストの time info を確認しない（Medium）

- 根拠:
  - `runtime/pluginhost/inner_vst2.go` は `TimeInfoFunc` を常に設定する（`callbacks.TimeInfo == nil` なら nil を返す）。
  - `format/vst2/host.go` は `TimeInfoFunc != nil` なら `sendVstTimeInfo` に 1 を返す。
  - `runtime/vst2plugin/plugin.go` の `canDo("receiveVstTimeInfo")` は常に 1 を返す。
- 影響: 内部プラグインは time info が利用可能と判断するが、外側ホストが提供しない場合は常に NULL を受け取る。テンポ同期やトランスポート表示が壊れる。
- 対応案: 外側ホストの time info 対応を確認してから `TimeInfoFunc` を設定する。`receiveVstTimeInfo` も実際の提供状況に合わせる。

#### V2-11 VST3 ラッパーのパラメータ編集キューを audio と UI が奪い合う（High / 対応済み）

- 根拠:
  - `runtime/vst3plugin/bridge.go` の `callbacks` は内部プラグインの `Automate` / `BeginEdit` / `EndEdit` / `UpdateDisplay` を 1 本の `edits` キューへ入れる。
  - `takeEdit` は先頭から 1 件ずつ取り出し、残りを毎回 `copy` する。
  - `runtime/vst3plugin/shim.cpp` の `Component::process` 側の `flushParameterEdits` がキューを消費するが、`kind != 1` は捨てる。
  - `Controller::flushEdits` 側も同じキューを消費する。
- 内容: component と controller が `IConnectionPoint` で接続されている場合、audio スレッドの `process` と GUI スレッドの `flushEdits` が同じキューを競合して取り出す。`process` 側が先に取ると `beginEdit` / `endEdit` / `updateDisplay` が捨てられ、`performEdit` が output parameter changes として出るか、GUI 側の `performEdit` として出るかがタイミング次第になる。
- 影響: オートメーションのジェスチャー境界が失われる。ホストに通知されるパラメータ変更の経路が不安定になる。パラメータ変更の順序が保証されない。`takeEdit` の O(n²) コピーも編集が多い場合に audio スレッドを圧迫する。
- 対応案: 編集イベントを発生源（component 用 / controller 用）と用途別に分ける。少なくとも `beginEdit` / `endEdit` は捨てず、どちらか一方の消費者に固定する。リングバッファで O(1) 取り出しにする。
- 対応:
  - `runtime/vst3plugin/edits.go` に、容量 4096 件の固定長リングバッファ `editQueue` を追加した。`push` / `pop` は O(1)、あふれた場合は既存のイベントを残して新規だけを捨て、破棄数を数える。取り出しは先頭のスロットをクリアして head を進めるだけで、旧実装の `copy` による O(n²) 消費をなくした。
  - `Bridge` のキューを 2 本に分けた。`automationEdits` は `Automate` だけを受け取り、`Component::process` が `goVST3TakeAutomateEvent` で消費して `outputParameterChanges` へ積む。`controlEdits` は `BeginEdit` / `EndEdit` / `UpdateDisplay` だけを受け取り、`Controller::flushEdits` が `goVST3TakeControlEvent` で消費して `IComponentHandler` へ渡す。consumer は互いのキューを触らないため、process が gesture を奪って捨てる経路がなくなった。
  - `Component::flushParameterEdits` は `outputParameterChanges == nullptr` のときキューを消費しない。旧実装はこの場合も全イベントを取り出して捨てていた。
  - `Bridge.Close` と `SetState` は保留中の編集を破棄する。state 復元では照合に通り、パラメータと内部 chunk の適用に成功した後に破棄するため、拒否された state や `SetChunk` が失敗した state は既存の保留イベントを変更しない。
  - あふれはキューごとに最初の 1 回だけログへ出す。オーディオスレッドの通常経路ではロック 1 回とスロット書き込みだけで、ログ出力は行わない。
- 回帰テスト:
  - `runtime/vst3plugin/edits_test.go` — リングバッファの FIFO（wrap / 部分 wrap）、容量超過時の既存イベント保持と破棄数、reset、複数 producer と consumer の並行実行、Bridge の用途別ルーティング、automation と control が互いを消費しないこと、process を繰り返しても beginEdit / endEdit が残ること、キューごとの overflow ログが 1 回だけであること、Close / SetState の後始末、拒否された SetState が保留イベントを保持すること。
  - `runtime/vst3plugin/edits_integration_test.go` — c-shared の `plugwith-vst3.so` を `lib/vst3` で実際にロードし、process ごとに beginEdit / automate / endEdit / updateDisplay を出す VST2 フィクスチャで、`OutputParameterChanges` が automate 1 件だけを含み、`TakeParameterChanges`（controller の performEdit）が空であることを 5 ブロックおよび 128 ブロックで確認する。このテストは component / process 経路のみを対象とし、gesture の controller 配信はエディタの attach が必要なため `edits_test.go` のキュー分離テストで担保する。
  - `runtime/vst3plugin/panic_test.go` / `export_guard_test.go` — 新しい 2 つの export も panic guard を通り、export 数が 41 であることを確認する。
- 確認: `CGO_LDFLAGS=-L/lib go test ./runtime/vst3plugin -count=1`、`go test -race ./runtime/vst3plugin -short -count=1`、`go test ./... -short -count=1` が成功。

#### V2-12 VST2 ラッパーの `Resume` 失敗が外側ホストへ伝わらない（Medium）

- 根拠: `runtime/vst2plugin/plugin.go` の `resumeLocked` は失敗をログして `p.active` を false のままにし、`dispatch(opMainsChanged)` は 0 を返す。
- 影響: 外側 VST2 ホストはプラグインが active になったと判断するが、実際には process が早期 return して無音になる。原因がホストから見えない。
- 対応案: `opMainsChanged` の戻り値だけに頼らず、`p.active` が false の間は process で無音を返す理由をログに残す。可能なら `audioMasterIOChanged` などのホスト通知で状態を伝える。

#### V3-01 `HasEditor` が「コントローラがある」だけで true になる（Medium）

- 根拠:
  - `lib/vst3/shim.cpp` の `hasEditor()` は `controller_ != nullptr` を返す。
  - `format/vst3/gui.go` の `Instance.HasEditor` は `lib/vst3.Instance.HasEditor` へ委譲する。
  - `runtime/pluginhost/inner_vst3.go` の `HasEditor` もその値を公開する。
  - `runtime/vst2plugin/plugin.go` は VST2 の `PluginHasEditor` フラグに反映する。
- 内容: `IEditController` は存在しても `createView("editor")` が X11 view を返さないプラグインがある。`Probe` は常に false だが、`Open` 後は true になるため、`-gui` の事前チェックや VST2 ホストの editor フラグが実態とずれる。
- 影響: `-gui` を付けると起動後に「editor がない」エラーになる。VST2 ホストが `effEditOpen` を呼んで失敗する。
- 対応案: `createView` を実際に試すか、少なくとも `isPlatformTypeSupported` 相当の判定をキャッシュする。失敗時に `HasEditor` を false に戻す。

#### V3-02 `ModulePath` がアーキテクチャ・補助ライブラリを誤選択し得る（Medium）

- 根拠: `lib/vst3/preflight.go` の `ModulePath` は、現在のアーキテクチャの `Contents/<machine>-linux` を優先し、その後 `Contents/*-linux/<stem>.so` と `Contents/*-linux/*.so` を glob する。
- 影響: マルチアーキテクチャのバンドルでは別アーキテクチャの `.so` を選び得る。バンドル内に helper の `.so` があると、それを VST3 モジュールとしてロードしようとする。
- 対応案: 現在の `GOARCH` に対応する `Contents/<machine>-linux` だけを候補にし、stem が一致する `.so` を優先する。候補が複数ある場合はエラーにする。

#### V3-03 ラッパーが内部プラグインのレイテンシ・テール・output parameter changes を伝えない（Medium・対応済み）

- 根拠: `Hosted.Latency` / `Tail` / `TakeOutputParameterChanges` を追加し、VST3 ラッパーの `getLatencySamples` / `getTailSamples` / `outputParameterChanges` と、VST2 ラッパーの `AEffect.initialDelay` / `effGetTailSize` / `audioMasterAutomate` へ接続した。
- 影響: VST3 ホストの遅延補償・テール処理と、内部オートメーションの転送が機能する。
- 対応案: 内部の `InfiniteTail` を VST3 `kInfiniteTail`、VST2 の unknown `1` へ変換し、output changes は各ラッパーのホスト通知経路へ流す。

#### V3-04 再 activate 失敗後に無音のまま復帰しない（Medium）

- 根拠:
  - `runtime/jack/vst3.go` の `reactivate` は、新しいレートで `Activate` に失敗し、変更前のレートへの復帰も失敗すると `active=false` のままログだけ出す。
  - `runtime/pluginhost/inner_vst3.go` の `reconfigureLocked` / `EditorIdle` も、再 activate 失敗をログするだけ。
- 影響: JACK は process callback を呼び続けるが、プラグインは inactive のため無音またはエラーになる。ユーザーには原因が分からない。
- 対応案: 再 activate 失敗を致命的状態として扱い、JACK クライアントを停止するか、UI / ログで明示する。変更前のレート復帰に失敗した場合は処理を再開しない。

#### V3-05 VST3 ラッパーの `SetState` が内部プラグインのロード失敗を隠す（Medium）

- 根拠: `runtime/vst3plugin/bridge.go` の `ensureHostLocked` はロード失敗時に `NewNull` を設定してエラーを返さない。`SetState` は設定変更後に `b.host = nil` として `ensureHostLocked()` を呼び、その後 true を返す。
- 影響: state が要求した内部プラグインのロードに失敗しても、VST3 ホストには state 復元成功と見える。実際は 2 in / 2 out のパススルーで動作し、音が変わらない。
- 対応案: `SetState` では `NewNull` へのフォールバックを禁止し、ロードエラーを false として返す。初回ロードのフォールバックと state 復元を分離する。

#### CL-01 descriptor / port_type の NULL チェックがない（High）

- 根拠:
  - `lib/clap/module.go` の `describeDescriptor` は `id`、`name`、`vendor`、`url`、`manual_url`、`support_url`、`version`、`description` を `C.GoString` で読む。必須の id / name が空の descriptor はスキップするが、NULL チェックは `C.GoString` の後。
  - `lib/clap/instance.go` の `readAudioPortsLocked` は `info.port_type` を `C.GoString` で読む。
- 内容: CLAP の descriptor は任意の文字列ポインタを返せる。NULL が返ると `C.GoString(nil)` で不正メモリアクセスになる。
- 影響: 不正な CLAP プラグインでラッパー / ホストがクラッシュする。standalone は子プロセスで隔離できるが、ラッパーは隔離されない。
- 対応案: C シムまたは Go 側で NULL チェック付きの文字列変換ヘルパを使い、必須フィールドが NULL なら descriptor を無効として扱う。`port_type` も NULL を許容する。

#### CL-02 `format/clap.OpenOptions` の SampleRate / MinFrames / MaxFrames は Activate 引数で上書きされる（Low）

- 根拠: `format/clap.Open` は値に既定値を入れて `lib/clap.OpenOptions` へ渡すが、実際の有効値は `Activate(sampleRate, minFrames, maxFrames)` の引数で決まる。`SampleRate()` は Open 直後だけ OpenOptions の値を返す。
- 影響: API 利用者が `OpenOptions` で activate 設定を指定できると誤解する。`runtime/pluginhost/inner_clap.go` も `SampleRate` / `MaxFrames` を渡しているが、実際は `Activate` で別の値を使う。
- 対応案: フィールドを削除するか、`Open` 内で activate まで行う設計に統一する。少なくともドキュメントを修正する。

#### CL-03 process status / イベント数 / note dialect の扱いが不完全（Medium）

- 根拠:
  - `lib/clap/instance.go` の `processLocked` は `CLAP_PROCESS_ERROR` 以外の status を区別せず、`CONTINUE_IF_NOT_QUIET` / `SLEEP` / `TAIL` でも残りブロックを処理する。
  - 入出力イベントリストは `lib/clap.MaxEventsPerBlock`（4096 件）固定。`pushAll` は表現できないイベントをスキップし、最初のエラーを返す。
  - `format/clap/events.go` の `coreEvents` は入力が `clap_event_midi` / SysEx 固定。`lib/clap` には `EventNoteOn` / `EventNoteOff` があるが、`format/clap` は MIDI から note event へ変換しない。
  - `runtime/pluginhost/inner_clap.go` と `runtime/jack/clap.go` は note-ports の dialect を見ずに MIDI を送る。
- 影響: `CLAP_NOTE_DIALECT_CLAP` しか受け付けないプラグインにノートが届かない。イベントが多いと無言で欠落する。tail / sleep 系の status を無視して余分な processing を行う。
- 対応案: note port の `supported_dialects` を見て `clap_event_note` に変換する経路を追加する。status ごとの処理を実装し、イベント上限を超えた場合はログまたはエラーにする。

#### CL-05 `clapHosted` が main thread からの `Suspend` で `stop_processing` を呼ばない（Medium）

- 根拠:
  - `runtime/pluginhost/inner_clap.go` の `Suspend` は `inst.Deactivate()` を呼ぶだけ。
  - `lib/clap/instance.go` の `deactivateLocked` は `pwclap_audio_thread_is_active()` が false のとき `stop_processing` を呼ばない。
- 影響: ラッパーが VST2/VST3 ホストの `setActive(false)` から停止した場合、CLAP プラグインは `stop_processing` を受け取らない。CLAP の仕様に反し、プラグインによっては次回 activate 時に状態が壊れる。
- 対応案: JACK ランタイムの `stopAudioProcessing` と同様に、audio thread に stop を要求して完了を待つ。またはラッパー側の audio スレッドで停止処理を実行する。

#### CL-06 CLAP GUI のホストコールバックが create 前・destroy 後を考慮していない（High・対応済み）

- 根拠:
  - `runtime/pluginhost/inner_clap.go` の `CheckEditorSize` は `editorOpen` を見ずに `AdjustGUISize` を呼ぶ。
  - `lib/clap/gui.go` の `AdjustGUISize` は `clap_plugin_gui.adjust_size` を直接呼ぶ。GUI 未作成または floating では呼ばない。
  - `runtime/pluginhost/inner_clap.go` の `EditorIdle` は `closed` の `WasDestroyed=true` を `editorOpen=false` にせず、`hide` / `show` 要求も一部しか処理しない。
  - その後 `Close` / `CloseEditor` が destroy 済み GUI に対して `HideGUI` を呼び得る。
- 内容: CLAP の `can_resize` / `adjust_size` / `set_size` は `create()` 後だけ有効で、`closed(was_destroyed=true)` はホストが `destroy()` を呼ぶ必要がある。現在のラッパーは外側 VST3 ホストの `checkSizeConstraint` などから create 前に `adjust_size` を呼び得る。
- 影響: `clap: host-misbehaving`、プラグインによっては assert / クラッシュ。GUI を閉じた後の再表示や destroy で不正な状態遷移になる。
- 対応案: `editorOpen` を単一の状態機械にし、`create` 前のサイズ問い合わせはキャッシュ値だけ返す。`closed` の `was_destroyed` に応じて destroy / 非表示を正しく分岐する。`hide` / `show` 要求を内側プラグインの GUI に反映する（外側 VST2 / VST3 ホストの可視性操作は両 ABI に該当 API がないため対象外）。

#### CL-07 CLAP の `ParamInfo.Module` をパラメータの単位として扱っている（Low）

- 根拠: `runtime/pluginhost/inner_clap.go` は `clap_param_info.module` を `ParamInfo.Unit` に代入し、`ParamLabel` でも `info.Module` を返す。
- 影響: VST2/VST3 ホストに表示されるパラメータの単位がモジュール名になる。`value_to_text` の表示と組み合わせると不自然な表示になる。
- 対応案: `Unit` は `value_to_text` から取得するか空にする。モジュール名は別フィールドとして保持する。

#### CL-08 `-gui` の事前チェックが `HasGUI` だけで、X11 対応を確認しない（Low / Medium）

- 根拠: `runtime/jack/clap.go` の `runCLAPClient` は `cfg.gui && !inst.HasGUI()` だけを確認する。`format/clap.Instance.HasGUI` は `lib/clap.Instance.HasGUI`（`clap.gui` 拡張の有無）を返し、X11 API の対応は見ない。実際の `gui/x11/clap.go` の `CLAPEditor.start` は `GUISupported(clap.GUIApiX11, ...)` を確認し、非対応ならエラーを返す。
- 影響: `-gui` を付けた起動が、プラグインのロード・JACK 接続の後に「X11 GUI 非対応」で失敗する。事前に分かる失敗を遅らせている。
- 対応案: `-gui` の事前チェックで `GUISupported(clap.GUIApiX11, false)` または floating を確認する。`Info.HasEditor` の意味（X-26）も合わせて整理する。

#### CL-09 CLAP の `info` が descriptor のみで、拡張情報を表示しない（Medium）

- 根拠: `runtime/standalone/clap.go` の `probeCLAPInProcess` は `clap.ProbeWith` を呼ぶ。`format/clap.ProbeWith` は `lib/clap.Module.Plugins()` の descriptor だけを列挙し、プラグインインスタンスを作らない。`lib/clap.Module.Probe` はインスタンスを作れるが使っていない。
- 内容: そのため `Probe` の `Inputs` / `Outputs` / `MIDIInputChannels` / `NumParams` / `NumPrograms` は nil、`HasEditor` は false になる。`Open` 経路では `format/clap.Open` が能力情報を埋める。
- 影響: CLAP の `plugwith info` だけでは、音声ポート数・パラメータ数・MIDI・レイテンシ・state 対応を判断できない。
- 対応案: 子プロセス内で安全にインスタンスを作る opt-in の `ProbeInstance` を追加する、または `info` の出力に「descriptor のみ」と明示する。`scan` 対応（X-03）と合わせて設計する。

#### CL-10 CLAP の再 activate 失敗後に処理を続ける（Medium）

- 根拠: `runtime/jack/clap.go` の `reactivate` は、`Activate` に失敗すると `paused=false` に戻して処理を続ける。`lib/clap.Instance` は `Deactivate` 後に `active=false` のまま。`runtime/pluginhost/inner_clap.go` の `reconfigureLocked` / `EditorIdle` も、再 activate 失敗をログするだけで `active=false` のままになる。
- 影響: JACK / ラッパーは process callback を呼び続けるが、プラグインは inactive のため `Process` がエラーを返すか無音になる。ログは `sizeWarning` で一度しか出ないため、原因が分かりにくい。
- 対応案: 再 activate 失敗を致命的状態として扱い、JACK クライアントを停止するか、UI / ログで明示する。変更前のレート復帰に失敗した場合は処理を再開しない。ラッパーでは外側ホストへ inactive を通知する方法も検討する。

### 3.4 完了済み（現行コードで確認）

- **X-02**: `probePlugin` は専用プロセスグループの kill、`Cmd.WaitDelay`、fd 3 の読み取り期限、隠しコマンドの stdout フォールバック廃止を実装している。
- **X-14**: `pluginhost.SelectionMatches` が state のプラグイン選択と設定を照合し、両ラッパーは一致しない state を丸ごと拒否する。state からの再ロード経路は削除した。
- **X-17**: `runtime/pluginhost/mainthread.go` のプロセス共有メインスレッドが、内部 VST3 / CLAP の生成から破棄までの非オーディオ呼び出しを 1 本の OS スレッドへディスパッチする。`pluginhost` のネイティブテストと両ラッパーの c-shared 結合テストで、thread trace が全ライフサイクルで同じスレッドを示すことを確認した。
- **X-21**: `internal/panicguard` が全 cgo export の panic をゼロ値へ変換し、export 名・panic 値・スタックトレースをログに残す。VST2 は main / dispatch / process / parameter、VST3 は全 41 export、`lib/vst2` は host callback を保護する。AST テストが export の取りこぼしを検出する。
- **V2-01**: `lib/vst2/vst_linux.go` の `lastDLError` は `dlerror()` の戻り値を `free` しない。
- **V2-02**: `format/vst2/preflight.go` は Linux でディレクトリを VST2 として許可しない。
- **V2-03**: `lib/vst2/effect.go` は C 側のサイズ / オフセットを起動時に照合し、不一致なら `EffectHeader` を無効にする。32 ビット実機は未検証。
- **V2-04**: `lib/vst2.Plugin.Close` は `unregisterCallback(unsafe.Pointer(p.p))` で正しいキーを削除し、`PlugEditTop` を公開している。
- **V2-06**: `lib/vst2.Plugin` の `Dispatch` と `ProcessFloat` / `ProcessDouble` は同じ mutex で直列化される。
- **V2-11**: `runtime/vst3plugin` は automation（output parameter changes 用）と control（`IComponentHandler` 用）の 2 本のリングバッファを持ち、`process` が `beginEdit` / `endEdit` / `updateDisplay` を消費しない。
- **V2-13**: `format/vst2.Info` の `LatencySamples` / `TailSamples`、`Hosted.Latency` / `Tail`、VST2 ラッパーの `initialDelay` / `effGetTailSize`、JACK の出力ポート遅延へ配線した。負値は 0、`effGetTailSize == 1` は無限テールに正規化し、ホスト自身の入出力遅延は `format/vst2.Host.InputLatency` / `OutputLatency` で別 API として扱う。
- **CL-04**: `format/clap.Open` は `infoFromInstance` で Inputs / Outputs / MIDI / NumParams / HasEditor を埋める。
- **CL-06**: `runtime/pluginhost/inner_clap.go` は `editorOpen` / `editorShown` の状態機械を持ち、create 前のサイズ問い合わせをキャッシュで返す。`closed(was_destroyed=true)` では `hide` を呼ばず `destroy` で応答し、`false` では表示中なら `hide` してから `destroy` する（未表示なら `hide` を省略）。`request_hide` / `request_show` は `EditorIdle` で内側プラグインの GUI に反映し、`Close` / `CloseEditor` 後の保留要求は破棄する。外側 VST2 / VST3 ホストのウィンドウを直接操作する API は両 ABI にないため、外側ホストへの可視性通知は行わない。回帰テストは `runtime/pluginhost/clap_gui_test.go`。

### 3.5 実装順序の提案

1. **安全性・ハングの解消**（`CL-06`（CLAP GUI ライフサイクル）、`V2-11`（VST3 ラッパーの編集キュー）、`X-14`（state の任意パス）、`X-17`（ラッパーのメインスレッド固定）、`X-21`（cgo export の panic）は対応済み）
2. **形式パリティの中核**
   - `X-27`（`Hosted` の拡張）
   - `V2-13`（VST2 latency / tail、対応済み）
   - `V3-06`〜`V3-10`（VST3 state / output changes / context / programs / bus、対応済み）
   - `CL-11`〜`CL-16`（CLAP state / latency / transport / double / requests / keep-loaded）
   - `V3-12`（VST3 ラッパーの ParamID）
3. **形式判定・scan・設定・state の整合性**
   - `X-01` / `X-03` / `X-04` / `X-05` / `X-12` / `X-13` / `X-15` / `X-16` / `X-18`
   - `V3-02` / `V3-05`
   - `CL-17` / `CL-18`
4. **リアルタイム性・トランスポート**
   - `X-06` / `X-07`
   - `V2-05`
   - `CL-13` / `V3-08`
5. **GUI の残り**
   - `X-08`（PollForEvent）
   - `X-19`（ラッパーの XEmbed）
   - `X-20`（エディタなしの main-thread サービス）
   - `CL-07` / `CL-08`
   - `V3-01` / `X-26`
   - `V3-11`
6. **ビルド・CI・テスト**
   - `X-23`（B-01〜B-09）
   - `X-24`（T-01〜T-08）
7. **ドキュメント・デッドコード**
   - `DOC-01`〜`DOC-09`
   - `X-09` / `X-10` / `X-11` / `X-28` / `X-29`

## 4. 参照ファイル

- 実行時:
  - `cmd/plugwith/main.go`, `cmd/plugwith-jack-client/main.go`, `cmd/plugwith-vst2/main.go`, `cmd/plugwith-vst3/main.go`
  - `runtime/standalone/*.go`
  - `runtime/jack/*.go`
  - `runtime/pluginhost/*.go`
  - `runtime/vst2plugin/*`, `runtime/vst3plugin/*`
  - `gui/x11/*.go`
- フォーマット:
  - `format/vst2/*.go`, `lib/vst2/*.go`, `lib/vst2/shim.c`
  - `format/vst3/*.go`, `lib/vst3/*.go`, `lib/vst3/shim.cpp`
  - `format/clap/*.go`, `lib/clap/*.go`, `lib/clap/shim.c`
  - `lib/clap/include`, `lib/vst3/include`
- ビルド・CI:
  - `default.nix`, `flake.nix`, `.github/workflows/test.yml`, `.gitignore`, `go.mod`
- ドキュメント:
  - `README.md`, `docs/current-tasks.md`, `docs/logs/2026-12-04_*migration.md`
