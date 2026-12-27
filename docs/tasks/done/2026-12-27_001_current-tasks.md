# plugwith 現行タスク

- 対象リビジョン: `tasks-p1` (`e90841c`, 2026-12-14)
- 最終更新: 2026-12-15
- 対象: `cmd/`, `format/`, `lib/`, `runtime/`, `gui/`, `host/`, `default.nix`, `flake.nix`, `.github/`, `README.md`, `docs/`
- 位置づけ: 現行実装の仕様・制約・課題・優先順位を 1 か所に集約したもの。形式ごとの機能差を埋めるためのチェックリストと、次に着手する順番を中心に構成する。
- 前回文書との差異: 前回は `f3fba3d`（VST2 / VST3 / CLAP の `lib/` 移行直後）を対象にしていた。今回の更新で `57a4163` までを取り込み、X-27（`Hosted` の完全 state / transport / output automation）、V2-13（VST2 latency / tail）、V3-06〜V3-10（VST3 state / output changes / context / programs / bus）、X-02 / X-14 / X-17 / X-21 / V2-11 / CL-06 の安全修正を反映した。前回文書のヘッダーは `f3fba3d` のままだったが、本文にはその後の変更が一部混在していたため、今回コードを読み直して整合させた。
- 検証方針: 記載内容は上記リビジョンの実装を実際に読み、コード上の根拠を確認した。実在のサードパーティプラグインでの再現確認を意味しない項目にはその旨を書く。
- 実装確認: `CGO_LDFLAGS=-L/lib go test ./... -count=1` と `-short -count=1` は全パッケージ成功（2026-12-12）。`go vet ./...` と `go build -buildmode=c-shared`（VST2 / VST3 ラッパー）も成功。ネイティブフィクスチャ、VST3 / CLAP の実フィクスチャテストは実行済み。CL-05 / CL-10 / V3-04 の追加テストは `-race -count=3` を含めて成功（2026-12-12）。実 JACK サーバ、実 X11 サーバ、実 DAW での結合テストは未実行。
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
- `lib/vst3`: VST3 の C++ shim、モジュールキャッシュ、インスタンス、パラメータ、state、program list、bus、process context、output parameter changes、X11 view を所有する。
- `lib/clap`: CLAP の C shim、ヘッダ、モジュール / インスタンス、audio-ports、note-ports、params、state、latency / tail、transport、gui、timer、thread-check、request 管理を所有する。
- `format`: standalone / JACK / pluginhost が共有する形式判定（`Detect`）。拡張子、VST3 バンドル、ELF エントリポイントの確認と優先順位を所有する。
- `format/vst2`, `format/vst3`, `format/clap`: CLI / JACK / ラッパー向けの共通語彙（`Info`、`Parameter`、`Instance`）へのアダプタ。`format` 層は `lib` の一部機能しか公開していない。
  - `format/vst2` は latency / tail、ホスト自身の入出力遅延、MIDI、program、`Instance.Plugin()` 経由の bank / program chunk を公開する。専用の `State` API はない。
  - `format/vst3` は state、process context、program list、bus、output parameter changes、X11 view を公開する。
  - `format/clap` は state、latency / tail、process context、`Requests` の全フィールド、double 処理、`KeepModuleLoaded` / `KeepLoaded` を公開する。
- `runtime/pluginhost`: 両ラッパーが内部プラグインを扱うための `Hosted` 抽象。VST2 / VST3 / CLAP の内部アダプタを持つ。
- `gui/x11`: X11 ウィンドウ、XEmbed、VST2 / VST3 / CLAP エディタ。
- `host`: フォーマット非依存の `Kind` など最小の語彙。

### 1.2 現状のサポート状況

| 機能 | VST2 | VST3 | CLAP |
| --- | --- | --- | --- |
| `plugwith info` | インスタンスを作って能力情報を取得 | インスタンスを作って能力情報を取得 | descriptor のみ（インスタンスを作らない） |
| `plugwith scan` | 対応（VST2 拡張子の再帰探索） | 対応（`.vst3` バンドルの再帰探索と明示パス） | 対応（`.clap` の再帰探索と明示パス） |
| `plugwith paths` | VST2 の既定パスのみ | 未対応 | 未対応 |
| JACK 音声処理 | 対応 | 対応 | 対応（float32 のみ） |
| JACK float64 | 対応（プラグインが対応する場合） | 対応（プラグインが対応する場合） | 対応（`-double` でプラグインが対応する場合） |
| JACK X11 エディタ | 対応（埋め込みのみ） | 対応（埋め込みのみ） | 対応（埋め込み / フローティング） |
| JACK MIDI 入力 | 対応（SysEx 含む） | 対応（MIDI 1.0 に変換できるイベントのみ） | 生 `clap_event_midi` / SysEx のみ（note dialect 変換なし） |
| JACK MIDI 出力 | 対応 | 対応（MIDI 1.0 に変換できるイベントのみ） | MIDI 1.0 に変換できるイベントのみ |
| `info` のパラメータ一覧 | 対応 | 対応 | `Open` 後は取得可能。`info` / `Probe` は不明（`unknown`） |
| プログラム一覧 | 対応 | `Probe` の `Info` と `Open` 後の `Instance.ProgramLists` / `ProgramNames` で取得可能。`Open` の `Info` には含まれない | 概念なし（`NumPrograms` は常に nil） |
| プログラム切り替え | VST2 ホスト / ラッパーで対応 | `format/vst3.Instance.SetProgram` と `Hosted` 経由で VST2 / VST3 ラッパーが対応。CLI / JACK に UI はない | 未対応（概念なし） |
| パラメータ操作 UI | なし | なし | なし |
| CLI / JACK の state 保存・復元 | JACK は `-state` / `-save-state` に対応。CLI はなし | JACK は `-state` / `-save-state` に対応。CLI はなし | JACK は `-state` / `-save-state` に対応。CLI はなし |
| ラッパー経由の state | VST2 内部は bank / program chunk、VST3 / CLAP 内部は完全 state | VST2 内部は bank / program chunk、VST3 / CLAP 内部は完全 state | VST2 内部は bank / program chunk、VST3 / CLAP 内部は完全 state |
| レイテンシ表示 | `Info` と `info` で表示 | `info` で表示 | `Open` 後の `Info` と `info` で表示（descriptor-only `Probe` は unknown） |
| レイテンシ補償 | JACK の出力ポート遅延と VST2 `AEffect.initialDelay` | JACK の出力ポート遅延と VST3 ラッパー `getLatencySamples` | JACK の出力ポート遅延 |
| トランスポート / time info | JACK transport を `Host.TimeInfoFunc` へ設定 | JACK transport / 外側 VST3 の `ProcessContext` を変換 | JACK transport / 外側ホストの transport を変換 |
| ラッパーのメインスレッド固定 | 対応（`pluginhost` の共通メインスレッド） | 対応（`pluginhost` の共通メインスレッド） | 対応（`pluginhost` の共通メインスレッド） |
| モジュールの保持 | `KeepLoaded` で保持可能。JACK / ラッパーは保持 | 終了まで保持（`KeepModuleLoaded` / `KeepLoaded`） | `KeepModuleLoaded` / `KeepLoaded` を公開。JACK / ラッパーは保持 |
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
| state | `Instance.Plugin()` / `Hosted` の bank / program chunk と `Info` の latency / tail | `format/vst3.State` / `Instance.State` / `SetState` | `format/clap.State` / `SetState` / `HasState` | JACK の `-state` / `-save-state` とラッパー state で使用する |
| レイテンシ / テール | `Info.LatencySamples` / `TailSamples`、`AEffect.initialDelay`、`effGetTailSize` | `Info.LatencySamples` / `TailSamples`、ラッパーの latency / tail | `Info.LatencySamples` / `TailSamples`、JACK のポート遅延 | 全形式で `Info` と JACK / ラッパーへ伝える |
| トランスポート | JACK transport を `Host.TimeInfoFunc` へ設定 | JACK / VST3 ラッパーから `ProcessContext` を設定 | JACK / 外側ホストから `ProcessContext` を設定 | JACK / 外側ホストの transport を各形式へ変換する |
| output parameter changes | VST3 / CLAP 内部の変更を `audioMasterAutomate` へ転送 | 内部変更を `outputParameterChanges` へ転送 | 内部変更を `ProcessResult.ParameterChanges` で受ける | ラッパーへ伝える（JACK はパラメータホストを持たない） |
| note dialect | VST2 MIDI / SysEx | MIDI 1.0 に変換できるイベントのみ | 入力は raw MIDI 固定。`lib/clap` は note event を扱える | note port の dialect を見て変換する |
| float64 | 対応 | 対応 | 対応（`-double` で選択） | JACK / `format` でも選択可能にする |
| ラッパーの state | VST2 chunk + パラメータ | 内部 VST3 の component / controller state + パラメータ | 内部 CLAP の state + パラメータ | 内部 state を丸ごと保存・復元する |
| モジュール保持 | `KeepLoaded`（JACK / ラッパーは保持） | 終了まで保持 | `KeepModuleLoaded` / `KeepLoaded`（JACK / ラッパーは保持） | 共通オプションにする |

今回の更新で X-06、X-31、X-08、X-19、X-20、X-26、CL-07、CL-08、X-01、X-27、V2-13、V3-06〜V3-10、CL-11〜CL-13、X-30、CL-05 / CL-10 / V3-04、X-15 / X-16 / V3-12、V3-11 / CL-15 / CL-19、X-12 / X-13 / X-18 / X-28 / X-29、CL-14 / CL-16 / CL-17 / CL-18、X-22、V2-05 / V2-07〜V2-10 / V2-12、V3-01 / V3-02、CL-02 / CL-03 / CL-09、X-09 / X-10 / X-25、X-24 は解消した。CLAP の `info` は引き続き descriptor のみだが、`Probe:` 行と `descriptorOnly` で制限を明示する。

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

- JACK の process 経路は、activate 時の最大ブロック事前確保（VST2 / VST3 / CLAP）、チャネルビュー・MIDI 変換用 scratch の再利用、`lib/vst3` のチャネルポインタ配列の事前確保、lock-free なログリング（`runtime/jack/rtlog.go`）を使う（X-06）。
- MIDI イベント payload、lib/clap のイベント envelope、ラッパー側の一部変換バッファなど、ブロックごとに残る割り当てはある。通常のバッファサイズでは動作するが、厳密なリアルタイム性（割り当て禁止、ロック禁止、優先度制御）は保証しない。
- VST3 / CLAP は activate 時の最大ブロックを最低 8192 フレームとし、JACK のバッファがそれを超える場合は 1 サイクルを複数の `process` に分割する。分割処理は 1 回の `process` と同じ結果になる保証はない。
- VST2 は JACK のバッファが大きくなったとき、process callback 内でプラグインのバッファを再確保する。
- VST3 の activate / deactivate と CLAP の停止待ちはメインスレッドとオーディオスレッドの同期を伴う。CLAP の停止待ちは最大 500ms。500ms 以内に process callback が来ない場合は、audio thread として印を付けたホスト側の専用スレッドで `stop_processing` を実行してから deactivate する。
- 再 activate に失敗した場合は致命的状態として扱う。JACK は旧サンプルレートへの復帰を 1 回試し、復帰できなければクライアントをエラー終了する。ラッパーは旧設定への復帰を試し、失敗したら `Resume` と `Process` がエラーを返し続ける（再ロードまで復帰しない）。
- JACK のポート構成はプラグインの宣言に依存する。VST2 はカテゴリとフラグ、VST3 は audio bus / event bus、CLAP は audio-ports / note-ports を使う。音声 bus も event bus も持たないプラグインは起動エラーになる。複数の audio bus は JACK のチャンネル数へ合算して平坦化する。VST3 の aux audio 入力は `sidechain_in_*` として区別する。
- `mainThreadHosted` はオーディオ処理以外の `Hosted` 呼び出しをメインスレッドへ送る。`ProcessFloat` / `ProcessDouble`、`SetTimeInfo`、`TakeOutputParameterChanges` はオーディオスレッドに残す。パラメータ一覧・名前・値・automation 可否・MIDI / tail 能力は open 時のキャッシュから返し、オーディオスレッドから実行器を待たない（X-31）。state / editor / activate は引き続きメインスレッド必須。
- 非メインスレッドからの `SetParamValue` は、CLAP は固定長の音声キュー、VST3 / 内部 VST2 は実行器の固定長 deferred ring に積む。どちらも呼び出し元を待たせない。

#### スレッドモデル

- CLAP の create / activate / deactivate / destroy と GUI 操作は「メインスレッド」で行う必要がある。
- `format/clap.Probe` は `LockOSThread` で probe 全体を 1 本の OS スレッドに固定する。JACK の CLAP / VST3 runtime も `LockOSThread` する。
- ラッパー（`plugwith-vst2` / `plugwith-vst3`）は、内部 VST3 / CLAP のインスタンス作成から破棄までを `runtime/pluginhost` の共通メインスレッド 1 本に固定する。`pluginhost` は `runtime.LockOSThread` した専用 goroutine を持ち、非オーディオの `Hosted` 呼び出しをすべてそこへディスパッチする（`ProcessFloat` / `ProcessDouble` はオーディオスレッドに残す）。
- `lib/clap` の thread-check は `pw_host_new` 時に記録した `pthread_self()` と比較する。ラッパーの内部 CLAP はこの専用スレッドで生成されるため、`init` / `activate` / `on_main_thread` / `timer` / `destroy` はプラグインから見ても同じメインスレッドになる。VST3 も component / controller の生成から terminate まで同じスレッドで扱う。
- 外側ホストが停止した後の `stop_processing` は、process callback が来ればそのスレッドに audio thread の印を付けて実行し、来なければ `format/clap.RunOnAudioThread` が `LockOSThread` した使い捨ての OS スレッドに audio thread の印を付けて実行する。どちらも thread-check には audio thread と見える。
- 外側ホスト（DAW）のメインスレッドと `pluginhost` の専用スレッドは別である。X11 やプラグインのメインスレッドコールバックは専用スレッドで直列化されるため、ホストの GUI スレッドとは一致しない。
- `pluginhost` は 16ms のメインスレッドサービスを持ち、外側ホストの idle が来なくても内部 CLAP / VST3 の `EditorIdle` 相当を回す（X-20）。VST3 ラッパーの controller gesture は、この実行器とは別に `Bridge` が持つ 16ms のサービス goroutine から配信する。外側ホストの `IComponentHandler` がラッパーへ再入して `b.mu` を取る一方、別の外側スレッドが `b.mu` を持ったまま実行器を待つとデッドロックするため、gesture flush を実行器上では呼ばない。
- VST3 の `IRunLoop` は `IPlugFrame` 経由でのみ提供する。`IHostApplication` の host context 経由では提供しない。
- ホストが `IRunLoop` を提供しない場合、`plugwith-vst3` の外側 view の `View::tick` は既定で無効。`PLUGWITH_VST3_IDLE_THREAD=1` で補助スレッドを使えるが、CLAP / JUCE ではメインスレッド規約違反により UI がフリーズすることがある。内部プラグインの `EditorIdle` は `pluginhost` の 16ms メインスレッドサービスが回すため、`View::tick` の有無に依存しない（X-20）。

#### GUI

- 対応プラットフォームは X11 のみ。Wayland ネイティブ、macOS、Windows のエディタ表示は未対応。
- `DISPLAY` がない場合は GUI を開けない。GUI を閉じると JACK クライアント全体が終了する。
- エディタを持たないプラグインに `-gui` を指定するとエラーになる。`HasEditor` は全形式で「X11 の view を作れる」意味に統一し、CLAP の `clap.gui` 拡張の有無は `HasGUI` で別に表す（X-26 / CL-08）。
- 埋め込み表示はホストの X11 親ウィンドウにプラグインの子ウィンドウを入れる方式。ホストは子ウィンドウを消去・再描画しない。描画はプラグイン自身のタイマーや run loop に依存する。
- VST2 は `effFlagsHasEditor` を持つプラグインのみ対応。`effEditGetRect` がサイズを返さない場合は 640x480 を既定値に使う。エディタ idle は約 60Hz。
- VST3 は `IEditController::createView("editor")` と `IPlugView::isPlatformTypeSupported("X11EmbedWindowID")` による埋め込みのみ。フローティング表示は未対応。`IPlugViewContentScaleSupport` があっても content scale 1.0 を通知するだけ。`IPlugView::onKeyDown` / `onWheel` は転送しない。
- CLAP は `clap.gui` の X11 API を使う。`get_preferred_api` があればその API / モードに従い、なければ埋め込みを試す。Wayland セッションでは Xwayland の埋め込みが黒くなる場合があるため、フローティング対応プラグインではフローティングを既定にする。
- CLAP の `get_resize_hints` によるリサイズヒント適用は未対応。`set_scale` は埋め込み時に 1.0 を通知する。フローティングウィンドウの transient、サイズ・位置の保存は未対応。
- 古い `clap-juce-extensions` を使うプラグイン（Odin2 など）は `clap_plugin_gui.show()` が false を返すことがある。子ウィンドウが作成済みなら表示を継続し、ラッパーでは 50ms 後に一度だけ `show()` を再試行する。
- 高 DPI スケーリング、GUI のサイズ・位置の保存は未対応。
- ラッパー内の CLAP / VST3 エディタは `gui/x11.Embedder` で XEmbed の `EMBEDDED_NOTIFY`、子ウィンドウ map、フォーカス移動を行う（X-19）。X11 接続はラッパーが別途開き、外側ホストの親ウィンドウの子を 100ms（起動後 3 秒）/ 1 秒（以降）間隔で走査する。クリックされたポップアップにはフォーカスを移す。`DISPLAY` がない場合は埋め込みだけを諦め、エディタ自体は失敗させない。外側ホストのイベントループや `get_resize_hints` の適用は引き続き行わない。

#### state・パラメータ・MIDI

- CLI には state の保存・復元、プリセット管理、セッション復元、パラメータ操作 UI がない。JACK は `-state` / `-save-state` で state を保存・復元する。
- ラッパーの state chunk は、ラッパー設定、内部プラグインの完全 state（VST2 は bank / program、VST3 は component / controller、CLAP は `clap.state`）、正規化パラメータ値を保存する。古いラッパーが保存した VST2 の生 chunk は、完全 state のデコードに失敗したときだけフォールバックとして適用する。
- ラッパーの state は内部プラグインのパス・ID を含む。復元時はこのパス・ID を設定済みの値と照合し、一致しない state はパラメータも内部 chunk も適用せず拒否する。state からの内部プラグイン切り替えはできない。
- VST3 の program list は `format/vst3.Instance.ProgramLists` / `ProgramNames` で取得し、`SetProgram` が unit の program change パラメータを設定する。program change パラメータを持たないプラグインは一覧のみで、切り替えと現在プログラムは不明になる。VST3 が複数の program list を持つ場合、ラッパーは先頭の非空リストだけを公開する。VST2 ラッパーは `AEffect.numPrograms` / `effSetProgram`、VST3 ラッパーは `IUnitInfo` と `kIsProgramChange` パラメータで見える。`Hosted.Program` は不明を 0 で表すため、program change パラメータを持たないプラグインをラッパー経由で見ると現在プログラムは 0 に見える。CLAP にはプログラムの概念がない。
- VST3 / CLAP のエディタで変更したパラメータは、VST3 ラッパーでは controller の `performEdit` として通知する。VST3 / CLAP 内部の process 中オートメーションは、VST2 ラッパーでは `audioMasterAutomate`、VST3 ラッパーでは `outputParameterChanges` へ転送する。ホストからのパラメータ変更は内部プラグインへ渡る。
- VST3 ラッパーは内部 VST2 の `Automate` を output parameter changes 用キューへ、`BeginEdit` / `EndEdit` / `UpdateDisplay` を controller の `IComponentHandler` 用キューへ分けて渡す。両キューは 4096 件のリングバッファで、あふれた新規イベントだけを捨てる（V2-11 対応）。control キューは `Bridge` の 16ms サービス goroutine が `pw_vst3_flush_control_edits` 経由で `Controller::flushEdits` を呼ぶため、エディタを開かないホストでも、内部が VST2 でも配信される（X-20）。この呼び出しは外側ホストの UI スレッドとは限らない専用スレッドから行われる。
- VST3 の MIDI CC は `IMidiMapping` が返すパラメータに変換し、マップされていない CC は破棄する。note expression / chord / scale など MIDI 1.0 に変換できないイベントは破棄する。
- CLAP の入力は `clap_event_midi`（SysEx は `clap_event_midi_sysex`）固定。`clap_event_note` への変換は行わない。`CLAP_NOTE_DIALECT_CLAP` しか受け付けないプラグインにはノートが届かない。
- CLAP の `clap.state` / `clap.latency` / `clap.tail` / transport / `Requests` / double 処理 / `KeepModuleLoaded` / `KeepLoaded` は `format/clap` から公開され、JACK とラッパーで使用する。JACK は `-double` で 64-bit 処理を選べる。
- `clap.request_restart` は JACK のメインスレッドで deactivate / activate する。ラッパーはエディタの有無に関係なく 16ms のメインスレッドサービスで `OnMainThread` / timer / restart、parameter rescan / clear / flush、state dirty、latency / tail、port rescan を処理する（X-20）。`clap.request_process` は要求フラグを記録するだけで処理状態を変更しない。
- VST2 ラッパーの `effProcessEvents` は MIDI のみ転送し、SysEx 入力は破棄する。内部からの MIDI / SysEx 出力は VST2 ホストへ転送する。

#### その他の制約

- 1 つの VST3 モジュールが複数の audio module class を公開する場合、`info` は同じパスを持つ複数項目を表示する。`plugwith-jack-client` では `-plugin-id` で選択する必要があり、未指定で複数ある場合はエラーになる。
- 1 ファイルに複数プラグインを含む bundled CLAP では、同じ `path` を持つ JSON エントリが複数並ぶ。テキスト表示も `Path:` が複数回現れる。
- VST3 のモジュールは `ModuleExit` / `dlclose` 中の補助スレッドによるクラッシュを避けるため、probe 子プロセスと JACK クライアントではプロセス終了まで保持する。モジュールの明示的なアンロード・再ロードはできない。
- VST3 の `Info.LatencySamples` / `TailSamples` は `info` に表示し、JACK の出力ポート遅延にも使う。
- 内部 VST2 の `AEffect` 入出力数は state 復元前に確定する必要がある。初回ロード時は環境変数か設定ファイルが必要。
- `Open` / `Probe` とラッパー設定はパスを絶対化・正規化する。ラッパー state の `Config.Plugin` も正規化済みのパスで保存する（X-12 解消済み）。
- ラッパー設定は環境変数（`PLUGWITH_VST2_PLUGIN` / `PLUGWITH_VST3_PLUGIN` など）、明示設定ファイル（`PLUGWITH_*_CONFIG`、なければ共有ライブラリの隣の sidecar `<so>.conf` または `<stem>.conf`）、`-ldflags -X` の既定値の順にマージする。空のフィールドだけが下位から埋まる。sidecar は明示設定ファイル（`PLUGWITH_*_CONFIG`）がない限り、環境変数でプラグインを指定した場合にも読む（X-18 解消済み）。
- VST2 の `AEffect` とコールバック橋渡しの C シムは残る。上流の plugin API は `-tags plugin` と host 側 API が排他で、汎用 dispatcher や `audioMaster` 公開、`AEffect` アクセスもないため、完全置換できない。
- Linux のみ検証。Nix パッケージの c-shared ビルドと生成した `.so` のロードは、過去ログでは未実行。
- 非 Linux の `Preflight` は `Open` と同じく `ErrUnsupported` を返す（X-29 解消済み）。

### 1.5 上限値・固定値

| 項目 | 値 | 出典 |
| --- | --- | --- |
| スタンドアロン probe のタイムアウト | 30 秒 | `runtime/standalone/sandbox.go` |
| probe の stdout / stderr 待ち | 2 秒 | `runtime/standalone/sandbox.go` |
| probe の fd 3 読み取り期限 | 500ms | `runtime/standalone/sandbox.go` |
| probe 子プロセスの出力保持 | 4096 バイト | `runtime/standalone/sandbox.go` |
| VST2 パラメータ / プログラム一覧 | 4096 件 | `format/vst2/inspect.go` |
| VST2 state chunk | 64 MiB | `lib/vst2/plugin.go` |
| VST3 パラメータ / program list | 4096 件 | `lib/vst3/shim.h` |
| VST3 unit（program list の対応付け） | 4096 件 | `lib/vst3/shim.h` |
| VST3 の output parameter changes | 4096 件 | `lib/vst3/shim.h` |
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
| CLAP 停止待ち | 500ms（その後 audio thread 印の専用スレッドで停止） | `runtime/jack/clap.go` |
| ラッパーの CLAP suspend の audio-thread 待ち | 20ms（その後 audio thread 印の専用スレッドで停止） | `runtime/pluginhost/inner_clap.go` |
| GUI / idle の Pump 間隔 | 16ms | `runtime/jack/clap.go`, `runtime/jack/vst3.go` |
| VST2 エディタ idle | 約 60Hz | `gui/x11/vst2.go` |
| 既定エディタサイズ | 640x480 | `gui/x11/x11.go` |
| JACK state ファイル | 64 MiB、8 part、part 名 64 バイト、format 32 バイト | `runtime/jack/state.go` |
| ラッパーの state chunk | 64 MiB | `runtime/vst2plugin/state.go`, `runtime/vst3plugin/state.go` |
| ラッパーの state パラメータ数 | 65536 件 | 同上 |
| ラッパーの state 文字列 | 1 MiB | 同上 |
| ラッパーの MIDI イベント | 4096 件 | `runtime/vst2plugin/plugin.go`, `runtime/vst3plugin/bridge.go` |
| VST3 ラッパーのパラメータ / プログラム | 4096 件 | `runtime/vst3plugin/bridge.go` |
| VST3 ラッパーの編集キュー（automation / control 各） | 4096 件 | `runtime/vst3plugin/edits.go` |
| VST2 ラッパーの `effGetParamName` / `Display` / `Label` | 8 バイトで切り詰め | `runtime/vst2plugin/vst2defs.go` |
| JACK の RT ログリング | 64 件、1 件 256 バイト | `runtime/jack/rtlog.go` |
| `mainThreadHosted` のパラメータキャッシュ / deferred ring | 4096 件 | `runtime/pluginhost/mainthread.go` |
| `pluginhost` のメインスレッドサービスの tick | 16ms | `runtime/pluginhost/mainthread.go` |
| VST3 ラッパーの controller gesture サービスの tick | 16ms | `runtime/vst3plugin/bridge.go` |
| ラッパー内 XEmbed の子ウィンドウ走査 | 100ms（起動後 3 秒）、以降 1 秒 | `gui/x11/embed.go` |
| ラッパー内 XEmbed の子ウィンドウ深さ | 4 | `gui/x11/embed.go` |
| X11 `PollForEvent` の連続許容エラー | 8 回 | `gui/x11/x11.go` |
| CLAP の音声スレッド用パラメータリング | 4096 件 | `lib/clap/instance.go` |

## 2. 次に取り組むべきタスク（推奨順）

問題の影響度、修正の独立性、他の作業の前提になるかを基準に並べた。ID は「3. チェックリスト」と「4. 解決済み課題」「5. 未解決課題の詳細」に対応する。

### P0: 誤動作・ハング・セッション破壊を止める

1. **V3-11 / CL-15 / CL-19（restart / rescan の反映）— 完了**
   - VST3 の `restartComponent` をフラグ別に処理し、CLAP の parameter rescan / clear / flush / latency / tail / port rescan を `format/clap` と JACK / ラッパーへ接続した。詳細は「4. 解決済み課題」を参照する。

### P1: 形式判定・scan・設定・パスの整合性

2. **X-01（形式判定の集約）— 完了**
   - `format.Detect` に拡張子・VST3 バンドル・ELF エントリポイントの判定と優先順位を集約し、standalone / JACK / pluginhost が同じ結果を使うようにした。詳細は「4. 解決済み課題」を参照する。
3. **X-03 / X-04 / X-05（scan と CLI 出力）— 完了**
   - `scan` を VST2 / VST3 / CLAP の混在に対応し、明示パス・`.vst3` バンドル・`.clap` を扱うようにした。存在しないパスは警告して残りの走査を継続する。JSON は常に配列になり、失敗件数の分母から bundled CLAP の複数 info を除外し、`-short` を JSON にも適用した。詳細は「4. 解決済み課題」を参照する。
4. **X-12 / X-13 / X-18 / X-28 / X-29（パス・ID・設定・環境）— 完了**
   - `Open` / `Probe` とラッパー設定でパスを絶対化・正規化した。`VersionNumber` の位取りを修正し、`UniqueIDFor` と VST3 クラス ID はプラグイン固有 ID を優先する。sidecar は環境変数指定時にも読み、フィールド単位でマージする。両ラッパーの環境変数取得を libc `getenv` に統一し、非 Linux の `Preflight` を `Open` と同じ `ErrUnsupported` にした。詳細は「4. 解決済み課題」を参照する。

### P2: 形式パリティとライフサイクル

5. **CL-14 / CL-16 / CL-17 / CL-18 / X-22 — 完了**
   - CLAP の double、`KeepModuleLoaded`、パス単位の `clap_entry` 共有、ID の大小文字、形式ごとのアンロード方針を揃えた。詳細は「4. 解決済み課題」を参照する。
6. **V2-05 / V2-07 / V2-08 / V2-09 / V2-10 / V2-12 / V3-01 / V3-02 / CL-02 / CL-03 / CL-09 — 完了**
    - JACK VST2 の `ProcessLevel` を process の前後で切り替え、内部 VST2 の表示名更新、editor / `effSetChunk` の失敗検出、`ParamDisplayAt` の値対応、time info の実提供確認、`Resume` 失敗時の無音理由を実装した。
    - VST3 の `HasEditor` を X11 view の可否で判定し、`ModulePath` のアーキテクチャ・補助 `.so` 選択を厳密にした。
    - CLAP の `OpenOptions` の activate 値を既定値として使い、process status / note dialect を実装し、descriptor-only `info` の制限を明示した。詳細は「4. 解決済み課題」と「5. 課題詳細」を参照する。

### P3: リアルタイム性・GUI

7. **X-06 / X-31（RT スレッド）— 完了**
    - JACK の process 内の割り当て・ロック・ログ、`mainThreadHosted` のメインスレッド待ちを削減した。詳細は「4. 解決済み課題」と `docs/logs/2026-12-14_004_x-06-x-31-rt-threads.md` を参照する。
    - 完了条件: activate 時の事前確保、lock-free なログキュー、オーディオスレッドから呼ばれる `Hosted` メソッドのキャッシュ化を実装した。
8. **X-08 / X-19 / X-20 / CL-07 / CL-08 / X-26 — 完了**
    - X11 の接続断、ラッパー内 XEmbed、エディタなしの main-thread サービスとプラグインタイマー、CLAP の parameter unit、`-gui` 事前チェック、`HasEditor` の意味を揃えた。詳細は「4. 解決済み課題」と `docs/logs/2026-12-14_005_x-08-x-19-x-20-cl-07-cl-08-x-26.md` を参照する。
    - 完了条件: `PollForEvent` の連続エラーと X11 接続断で終了、`EMBEDDED_NOTIFY` / map / focus、エディタなしでも `OnMainThread` / timer / request / VST3 gesture を処理、`HasEditor` と実際の view 可否を一致させた。

### P4: 品質・ビルド・ドキュメント

9. **X-23 / B-01〜B-09**
    - Nix の `checkPhase`、アーキテクチャ依存パス、version、cleanSource、CI の path / vet / race / nix build、`.gitignore`、`go.mod` を埋める。
10. **X-24 / T-01〜T-08 — 完了**
    - standalone / pluginhost / JACK モック結合 / X11 / c-shared ラッパー / fuzz の回帰テストを追加し、CI に `go test -race ./...` を追加した。VST2 ラッパーの time info probe が callback 登録前に走って常に無効になる問題も修正した。詳細は「4. 解決済み課題」と `docs/logs/2026-12-15_003_x-24-regression-tests.md` を参照する。
11. **X-09 / X-10 — 完了**
    - `Hosted` の処理部分を `ProcessHost` として切り出し、JACK のポート登録・クライアント接続・state 入出力・起動情報表示・クライアントループ・コールバック設定、ラッパーの XEmbed・latency / tail・再 activate ロールバック・MIDI 変換・CLAP 停止ハンドシェイクを共通化した。重複ユーティリティは `internal/*` に統合した。詳細は「4. 解決済み課題」と `docs/logs/2026-12-15_001_x-09-x-10-host-abstraction-utilities.md` を参照する。
12. **X-25 — 完了**
    - 形式非依存の `Kind` から VST2 カテゴリへの変換で、`KindEffect` だけを Effect にし、不明な `Kind` は Unknown にした。詳細は「4. 解決済み課題」を参照する。
13. **DOC-01〜DOC-09、X-32**
    - README の古い記述、probe の孤児化を整理する。

## 3. チェックリスト

凡例: `[ ]` は未完了、`[x]` は現行コードで完了を確認したもの。詳細は「4. 解決済み課題」「5. 未解決課題の詳細」の同名 ID を参照する。同じ ID が複数の runtime / 形式に現れる場合は、その runtime / 形式にも影響するという意味。

### 3.1 横断（形式共通）

- [x] **X-00** VST2 の `dlerror` 解放バグを `lib/vst2` の自前ローダで回避する（旧 `V2-01`）。
- [x] **X-00b** VST2 の `Plugin.Close` リークと `effEditTop` の数値依存を解消する（旧 `V2-04`）。
- [x] **X-01** 形式判定を `format.Detect` に集約した。`.clap` / `.vst3` 拡張子を優先し、それ以外は VST2 → CLAP → VST3 の ELF エントリポイント順で判定する。判定結果は format と根拠（`Evidence` / `Detail`）を返す。
- [x] **X-02** probe のタイムアウトを子プロセス・孫プロセス・fd 3 まで含めて確実にする。
- [x] **X-03** `scan` を VST2 / VST3 / CLAP の混在に対応した。ディレクトリの再帰探索で `.so` / `.vst3` バンドル / `.clap` を見つけ、明示パスは拡張子に関係なく調べる。`.vst3` バンドルは 1 件として扱い、内部の `.so` を二重に列挙しない。
- [x] **X-04** `runInfo` / `runScan` の空行、失敗件数、JSON 形状、不明 format、`-short` を修正した。JSON は常に配列で、失敗件数の分母は入力パス数（bundled CLAP の info 数ではない）。`-short` は text / JSON の両方で詳細リストを省略する。
- [x] **X-05** 存在しないパスを `ScanWarning` として報告し、残りのディレクトリ / 明示パスの走査を継続するようにした。
- [x] **X-06** リアルタイムスレッド内の割り当て・ロック・ログを削減する。activate 時の事前確保、view / MIDI scratch の再利用、`lib/vst3` のチャネルポインタ事前確保、lock-free ログリングを実装した。イベント payload など一部のブロック割り当ては残る。
- [x] **X-07** JACK transport / time info / レイテンシ補償を VST2 / VST3 / CLAP に配線する。JACK の `jack_transport_query` を VST2 `TimeInfo` / VST3 `ProcessContext` / CLAP transport へ変換し、出力ポートへ latency を設定する。
- [x] **X-08** X11 の `PollForEvent` の連続エラーでエディタを終了する。致命的な接続断で無限ループしない。
- [x] **X-09** `Hosted` 抽象の形式固有フィールドを整理し、JACK / ラッパーの共通処理を集約した。`ProcessHost` を `Hosted` に埋め込み、JACK の共通 runtime 処理と pluginhost の共通エディタ・latency / tail・再 activate・停止処理を `internal` と `runtime/*` の共通ヘルパーへ寄せた。
- [x] **X-10** 重複している MIDI 長、ASCII、ホーム展開、音声バッファ、設定、state のユーティリティを `internal/midi` / `internal/ascii` / `internal/pathutil` / `internal/audiobuf` / `internal/wrapperconfig` / `internal/wrapperstate` に統合した。
- [x] **X-11** デッドコードを削除し、`Bridge.Close` の `closed` を必ず設定する。`closed` は atomic にして Close 後の全 export と再初期化を拒否し、`ProbeDescription` / `CopyASCII` / `vst2plugin.versionNumber` / `vst2plugin.vst2Category` / `initialized` / `hostIOChanged` / `vst2plugin.debugf` を削除した。
- [x] **X-12** `Open` / `Probe` / `ModulePath` の入口でパスを絶対化・正規化し、キャッシュキーと state のパスを統一する。
- [x] **X-13** `VersionNumber` の位取りと `UniqueIDFor` の一意性を修正し、パス変更でホストの ID が変わらないようにする。
- [x] **X-14** state chunk からの任意プラグイン・パスの再ロードを禁止し、設定済みパス / ID との照合を必須にする。state に記録された選択が設定と一致しない場合は、パラメータも内部 chunk も含めて state 全体を拒否する。
- [x] **X-15** state のパラメータ復元を ID 優先に変更する。`restoreStateParams` が非 0 の ID を `ParamInfo` と照合し、見つからない場合だけ index にフォールバックする。VST2 内部は ID が 0 なので index を使う。
- [x] **X-16** state 形式（version 2）を長さ付き TLV と CRC32 にし、未知フィールドを読み飛ばせるようにした。version 1 も読み込める。`HasInner` は `len(InnerChunk) > 0` から求める。
- [x] **X-17** ラッパーの内部 VST3 / CLAP のインスタンス生成から破棄までを 1 本の OS スレッドに固定する。`runtime/pluginhost` の共通メインスレッドがオーディオ処理以外の全 `Hosted` 呼び出しをディスパッチする。
- [x] **X-18** sidecar 設定を環境変数でプラグインを指定した場合にも読み、フィールド単位でマージする。
- [x] **X-19** ラッパー内の CLAP / VST3 エディタに XEmbed の `EMBEDDED_NOTIFY`、子ウィンドウ map、フォーカス処理を追加した。`gui/x11.Embedder` を `EditorIdle` から駆動する。
- [x] **X-20** エディタの有無に関係なく、CLAP / VST3 の main-thread 要求と timer を処理するサービスを設けた。16ms の `pluginhost` サービスと VST3 controller の gesture flush を含む。
- [x] **X-21** VST2 dispatch / VST3 export / VST2 host callback の cgo 境界で panic を recover し、エラー値に変換する。CLAP ラッパーは現行ツリーにないため対象外（`lib/clap` のホストコールバックは C 実装で Go export を持たない）。
- [x] **X-22** VST3 / CLAP / VST2 のモジュール・プラグインのライフサイクルを統一し、`KeepLoaded` / `KeepAlive` の共通オプションを設ける。`KeepLoaded` を VST2 / VST3 / CLAP のオプションと `pluginhost.OpenOptions` に追加し、JACK とラッパーは終了までモジュールを保持する。
- [ ] **X-23** Nix / CI のビルド・テスト設定を修正する（`B-01`〜`B-09`）。
- [x] **X-24** `runtime/standalone`、`runtime/pluginhost`、JACK モック結合、X11、ラッパー、fuzz の回帰テストを追加し、CI に `go test -race ./...` を追加した（`T-01`〜`T-08`）。
- [x] **X-27** `Hosted` に VST3 / CLAP の完全 state / latency / tail / transport / output parameter changes を追加し、内部状態をラッパーから扱えるようにする。
- [x] **X-28** ラッパーの環境変数取得を `os.Getenv` と libc `getenv` で統一する。
- [x] **X-29** 非 Linux の `Preflight` と `Open` の対応判定を一致させる。
- [x] **X-30** CLAP GUI の外側ホストコールバックを `clapHosted.mu` の外で呼ぶ。`OpenEditor` / `EditorIdle` の `SizeWindow` をロック解放後に実行し、`TryLock` で再入を検出する回帰テストを追加した。
- [x] **X-31** オーディオスレッドから `mainThreadHosted` のディスパッチを呼ばない、または待ち時間をなくす（新規）。パラメータ・MIDI / tail 能力をキャッシュし、`SetParamValue` は CLAP の固定長音声キューまたは実行器の deferred ring に積む。state / editor / activate だけをメインスレッドへ送る。
- [ ] **X-32** 親プロセスの SIGINT / SIGTERM で probe 子プロセスを残さない（新規）。
- [x] **X-33** `lib/vst3.SetState` が失敗時にも保留オートメーションを破棄する。`SetState` の冒頭で `defer ClearPendingParameters()` を実行し、half setter は保留を消さない契約を維持する。
- [x] **X-25** 形式非依存の `Kind` から VST2 カテゴリへの変換で、`KindEffect` を Effect、不明を Unknown にする。
- [x] **X-26** CLI / JACK / ラッパーで `HasEditor` を「X11 view を作れる」に統一し、CLAP は `HasGUI`、VST3 は `HasController` / `HasEditorView` を別に持つ。

### 3.2 VST2

#### 3.2.1 共通（`format/vst2`, `lib/vst2`）

- [x] **V2-01** VST2 の in-process ロードで `dlerror` バグを踏まない。`lib/vst2/vst_linux.go` は `dlerror()` を解放しない。
- [x] **V2-02** `Preflight` が Linux で任意のディレクトリを VST2 として許可しない。`format/vst2/preflight.go` はディレクトリを拒否する。
- [x] **V2-03** `AEffect` ミラーのレイアウトを起動時に検証する。`lib/vst2/effect.go` の `EffectAvailable` / `EffectHeader` が C 側と照合する（32 ビット実機は未検証）。
- [x] **V2-04** 上流の `Plugin.Close` リークと `effEditTop` の数値依存を解消する。`lib/vst2` がコールバックを正しいキーで解除し、`PlugEditTop` を公開する。
- [x] **V2-05** JACK の VST2 process callback の前後で `ProcessLevel` を realtime / user に切り替える。
- [x] **V2-06** VST2 エディタと audio thread の同時呼び出しを直列化する。`lib/vst2.Plugin` の `Dispatch` と `ProcessFloat` / `ProcessDouble` は同じ mutex を共有する（GUI が audio を待たせる副作用は X-06 の範囲。主な process 割り当ては X-06 で削減済み）。
- [x] **V2-13** VST2 の latency / tail を `Info` とラッパーへ公開する。`format/vst2.Info` に `LatencySamples` / `TailSamples` を追加し、負値は 0、`effGetTailSize == 1` は無限テールとして正規化する。
- [x] **X-12** パス正規化と state の `Config.Plugin` の絶対化を統一する。
- [x] **X-13** VST2 の `VersionNumber` / `UniqueIDFor` とラッパーの ID 生成を修正する。
- [x] **X-22** VST2 のアンロード方針を VST3 / CLAP の `KeepLoaded` と統一する。`lib/vst2.OpenOptions.KeepLoaded` と `format/vst2.Options.KeepLoaded` を追加した。
- [x] **X-24** VST2 のローダ連続失敗・空パス、ラッパー state の不正形式・ロード失敗時拒否のテストを追加した。32-bit 境界変換は既存の `IntSize` 分岐テストで担保する。

#### 3.2.2 スタンドアロン CLI

- [x] **X-01** 拡張子のない `.so` を standalone / JACK / pluginhost で同じ形式と判定する。
- [x] **X-02** probe のハングを修正する。
- [x] **X-03** VST2 以外の `scan` を実装した。`format.DiscoverPlugins` が `.vst3` バンドルと `.clap` も探索する。
- [x] **X-04** JSON / エラー表示を修正した。JSON は常に配列で、`-short` を適用する。
- [x] **X-05** `scan` の存在しないディレクトリ処理を修正した。警告して残りの走査を継続する。
- [x] **X-12** `Probe` / `Open` のパス正規化を統一する。
- [x] **V2-13** VST2 の latency / tail を `info` に表示する。

#### 3.2.3 JACK クライアント

- [x] **V2-05** `ProcessLevel` を process callback の前後で realtime / user に切り替える。
- [x] **X-06** リアルタイムスレッド内の割り当て・ロック・ログを削減する。activate 時の事前確保、view / MIDI scratch の再利用、`lib/vst3` のチャネルポインタ事前確保、lock-free ログリングを実装した。イベント payload など一部のブロック割り当ては残る。
- [x] **X-07** JACK transport / time info / レイテンシ補償を追加する。
- [x] **X-08** X11 エラー時の無限ループを修正した。`PollForEvent` の連続エラーでエディタを終了する。
- [x] **X-01** JACK の形式判定を `format.Detect` に統一する。
- [x] **V2-13** `Host.TimeInfo` と latency / tail を JACK のポート遅延へ反映する。
- [x] **V2-06** エディタと audio の Plugin 呼び出しは `lib/vst2` の mutex で直列化される（リアルタイム性の副作用は X-06 の範囲。主な process 割り当ては X-06 で削減済み）。

#### 3.2.4 VST2 ラッパー（`plugwith-vst2`）

- [x] **X-14** state からの任意プラグイン再ロードを禁止する。一致しない state は丸ごと拒否する。
- [x] **X-15** state のパラメータ復元を ID 優先にする（VST2 内部は index）。
- [x] **X-16** state 形式の前方互換性と `HasInner` を修正する。
- [x] **X-18** sidecar 設定のマージ条件を修正する。
- [x] **V2-07** state / 設定変更後に `refreshIdentity` / `writeEffect` を実行し、`audioMasterUpdateDisplay` でホストへ通知する。
- [x] **V2-08** 内部 VST2 の `effEditOpen` の戻り値を確認し、`effSetChunk` は chunk 対応フラグと読み戻しで検証する。
- [x] **V2-09** `ParamDisplayAt` は一時的に値を設定して表示を取得し、元の値へ戻す。
- [x] **V2-10** 外側ホストの time info を probe し、提供時だけ `receiveVstTimeInfo` / `sendVstTimeInfo` を肯定する。
- [x] **V2-12** `Resume` 失敗時は process を無音にし、理由を stderr に出力する。
- [x] **V2-13** `effGetTailSize` / latency を内部プラグインの値へ対応させる。`effGetTailSize` は `Hosted.Tail()`、`AEffect.initialDelay` は `Hosted.Latency()` を使う。
- [x] **X-21** VST2 dispatch / VST3 export の panic を recover する。
- [x] **X-25** 不明カテゴリを Effect にしない。
- [x] **X-26** `HasEditor` の意味を統一した。
- [x] **X-28** VST2 ラッパーの環境変数取得を libc 経由に統一する。

#### 3.2.5 VST3 ラッパー（`plugwith-vst3`）

- [x] **V2-11** VST3 ラッパーの編集キューを発生源・用途別に分け、`beginEdit` / `endEdit` を捨てないようにする。
- [x] **X-14** state からの任意プラグイン再ロードを禁止する。一致しない state は丸ごと拒否する。
- [x] **X-15** state のパラメータ復元を ID 優先にする。
- [x] **X-16** state 形式の前方互換性と `HasInner` を修正する。
- [x] **X-18** sidecar 設定のマージ条件を修正する。
- [x] **V2-08 / V2-09 / V2-10** 内部 VST2 の editor / display / time info を修正した。
- [x] **V2-13** 内部 VST2 の latency / tail を VST2 / VST3 ホストへ伝える。`Hosted.Latency()` / `Tail()` は `format/vst2.Info` の正規化済みの値を使う。
- [x] **X-21** VST2 dispatch / VST3 export の panic を recover する。
- [x] **X-25** 不明カテゴリを Effect にしない。
- [x] **X-26** `HasEditor` の意味を統一した。
- [x] **X-28** 環境変数取得を libc 経由に統一する。
- [x] **V3-12** VST3 ラッパーのパラメータ ID に index ではなく内部プラグインの安定 ID を使う。Bridge が index と外側 ParamID を対応付け、安定 ID がない場合だけ index へフォールバックする。

### 3.3 VST3

#### 3.3.1 共通（`format/vst3`, `lib/vst3`）

- [x] **V3-01** `format/vst3` の `HasEditor` は `createView("editor")` が X11 view を返せるかを一度だけ probe してキャッシュする。
- [x] **V3-02** `ModulePath` は `Contents/<machine>-linux` だけを候補にし、bundle 名と一致する `.so` を優先する。複数の不明な `.so` はエラーにする。
- [x] **V3-03** ラッパーが内部プラグインのレイテンシ・テール・output parameter changes を伝えるようにする。VST3 ラッパーの latency / tail / output changes、VST2 ラッパーの `initialDelay` / tail / output changes を内部値へ接続した。
- [x] **V3-04** 再 activate 失敗後に無音のまま復帰しない状態を修正する。JACK は旧サンプルレートへの復帰を 1 回試し、復帰できなければ致命的エラーとしてクライアントを停止する。ラッパーは `Resume` と `Process` からエラーを返し続ける。
- [x] **V3-05** `SetState` / `Initialize` で内部プラグインのロード失敗をパススルーで隠さない。`Bridge.hostErr` と `templateState.err` が失敗を保持し、`SetState` は表示名・パラメータ・chunk を適用せず false を返す。
- [x] **V3-06** `format/vst3` に component / controller state を公開する。`format/vst3.State` / `SetState` と `Hosted` 接続を追加し、ラッパー state と JACK の `-state` / `-save-state` で使用する。
- [x] **V3-07** `format/vst3` に `OutputParameterChanges` を公開し、JACK / ラッパーへ伝える。`format/vst3.OutputParameterChanges` と `Hosted.TakeOutputParameterChanges` を追加した。
- [x] **V3-08** `format/vst3` に `ProcessContext` / transport を公開し、JACK transport から設定する。外側 VST3 ホストの `ProcessContext` は `Hosted.SetTimeInfo` へ転送する。
- [x] **V3-09** `format/vst3.Instance` に program list / program 名 / current program / SetProgram を公開し、`Hosted` のプログラム API へ接続する。
- [x] **V3-10** `format/vst3` に bus 一覧を公開する。`Info.Buses` に audio / event bus の media type・direction・main / aux・channel 数・名前を追加し、JACK の `sidechain_in_*` と `plugwith info` へ反映した。
- [x] **V3-11** `restartComponent` のフラグ（IO / latency / parameter / MIDI CC など）を種類別に処理し、`RefreshInfo` を呼ぶ。
- [x] **V3-12** VST3 ラッパーのパラメータ ID に index ではなく内部プラグインの安定 ID を使う。Bridge が index と外側 ParamID を対応付け、安定 ID がない場合だけ index へフォールバックする。
- [x] **X-12** `Probe` / `Open` のパスを絶対化し、`Info.Path` と state のパスを統一する。
- [x] **X-13** VST3 の `Info.Version` とラッパーの class ID をパス非依存にする。
- [x] **X-22** VST3 の `KeepModuleLoaded` / `KeepProbeAlive` を共通オプションにする。`KeepLoaded` を共通名の別名として追加した。
- [x] **X-33** `lib/vst3.SetState` の失敗時に保留オートメーションを破棄する。`defer ClearPendingParameters()` を追加した。
- [x] **X-24** VST3 の残りの結合テストを追加した。JACK はモックで callback / state を、ラッパーは c-shared で state / 複数インスタンス / editor の view 作成を検証した。

#### 3.3.2 スタンドアロン CLI

- [x] **X-03** VST3 の `scan` と明示パス対応を追加した。`.vst3` バンドルは 1 件として探索し、明示パスは拡張子に関係なく調べる。
- [x] **X-04** JSON / エラー表示を修正した。JSON は常に配列で、`-short` を適用する。
- [x] **X-12** `Probe` のパスを正規化する。
- [x] **V3-01** `info` の `Editor: no` と `Open` 後の `HasEditor` の差を README に明記した。
- [x] **V3-09** `info` のプログラム表示と `Open` 後の program list API の差を整理する。`info` は `Probe` のスナップショット、`Open` 後は `Instance.ProgramLists` / `ProgramNames` / `CurrentProgram` / `SetProgram` を使う。
- [ ] **DOC-09** `HasEditor` の意味を README と `info` で統一する。

#### 3.3.3 JACK クライアント

- [x] **V3-01** `-gui` の事前チェックは `Open` が probe した X11 view の可否を使う。
- [x] **V3-04** 再 activate 失敗を致命的状態として扱い、UI / ログ / クライアント停止で明示する。
- [ ] **V3-07** output parameter changes を JACK のパラメータ / ホスト通知へ反映する。JACK クライアントはパラメータホストを持たないため、現状は通知先がない。
- [x] **V3-08** JACK transport を `lib/vst3.ProcessContext` へ変換する。
- [x] **V3-11** `restartComponent` のフラグを種類別に処理し、`RefreshInfo` を呼ぶ。
- [x] **X-06** リアルタイムスレッド内の割り当て・ロック・ログを削減する。activate 時の事前確保、view / MIDI scratch の再利用、`lib/vst3` のチャネルポインタ事前確保、lock-free ログリングを実装した。イベント payload など一部のブロック割り当ては残る。
- [x] **X-07** JACK transport / time info / レイテンシ補償を追加する。
- [x] **X-08** X11 エラー時の無限ループを修正した。`PollForEvent` の連続エラーでエディタを終了する。
- [x] **X-12** モジュールパスの正規化を修正する。
- [x] **X-22** モジュールのアンロード・再ロード方針を整理する。JACK は VST2 / VST3 / CLAP とも終了まで保持する。
- [x] **V3-03** JACK のレイテンシ補償に `Info.LatencySamples` を使う。

#### 3.3.4 VST2 ラッパー（`plugwith-vst2`）

- [x] **V3-01** 内部 VST3 の `HasEditor` は X11 view の可否を使うため、VST2 ホストの editor フラグも実態と一致する。
- [x] **V3-03** 内部 VST3 のレイテンシ・テールを VST2 ホストへ伝える。`effGetTailSize` は `Hosted.Tail()`、`AEffect.initialDelay` は `Hosted.Latency()` を使う。
- [x] **V3-06 / V3-07 / V3-08** 内部 VST3 の state / output changes / process context を `Hosted` 経由で VST2 ラッパーへ接続する。
- [x] **V3-09** 内部 VST3 の program list を `Hosted` 経由で VST2 ラッパーへ接続する。`Hosted.NumPrograms` / `ProgramName` / `Program` / `SetProgram` が内部 VST3 の値を返し、VST2 の `AEffect.numPrograms` / `effSetProgram` / `effGetProgramName` から見える。
- [x] **X-14** state の任意パスを修正する。パス / ID が設定と一致しない state は拒否する。
- [x] **X-15 / X-16** state の ID/index、前方互換性を修正する。
- [x] **X-17** 内部 VST3 のメインスレッド固定を修正する。`pluginhost` の共通メインスレッドが component / controller の生成から破棄までを扱う。
- [x] **X-18** sidecar 設定のマージ条件を修正する。
- [x] **X-19** 内部 VST3 エディタの XEmbed 処理を追加した。
- [x] **X-20** エディタなしでも VST3 の restart / run loop / controller gesture を処理する。
- [x] **X-21** VST3 export の panic を recover する。
- [x] **X-25** 不明カテゴリを Effect にしない。
- [x] **X-26** `HasEditor` の意味を統一した。
- [x] **V3-11** 内部 VST3 の restart flag をラッパー側でも処理する。

#### 3.3.5 VST3 ラッパー（`plugwith-vst3`）

- [x] **V3-01** 内部 VST3 の `HasEditor` を X11 view の有無で判定する。
- [x] **V3-03** 内部 VST3 のレイテンシ・テール・output parameter changes を VST3 ホストへ伝える。
- [x] **V3-05** `SetState` / `Initialize` で内部プラグインのロード失敗をパススルーで隠さない。未設定のパススルーのみ成功扱いを維持する。
- [x] **V3-06 / V3-07 / V3-08** 内部 VST3 の state / output changes / process context を VST3 ホストへ伝える。
- [x] **V3-09** 内部 VST3 の program list を VST3 ホストへ伝える。`Hosted` のプログラム API を `IUnitInfo` と `getProgramName` へ接続し、内部 VST3 の program change パラメータを `kIsProgramChange` として外側 VST3 ホストへ公開する。
- [x] **V3-11** 内部 VST3 の restart flag をホストへ反映する。
- [x] **V3-12** VST3 ラッパーのパラメータ ID に index ではなく内部プラグインの安定 ID を使う。Bridge が index と外側 ParamID を対応付け、安定 ID がない場合だけ index へフォールバックする。
- [x] **X-14** state の任意パスを修正する。パス / ID が設定と一致しない state は拒否する。
- [x] **X-15 / X-16** state の ID/index、前方互換性を修正する。
- [x] **X-17** 内部 VST3 のメインスレッド固定を修正する。`pluginhost` の共通メインスレッドが component / controller の生成から破棄までを扱う。
- [x] **X-18** sidecar 設定のマージ条件を修正する。
- [x] **X-19** 内部 VST3 エディタの XEmbed 処理を追加した。
- [x] **X-20** エディタなしでも VST3 の restart / run loop / controller gesture を処理する。
- [x] **X-21** VST3 export の panic を recover する。
- [x] **X-25** 不明カテゴリを Effect にしない。
- [x] **X-26** `HasEditor` の意味を統一した。
- [x] **V2-11** 編集キューを用途別に分ける。

### 3.4 CLAP

#### 3.4.1 共通（`lib/clap`, `format/clap`）

- [x] **CL-01** descriptor / port_type の NULL を確認する。`C.GoString(nil)` は空文字を返し、必須の id / name が空の descriptor は既にスキップされる。`port_type` が NULL でもクラッシュせず空文字になる。追加の NULL ガードは不要（クラッシュ再現なし）。
- [x] **CL-02** `OpenOptions` の SampleRate / MinFrames / MaxFrames を `Activate(0, 0, 0)` の既定値として使い、明示引数を優先する。
- [x] **CL-03** `ProcessSleep` で残りブロックを打ち切り、イベント数超過をエラーにし、CLAP 専用 note port 向けに MIDI note を `clap_event_note` へ変換する。
- [x] **CL-04** `Open` 後に `Info` の MIDI / パラメータ情報を埋める。`format/clap.Open` は `infoFromInstance` で Inputs / Outputs / MIDI / NumParams / HasEditor を埋める。
- [x] **CL-05** JACK の停止時に `stop_processing` が audio thread で確実に走るようにする（500ms 待って来ない場合は audio thread 印の専用スレッドで実行する）。
- [x] **CL-06** 内部 CLAP GUI の create 前 / destroy 後 / `closed(was_destroyed)` を正しく扱う。`CheckEditorSize` は未作成ではキャッシュだけを返し、destroy 済み GUI への `hide` を抑止する。
- [x] **CL-07** CLAP の parameter module を Unit として扱わない。`ParamInfo.Module` に分離し、`Unit` と `ParamLabel` は空にした。
- [x] **CL-08** `-gui` の事前チェックを `HasGUI` ではなく `HasEditor`（X11 対応）で行う。
- [x] **CL-09** CLAP の `info` は引き続き descriptor のみだが、`Probe:` 行と `descriptorOnly` で制限を明示する。
- [x] **CL-10** 再 activate 失敗を致命的状態として扱う。
- [x] **CL-11** `format/clap` に `State` / `SetState` / `HasState` を公開する。ラッパー state と JACK の `-state` / `-save-state` で使用する。
- [x] **CL-12** `format/clap.Info` に latency / tail を追加し、CLI / JACK / ラッパーへ伝える。
- [x] **CL-13** `format/clap` に `ProcessContext` / transport を公開する。
- [x] **CL-14** `format/clap` に double 処理を公開する。`Instance.SupportsDouble` / `Instance.ProcessDouble` / `DoubleFrame` を追加した。
- [x] **CL-15** `format/clap.Requests` を `lib/clap.Requests` の全フィールドへ拡張する。Restart / Process / Callback に加えて parameter rescan / clear / flush、state dirty、latency / tail changed、port rescan を公開した。
- [x] **CL-16** `format/clap.OpenOptions` に `KeepModuleLoaded` を公開する。`Options` / `OpenOptions` から `lib/clap` へ渡す。
- [x] **CL-17** 同じ `.clap` を独立した 2 つの `lib/clap.Module` で開いた場合の `clap_entry` 共有をパス単位にする。絶対パス単位のレジストリで `clap_entry` を共有する。
- [x] **CL-18** CLAP の plugin ID 選択を大文字小文字を区別しない形に統一する。`lib/clap.selectPlugin` は完全一致を優先したうえで `EqualFold` にフォールバックする。
- [x] **CL-19** パラメータ rescan / clear / flush を受けたときに `clapHosted.params` のキャッシュを更新する。
- [x] **X-12** `Probe` / `Open` のパスを絶対化・正規化する。
- [x] **X-22** CLAP の `KeepAlive` / アンロード方針を VST3 と共通化する。`KeepLoaded` / `KeepModuleLoaded` を公開し、JACK は保持する。

#### 3.4.2 スタンドアロン CLI

- [x] **CL-09** CLAP の `info` を descriptor のみから拡張するか、その制限を明示する。
- [x] **CL-01** NULL descriptor でクラッシュしないことを確認する。
- [x] **CL-12** latency / tail を `info` に表示する。
- [x] **X-02** probe のハングを修正する。
- [x] **X-03** CLAP の `scan` を実装した。`.clap` をディレクトリから再帰探索し、明示パスも調べる。
- [x] **X-04** JSON / エラー表示を修正した。JSON は常に配列で、`-short` を適用する。
- [x] **X-12** `Probe` のパスを正規化する。

#### 3.4.3 JACK クライアント

- [x] **CL-03** note dialect を見て `clap_event_note` に変換する経路を追加した。
- [x] **CL-08** `-gui` の事前チェックを `HasGUI` ではなく `HasEditor`（X11 対応）で行う。
- [x] **CL-10** 再 activate 失敗を致命的状態として扱う。
- [x] **CL-13** JACK transport を `lib/clap.ProcessContext` へ変換する。
- [x] **CL-14** float64 処理を JACK から選択できるようにする。`-double` で CLAP の 64-bit 処理を選べる。
- [x] **CL-15** parameter rescan / state dirty / latency / tail / port rescan を処理する。
- [x] **X-06** リアルタイムスレッド内の割り当て・ロック・ログを削減する。activate 時の事前確保、view / MIDI scratch の再利用、`lib/vst3` のチャネルポインタ事前確保、lock-free ログリングを実装した。イベント payload など一部のブロック割り当ては残る。
- [x] **X-07** JACK transport / time info / レイテンシ補償を追加する。
- [x] **X-08** X11 エラー時の無限ループを修正した。`PollForEvent` の連続エラーでエディタを終了する。
- [x] **X-12** パス正規化を修正する。
- [x] **X-22** CLAP のアンロード方針を整理する。JACK は `KeepModuleLoaded: true` で終了まで保持する。
- [x] **CL-05** JACK の停止時に `stop_processing` が audio thread で確実に走るようにする。

#### 3.4.4 VST2 ラッパー（`plugwith-vst2`）

- [x] **CL-05** 内部 CLAP の `Suspend` で `stop_processing` を audio thread に実行させる。
- [x] **CL-06** 内部 CLAP GUI の create 前 / destroy 後 / `closed(was_destroyed)` を正しく扱う。
- [x] **CL-07** CLAP の parameter module を Unit として扱わない。
- [x] **CL-10** 再 activate 失敗を致命的状態として扱う。
- [x] **CL-11 / CL-12 / CL-13** 内部 CLAP の state / latency / transport を `Hosted` 経由で VST2 ラッパーへ接続する。
- [x] **CL-15** 内部 CLAP の requests を接続する。
- [x] **CL-14 / CL-16** 内部 CLAP の double / keep-loaded を接続する。`pluginhost.OpenOptions.KeepLoaded` を内部 CLAP へ渡し、JACK は `format/clap` の double を使う。
- [x] **CL-17** 同じ `.clap` の複数インスタンスを扱う場合の entry 共有を修正する。`lib/clap` の絶対パス単位レジストリで共有する。
- [x] **X-14** state の任意パスを修正する。パス / ID が設定と一致しない state は拒否する。
- [x] **X-15 / X-16** state の ID/index、前方互換性を修正する。
- [x] **X-17** 内部 CLAP のメインスレッド固定を修正する。
- [x] **X-18** sidecar 設定のマージ条件を修正する。
- [x] **X-19** 内部 CLAP エディタの XEmbed 処理を追加した。
- [x] **X-20** エディタなしでも CLAP の main-thread 要求 / timer を処理する。
- [x] **X-21** CLAP export の panic を recover する。現行ツリーに CLAP ラッパーはないため対象外（`lib/clap` のホストコールバックは C 実装で Go export を持たない）。
- [x] **X-25** カテゴリ不明を Effect にしない。
- [x] **X-26** `HasEditor` の意味を統一した。
- [x] **CL-18** plugin ID の大文字小文字を統一する。`lib/clap.selectPlugin` が `EqualFold` にフォールバックする。
- [x] **CL-19** parameter rescan / clear / flush を `clapHosted` に反映する。
- [x] **X-30** GUI コールバックのロック保持を修正する。`clapHosted` は `SizeWindow` をロック解放後に呼ぶ。

#### 3.4.5 VST3 ラッパー（`plugwith-vst3`）

- [x] **CL-05** 内部 CLAP の停止処理を修正する。
- [x] **CL-07** 内部 CLAP の parameter module を修正した。
- [x] **CL-10** 再 activate 失敗を致命的状態として扱う。
- [x] **CL-11 / CL-12 / CL-13** 内部 CLAP の state / latency / transport を VST3 ホストへ接続する。
- [x] **CL-15** 内部 CLAP の requests を接続する。
- [x] **CL-14 / CL-16** 内部 CLAP の double / keep-loaded を接続する。`pluginhost.OpenOptions.KeepLoaded` を内部 CLAP へ渡し、JACK は `format/clap` の double を使う。
- [x] **CL-17** 同じ `.clap` の複数インスタンスを扱う場合の entry 共有を修正する。`lib/clap` の絶対パス単位レジストリで共有する。
- [x] **CL-18** plugin ID の大文字小文字を統一する。`lib/clap.selectPlugin` が `EqualFold` にフォールバックする。
- [x] **CL-19** parameter rescan / clear / flush を `clapHosted` に反映する。
- [x] **X-14** state の任意パスを修正する。パス / ID が設定と一致しない state は拒否する。
- [x] **X-15 / X-16** state の ID/index、前方互換性を修正する。
- [x] **X-17** 内部 CLAP のメインスレッド固定を修正する。
- [x] **X-18** sidecar 設定のマージ条件を修正する。
- [x] **X-19** 内部 CLAP エディタの XEmbed 処理を追加した。
- [x] **X-20** エディタなしでも CLAP の main-thread 要求 / timer を処理する。
- [x] **X-21** CLAP export の panic を recover する。現行ツリーに CLAP ラッパーはないため対象外。
- [x] **X-25** カテゴリ不明を Effect にしない。
- [x] **X-26** `HasEditor` の意味を統一した。
- [x] **X-30** GUI コールバックのロック保持を修正する。`clapHosted` は `SizeWindow` をロック解放後に呼ぶ。

### 3.5 ドキュメント・ビルド・テスト

- [ ] **DOC-01** `README.md` の「既知の制限」を runtime 別に整理し、`plugwith` / `plugwith-jack-client` / `plugwith-vst2` / `plugwith-vst3` のどこを指すか明記する。
- [ ] **DOC-02** `README.md` の VST3 / CLAP の state・パラメータ・レイテンシ記述を実装と一致させる。`format/clap` の state / latency / transport / double / `KeepModuleLoaded` / `Requests` は公開済みである。
- [ ] **DOC-03** `README.md` の「今後の予定」から実装済み項目（VST3 のパラメータ収集、VST3 の program list、VST2 latency など）を外し、未実装項目だけにする。
- [x] **DOC-04** `README.md` の scan 記述を X-03 / X-04 / X-05 の実装に合わせて更新した。VST3 バンドルと CLAP の再帰探索、明示パス、存在しないパスのスキップ、常に配列の JSON を記載した。
- [ ] **DOC-05** `README.md` の「1 つの共有ライブラリにつき 1 つの内部プラグイン」を「1 つの `.so` は 1 つの内部プラグイン設定を持つ。同じ設定で複数インスタンスは作れる」と正確に書く。
- [ ] **DOC-06** CLAP の現状（`info` は descriptor のみ、JACK の `-double`、プリセット UI なし）を README と利用者向け文書に反映する。state / latency / transport / `scan` は実装済みなので「未実装」と書かない。
- [ ] **DOC-07** `README.md` のライセンス節にプロジェクト本体の `UNLICENSE`（パブリックドメイン）を明示し、`default.nix` の `meta.license` を設定する。
- [ ] **DOC-08** README / 利用者向け文書の重複・古い記述を整理し、本書を現状把握の基準にする。
- [ ] **DOC-09** VST3 の `Editor:` が probe では常に `no`、`Open` 後は edit controller の有無で `yes` になることを README に明記する。CLAP の `HasEditor` が X11 対応を意味しない点も書く。
- [ ] **B-01** `default.nix` の `checkPhase = "true";` を削除するか、`go test ./...` を実行する。
- [ ] **B-02** `default.nix` の VST3 バンドルパスを `x86_64-linux` 固定からホストアーキテクチャ依存にする。
- [ ] **B-03** `default.nix` の `version` と実行時 `Version` を `-ldflags -X` で一致させる。
- [ ] **B-04** `lib.cleanSource` の対象を整理し、ログ・ビルド成果物・一時ファイルを Nix ソースに含めない。
- [ ] **B-05** CI の path filter に `**/*.cpp`、`**/*.nix`、`**/*.md` などを追加する。
- [ ] **B-06** CI に `go vet ./...`、`go test -race ./...`、`nix build` を追加する。
- [ ] **B-07** `.gitignore` に `/result`、`*.log`、`.tmp-arion-*`、`*.vst3/`、`*.clap`、`*.conf` などを追加する。
- [ ] **B-08** `flake.nix` の `description = "infolista";` をプロジェクトの説明に更新する。
- [ ] **B-09** `go.mod` の `go 1.26.11` を `go 1.26` とし、必要なら `toolchain` でパッチ版を指定する。
- [x] **T-01** `runtime/standalone` の `reorderArgs`、`runInfo` / `runScan` の出力・JSON 形状、不明 format、`-short` のテストを追加した。`format.DiscoverPlugins` の混在探索・存在しないパス・明示パスもテスト済み。probe の timeout / 子プロセス失敗 / fd 3 / プロセスグループは既にテスト済み。
- [x] **T-02** `runtime/pluginhost` の `ApplyConfig` の既定値・上書き・負値 clamp、`VersionNumber` / `UniqueIDFor` の空入力・空白・異常値のテストを追加した。
- [x] **T-03** JACK の VST2 / VST3 / CLAP について、process / buffer size / sample rate / shutdown をモックで検証する結合テストを追加した。CLAP / VST2 の state part のファイル経由 round-trip も追加した（実 JACK サーバは環境制約で未実行）。
- [x] **T-04** X11 の接続・XEmbed・フォーカス・`PollForEvent` エラーは既存テストで、無効な parent / `DISPLAY` なしの `OpenEmbedder` と VST2 editor のウィンドウ・サイズヒント更新を追加した（Xvfb で成功）。
- [x] **T-05** VST2 / VST3 ラッパーの不正 state 拒否、VST2 のロード失敗時 state 拒否、c-shared VST2 ラッパーの time info 提供有無による `receiveVstTimeInfo` と内部 VST2 への forwarding の回帰テストを追加した。time info probe が callback 登録前に走っていた問題も修正した。
- [x] **T-06** c-shared VST2 / VST3 ラッパーを実フィクスチャの内部プラグインで開き、state round-trip、複数インスタンスの独立性、editor の公開（VST2 の editor rect、VST3 の CreateView / ViewSize）を追加した。実 DAW での editor 表示は未実行。
- [x] **T-07** wrapper state / hosted state / JACK state デコーダ、CLAP descriptor 変換、VST2 event byteSize、MIDI メッセージ長の fuzz target を追加した。
- [x] **T-08** GitHub Actions の test job に `go test -race ./...` を追加した。

## 4. 解決済み課題: 問題だった点と解決手法

### X-12 パスの絶対化が形式ごとに不統一（Medium・解決済み）

- 問題だった点:
  - `format/vst2.Open` は `filepath.Abs` する一方、`lib/clap.Module` は入力パスを `Info.Path` に残し、`lib/vst3.Module` も入力パスを `Module.path` / `Info.Path` に保持していた。`Probe` と `Open`、相対パスと絶対パスで `Info.Path` が変わった。
  - ラッパー state の `Config.Plugin` も入力パスをそのまま保存していたため、CWD が変わると state のパスを再解決できなかった。
- 解決した手法:
  - `lib/vst3.Open` と `lib/clap.Open` の入口で `filepath.Abs`（内部で `Clean`）を行い、`Module.Path`、`Instance.Path`、`Info.Path`、キャッシュキーを同じ絶対パスへ揃えた。`ModulePath` は従来どおり絶対パスを返す。
  - 両ラッパーの `loadConfig` は設定ファイル・環境変数・既定値のマージ後に `pluginhost.NormalizePluginPath` を通し、`Config.Plugin` と state に絶対パスを記録する。`pluginhost.Open` も入口で同じ正規化を行う。
  - `format/vst2` / `format/vst3` / `format/clap` の `Open` / `Probe` に相対パスを渡すテストを追加し、`Info.Path` が絶対パスになることを検証した。
- 残る制約: シンボリックリンクは `filepath.Abs` では解決しない。state の同一性判定は `SelectionMatches` が `EvalSymlinks` で吸収する。

### X-13 `VersionNumber` と `UniqueIDFor` の衝突・一意性の問題（Medium・解決済み）

- 問題だった点:
  - `runtime/pluginhost.VersionNumber` は `1.2.13` と `1.3.3` をどちらも 1033 にしていた。
  - `UniqueIDFor` の呼び出しがパスを先頭に含めていたため、プラグインを移動すると VST2 unique ID と VST3 ラッパーのクラス ID が変わった。32 ビット FNV の 0 もそのまま公開され得た。
- 解決した手法:
  - `VersionNumber` を「1〜4 個の十進コンポーネントをバイトへ詰める」規則に変更した（`major<<24 | minor<<16 | patch<<8 | build`、major は 0..127）。数値でない、5 個以上、範囲外の場合は FNV-1a の安定ハッシュへフォールバックする。`1.2.13` / `1.3.3` / `1.2.3-beta` などの非衝突テストを追加した。
  - `UniqueIDFor` は非 0 を保証し、`FallbackUniqueID` がプラグイン自身の VST3 class ID / CLAP ID / VST2 `AEffect.uniqueID` を先に、名前、パスの順でフォールバックする。`pluginhost.ApplyConfig`、`inner_vst3` / `inner_clap`、VST2 ラッパーの `refreshIdentity` を同じ規則へ揃えた。
  - VST3 ラッパーの `pluginUIDs` は `SourceID` / `UniqueID` がある限り `SourcePath` を identity に含めない。クラス ID が全 0、または processor と controller が同一になった場合は salt 付きで再ハッシュする衝突検出を追加した。`goVST3Description` は `VersionText` が空でもバイトパック済みの `Version` を 1000 進としてデコードせず、shim の既定値 `1.0.0` に任せる。
  - `VersionNumber` / `UniqueIDFor` / `FallbackUniqueID` / `ApplyConfig` / `pluginUIDs` のパス非依存性と衝突検出に加え、実際の CLAP / VST3 フィクスチャを 2 つのパスへ複製して `Hosted.Describe().UniqueID` が一致することを検証する回帰テストを追加した。
- 残る制約: VST2 の unique ID は 32 ビットのため、異なるプラグイン同士のハッシュ衝突をプロセス横断で検出することはできない。衝突検出は 1 つのラッパーが公開するクラス ID の全 0 / 重複に限定する。

### X-18 sidecar 設定が環境変数のプラグイン指定時に読まれない（Medium・解決済み）

- 問題だった点:
  - 両ラッパーの `loadConfig` は `PLUGWITH_*_CONFIG` が空かつ `cfg.Plugin == ""` のときだけ sidecar を探していた。`PLUGWITH_*_PLUGIN` を設定すると sidecar の `name` / `vendor` / `product` が無視された。
- 解決した手法:
  - 明示設定ファイルがない場合は常に sidecar を探索し、環境変数 → 設定ファイル → `-ldflags` 既定値の順でフィールド単位にマージする。環境変数が設定したフィールドは上書きされない。
  - `loadConfigWith` を追加し、環境変数と sidecar の探索をテストから注入できるようにした。`PLUGWITH_*_PLUGIN` と sidecar の併用、明示設定ファイルが sidecar を置き換えること、パス正規化を両ラッパーで検証した。
- 残る制約: sidecar は共有ライブラリの隣（`<so>.conf` / `<stem>.conf`）だけを探す。探索パスの追加は別タスク。

### X-28 ラッパーの環境変数取得が VST2 と VST3 で異なる（Low・解決済み）

- 問題だった点: `runtime/vst2plugin/config.go` は `os.Getenv`、`runtime/vst3plugin` は libc の `getenv` を使っており、ホストが libc の `setenv` で設定した値を VST2 ラッパーだけが見ない可能性があった。
- 解決した手法: `runtime/pluginhost.Getenv` を追加し、libc の `getenv` を両ラッパーの `debugEnabled` と `loadConfig` で使うようにした。VST3 側の重複実装を削除し、libc 経由で値が見えることと未設定時に空文字を返すことをテストした。
- 残る制約: Go の `os.Setenv` は libc の `setenv` も更新するため、通常のテストでは両者の差は再現しない。ホストが環境を差し替える実 DAW での確認は未実施。

### X-29 非 Linux の `Preflight` と `Open` の判定が一致しない（Low・解決済み）

- 問題だった点: `format/vst2.Preflight` は非 Linux でディレクトリを含む任意のパスを許可し、`lib/clap.Preflight` は非 Linux で通常ファイルを許可していたが、それぞれの `Open` は `ErrUnsupported` を返していた。形式判定が通ってからロードで初めて未対応が分かった。
- 解決した手法:
  - `format/vst2.Preflight` と `lib/clap.Preflight` の先頭で `platformSupported(goos)` を確認し、非 Linux は `ErrUnsupported`（VST2 は `lib/vst2.ErrUnsupported` をラップ）で拒否する。`lib/clap.openModuleEntry` も同じヘルパーを使う。
  - `lib/vst3.Preflight` はプラットフォーム判定を `ModulePath` より先に移し、`Open` と同じ `ErrUnsupported` を返す。
  - `platformSupported("linux")` / 非 Linux の判定テストを追加した。Linux 上の実行では非 Linux 分岐自体は実行できないため、ヘルパーを直接検証する。
- 残る制約: 非 Linux 実機での `Open` / `Preflight` の一致は未検証。

### X-27 `Hosted` に VST3 / CLAP の完全 state / latency / tail / transport / output changes がない（High / Medium・解決済み）

- 問題だった点:
  - `runtime/pluginhost` の `Hosted` は `GetChunk` / `SetChunk` しか持たず、latency / tail / time info / process context / output parameter changes に到達できなかった。
  - `inner_vst3` / `inner_clap` の `GetChunk` / `SetChunk` は常に nil 相当で、VST3 / CLAP 内部の state・latency・tail・output automation がラッパーから失われていた。
  - VST3 ラッパーの `getLatencySamples` は 0、`getTailSamples` は `kNoTail` を返し、内部値と無関係だった。
- 解決した手法:
  - `Hosted` に `State` / `SetState` / `CanSaveState` / `CanRestoreState` / `Latency` / `Tail` / `SetTimeInfo` / `TakeOutputParameterChanges` を追加した。
  - VST2 は bank / program chunk、VST3 は component / controller、CLAP は `clap.state` を共通 state として包む。無限テールは `InfiniteTail`（-1）で表す。
  - JACK は `-state` / `-save-state` でこの state を保存・復元し、process 前に JACK transport を `SetTimeInfo` へ渡す。
  - VST3 ラッパーは `getLatencySamples` / `getTailSamples` / `outputParameterChanges` / `ProcessContext` へ、VST2 ラッパーは `AEffect.initialDelay` / `effGetTailSize` / `audioMasterAutomate` / `TimeInfo` へ接続した。
  - state envelope、transport 変換、output changes、各形式の round-trip をテストした。

### V2-13 VST2 の latency / tail が `Info` とラッパーに出ていない（Medium・解決済み）

- 問題だった点:
  - `lib/vst2.Plugin` は `TailSize()` を持ち、`AEffect.InitialDelay` も読めたが、`format/vst2.Info` に latency / tail のフィールドがなかった。
  - VST2 ラッパーは `AEffect.initialDelay` と `effGetTailSize` を内部値へ接続しておらず、JACK のポート遅延にも反映していなかった。正規化も各所に分散していた。
- 解決した手法:
  - `format/vst2.Info` に `LatencySamples` / `TailSamples` を追加し、`format/vst2/latency.go` で負値を 0、`effGetTailSize == 1` を `^uint32(0)`（VST3 `kInfiniteTail` / CLAP `UINT32_MAX` と同じ無限テール）へ正規化した。
  - `format/vst2.Host` に `InputLatency` / `OutputLatency` を追加し、`audioMasterGetInputLatency` / `OutputLatency` に答える。これはホスト自身の遅延で、プラグインの `InitialDelay` とは別物。
  - VST2 ラッパーは `Hosted.Latency()` / `Tail()` を使い、`initialDelay` を int32 に clamp、`effGetTailSize` の無限 / 不明を VST2 の `1` に変換する。JACK は `Info.LatencySamples` を起動表示と `jack_port_set_latency` の両方に使う。
  - 負値・0・1・有限値・`UINT32_MAX`・AEffect ヘッダ不可の境界テストを追加した。
- 残る制約: 32-bit の `lib/vst2.TailSize()` は `UINT32_MAX` を -1 として返し得る。`Hosted.Latency()` / `Tail()` は Open 時の `Info` スナップショットで、`effOpen` 後の変更には追従しない。

### V3-06 `format/vst3` に state がない（High / Medium・解決済み）

- 問題だった点:
  - `format/vst3` に component / controller state を取得・復元する API がなく、ラッパー state の inner chunk と JACK の state ファイルに VST3 の完全 state を保存できなかった。
  - `format/vst3.SetState` が component 復元後に controller 復元で失敗すると、復元前にキューされたオートメーションが次の process で適用され、controller と不一致になった。
  - JACK の state 適用は空の component / controller part を「half なし」として扱い、切り詰められた state を成功扱いしていた。
- 解決した手法:
  - `format/vst3.State` / `Instance.State` / `SetState` / `SetComponentState` / `SetControllerState` / `ClearPendingParameters` を追加した。`SetState` は冒頭で `defer ClearPendingParameters()` を実行し、失敗時も保留値を破棄する。
  - `runtime/pluginhost` の VST3 アダプタが state を envelope 化し、ラッパーと JACK が `Hosted.State` / `SetState` を使う。
  - JACK の `applyVST3State` は空の既知 half を拒否し、未知 part は前方互換のため無視する。`0 part` は state を持たない VST3 の no-op として維持する。
  - 実フィクスチャで両 half / 片 half / 空 part / 未知 part / ファイル経由の保存復元を検証した。
- 残る制約: 実 JACK サーバと実 DAW での state 保存・復元は未検証。

### V3-07 VST3 の output parameter changes が失われる（Medium・解決済み）

- 問題だった点:
  - 内部 VST3 / CLAP が process 中に出すパラメータ変更を `Hosted` から取り出す API がなく、VST3 ラッパーの `outputParameterChanges` と VST2 ラッパーの `audioMasterAutomate` に届かなかった。
- 解決した手法:
  - `format/vst3.OutputParameterChanges` と `Hosted.TakeOutputParameterChanges` を追加した。
  - VST3 ラッパーの `Component::process` は内部 changes を `outputParameterChanges` の `IParamValueQueue` へ積み、VST2 ラッパーは `audioMasterAutomate` へ転送する。frame はブロック内に clamp し、value は [0, 1] に clamp する。
  - 出力 changes は process 成功時に収集し、inactive / process error 時はクリアする。VST2 / VST3 / CLAP の output automation テストを追加した。
- 残る制約: JACK クライアントはパラメータホストを持たないため、通知先はラッパーのみ。

### V3-08 VST3 の process context / transport が未配線（Medium・解決済み）

- 問題だった点:
  - JACK の transport と外側 VST3 ホストの `ProcessContext` が VST3 プラグインへ渡らず、テンポ同期・再生位置・ループ・拍子が失われていた。
- 解決した手法:
  - `format/vst3` に `ProcessContext` / `SetProcessContext` / `ClearProcessContext` を公開した。
  - JACK は process 前に JACK transport を `vst2.TimeInfo` 経由で `vst3host.ProcessContext` へ変換して設定する。VST3 ラッパーは外側ホストの `ProcessContext` を `Hosted.SetTimeInfo` へ転送する。
  - BBT / tick / tempo / time signature / loop / playing / recording の変換と round-trip をテストした。

### V3-09 VST3 の program list が `Open` インスタンスから使えない（Medium・解決済み）

- 問題だった点:
  - `lib/vst3.Instance` は `ProgramLists` / `ProgramName` / `ProgramNames` を持っていたが、`format/vst3.Instance` は公開していなかった。`format/vst3.Probe` だけが `Info` に program list を詰め、`runtime/pluginhost` の `NumPrograms` / `Program` / `SetProgram` は 0 / no-op だった。
  - VST3 には汎用の「プログラム番号を選ぶ」API がなく、program change パラメータの unit と stepCount を解決する必要があった。
- 解決した手法:
  - `lib/vst3.Parameter` に `UnitID`、`ProgramList` に `UnitID` を追加し、C++ shim が `ParameterInfo::unitId` と `IUnitInfo` の unit を返すようにした。
  - `format/vst3.Instance` に `ProgramLists` / `ProgramNames` / `ProgramName` / `CurrentProgram` / `SetProgram` を追加した。`SetProgram` は list の unit に対応する `kIsProgramChange` パラメータを探し、`index / stepCount` の正規化値を設定する。program change パラメータがないプラグインは一覧のみ、空 list は全 API 失敗、同一 unit に複数候補がある場合は切り替えない。
  - `runtime/pluginhost` は最初の非空 program list を `Hosted` の programs API へ接続し、`ParamInfo.ProgramChange` を追加した。VST2 ラッパーは `AEffect.numPrograms` / `effSetProgram` / `effGetProgramNameIndexed`、VST3 ラッパーは `IUnitInfo` / `kIsProgramChange` で公開する。
  - VST2 の `effSetProgram` が `index` ではなく VST2 規約どおり `value` を読むよう修正した。
  - 実フィクスチャと c-shared ラッパーで一覧・名前・current program・切り替え・program change なし・空 list を検証した。
- 残る制約: 複数 program list / unit を持つ実プラグインは未検証。ラッパーは先頭の非空リストへ平坦化する。CLI / JACK にプログラム選択 UI はない。program list の再取得は V3-11 の restart 処理で行う。

### V3-10 VST3 の bus 一覧が `format` にない（Low / Medium・解決済み）

- 問題だった点:
  - `lib/vst3.Info.Buses` は audio / event bus を持っていたが、`format/vst3.Info` は `Inputs` / `Outputs` の合計だけを保持していた。JACK は複数 bus を平坦化し、`plugwith info` は bus ごとの情報を表示しなかった。sidechain / aux 入力の区別も失われていた。
- 解決した手法:
  - `lib/vst3.Bus` に `Type`（main / aux）を追加し、C++ shim の bus info に `bus_type` を追加した。
  - `format/vst3.Bus` と `Info.Buses` を追加し、media type / direction / bus type を JSON 境界でも安定な文字列（`audio` / `event`、`input` / `output`、`main` / `aux`）で表す。`Bus.IsSidechain()` は aux audio 入力を判定する。
  - JACK の `makeVST3PortPlan` は bus 一覧からチャンネル合計・MIDI port・sidechain チャンネルを求める。aux audio 入力は `sidechain_in_*`、それ以外は `audio_in_*` とし、チャンネル順はプラグインへ渡す bus 順のまま変えない。bus 一覧が空なら従来の `Inputs` / `Outputs` / MIDI チャンネル数へフォールバックする。
  - `plugwith info` は `Buses:` 行と bus ごとの表を表示する。ラッパーは `Hosted` が bus 語彙を持たないため合計チャンネルの 1 bus へ平坦化することを README / `pluginhost.Description` に明記した。
  - `multibus` フィクスチャで Open / Probe / JSON / sidechain 判定 / JACK のポート計画 / ラッパーの平坦化を検証した。
- 残る制約: 実 JACK サーバ上での `sidechain_in_*` 登録は未検証。sidechain が main の間に挟まる interleaved 並びの固定テストは未追加。

### CL-11 `format/clap` に state がない（Medium・解決済み）

- 問題だった点: `format/clap` が `lib/clap` の `clap.state` を公開せず、ラッパー state と JACK の state ファイルに CLAP の内蔵 state を保存できなかった。
- 解決した手法: `format/clap.HasState` / `State` / `SetState` を追加し、`Hosted.State` / `SetState` と JACK の `-state` / `-save-state` へ接続した。`SetState` は復元後に保留パラメータをクリアする。state round-trip / malformed / closed をテストした。
- 残る制約: 実サードパーティ CLAP の state は未検証。

### CL-12 `format/clap` に latency / tail がない（Medium・解決済み）

- 問題だった点: `format/clap.Info` に latency / tail がなく、CLAP の遅延・テールが `info`、JACK、ラッパーへ伝わらなかった。
- 解決した手法: `format/clap.Info` に `LatencySamples` / `TailSamples` を追加し、`Open` 時に `clap.latency` / `clap.tail` の値を埋める。`Hosted.Latency` / `Tail` と JACK の表示・出力ポート遅延へ接続し、`UINT32_MAX` を `InfiniteTail` に変換した。

### CL-13 `format/clap` に transport / process context がない（Medium・解決済み）

- 問題だった点: JACK の transport と外側ホストの transport が CLAP の `clap_event_transport` へ届かず、テンポ同期・再生位置・ループが失われていた。
- 解決した手法: `format/clap.ProcessContext` / `SetProcessContext` / `ClearProcessContext` / `ProcessContext` を公開し、JACK は process 前に transport を設定する。VST2 / VST3 ラッパーは `Hosted.SetTimeInfo` 経由で同じ変換を使う。fixed-point の境界と round-trip をテストした。

### CL-14 `format/clap` が double 処理を公開しない（Low / Medium・解決済み）

- 問題だった点: `lib/clap.Instance.ProcessDouble` / `SupportsDouble` はあったが、`format/clap.Process` は float32 固定で、JACK の CLAP runtime も 64-bit 音声を選べなかった。
- 解決した手法: `format/clap.DoubleFrame`、`Instance.ProcessDouble`、`Instance.SupportsDouble` を追加した。JACK は `-double` で 64-bit を要求でき、`chooseCLAPProcessMode` がプラグインの対応と要求を照合する。JACK の CLAP バッファはモード別に確保し、JACK の float32 ポートとの変換を行う。`gain` / `gain-no64` フィクスチャで audio の一致と非対応エラーを検証した。
- 残る制約: `-double` は CLAP のみ。64-bit を要求したが未対応の場合は起動エラーになる。

### CL-16 `format/clap` が `KeepModuleLoaded` を公開しない（Low・解決済み）

- 問題だった点: `lib/clap.Options` / `OpenOptions` の `KeepModuleLoaded` が `format/clap` に公開されず、ラッパーや JACK から CLAP の終了時アンロードを避けられなかった。
- 解決した手法: `format/clap.Options` / `OpenOptions` に `KeepModuleLoaded` と共通名の `KeepLoaded` を追加し、`lib/clap` へ渡す。`Open` はインスタンス生成が成功した後だけ keep-loaded を sticky にし、失敗した Open はライブラリを解放する。entry trace 付きフィクスチャで Open / Probe / Close の挙動を検証した。

### CL-17 CLAP の `clap_entry` 参照カウントが Module 単位（Medium・解決済み）

- 問題だった点: 同じ `.clap` を独立した 2 つの `lib/clap.Module` で開くと、それぞれが `clap_entry.init` を呼び、片方の Close がもう片方の使用中に `deinit` / `dlclose` し得た。
- 解決した手法: `lib/clap/module.go` に絶対パス単位の `moduleEntries` レジストリを追加した。取得時に既存 entry の参照を増やし、最後の参照が消えたときだけ `deinit` / `dlclose` する。`KeepModuleLoaded` の entry は参照 0 でも initialized / mapped のまま残し、後続の Open が再利用する。entry trace 付きフィクスチャで 2 Module + 2 Instance の init 1 回 / deinit 1 回を検証した。
- 残る制約: ファイルを置き換えても keep-loaded entry は古いマッピングを使い続ける（プロセス終了まで保持する設計）。

### CL-18 CLAP の plugin ID 選択が大小文字で揺れる（Low・解決済み）

- 問題だった点: `lib/clap.selectPlugin` は完全一致だけで、VST3 の `selectAudioClass` の `EqualFold` と挙動が違った。
- 解決した手法: 完全一致を優先し、見つからない場合だけ `strings.EqualFold` で再探索する。`gain-bundled` フィクスチャで大文字 ID の選択を検証した。

### X-22 モジュール・プラグインのライフサイクルが形式ごとに不統一（Low / Medium・解決済み）

- 問題だった点: VST3 は終了までモジュールを保持し、VST2 は Close でアンロード、CLAP は `format` に keep-loaded がなく、形式ごとにアンロード方針が異なっていた。
- 解決した手法: `KeepLoaded` を VST2 / VST3 / CLAP の共通オプション名として追加した。VST2 は `lib/vst2.OpenOptions.KeepLoaded` で `dlclose` を省略し、VST3 は既存の `KeepModuleLoaded` の別名、CLAP は `KeepModuleLoaded` と `KeepLoaded` の両方を受け付ける。`runtime/pluginhost.OpenOptions.KeepLoaded` が内部形式へ伝播し、JACK と両ラッパーは終了までモジュールを保持する。CLAP の entry trace を使った pluginhost テストで伝播を検証した。
- 残る制約: `KeepLoaded` の間はアンロードも再ロードもできず、マッピングとプラグインのグローバル状態はプロセス終了まで残る。

### X-02 probe のタイムアウトが子プロセス・孫プロセス・fd 3 で破れる（High・解決済み）

- 問題だった点:
  - `exec.CommandContext` は子プロセスを kill するが、`Cmd.WaitDelay` がなく、子プロセスが helper に stdout / stderr / fd 3 を継承させると `cmd.Run` や fd 3 の読み取りが戻らなかった。
  - `probeResultWriter` が fd 3 を使えない場合に stdout へフォールバックし、隠しコマンドを直接実行するとプラグイン出力が JSON を壊し得た。
- 解決した手法:
  - `probePlugin` は `Cmd.WaitDelay`（2 秒）、`Setpgid` による専用プロセスグループ、`killProbeProcess` によるグループ kill、fd 3 の読み取り期限（500ms）を実装した。
  - 隠しコマンドは `PLUGWITH_PROBE_CHILD` がない場合にエラーとし、stdout へのフォールバックを廃止した。プロセス起動に失敗した場合は in-process probe に戻さず失敗する。`-timeout 0` は無制限。
  - `runtime/standalone/sandbox_test.go`、`sandbox_script_test.go`、`probe_process_unix_test.go`、`testdata/hang.c` で timeout / グループ kill / fd 3 / JSON / 子プロセス失敗を検証した。
- 残る制約: 親プロセスが SIGINT / SIGTERM で終了した場合の probe 子プロセスの孤児化は X-32。setsid でグループを脱出した孫はグループ kill の対象外だが、fd の期限で probe 自体は有界。

### X-07 JACK に transport / time info / latency compensation がない（Medium・解決済み）

- 問題だった点: JACK の transport が VST2 `TimeInfo` / VST3 `ProcessContext` / CLAP transport に渡らず、出力ポートの latency も設定していなかった。
- 解決した手法: `runtime/jack/transport_linux.go` で `jack_transport_query` を呼び、BBT / frame / tempo / time signature / tick を `vst2.TimeInfo` へ変換する。VST2 は `Host.TimeInfoFunc`、VST3 / CLAP は process context へ変換し、出力ポートへ `Info.LatencySamples` を設定する。非 Linux は no-op。JACK の BBT / tick / 無効値 / 並行呼び出しをテストした。

### X-14 state chunk が任意のプラグイン・パスをロードする（High・解決済み）

- 問題だった点:
  - VST2 ラッパーの `setChunk` と VST3 ラッパーの `SetState` が、state に記録された `Config.Plugin` / `PluginID` をそのまま `openHosted` に渡していた。DAW のプロジェクトファイルに保存された state を読み込むと、任意の共有ライブラリを `dlopen` させられた。
- 解決した手法:
  - `runtime/pluginhost/identity.go` の `SelectionMatches` を唯一の照合実装にした。前後の空白、`.` / `..`、相対 / 絶対パス、シンボリックリンク（存在しないファイルは親ディレクトリで解決）を吸収し、ID は大文字小文字を区別しない。
  - 両ラッパーは一致しない state を丸ごと拒否し、パラメータも内部 chunk も適用しない。state からの再ロード経路は削除した。記録側にパスも ID もない state は切り替えを要求していないので受理し、設定側にパスがないのに state がパスを名指す場合は拒否する。
  - `identity_test.go`、`state_selection_test.go`、`state_selection_native_test.go` で拒否・受理・実 VST2 / VST3 ローダを検証した。
- 残る制約: ハードリンクは同一視しない（fail-closed）。設定側のパスは読み込み時に絶対化される（X-12）。クラス ID の一致は X-13 の範囲。state の ID 復元は X-15、VST3 の ParamID は V3-12 で対応済み。

### X-17 ラッパーの VST3 / CLAP メインスレッド契約が守られていない（High・解決済み）

- 問題だった点:
  - `format/clap` / `lib/clap` と `format/vst3` / `lib/vst3` は、インスタンスの生成から破棄までを同じメインスレッドで扱うことを要求する。しかし `runtime/pluginhost` の内部アダプタは `LockOSThread` せず、Go の goroutine が cgo 呼び出しごとに別の OS スレッドへ移り得た。
  - CLAP の thread-check から見ると「メインスレッドではない」状態になり、UI フリーズや assert / クラッシュの原因になった。
- 解決した手法:
  - `runtime/pluginhost/mainthread.go` にプロセス共有のメインスレッド実行器を追加した。`runtime.LockOSThread` した goroutine がタスクを直列実行し、実行器自身からの再入は同じスレッドで inline 実行する。
  - `mainThreadHosted` が `Describe`、パラメータ、state、sample rate / block size、activate / deactivate、GUI、idle、`Close` を実行器へディスパッチする。`ProcessFloat` / `ProcessDouble`、`SetTimeInfo`、`TakeOutputParameterChanges` はオーディオスレッドに残す。
  - `openCLAPHosted` / `openVST3Hosted` は `clap.Open` / `vst3host.Open` 自体をメインスレッドで実行する。実行器はプロセス共有なので、複数インスタンス、factory probe の template、VST3 / CLAP 混在でも同じメインスレッドを見る。
  - `mainthread_test.go` / `mainthread_dispatch_test.go` / `mainthread_native_test.go` / 両ラッパーの c-shared 結合テストで、ライフサイクルが同一 OS スレッドで動くことを確認した。
- 残る制約: 外側ホストのメインスレッドとは別スレッドである。RT 経路のパラメータ待ち合わせは X-31 で解消した（state / editor / activate はメインスレッド必須）。

### X-21 VST2 dispatch / VST3 Go export に panic recover がない（High・解決済み）

- 問題だった点:
  - VST2 ラッパーの `goVST2Dispatch` / `SetParameter` / `GetParameter` と、VST3 ラッパーの 41 個の `goVST3*` export が panic を recover していなかった。`unsafe` の境界チェック漏れや nil アクセスで Go の panic が cgo 境界を越えると、ホストプロセス全体が異常終了した。
- 解決した手法:
  - `internal/panicguard` を追加し、export 名・panic 値・スタックトレースを含むレポートを作って `T` のゼロ値または void を返す。レポート自身の panic は握りつぶす。
  - VST2 ラッパーの main / dispatch / process / parameter、VST3 ラッパーの全 export、`lib/vst2` の host callback を `panicguard` 経由にした。VST3 の process export は panic 時にブリッジの mutex を解放する。
  - `panicguard_test.go`、両ラッパーの `panic_test.go`、`export_guard_test.go` でゼロ値・スタックトレース・`panic(nil)`・mutex 解放・全 export の guard を検証した。
- 残る制約: CLAP ラッパーは現行ツリーにない。将来追加する場合は `internal/panicguard` を使う。

### V2-11 VST3 ラッパーのパラメータ編集キューを audio と UI が奪い合う（High・解決済み）

- 問題だった点:
  - `runtime/vst3plugin` は内部プラグインの `Automate` / `BeginEdit` / `EndEdit` / `UpdateDisplay` を 1 本のキューへ入れ、`Component::process` と `Controller::flushEdits` の両方が消費していた。`process` が先に取ると gesture が捨てられ、出力経路がタイミング次第で変わった。`takeEdit` の `copy` による O(n²) 消費も audio スレッドを圧迫した。
- 解決した手法:
  - `edits.go` に容量 4096 件の固定長リングバッファを追加し、`push` / `pop` を O(1) にした。あふれた場合は既存イベントを残して新規だけを捨て、破棄数を数える。
  - `automationEdits`（`Automate` のみ、process が消費）と `controlEdits`（`BeginEdit` / `EndEdit` / `UpdateDisplay`、controller が消費）に分離した。consumer は互いのキューを触らない。
  - `flushParameterEdits` は `outputParameterChanges == nullptr` のときキューを消費しない。`Close` と成功した `SetState` は保留編集を破棄し、拒否された state は保持する。あふれログはキューごとに 1 回だけ。
  - `edits_test.go` / `edits_integration_test.go` で FIFO、容量超過、並行 producer / consumer、ルーティング、close / state、c-shared 経由の output changes を検証した。

### V3-03 ラッパーが内部プラグインのレイテンシ・テール・output parameter changes を伝えない（Medium・解決済み）

- 問題だった点: 内部 VST3 / CLAP の latency / tail / output automation が `Hosted` から外側ホストへ届かず、VST3 ホストの遅延補償・テール処理・オートメーションが機能しなかった。
- 解決した手法: `Hosted.Latency` / `Tail` / `TakeOutputParameterChanges` を追加し、VST3 ラッパーの `getLatencySamples` / `getTailSamples` / `outputParameterChanges`、VST2 ラッパーの `AEffect.initialDelay` / `effGetTailSize` / `audioMasterAutomate` へ接続した。無限テールは VST3 `kInfiniteTail`、VST2 の unknown `1` に変換する。

### V3-05 VST3 ラッパーの `SetState` / `Initialize` が内部プラグインのロード失敗を隠す（Medium・解決済み）

- 問題だった点: `ensureHostLocked` が `pluginhost.Open` の失敗時に `NewNull` を設定するだけでエラーを保持せず、`Initialize` は `b.host != nil` だけで true、`SetState` は `NewNull.SetChunk` が nil を返すため true を返していた。ファクトリ照会用の `templateState` も同じくロード失敗を捨てていた。
- 解決した手法: `Bridge.hostErr` と `templateState.err` にロード失敗を保持し、フォールバックの `NewNull` は export を安全に保つためだけに残した。`Initialize` は `hostErr == nil` のときだけ true、`SetState` は state 選択の検証後・表示名 / パラメータ / chunk の適用前に `hostErr` を確認して false を返す。未設定（`Plugin == ""`）の意図的なパススルーは失敗ではないため、従来どおり `Initialize` は true。
- 検証: `runtime/vst3plugin/load_failure_test.go` で直接ロード失敗、未設定、既存 host、state 拒否時の無変更（表示名・パラメータ・chunk・automation / control キュー・`lastParamChanges`）を確認した。`load_failure_integration_test.go` は c-shared ラッパーをビルドし、内部プラグインが存在しない場合に `vst3host.Open` が `failed to initialize component` で失敗することを確認する。

### X-11 / X-33 VST3 ラッパーの `Close` 状態と `lib/vst3.SetState` の失敗時 pending（Medium・解決済み）

- 問題だった点: `Bridge.Close` が `closed` を設定しないため、close 直前に参照を取得した export が `ensureHostLocked` から内部プラグインを再生成し得た。`Bridge.initialized` は設定だけで読まれず、`ProbeDescription` / `selectVST3Info` / `selectCLAPInfo` / `CopyASCII` / `vst2plugin.versionNumber` / `vst2plugin.vst2Category` / `vst2plugin.debugf` / `hostIOChanged` は未使用だった。`lib/vst3.SetState` は成功時だけ `ClearPendingParameters()` を呼び、失敗時は復元前のオートメーションが次の process で component に適用され得た。
- 解決した手法: `Bridge.closed` を `atomic.Bool` にし、`Close` が必ず設定する冪等な経路にした。`ensureHostLocked`、`bridgeValue` / `bridgeVoid`、`retainBridge`、`takeEditorResize`、output changes / edit queue 消費経路が closed を拒否する。`Close` はホスト、automation / control キュー、`lastEvents`、`lastParamChanges`、保留 resize を破棄し、late callback も atomic ガードで捨てる。`initialized` と未使用 API / 定数を削除した。`lib/vst3.SetState` は冒頭の `defer ClearPendingParameters()` で成功・失敗の両方で保留値を破棄し、half setter の「クリアしない」契約は維持した。
- 検証: `runtime/vst3plugin/close_test.go` で Close の冪等性、全 export 拒否、ホスト再生成なし、キュー / output events / 保留 resize の破棄、late callback と `retainBridge` の拒否を確認した。`lib/vst3/clear_test.go` は実フィクスチャで component / controller 各失敗時の pending 破棄と half setter の保持を確認した。Caster が変異テストで各ガードの検出力を確認した。

### X-30 CLAP GUI の外側ホストコールバックが `clapHosted.mu` 保持中に呼ばれる（Medium・解決済み）

- 問題だった点: `clapHosted.OpenEditor` / `EditorIdle` が `a.mu` を保持したまま `SizeWindow` を呼び、VST2 ラッパーでは `audioMaster(hostSizeWindow, ...)` として外側ホストへ同期コールバックしていた。外側ホストが `sizeWindow` から同期的に wrapper の editor 操作へ再入すると `a.mu` の再取得でデッドロックし得た。
- 解決した手法: `OpenEditor` と `EditorIdle` の `SizeWindow` 呼び出しを、ロックを解放する `defer` の後半へ移した。コールバックはプラグインの GUI 状態を更新した後に、`a.mu` を保持せず呼ばれる。パニック時もロック解放が先に走る。コールバック中に `EditorRect` / `EditorIdle` へ再入しても同じ mutex を再取得しない。
- 検証: `runtime/pluginhost/clap_gui_test.go` に `TestCLAPHostedOpenEditorSizeWindowReentry` と `TestCLAPHostedEditorIdleResizeReentry` を追加した。`SizeWindow` 内で `clapHosted.mu.TryLock` が成功すること（ロック非保持）と、`EditorRect` / `EditorIdle` へ再入できることを確認する。変異テストでコールバックをロック内へ戻すと両テストが失敗することを確認した。
- 残スコープ: VST2 ラッパー自身の `p.mu` を保持したまま `audioMaster(hostSizeWindow, ...)` を呼ぶ経路と、`runtime/pluginhost/inner_vst3.go` の同型の `SizeWindow` 呼び出しは本項目の対象外で未修正。実 VST2 ホストからの同期再入は未検証。

### CL-04 `Open` 後に `Info` が能力情報を埋めない（Low / Medium・解決済み）

- 問題だった点: `format/clap.Open` が `lib/clap` のインスタンスを持っているのに、`Info` の Inputs / Outputs / MIDI / NumParams / HasEditor を descriptor のままにしていた。
- 解決した手法: `infoFromInstance` で `core.Info` とパラメータ数を `format/clap.Info` へ変換し、`Open` の戻り値に反映した。descriptor-only の `Probe` は nil / false のまま維持する。

### CL-06 内部 CLAP GUI のライフサイクルが不正（High・解決済み）

- 問題だった点:
  - `CheckEditorSize` が GUI 作成前に `adjust_size` を呼び、destroy 済み GUI に `hide` を呼び得た。`closed(was_destroyed)` の意味も反映されず、`request_hide` / `request_show` の一部が失われた。
  - 古い `clap-juce-extensions` は `show()` が false を返しても子ウィンドウを作ることがあり、その場合に GUI を破棄してしまっていた。
- 解決した手法:
  - `clapHosted` に `editorOpen` / `editorShown` / `showPending` の状態機械を追加した。create 前のサイズ問い合わせはキャッシュだけを返し、`closed(was_destroyed=true)` では `hide` を呼ばず `destroy` で応答する。`false` では表示中なら `hide` してから destroy する。
  - `request_hide` / `request_show` / resize を `EditorIdle` で内側 GUI に反映し、`Close` / `CloseEditor` 後の保留要求は破棄する。`show()` が false でも子ウィンドウが作成済みなら表示を継続し、50ms 後に一度だけ再試行する。
  - `runtime/pluginhost/clap_gui_test.go` で create 前 / destroy 後 / closed / show 再試行 / 再オープン / attach 失敗を検証した。

### CL-05 / CL-10 / V3-04 停止と再 activate 失敗の扱い（Medium・解決済み）

- 問題だった点:
  - `clapHosted.Suspend` は `inst.Deactivate()` を呼ぶだけで、main thread からは `lib/clap` が `stop_processing` を呼ばない。JACK の CLAP も 500ms 待って process callback が来ない場合は stop を諦め、deactivate だけを行っていた。
  - `runtime/jack/vst3.go` / `clap.go` の `reactivate`、`runtime/pluginhost/inner_vst3.go` / `inner_clap.go` の `reconfigureLocked` / `EditorIdle` は再 activate 失敗をログするだけだった。プラグインは inactive のまま process callback が呼ばれ続け、無音または毎ブロックのエラーになった（V3-04 / CL-10）。
- 解決した手法:
  - `lib/clap.EnterAudioThread` をインスタンス非依存にし、`format/clap.RunOnAudioThread` を追加した。audio thread の印を付けた専用 OS スレッドで `stop_processing` を実行できる。
  - `clapHosted.Suspend` は `suspended` を立てて最大 20ms 待ち、process callback が来ればそのスレッドに audio thread の印を付けて stop する。来なければ `RunOnAudioThread` で確実に呼んでから `Deactivate` する。どちらの経路でも `stop_processing` が audio thread として見え、deactivate より先に一度だけ走る。`Close` と `reconfigureLocked` も同じ経路を使う。
  - JACK の CLAP は 500ms 待って process callback が来ない場合に `RunOnAudioThread` で stop し、その後 `Deactivate` する。タイムアウト時の再 activate 延期はやめた。
  - JACK の CLAP / VST3 は、停止中 / fatal 中に出力ポートを 0 で埋める。ラッパー側は `Process` エラー時に出力バッファをゼロ化しない（既存挙動で残スコープ）。
  - JACK の VST3 / CLAP の `reactivate` は、失敗時に旧サンプルレートへ 1 回復帰する。復帰できれば旧設定のまま継続してログに残し、復帰できなければ致命エラーを記録して `done` を閉じ、run loop がエラーで終了する。CLAP は process callback を paused のまま、VST3 は `failed` で出力を無音にする。
  - `pluginhost` の VST3 / CLAP は、再 activate 失敗時に旧サンプルレート / ブロックサイズへ 1 回復帰する。復帰できなければ `fatalErr` を設定し、`Resume` は同じエラーを返し、`ProcessFloat` / `ProcessDouble` は無音ではなくエラーを返す。初回 activate（`Resume`）の失敗は外側ホストへそのまま返し、致命的状態にはしない。
- 検証:
  - `runtime/pluginhost/reactivate_test.go`: traced fixture で、(a) process callback が無いときの fallback 経路、(b) process callback が handshake 窓内に来る経路（テストでは `clapAudioStopTimeout` を 1 秒へ広げて決定的にする）の両方で、`stop_processing` が `deactivate` より前に `Main=0` / `Audio=1` で記録されることを確認する。(b) は process を専用 OS スレッドで回しながら `Suspend` し、同じ TID の `stop_processing` があることも確かめる。CLAP / VST3 の再 activate 失敗で rollback も失敗した場合は `Resume` と `ProcessFloat` / `ProcessDouble` がエラーになり、rollback が成功した場合は入力がそのまま出力されることを確認する。
  - `runtime/jack/reactivate_test.go`: process callback が無い状態でも `stopProcessing` が audio thread 印のスレッドで `stop_processing` を実行すること、CLAP / VST3 の fatal と rollback 成功の分岐を確認する。
  - フィクスチャに `PWCLAP_REJECT_SAMPLE_RATE` と `PW_VST3_FIXTURE_REJECT_SAMPLE_RATE`（カンマ区切りのサンプルレート）を追加した。
  - 新規テストの `-race -count=3`、対象 4 パッケージ、`./...`、`go vet`、`gofmt` を実行した。
- 残スコープ:
  - `stop_processing` を実行する OS スレッドは、実際に `process` を呼んだスレッドとは限らない。process callback が来ない場合は audio thread の印だけを付けた専用スレッドを使うので、`stop_processing` で pthread ID の一致を要求するプラグインには満たない。
  - rollback が成功した場合、プラグインは旧サンプルレート / ブロックサイズのまま、JACK / 外側ホストは新しい値のまま継続する。ピッチやテンポの不一致が見える可能性がある。
  - ラッパーは `Process` エラー時に出力バッファをゼロ化しない（既存挙動）。fatal 中に外側ホストが古いバッファ内容を受け取る可能性は残る。
  - JACK は 500ms 待ってから fallback する。JACK サーバが既に process を呼ばない場合だけ fallback に入る。実 JACK サーバでの停止は未検証。
  - 再 activate 失敗はフィクスチャの activate 拒否で検証しており、実プラグインでの確認はしていない。
  - ラッパーの致命的状態は wrapper の再ロードまで解除しない。ホストがサンプルレートを変えても再試行しない。

### その他の完了項目

#### X-00 / V2-01 `dlerror` の戻り値を解放していた（High・解決済み）

- 問題だった点: 上流 `pipelined.dev/audio/vst2` のローダが `dlerror()` の戻り値を `free` しており、VST2 のロード失敗時に未定義動作・クラッシュを起こし得た。
- 解決した手法: `lib/vst2/vst_linux.go` の自前ローダに置き換え、`lastDLError` は `dlerror()` の戻り値を解放しない。

#### X-00b / V2-04 `Plugin.Close` のリークと `effEditTop` の数値依存（Medium・解決済み）

- 問題だった点: 上流の `Plugin.Close` がコールバックマップを誤ったキーで解除してリークし、`effEditTop` の数値を直接埋め込んでいた。
- 解決した手法: `lib/vst2.Plugin.Close` は `unregisterCallback(unsafe.Pointer(p.p))` で正しいキーを削除し、`effEditTop` は `lib/vst2.PlugEditTop` として公開した。

#### V2-02 `Preflight` が Linux のディレクトリを VST2 として許可していた（Medium・解決済み）

- 問題だった点: Linux では VST2 プラグインが共有ライブラリなので、ディレクトリを VST2 としてロードしようとすると誤ったエラーや `dlopen` 失敗になった。
- 解決した手法: `format/vst2/preflight.go` は Linux でディレクトリを明示的に拒否し、`lib/vst2.Open` の事前チェックと一致させた。

#### V2-03 `AEffect` ミラーのレイアウト検証がない（High・解決済み）

- 問題だった点: Go 側の `AEffect` ミラーが C 側の構造体とサイズ / オフセットで一致しないと、フィールド読み書きがメモリ破壊になる。
- 解決した手法: `lib/vst2/effect.go` が C 側のサイズとオフセットを起動時に照合し、不一致なら `EffectHeader` を無効にする。64 ビット環境で確認済み、32 ビット実機は未検証。

#### V2-06 エディタと audio thread の同時呼び出し（Medium・解決済み）

- 問題だった点: VST2 エディタの dispatch と audio thread の process が同じプラグインを同時に呼び、プラグイン内部の状態を壊し得た。
- 解決した手法: `lib/vst2.Plugin` の `Dispatch` と `ProcessFloat` / `ProcessDouble` が同じ mutex を共有し、呼び出しを直列化する。GUI が audio を待たせる副作用は X-06 の範囲。

#### CL-01 descriptor / port_type の NULL でクラッシュしないことを確認（High（指摘）・確認済み）

- 問題だった点: `describeDescriptor` が `C.GoString(d.id)` / `d.name` を NULL チェックなしで読み、`readAudioPortsLocked` が `info.port_type` をそのまま `C.GoString` していたため、NULL でクラッシュするという指摘があった。
- 解決した手法: `C.GoString(nil)` が空文字を返すこと、必須の id / name が空の descriptor は `describeDescriptor` がスキップすることをコードと `C.GoString(nil)` の実測で確認した。`port_type` が NULL でも空文字になりクラッシュしない。追加の NULL ガードは不要と判断した。

### X-15 / X-16 ラッパー state の ID 復元・前方互換性・チェックサム（Medium・解決済み）

- 問題だった点:
  - 両ラッパーの `setChunk` / `SetState` は state に保存した `stateParam.ID` を無視し、index だけで `SetParamValue` していた。プラグインの更新で index が変わると別のパラメータに値が復元された。
  - state は version 1 の固定レイアウトで、未知フィールドを読み飛ばせず、全体のチェックサムもなかった。`HasInner` は内蔵 chunk が nil でも true になり得た。
- 解決した手法:
  - `restoreStateParams` を追加し、`ID` が非 0 なら `ParamInfo` の ID と照合して復元し、見つからない場合だけ index にフォールバックする。VST2 内部は ID が 0 なので index を使う。ID が 0 または重複する場合はパラメータ一覧全体を index 空間へフォールバックし、V3-12 の外側 ParamID 規則と揃える。
  - state を version 2 の長さ付き TLV 形式にした。payload は CRC32 で検証し、未知フィールドは長さで読み飛ばす。version 1 のデコーダは残し、旧 state を読み込める。
  - `HasInner` は decode 時に `len(InnerChunk) > 0` から求める。encoder は chunk の有無だけを保存する。
  - round-trip / 旧形式 / 未知フィールド / チェックサム破損 / 末尾バイト / `HasInner` のテストと、ID 優先・index フォールバックの復元テストを追加した。

### V3-12 VST3 ラッパーがパラメータ ID に index を使う（High / Medium・解決済み）

- 問題だった点:
  - `goVST3ParamInfo` が `out.id = index` とし、`getParamNormalized` / `setParamNormalized` / `getParamStringByValue`、input / output parameter changes、gesture 通知のすべてが index を ParamID として扱っていた。内部プラグインの安定 ID は外側ホストへ渡らなかった。
- 解決した手法:
  - Bridge が内部 index と外側 ParamID の対応表を持つ。内部 VST3 / CLAP は安定 ID を使い、ID が 0 または重複する場合（VST2 内部など）は index 空間へフォールバックする。
  - `getParameterInfo` は安定 ID を返し、`getParamNormalized` / `setParamNormalized` / `getParamStringByValue`、`applyInputParameterChanges` は ParamID から index へ変換する。
  - output parameter changes と `automation` / `beginEdit` / `endEdit` は index から外側 ParamID へ変換する。存在しない index のイベントは捨てる。state 復元後は対応表を再構築する。
  - 安定 ID の公開、ID ベースの get / set、index フォールバック、オートメーションと output changes の変換をテストした。
- 残る制約: 実 DAW でのオートメーション互換は未検証。restart / rescan によるパラメータ一覧の変更は V3-11 / CL-19 で対応した。

### V3-11 `restartComponent` のフラグが種類別に処理されない（Medium・解決済み）

- 問題だった点: `runtime/jack/vst3.go` の `service` は `TakeRestartFlags` の値をログに出すだけで、`RestartLatencyChanged` / `RestartIOChanged` / `RestartParamValuesChanged` / `RestartMIDICCAssignmentChanged` などを区別していなかった。`lib/vst3.Instance.RefreshInfo` は呼ばれず、`inner_vst3.EditorIdle` はどのフラグでも deactivate / activate していた。
- 解決した手法:
  - `format/vst3` と `lib/vst3` に `RefreshLatencyTail` と `RefreshMidiMapping` を追加した。前者は active 中の latency / tail 変更を deactivate せずに反映し、後者は `IMidiMapping` を再取得する。shim は古い `IMidiMapping` を close まで保持し、process 中の use-after-free を避ける。
  - JACK は `classifyVST3Restart` でフラグを分類する。latency だけなら `RefreshLatencyTail` と `applyLatency`、MIDI CC だけなら `RefreshMidiMapping`、IO / routing / 全体 reload は deactivate → `RefreshInfo` → JACK ポートの unregister / register → activate の順で処理する。
  - ラッパーの `vst3Hosted` も同じ分類で処理する。parameter values / titles は `paramIndexes` と program cache を再構築し、`UpdateDisplay` で外側ホストへ通知する。IO / routing は `RefreshInfo` と再 activate を行い、外側 VST3 ホストの `restartComponent`（`kParamValuesChanged`）でパラメータ表示を更新する。
  - VST3 ラッパーの `Bridge` は `editUpdateDisplay` を処理するときに ParamID 対応表を無効化し、次の `getParameterInfo` で安定 ID を再構築する。
- 検証: `lib/vst3` / `format/vst3` に `RefreshLatencyTail` のテストを追加した。`runtime/pluginhost` の実フィクスチャで latency 変更と IO 変更（ステレオ → モノ）を検証し、モノラル process が成功することを確認した。`runtime/jack` でフラグ分類、latency 変更、IO 変更、MIDI CC 変更を検証した。`runtime/vst3plugin` で `updateDisplay` 後の ParamID 対応表再構築を検証した。
- 残スコープ: `RestartReloadComponent` はコンポーネントの再生成ではなく deactivate / `RefreshInfo` / activate で近似する。ラッパーは外側ホストのバスレイアウトを実行中に変更できないため、IO 変更は内部状態と `Describe` だけ更新し、外側ホストへ `kIoChanged` を送らない。VST3 SDK は latency 変更時の deactivate / activate を求めるが、本実装は active のまま `getLatencySamples` を再取得するため、activate 時にしか値を更新しないプラグインでは古い値が残り得る。未知の restart flag はログに残す。エディタを開いていなくても 16ms のメインスレッドサービスが restart flag を処理する（X-20）。実 DAW / 実 JACK サーバでの確認は未実施。

### CL-15 `format/clap.Requests` が `lib/clap` の要求を捨てる（Medium・解決済み）

- 問題だった点: `lib/clap.Instance.TakeRequests` は parameter rescan / clear / flush、state dirty、latency / tail changed、audio / note port rescan を返すが、`format/clap.Requests` は Restart / Process / Callback の 3 つだけを公開していた。JACK とラッパーもこの 3 つしか見ていなかった。
- 解決した手法:
  - `format/clap.Requests` を `lib/clap.Requests` の全フィールドへ拡張し、`Empty` を追加した。`ParameterClear` はスライスをコピーする。
  - `format/clap` に `RefreshInfo`、`RefreshLatencyTail`、`FlushParameters` を追加した。`RefreshInfo` は `format/clap.Instance.Info` も置き換える。
  - JACK は latency / tail 変更を `RefreshLatencyTail` と `applyLatency` へ反映し、parameter 系は JACK にパラメータホストがないため要求を消費してログへ残す。port rescan は JACK のポートを実行中に付け替えないため、ログで再起動を促す。`applyLatency` は 0 の latency も反映できるようにした。
- 検証: `format/clap` の要求テストを全フィールドへ更新し、`FlushParameters` と `RefreshInfo` のテストを追加した。`lib/clap` で active 中の `RefreshLatencyTail` を検証した。`runtime/jack` で service が全要求を消費し latency / tail を更新することを検証した。

### CL-19 パラメータ rescan / clear / flush がキャッシュに反映されない（Medium・解決済み）

- 問題だった点: `runtime/pluginhost/inner_clap.go` の `clapHosted.params` は open 時に一度だけ構築され、`EditorIdle` は `TakeRequests` の Restart だけを見ていた。プラグインがパラメータを追加・削除・改名しても `NumParams` / `ParamInfo` が古いままだった。
- 解決した手法:
  - `rebuildParamsLocked` を追加し、`ParameterRescan` の INFO / ALL で `params` と `paramIDs` を再構築する。保留中の自動化は stable ID で新しい index へ移し、消えたパラメータの値は捨てる。
  - `ParameterClear` は ALL / AUTOMATIONS のとき該当 ID の保留値を削除する。`ParameterFlush` は inactive なら `clap_plugin_params.flush` を実行して出力 parameter change を取り込み、active なら次の process に任せる（CLAP の thread 契約）。
  - パラメータ一覧が変わったときは `UpdateDisplay` で外側ホストへ通知する。`SizeWindow` と同じく `a.mu` を解放してから呼ぶ。`restart` 後の activate で再送される要求は 1 回だけ drain し、restart が毎 idle で繰り返されないようにした。
  - audio / note port rescan は active 中に保留し、次の deactivate で `RefreshInfo` を呼ぶ。
  - VST2 ラッパーは `effIdle` / `effEditIdle` の後に `writeEffect` を呼び、`AEffect.numParams` / `numPrograms` / latency を更新する。VST3 ラッパーは `editUpdateDisplay` で ParamID 対応表を無効化する。
- 検証: 実フィクスチャの activate でパラメータを 10 → 11 に増やし、`EditorIdle` 後の `NumParams` / `ParamInfo` と `UpdateDisplay` 通知を検証した。latency / tail の更新も同じテストで確認した。`ParameterClear` が保留値を削除し、他のパラメータの値を残すことを検証した。
- 残スコープ: パラメータの追加・削除は `ParamInfo` / `NumParams` の再取得で反映するが、外側 VST2 / VST3 ホストのオートメーション再マッピングはホスト依存で未検証。active 中の `request_flush` は audio thread で flush せず、次の `process` に保留中の自動化を任せる。エディタを開いていなくても 16ms のメインスレッドサービスが request を処理する（X-20）。VST2 ラッパーの `AEffect.numParams` 再通知は `effIdle` / `effEditIdle` 後の `writeEffect` で行うが、結合テストはない。

### X-01 形式判定が 3 箇所に重複し、同じパスで結果が変わる（Medium・解決済み）

- 問題だった点:
  - `runtime/standalone/sandbox.go` の `probeInProcess` は `isCLAPPath` → `isVST3Path` → それ以外 VST2 の順で、拡張子のない `.so` に `GetPluginFactory` があると VST3 を選んだ。
  - `runtime/jack/run.go` と `runtime/pluginhost/pluginhost.go` の `detectFormat` は `.clap` / `.vst3` 拡張子を優先し、それ以外は VST2 → CLAP → VST3 の `Preflight` 順だった。同じパスで `info` と JACK / ラッパーの判定が変わった。
- 解決した手法:
  - `format/detect.go` を追加し、`Format`（`VST2` / `VST3` / `CLAP`）、`Evidence`（`EvidenceExtension` / `EvidenceBundle` / `EvidenceEntryPoint`）、`Result{Format, Evidence, Detail}`、`Detect`、`ErrNotPlugin` を公開した。
  - `.clap` / `.vst3` 拡張子（大小文字を無視）を優先する。拡張子で決まった場合は preflight をせず、欠損や不正なファイルは各形式のローダに報告させる。これにより `info` の probe も、ロードできない理由をその形式のエラーとして返せる。
  - 拡張子がない場合は VST2 → CLAP → VST3 の順に既存の `Preflight` を呼ぶ。VST2 は `VSTPluginMain`、CLAP は `clap_entry`、VST3 は `GetPluginFactory` を見る。VST3 の `Preflight` がディレクトリを受け入れた場合は `EvidenceBundle` として扱う。
  - `runtime/standalone` の `probeInProcess` は `format.Detect` を使い、`isCLAPPath` / `isVST3Path` / `formatOf` を削除した。`runScan` は probe 結果の `CLAP` フィールドで「CLAP scanning is not implemented yet」を判定する。
  - `runtime/jack` / `runtime/pluginhost` の `detectFormat` と形式 enum を削除し、`format.Detect` の `Format` で分岐する。
  - 判定失敗は `ErrNotPlugin` をラップし、VST2 / CLAP / VST3 の各 `Preflight` が失敗した理由を 1 行に並べる。
- 検証:
  - `format/detect_test.go` を追加した。C コンパイラで `VSTPluginMain` / `clap_entry` / `GetPluginFactory` の組み合わせだけをエクスポートする ELF 共有ライブラリを作り、拡張子の優先（大文字含む）、拡張子の内容無視、エントリポイントの優先順位（VST2 → CLAP → VST3）、拡張子なし VST3 バンドル、非プラグインの拒否、失敗理由の列挙を検証する。
  - `go test ./... -count=1`、`go test -race ./format ./runtime/standalone ./runtime/jack ./runtime/pluginhost -count=1`、`go vet ./...`、`gofmt -l` を実行した。
- 残スコープ:
  - 拡張子で決めたパスは `Detect` では preflight しない。存在確認と ELF 検証は各形式の `Open` / `Probe` が行う。
  - 非 Linux の `Preflight` と `Open` のプラットフォーム判定は X-29 で統一した。
  - 実サードパーティプラグインでの確認ではなく、ELF シンボルを持つスタブと既存のフィクスチャで検証した。

### X-03 `scan` が VST3 を黙って捨て、CLAP を実質走査しない（Medium・解決済み）

- 問題だった点:
  - `runtime/standalone/run.go` の `runScan` は `vst2host.PluginPaths` と `vst2.ScanPaths` だけを使い、`infos[0].VST2 == nil` の結果を捨てていた。明示 `.clap` は `CLAP scanning is not implemented yet` を返し、明示 VST3 は結果にもエラーにもならなかった。
  - VST3 バンドル内の `.so` を VST2 として probe してから捨てる無駄もあった。
- 解決した手法:
  - `format/scan.go` に `DiscoverPlugins(roots []string) ([]string, []ScanWarning)` を追加した。`.clap` / `.vst3` と `lib/vst2.FileExtension` を大小文字を無視して候補にし、通常のディレクトリは再帰探索する。
  - `.vst3` バンドルディレクトリは 1 プラグインとして追加し、`fs.SkipDir` で内部の `Contents/*-linux/*.so` を列挙しない。明示されたファイルは拡張子に関係なく候補にする。重複はパスで排除し、結果はソートする。
  - `runtime/standalone` は `vst2host.PluginPaths` の代わりに `format.DiscoverPlugins` を使い、probe は既存の `format.Detect` に任せる。これにより拡張子なしの VST2 / VST3 / CLAP も形式どおりに分類される。
  - `scan` のテキスト表示は `Name / Format / Vendor / Category / Kind / I/O / Params / Programs / Path` の混在表にし、`-short` では `Name / Format / Path` だけにした。VST3 の Category はサブカテゴリ、CLAP は features を使う。
  - JSON は成功 entry と失敗 entry の両方を含み、各 entry に `format` を追加した。bundled CLAP / VST3 は 1 パスにつき複数の成功 entry を返す。
- 検証:
  - `format/scan_test.go` で、VST2 / VST3 バンドル / CLAP の混在、バンドル内部の `.so` を二重列挙しないこと、大文字拡張子、明示バンドルと拡張子なし明示ファイル、`~` 展開、存在しないパスの警告を検証した。
  - `runtime/standalone/run_test.go` で、混在 scan の表、`-short`、JSON の配列形状、存在しないパスを挟んだ継続を検証した。
  - 実フィクスチャ（`format/vst2` / `lib/vst3` / `lib/clap`）を一時ディレクトリへ置き、`plugwith scan` が 3 形式を同一表に表示し、壊れた `.so` をエラーとして報告することを手動でも確認した。
- 残スコープ:
  - `[path]` 省略時の既定ディレクトリは VST2 のものだけ。ディレクトリ内の拡張子なしプラグインは（明示パスと違って）探索しない。
  - 非 Linux の VST3 / CLAP バンドルレイアウトと、実サードパーティプラグインでの scan は未検証。

### X-04 `runInfo` / `runScan` のエラー表示と JSON が不正確（Medium・解決済み）

- 問題だった点:
  - `runInfo` のテキスト出力は entry の index で空行を入れるため、先頭がエラー entry だと最初の成功 entry の前に空行が入った。
  - 失敗数を `len(probeErrs)` / `len(entries)` で計算するため、bundled CLAP の複数 info で分母が水増しされた。
  - `-short` を JSON に適用せず、JSON は 1 件ならオブジェクト、複数なら配列で形が変わった。`decodeProbeResponses` は不明な `Format` を VST2 としてデコードした。
- 解決した手法:
  - info / scan で `reportEntry` と `writeReport` / `writeScanReport` を共有し、JSON を常に配列にした。entry は `path` / `format` / `info` / `error` を持つ。
  - テキストの空行は「実際に出力した info ブロックの間」だけに入れ、エラー entry を挟んでも先頭に空行を出さない。
  - 失敗件数は、入力されたプラグインのパス数を分母にし、1 パスにつき最大 1 回だけ失敗として数える。bundled library の部分失敗は成功 entry を残したまま 1 回だけ数える。
  - `pluginInfo.jsonValue(short)` を追加し、`-short` を JSON にも適用した。VST2 は parameters / programs / capabilities、VST3 は buses / parameters / programs / programLists、CLAP は details の description / URL / manualURL / supportURL / features を落とす。
  - `decodeProbeResponses` は `VST2` / `VST3` / `CLAP` だけを受け付け、それ以外を `unknown probe format` エラーにした。
  - CLAP の bundled descriptor の部分失敗は、成功した info entry を残したまま error entry を JSON に追加し、stderr にも出力する。`info` は失敗があれば終了コード 1、`scan` は 1 件でも成功すれば終了コード 0 のまま（全滅時は `N of M plugins could not be inspected` を返す）。VST3 の複数クラス probe は 1 クラスでも成功すれば失敗を返さない既存契約のため、この経路では error entry は出ない。
- 検証:
  - `runtime/standalone/run_test.go` で、単一 entry でも JSON が配列になること、先頭エラー時の空行、bundled CLAP の分母が 2 パス（3 entry）になること、不明 format の拒否、text / JSON の `-short`、混在 scan の JSON と `-short`、部分失敗の info / error entry、全滅時の JSON を検証した。
  - `format/scan_test.go` の探索結果と合わせて、`runScan` の継続・全滅時の件数も検証した。
- 残スコープ:
  - JSON は常に配列になり、entry に `format` が増えた。旧形式の単一オブジェクトを期待する利用者は更新が必要。
  - `vst2host.Result` の strict な `PluginPaths` は API として残している。CLI の scan は `format.DiscoverPlugins` を使う。

### X-05 存在しないディレクトリを 1 つ渡すと `scan` 全体が失敗する（Medium・解決済み）

- 問題だった点:
  - `format/vst2/scan.go` の `PluginPaths` は `os.Stat` のエラーを即 return し、`runScan` もそのエラーで全体を終了していた。既定ディレクトリは `ExistingDirs` で除外するが、明示指定は除外しなかった。
- 解決した手法:
  - `format.DiscoverPlugins` は root ごとに `os.Stat` / `filepath.WalkDir` のエラーを `ScanWarning` に変え、次の root の走査を続ける。`ScanWarning` は `Unwrap` を持つので `errors.Is(err, os.ErrNotExist)` で原因を調べられる。
  - `runScanWith` は警告を stderr に出力したうえで残りの候補を probe する。候補が 0 件のときだけエラーにし、候補の全滅時は件数付きのエラーを返す。
  - 既定の VST2 ディレクトリは従来どおり `ExistingDirs` で欠損を除外する。
- 検証:
  - `format/scan_test.go` で、存在しない root を先に渡しても既存 root の候補が返ること、警告が `os.ErrNotExist` をラップすることを検証した。
  - `runtime/standalone/run_test.go` で、`runScanWith` が存在しない root の警告を出しつつ既存ディレクトリの VST2 / CLAP を表示することを検証した。
  - CLI でも `plugwith scan missing existing` が既存側の結果を返し、終了コード 0 になることを確認した。
- 残スコープ:
  - `format/vst2.PluginPaths` は「エラーを返す」契約のまま残している。CLI は `format.DiscoverPlugins` を使うため、ユーザー向けの scan は継続する。

### X-25 不明な `Kind` が VST2 の Effect になる（Low / Medium・解決済み）

- 問題だった点: `runtime/pluginhost/pluginhost.go` の `vst2Category` は default が `return 1`（VST2 `kPlugCategEffect`）で、`KindEffect` の明示的な分岐がなかった。分類できない VST3 / CLAP 内部プラグインが VST2 ホストに Effect として見え、ホストのカテゴリ別 UI や MIDI ポート判定が誤る可能性があった。
- 解決した手法: `vst2Category` に `KindEffect` → `PluginCategoryEffect` の分岐を明示し、default を `PluginCategoryUnknown`（0）に変更した。ほかの既知の `Kind` は従来どおり対応する VST2 カテゴリへ変換する。
- 検証: `runtime/pluginhost/category_test.go` で全既知 `Kind`、`KindUnknown`、空文字、未知の `Kind` 文字列の変換を検証した。未知の値が Effect（1）ではなく Unknown（0）になることを確認した。
- 残スコープ: カテゴリは VST2 ホストへ `effGetPlugCategory` で公開される値であり、外側ホスト側のカテゴリ別表示・MIDI ポート判定の実機確認は未実施。

### X-24 回帰テスト・fuzz・CI race のギャップ（Medium・解決済み）

- 問題だった点:
  - `runtime/standalone` の CLI 出力・JSON・不正 format、`runtime/pluginhost` の `ApplyConfig` / version / ID 異常系、JACK の callback ライフサイクル、X11 の接続・リサイズ、ラッパーのロード失敗時 state と time info、c-shared ラッパーの state / editor / 複数インスタンスの回帰テストが不足していた。
  - state デコーダ、CLAP descriptor、VST2 event、MIDI 長の fuzz target がなく、CI で `-race` も実行していなかった。
  - c-shared VST2 ラッパーの time info テストを追加したところ、`probeTimeInfo` が `VSTPluginMain` 内（外側 callback 登録前）に走るため常に失敗することが判明した。
- 解決した手法:
  - `runtime/pluginhost/version_test.go` に `ApplyConfig` の既定値・上書き・負値 clamp と `UniqueIDFor` の空入力テストを追加した。`runtime/standalone` は既存の T-01 テストを回帰確認した。
  - `runtime/jack/lifecycle_test.go` を追加し、VST2 / VST3 / CLAP の buffer size / sample rate callback、process、shutdown channel、client loop、CLAP / VST2 の state part のファイル経由 round-trip をモックで検証した。
  - `gui/x11/x11_test.go` に `OpenEmbedder` の無効 parent / `DISPLAY` なしと VST2 editor の `ConfigureWindow` / `WM_NORMAL_HINTS` リサイズテストを追加した。
  - VST2 ラッパーに `loadErr` を保持し、内部プラグインのロード失敗後は state の表示名・パラメータ・chunk を適用せず拒否するようにした。VST2 / VST3 の不正 state 拒否テストも追加した。
  - VST2 ラッパーの time info probe を `p.mu` の外で最初の dispatch / process 時に 1 回実行するよう修正し（probe 中の再入は atomic state で skip）、probe 成功後は `vst2Hosted.SetCallbacks` 経由で内部 VST2 の `Host.TimeInfoFunc` も更新するようにした。c-shared テスト `TestVST2WrapperTimeInfoFollowsOuterHost` / `TestVST2WrapperForwardsTimeInfoToInnerVST2` と `TestVST2HostedSetCallbacksUpdatesTimeInfoCapability` で、外側ホストの time info 提供有無と内部 VST2 への forwarding を確認した。
  - c-shared VST2 / VST3 ラッパーのテストで、state round-trip、複数インスタンスの独立性、editor の公開（VST2 の `HasEditor` / `EditorRect`、VST3 の `CreateView` / `ViewSize`）を確認した。
  - `lib/vst2/loader_test.go` に連続失敗後の再ロードと空パスのテストを追加した。32-bit は実ビルド環境がないため、既存の `IntSize` 分岐付き境界値テストと `clampInitialDelay` / `samplesToInt` のテストで変換を担保する。
  - fuzz target として `FuzzCodecDecode`、`FuzzHostedStateDecoders`、`FuzzJACKStateDecode`、`FuzzDescriptorInfo`、`FuzzDecodeMIDIEvent`、`FuzzMIDIMessage` を追加した。CLAP descriptor は C 構造体から切り出した純粋な `descriptorInfo` を fuzz する。
  - `.github/workflows/test.yml` に `go test -race ./...` の step を追加した。
- 検証:
  - `CGO_LDFLAGS=-L/lib go test ./... -count=1` / `-short -count=1` が全パッケージ成功。
  - 6 つの fuzz target を各 1 秒実行して成功。
  - Xvfb 上で `gui/x11` の全テスト（新規リサイズ・接続テストを含む）が成功。
  - Caster による独立検証は `docs/logs/2026-12-15_003_x-24-regression-tests.md` を参照する。
- 残る制約:
  - 実 JACK サーバ、実 DAW、実 X11 上のプラグイン editor 表示はこの環境で実行できないため、JACK はモック、X11 は Xvfb、ラッパーは実フィクスチャの c-shared テストで代替した。
  - 32-bit 実機・実ビルドは 32-bit libc ヘッダと上流 `pipelined.dev/audio/vst2` の制約により未実行である。
  - state / CLAP / VST2 の fuzz は seed corpus と短時間のランダム入力による確認であり、長時間のキャンペーンは CI に入れていない。

## 5. 課題詳細（解決済みを含む）

### 5.1 横断

#### X-06 リアルタイムスレッド内の割り当て・ロック・ログが広範囲に残る（Medium・解決済み）

- 問題だった点: `runtime/jack` の process がバッファ拡張時や毎ブロックにスライスを確保し、`lib/vst3` の process が毎ブロック `C.malloc` し、JACK の各 runtime が audio thread から直接ログを出力していた。
- 解決した手法:
  - JACK VST2 / VST3 / CLAP は activate 時に最低 8192 フレームを事前確保し、VST2 は実バッファサイズの変化をプラグインへ通知したまま、拡張時だけ再確保する。
  - CLAP / VST3 のチャネルビュー、MIDI 変換、出力イベントは再利用 scratch にした。`lib/vst3` のチャネルポインタ配列は Activate で `C.malloc` し、Deactivate / Close / Activate 失敗で解放する。
  - `lib/clap` は入力イベントと結果イベントの envelope を再利用し、process 中は `pushAll` を in-place ソートにした。結果イベントは mutex 内でコピーして返すため、`format/clap` の並行 `Process` 契約を維持する。
  - `runtime/jack/rtlog.go` に 64 スロット・256 バイトの lock-free ログリングを追加し、process からは CAS とコピーだけ、出力は service tick で行う。VST2 の run loop にも 16ms の service ticker を追加した。
- 残る制約: MIDI payload、lib/clap のイベント payload、`lib/vst3` の MIDI / output event、`vst2plugin.floatChannels`、JACK の `midiToVST2` など、ブロックごとの割り当ては残る。RT ログはリング満杯時に新しいメッセージを捨てる。

#### X-08 X11 の `PollForEvent` エラーで無限ループになる（Medium・解決済み）

- 問題だった点: `gui/x11/vst2.go`、`gui/x11/vst3.go`、`gui/x11/clap.go` の `pumpEvents` は、`PollForEvent` がエラーを返すと `continue` で同じループを回り続けた。X11 接続が切れるとメインスレッドがビジー状態になり、GUI も終了できなくなった。
- 解決した手法: `gui/x11/x11.go` に `eventPump` を追加した。同じ `PollForEvent` エラーが `maxConsecutiveEventErrors`（8 回）連続したら `signalDone()` する。さらに、イベントがないときに 1 秒間隔で `GetInputFocus` の往復を行い、`io.EOF` などが `maxConnectionProbeErrors`（3 回）連続したら終了する。xgb は接続断で event channel を close するため、以降 `PollForEvent` が `(nil, nil)` を返し続け、エラーだけでは検出できない。3 つの editor の `pumpEvents` を同じヘルパーへ統一した。`TestEventPumpStopsAfterConsecutiveErrors` / `TestEventPumpDetectsClosedConnection` で境界を検証した。Xvfb を kill する手動確認で CLAP エディタが約 3 秒で終了することも確認した。
- 残る制約: 検出は最大で約 3 秒遅れる。接続が生きたまま同じプロトコルエラーを 8 回返す異常系でもエディタを閉じる。3 つのエディタの接続断を自動で再現する回帰テストは Xvfb の起動・停止を伴うため追加していない（`eventPump` の単体テストで代替）。

#### X-09 形式ごとのホスト処理が並置され、共通抽象化がない（Low / Medium・解決済み）

- 問題だった点: `runtime/jack/vst2.go`、`vst3.go`、`clap.go` が `runVST*Client` をそれぞれ実装し、`runtime/pluginhost/inner_vst2.go` / `inner_vst3.go` / `inner_clap.go` も同様だった。メインスレッド、停止処理、イベント変換、バッファ管理、state、レイテンシの修正を 3 箇所へ反映する必要があり、実際に `clapHosted` と JACK CLAP で `stop_processing` の実装が異なっていた。
- 解決した手法:
  - `runtime/pluginhost` の `Hosted` から処理系のメソッドを `ProcessHost` として切り出し、`Hosted` に埋め込んだ。XEmbed は `editorEmbedder`、latency / tail 変換は `optionalLatency` / `optionalTail`、再 activate のロールバックは `internal/reactivate`、CLAP の停止待ちは `internal/audiostop.Handshake`、MIDI 変換は `convertMIDIEvents` と `internal/midi` に統一した。
  - `runtime/jack/runtime.go` にポート登録・解除、JACK クライアント接続、callback 登録と activate、sample rate / buffer size 取得、session state の読み書き、起動情報表示、16ms の `clientLoop` を追加し、VST2 / VST3 / CLAP の `runVST*Client` と各 runtime から使うようにした。再 activate のロールバックも `internal/reactivate` を共有する。
  - CLAP の stop_processing は JACK とラッパーで同じハンドシェイクを使い、チャネル公開後に要求フラグを立てる順序にした。
- 検証: `runtime/jack/runtime_test.go`、`runtime/pluginhost/reactivate_test.go`、`internal/audiostop/handshake_test.go`、`internal/reactivate/reactivate_test.go` で共通処理を検証し、既存の JACK / ラッパー / 形式テストを維持した。
- 残る制約: 形式ごとのプラグイン API 呼び出し自体（作成・activate・process・GUI の詳細）は各アダプタに残る。実 JACK サーバ / 実 DAW での結合確認は未実施。

#### X-10 同じユーティリティが複数パッケージに重複している（Low・解決済み）

- 問題だった点: `midiMessageLength` が `runtime/jack/vst2_midi.go`、`runtime/pluginhost/inner_vst2.go`、`runtime/vst2plugin/util.go`、`format/clap/events.go` に重複していた。`copyASCII` は `runtime/vst2plugin` / `lib/vst2` / `format/vst2` に類似実装があり、`expandHome` は `format` / `format/vst2` / 両ラッパーに重複していた。`config.go` と `state.go` は両ラッパーでほぼ同一で、`allocFloats` / `allocDoubles` は JACK の CLAP / VST3 で重複していた。
- 解決した手法:
  - `internal/midi`（`MessageLength` / `ClampData` / `IsSysEx`）、`internal/ascii`（`Copy` / `CopyPrintable`）、`internal/pathutil`（`ExpandHome`）、`internal/audiobuf`（`AllocFloat32` / `AllocFloat64` / `ResizeViews`）を新設して既存呼び出しを置き換えた。
  - 両ラッパーの設定読み込みと state エンコード / デコード / パラメータ復元を `internal/wrapperconfig` と `internal/wrapperstate` に統合した。`pluginhost.Config` は `wrapperconfig.Config` の alias、`pluginhost.RestoreWrapperParams` が parameter fallback を担当する。ラッパー側には既存テストと内部利用のための薄い互換ラッパーだけを残し、`runtime/vst2plugin/util.go` は削除した。
  - MIDI 長は MIDI 1.0 の固定長メッセージ基準に統一し、SysEx 開始 (0xF0) と未定義の 0xF4 / 0xF5 は 0 を返すようにした。呼び出し側は SysEx を先に分岐する。
- 検証: 各 `internal/*` パッケージに単体テストを追加し、既存の wrapper state/config テスト、`format/clap`、`lib/vst2`、JACK MIDI テストを更新・維持した。state の magic / バージョン / フィールド順 / 上限値 / エラー文言と設定の優先順位は変更前と互換であることを Caster が HEAD と比較して確認した。
- 残る制約: `midi.MessageLength(0xF0)` は従来の一部実装が 1 を返していたものから 0 に統一したため、SysEx を別経路で扱わない呼び出しでは 0xF0 の単独 MIDI イベントを破棄する。

#### X-19 ラッパー内の CLAP / VST3 エディタに XEmbed の埋め込み処理がない（Medium・解決済み）

- 問題だった点: `runtime/pluginhost/inner_clap.go` の `OpenEditor` は `CreateGUI` → `SetGUIParent` → `ShowGUI` だけで、`gui/x11/clap.go` の `waitViewable` / `embedChildren` / フォーカス処理がなかった。`inner_vst3.OpenEditor` も `CreateView` → `AttachView` だけで、`gui/x11/vst3.go` の `embedChildren` / `focus` / `IRunLoop` 待ちがなかった。ラッパー内の CLAP / VST3 エディタが黒いまま、またはキーボード入力を受け取れなかった。
- 解決した手法:
  - `gui/x11/embed.go` に `Embedder` を追加した。親ウィンドウ配下の子を深さ 4 まで走査し、`_XEMBED_INFO` を持つクライアントへ `XEMBED_EMBEDDED_NOTIFY` を送り、未 map の子を map し、最初の viewable 子へ `XSetInputFocus` と `XEMBED_WINDOW_ACTIVATE` / `XEMBED_FOCUS_IN` を送る。クリックされたポップアップにもフォーカスを移す。
  - `inner_clap` / `inner_vst3` の `OpenEditor` で `Embedder` を開き、`EditorIdle` から `Pump()` する。エディタを閉じる / GUI を destroy する / `Close` する経路で X11 接続も閉じる。`DISPLAY` がない場合は埋め込みだけを諦め、エディタ自体は失敗させない。
  - X11 のイベントマスクはラッパー自身の接続にだけ設定する。外側ホストやプラグインのマスクは変更しない。
- 残る制約: 親ウィンドウの map 待ち（`waitViewable`）は行わない。子ウィンドウの走査は 100ms（起動後 3 秒）/ 1 秒（以降）間隔で、即時ではない。外側ホスト固有のイベントループや `get_resize_hints` は引き続き扱わない。実 DAW での表示確認は未実施で、`gui/x11` の Xvfb テストとラッパーのユニットテストだけを実行した。

#### X-20 内部 CLAP / VST3 のホスト要求がエディタ idle でしか処理されない（Medium・解決済み）

- 問題だった点: `runtime/pluginhost/inner_clap.go` の `EditorIdle` はエディタが開いていなくても `TakeRequests` を呼ぶが、`EditorIdle` 自体が外側ホストの idle からしか呼ばれなかった。VST2 ラッパーは `effIdle` / `effEditIdle`、VST3 ラッパーは `IPlugView::onTimer` / `tick` から呼ぶ。`runtime/vst3plugin/shim.cpp` の `View::tick` は `attached_` な view がある場合だけ `goVST3EditorIdle` を呼び、`Controller::flushEdits` もその tick でしか走らなかった。エディタを開いていない内部 CLAP / VST3 の `request_restart` / `request_callback` / timer / state dirty と、VST3 の gesture 通知が遅延または失われた。
- 解決した手法:
  - `runtime/pluginhost/mainthread.go` の実行器に 16ms の ticker を追加し、`mainThreadHosted.serviceTick` で `Hosted.EditorIdle` を呼ぶ。エディタの有無に関係なく、CLAP の `OnMainThread` / `FireTimers` / `TakeRequests` と VST3 の `TakeRestartFlags` が回る。
  - パラメータ rescan は `paramTableDirtyReporter`（`TakeParamTableDirty`）で検出し、wrapper のキャッシュをその時だけ再構築する。全 descriptor を毎 tick 比較しない。
  - VST3 ラッパーの controller gesture は、実行器とは別に `Bridge` が持つ 16ms のサービス goroutine から `pw_vst3_flush_control_edits` → `Controller::flushEdits` を呼んで配信する。この経路は内部プラグインが VST2 / VST3 / CLAP のどれでも動く。外側ホストの `IComponentHandler` は wrapper へ再入できるため、実行器上で呼ぶと `b.mu` を待ってデッドロックし得る。C++ 側は bridge id のレジストリで controller を引き、`addRef` してから flush する。`flushEdits` は `View::tick` とサービス goroutine の同時呼び出しを mutex で直列化する。`TestVST3WrapperDeliversControllerGesturesWithoutEditor` がエディタなしの beginEdit / endEdit 配信を実フィクスチャで検証する。
- 残る制約: サービス tick は 16ms 固定で、プラグインが要求する timer 間隔より細かい保証はない。VST3 の `IRunLoop` の FD / timer は view がある間だけ登録されるため、view のない状態では `PumpRunLoopTimers` に相当する処理はない。gesture の配信は外側ホストの UI スレッドとは限らない専用 goroutine から行われる。

#### X-26 `HasEditor` の意味が「controller がある」と「X11 view を作れる」で揺れる（Medium・解決済み）

- 問題だった点: VST3 の `lib/vst3.Instance.HasEditor` は edit controller の有無を返し、`format/vst3.Instance.HasEditor` はそれを委譲していた。CLAP の `Info.HasEditor` は `clap.gui` 拡張の有無だけで、X11 対応を見ていなかった。ラッパーの `clapHosted.HasEditor` は `HasGUI() && GUISupported(X11, false)` で判定が異なり、JACK の CLAP `-gui` 事前チェックは `inst.HasGUI()` だけだった。`-gui` を付けると起動後に「editor がない」エラーになったり、`info` の `Editor:` と実際の起動可否が一致しなかった。
- 解決した手法:
  - 公開する `HasEditor` を全形式で「X11 の editor view を作れる」に統一した。`pluginhost.Hosted.HasEditor` の契約をコメントで明記し、ラッパーは埋め込み可否（CLAP は X11 embedded）を返す。
  - CLAP は `lib/clap.Info.HasGUI` と `format/clap.Info.HasGUI` を追加し、`HasEditor` は `HasGUI && GUISupported(X11, false|true)` で求める。JACK の `-gui` 事前チェックは `inst.HasEditor()` を使い、非 X11 GUI には専用のエラーメッセージを返す（CL-08）。
  - VST3 は `lib/vst3.Instance.HasController` を追加し、`State` / `SetState` の controller 判定をそちらへ移した。`HasEditor` は互換 alias として残し、X11 view の判定は既存の `HasEditorView` / `format/vst3.Instance.HasEditor` が担う。
  - `gain.c` に `PWCLAP_GUI_API` を追加し、非 X11 の GUI を持つ fixture で `HasGUI=true` / `HasEditor=false` を検証した（`TestGUINonX11IsNotAnEditor`）。
- 残る制約: `format/clap.Info.HasEditor` は `Open` のスナップショットで、descriptor-only `Probe` は false のまま。ラッパーの CLAP はフローティング専用 GUI を扱えないため、`HasEditor` は埋め込み可否のままである。

#### X-31 オーディオスレッドから `mainThreadHosted` のディスパッチが呼ばれ得る（Medium・解決済み）

- 問題だった点: `mainThreadHosted` の `NumParams` / `ParamInfo` / `ParamValue` と `SetParamValue` が audio thread から実行器を待ち得た。`vst2plugin.flushOutputParameterChanges` は process 直後に `NumParams` を呼び、外側ホストの `getParameter` も `ParamValue` を呼んだ。
- 解決した手法:
  - open 時に `paramSnapshot`（ParamInfo、atomic な値、automation 可否）を構築し、`NumParams` / `ParamInfo` / `ParamValue` / `ParamName` / `ParamLabel` / `CanAutomate` は snapshot から返す。state / editor / 再 activate 後に snapshot を更新する。
  - VST2 ラッパーは `numParams`、MIDI 能力、tail をキャッシュし、`process` / `sendEvents` / `effGetTailSize` / `effCanBeAutomated` / パラメータ取得から実行器を呼ばない。
  - `SetParamValue` は、メインスレッドからは inline、それ以外は固定長 deferred ring に積む。CLAP は cached descriptor と `lib/clap` の固定長音声リングだけを使う queue-only 経路、VST3 は実行器で controller を更新する deferred 経路にした。どちらも audio thread を待たせない。
  - `lib/clap` の音声リングは次回 process で `CLAP_EVENT_PARAM_VALUE` として配送し、`ClearQueuedParameterValue` で CL-19 の clear にも追従する。
- 残る制約: VST3 の deferred 書き込みは実行器の空きに依存するため、音声ブロックへの反映が 1 ブロック以上遅れることがある。CLAP の `a.mu` は state 保存中に audio 側の queue-only 書き込みと短く競合し得る（プラグイン呼び出し・実行器待ちはない）。`CanReceiveMIDI` / `CanSendMIDI` / `TailSamples` など VST3 ラッパーの一部問い合わせは引き続き実行器へ送る。

#### X-32 親プロセスの SIGINT / SIGTERM で probe 子プロセスが残る（Low・新規）

- 根拠: `runtime/standalone/probeWithExecutable` は context の期限切れで子プロセスグループを kill するが、親が SIGINT / SIGTERM で終了する経路では `cmd.Cancel` が呼ばれず、子プロセスが孤児として残り得る。
- 影響: ユーザーが `plugwith info` を中断した後、プラグインをロードした子プロセスが残る。ファイルやデバイスを掴んだままになる。
- 対応案: 親で `signal.NotifyContext` を使い、`cmd.Cancel` でプロセスグループを kill する。少なくとも SIGINT / SIGTERM を子へ転送する。

### 5.2 VST2

#### V2-05 JACK の `ProcessLevel` が realtime のまま（Medium・解決済み）

- 問題だった点: `runtime/jack/vst2.go` の `start` で `r.host.ProcessLevel = vst2.ProcessLevelRealtime` を設定し、`process` の前後で戻さなかった。プラグインが GUI / idle から `audioMasterGetCurrentProcessLevel` を問い合わせても「リアルタイム処理中」と誤認した。
- 解決した手法: 固定値を削除し、`vst2Runtime.enterProcessLevel` を追加した。JACK の process callback の間だけ realtime にし、defer で user（既定値）へ戻す。`format/vst2.Host.ProcessLevelFunc` を追加し、JACK と `pluginhost` の内部 VST2 は atomic な値を公開する。これにより audio thread が GUI thread の読む plain field を書き換えない。`TestVST2ProcessLevelAroundBlock` / `TestHostProcessLevelFuncTakesPrecedence` で host callback の応答を検証した。

#### V2-07 state / 設定変更が表示名に反映されない（Medium・解決済み）

- 問題だった点: `setChunk` は `p.cfg.Name` / `Vendor` / `Product` を書き換えるが、`p.name` / `p.vendor` / `p.product` を再計算しなかった。
- 解決した手法: `setChunk` の最後で `refreshIdentity` と `writeEffect` を呼び、`pendingDisplay` を立てる。`dispatchWithRecovery` が lock 解放後に `flushPendingDisplay` を呼び、`audioMasterUpdateDisplay` でホストへ通知する。同期 callback の再入で lock を保持しない。`TestSetChunkRefreshesDisplayIdentity` で検証した。

#### V2-08 内部 VST2 の editor 操作の失敗が無視される（Medium・解決済み）

- 問題だった点: `OpenEditor` は `Dispatch` の戻り値を無視し、`SetChunk` も常に `nil` を返していた。editor を開けない場合や chunk を無視するプラグインでも成功扱いになった。
- 解決した手法: `OpenEditor` は `effEditOpen` の戻り値 0 をエラーにする。`SetChunk` は `PluginProgramChunks` フラグを確認し、非空 chunk は書き込み後の `effGetChunk` 読み戻しが空なら失敗とする。`ErrStateFormat` を追加し、旧形式 state のフォールバックは envelope のデコード失敗時だけに限定した。`TestVST2HostedEditorOpenFailure` / `TestVST2HostedSetChunkFailure` / `TestVST2HostedSetChunkWithoutChunkSupport` で検証した。

#### V2-09 `ParamDisplayAt` が値を無視する（Medium・解決済み）

- 問題だった点: `ParamDisplayAt(index, value)` は `ParamDisplay(index)` に委譲し、渡された値を捨てていた。
- 解決した手法: 現在値と異なる場合だけ一時的に `SetParamValue` し、`ParamValueName` を読んで元の値へ戻す。lib/vst2 の mutex により audio callback とは直列化される。値が同じ場合と範囲外 index は plugin を呼ばずに処理する。`TestVST2HostedParamDisplayAtValue` で表示と復元を検証した。

#### V2-10 内部 VST2 に time info を「あり」と答えるが、外側ホストの time info を確認しない（Medium・解決済み）

- 問題だった点: 内側 VST2 の `TimeInfoFunc` を常に設定し、VST2 ラッパーの `canDo("receiveVstTimeInfo")` も常に 1 を返していた。外側ホストが time info を提供しない場合も「利用可能」と嘘をついた。
- 解決した手法: VST2 ラッパーは外側ホストの `audioMasterGetTime` を 1 回 probe し、非 NULL のときだけ `receiveVstTimeInfo` を肯定する。`lib/vst2` は `VSTPluginMain` から戻ってから callback を登録するため、probe は最初の dispatch / process 時に実行する（X-24 で修正）。`pluginhost.Callbacks.TimeInfoAvailable` を追加し、内側 VST2 の `Host.TimeInfoFunc` は提供がある場合だけ設定する。VST3 ラッパーは `ProcessContext` を提供するため true を渡す。`TestVST2HostedTimeInfoCapability` と c-shared の `TestVST2WrapperTimeInfoFollowsOuterHost` で `sendVstTimeInfo` と `HostGetTime` の応答を検証した。

#### V2-12 VST2 ラッパーの `Resume` 失敗が外側ホストへ伝わらない（Medium・解決済み）

- 問題だった点: `resumeLocked` は失敗をログして `p.active` を false のままにし、`dispatch(opMainsChanged)` は 0 を返していた。ホストから見ると成功と区別できず、process が無音の理由も不明だった。
- 解決した手法: `resumeErr` に失敗理由を保持し、`reportInactive` が process を無音で埋めたことを 1 回だけ stderr に出力する。process は active でない間、外側ホストの出力バッファを明示的に 0 で埋める。`TestResumeFailureIsReportedAndSilencesProcess` で検証した。VST2 の `effMainsChanged` には失敗を返す規約がないため、ホストへの signal は戻り値 0 のままである。

### 5.3 VST3

#### V3-01 `HasEditor` が「コントローラがある」だけで true になる（Medium・解決済み）

- 問題だった点: `lib/vst3` の `hasEditor()` は `controller_ != nullptr` を返し、`format/vst3.Instance.HasEditor` がそれをそのまま公開していた。edit controller はあるが X11 view を作れないプラグインで、`-gui` の事前チェックと実際の `createView` が食い違った。
- 解決した手法: shim に `hasEditorView()` を追加し、`createView("editor")` と `isPlatformTypeSupported(X11EmbedWindowID)` を 1 回だけ probe してキャッシュする。`CreateView` の失敗でもキャッシュを false にする。`format/vst3.Instance.HasEditor` はこの結果を返し、`Open` / `RefreshInfo` が `Info.HasEditor` を更新する。`lib/vst3.Instance.HasEditor` は edit controller の有無のまま残した。`TestEditorViewWithoutX11Support` と `TestOpenHasEditorRequiresX11View` で検証した。

#### V3-02 `ModulePath` がアーキテクチャ・補助ライブラリを誤選択し得る（Medium・解決済み）

- 問題だった点: `ModulePath` は現在のアーキテクチャを優先した後、別アーキテクチャや任意の `.so` へフォールバックしていた。helper の `.so` を VST3 モジュールとしてロードし得た。
- 解決した手法: `Contents/<machineName()>-linux` だけを候補にし、bundle 名と一致する `<stem>.so` を優先する。一致せず `.so` が複数ある場合はエラーにし、別アーキテクチャだけのバンドルも拒否する。`TestModulePathRejectsOtherArchitecture` と `TestModulePathRejectsAmbiguousModules` を追加した。

### 5.4 CLAP

#### CL-02 `format/clap.OpenOptions` の SampleRate / MinFrames / MaxFrames は Activate 引数で上書きされる（Low・解決済み）

- 問題だった点: `OpenOptions` の値は既定値として保存されるだけで、`Activate` の引数が常に有効値になった。利用者が `OpenOptions` で activate 設定を指定できると誤解した。
- 解決した手法: `lib/clap.Instance` に open 時の既定値を保持し、`Activate` の sample rate が 0 / 不正、min / max frames が 0 のときはその既定値を使う。明示引数は従来どおり優先する。`TestActivateUsesOpenOptionsDefaults` と `TestActivateArgumentsOverrideOpenOptions` で検証した。

#### CL-03 process status / イベント数 / note dialect の扱いが不完全（Medium・解決済み）

- 問題だった点: `CLAP_PROCESS_ERROR` 以外の status を区別せず、`SLEEP` でも残りブロックを処理していた。イベント上限超過は部分適用ののちエラーになった。raw MIDI 固定で、`CLAP_NOTE_DIALECT_CLAP` しか受け付けない note port にノートが届かなかった。
- 解決した手法: `ProcessSleep` で残りの出力を 0 で埋めて打ち切り、スキップしたフレーム分も `steady_time` を進める。`TAIL` / `CONTINUE_IF_NOT_QUIET` は継続する。入力イベントが 1 ブロックの上限を超えた場合は plugin を呼ぶ前に件数付きエラーを返し、保留パラメータは保持する。`format/clap` は `NoteInputs` の dialect を見て、raw MIDI 非対応かつ CLAP dialect 対応のとき MIDI note on/off を `clap_event_note` に変換する（CC / SysEx はそのモードでは破棄）。raw MIDI を送る場合は最初に MIDI dialect を宣言した port index を使う。`gain-clapnotes` フィクスチャと `TestProcessSleepStopsSplittingTheBlock` / `TestProcessTailKeepsSplittingTheBlock` / `TestProcessRejectsMoreEventsThanTheBlockLimit` / `TestProcessConvertsNotesForCLAPOnlyDialects` で検証した。

#### CL-07 CLAP の `ParamInfo.Module` をパラメータの単位として扱っている（Low・解決済み）

- 問題だった点: `runtime/pluginhost/inner_clap.go` は `clap_param_info.module` を `ParamInfo.Unit` に代入し、`ParamLabel` でも `info.Module` を返していた。VST2 / VST3 ホストに表示されるパラメータの単位がモジュール名になり、`value_to_text` の表示と組み合わせると不自然だった。
- 解決した手法: `pluginhost.ParamInfo` に `Module` を追加し、CLAP の module はそこへ入れる。`Unit` と `ParamLabel` は空にした。`value_to_text` は単位を値の表示に混ぜるため、単位の抽出には使わない。`TestCLAPHostedParamModuleIsNotAUnit` で `Unit=""` / `Module="Main"` / `ParamLabel=""` を検証した。
- 残る制約: VST2 / VST3 ホストには module を表示する場所がないため、module は wrapper からは見えない。CLAP の desktop / macOS のパラメータ表示も従来どおり `value_to_text` に依存する。

#### CL-08 `-gui` の事前チェックが `HasGUI` だけで、X11 対応を確認しない（Low / Medium・解決済み）

- 問題だった点: `runtime/jack/clap.go` の `runCLAPClient` は `cfg.gui && !inst.HasGUI()` だけを確認していた。`format/clap.Instance.HasGUI` は `clap.gui` 拡張の有無を返し、X11 API の対応は見ないため、プラグインのロードと JACK 接続の後に「X11 GUI 非対応」で失敗し得た。
- 解決した手法: `format/clap.Instance.HasEditor()`（X11 embedded または floating の view を作れる）を事前チェックに使う。`HasGUI` が true で `HasEditor` が false の場合は、GUI はあるが X11 windowing API がない旨を区別して表示する。非 X11 GUI の fixture で `format/clap` の判定を検証した（`TestGUINonX11IsNotAnEditor`）。
- 残る制約: JACK サーバ / 実プラグインを使った `-gui` の結合テストはない。`HasEditor` は X11 の embedded / floating のどちらか一方でも true なので、実際のモード選択は起動時の `GUISupported` で追加検証する。

#### CL-09 CLAP の `info` が descriptor のみで、拡張情報を表示しない（Medium・解決済み）

- 問題だった点: `format/clap.ProbeWith` は descriptor だけを列挙するため、`Inputs` / `Outputs` / `NumParams` / レイテンシ / state 対応が `unknown` になる。出力に「descriptor のみ」という説明もなく、値を「存在しない」と誤読しやすかった。
- 解決した手法: インスタンスを作らない方針は維持し、`format/clap.Info.DescriptorOnly` を追加した。`Probe` は true、`Open` は false にし、`plugwith info` は `Probe: descriptor only ...` 行を表示する。JSON には `"descriptorOnly": true` が入る。`TestWriteCLAPInfoDescriptorOnly` と `format/clap` の Info テストで検証した。インスタンスを作る opt-in probe は未実装で、必要になった場合の拡張点は残している。

### 5.5 ドキュメント・ビルド・テストの詳細

#### DOC-01〜DOC-09（Low / Medium）

- README の「既知の制限」が runtime 別になっていない。`plugwith` / `plugwith-jack-client` / ラッパーのどこを指すか明記する。
- README の VST3 / CLAP の state・パラメータ・レイテンシ記述が実装より古い。特に CLAP の state / latency / transport は実装済みなので「未実装」と書かない。
- README の「今後の予定」から実装済み項目を外す。
- ラッパーの「1 共有ライブラリ 1 内部プラグイン」の表現、ライセンス、`HasEditor` の意味を修正する。
- README の重複・古い記述を整理し、本書を基準にする。

#### X-23 / B-01〜B-09（Low / Medium）

- `default.nix` の `checkPhase = "true"` により Nix ビルドで Go テストが走らない。
- VST3 バンドルパスが `x86_64-linux` 固定。`meta.platforms` と矛盾する。
- `default.nix` の `version` と実行時 `Version` が一致しない（`-ldflags -X` なし）。
- `lib.cleanSource` が未追跡のログ・`result`・`.tmp-arion-*`・`*.vst3/` を含み得る。
- CI の path filter が `.cpp` / `.nix` / `.md` を対象外にし、`go vet` / `-race` / `nix build` も実行しない。
- `.gitignore` がログ・`result`・`.tmp-arion-*`・バンドル・sidecar を無視しない。
- `flake.nix` の `description` が `infolista` のまま。
- `go.mod` の `go 1.26.11` がパッチ版固定。

#### X-24 / T-01〜T-08（Medium・解決済み）

- `runtime/standalone`、`runtime/pluginhost`、JACK モック結合、X11（Xvfb）、c-shared ラッパーの state / editor / 複数インスタンス、fuzz target、CI の `-race` を追加した。詳細と残る制約は「4. 解決済み課題」の X-24 を参照する。

## 6. 参照ファイル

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
  - `README.md`, `docs/tasks/done/2026-12-27_001_current-tasks.md`, `docs/logs/2026-12-04_*migration.md`, `docs/logs/2026-12-05_*`, `docs/logs/2026-12-09_*`, `docs/logs/2026-12-12_*`
