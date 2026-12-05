# plugwith 現行タスク

- 対象リビジョン: `main` (`57396f05e23c2178322904f2e0ded90c0b9ef967`, 2026-12-03)
- 最終更新: 2026-12-04
- 対象: `cmd/`, `format/`, `runtime/`, `gui/`, `host/`, `default.nix`, `flake.nix`, `.github/`, `README.md`, `docs/`
- 位置づけ: 現行実装の仕様・制約・課題・優先順位を 1 か所に集約したもの。本書だけで現状を把握できるようにする。
- 検証方針: 記載内容は上記リビジョンの実装を実際に読み、コード上の根拠を確認した。実在のサードパーティプラグインでの再現確認を意味しない項目にはその旨を書く。
- 重要度:
  - **High**: クラッシュ、ハング、データ破壊、ホスト全体への影響、信頼境界の問題
  - **Medium**: 誤動作、互換性不足、主要機能の未実装、運用上の落とし穴
  - **Low**: 保守性、UX、ドキュメント、テスト・ビルドの改善

## 1. 概要

### 1.1 実行形態（runtime）

`plugwith` は 3 種類のプラグインフォーマットを、次の 4 つの runtime から扱う。

| runtime | コマンド / 成果物 | 実装 | 役割 |
| --- | --- | --- | --- |
| スタンドアロン CLI | `plugwith` | `runtime/standalone` | `info` / `scan` / `paths`。プラグインごとに隠しコマンド `__probe` を子プロセス起動する |
| JACK クライアント | `plugwith-jack-client` | `runtime/jack` | 1 プラグインを JACK クライアントとして音声処理する。`-gui` で X11 エディタを表示する |
| VST2 ラッパー | `plugwith-vst2` (`.so`) | `runtime/vst2plugin` | VST2 ホストから読み込まれ、内部で VST2 / VST3 / CLAP の 1 つをホストする |
| VST3 ラッパー | `plugwith-vst3` (`.so`) | `runtime/vst3plugin` | VST3 ホストから読み込まれ、内部で VST2 / VST3 / CLAP の 1 つをホストする |

共通部分:

- `format/vst2`, `format/vst3`, `format/clap`: 各フォーマットのホスト側アダプタ。`format/clap` は `lib/clap` に委譲し、独自の cgo / C コードを持たない。
- `runtime/pluginhost`: 両ラッパーが内部プラグインを扱うための `Hosted` 抽象。VST2 / VST3 / CLAP の内部アダプタを持つ。
- `gui/x11`: X11 ウィンドウ、XEmbed、VST2 / VST3 / CLAP エディタ。
- `host`: フォーマット非依存の `Kind` など最小の語彙。
- `lib/clap/include`, `lib/vst3/include`: 同梱ヘッダ（MIT）。

### 1.2 現状のサポート状況

| 機能 | VST2 | VST3 | CLAP |
| --- | --- | --- | --- |
| `plugwith info` | 対応 | 対応 | descriptor のみ（インスタンスを作らない） |
| `plugwith scan` | 対応 | 未対応（明示パスも結果に出さず捨てる） | 未対応（明示 `.clap` はエラー） |
| `plugwith paths` | VST2 の既定パスのみ | 未対応 | 未対応 |
| JACK 音声処理 | 対応 | 対応 | 対応 |
| JACK X11 エディタ | 対応（埋め込みのみ） | 対応（埋め込みのみ） | 対応（埋め込み / フローティング） |
| JACK MIDI 入力 | 対応（SysEx 含む） | 対応（MIDI 1.0 に変換できるイベントのみ） | 生 `clap_event_midi` のみ（note dialect 変換なし） |
| JACK MIDI 出力 | 対応 | 対応（MIDI 1.0 に変換できるイベントのみ） | MIDI 1.0 に変換できるイベントのみ |
| `info` のパラメータ一覧 | 対応 | 対応 | 不明（`unknown`） |
| パラメータ操作 UI | なし | なし | なし |
| CLI / JACK の state 保存・復元 | なし | なし | なし |
| ラッパー経由の state | VST2 内部は chunk、VST3 / CLAP 内部はパラメータ値のみ | 同左 | 同左 |
| レイテンシ表示 | なし | `info` で表示 | なし |
| レイテンシ補償 | なし | なし | なし |
| プログラム切り替え | VST2 ホスト / ラッパーで対応 | `format/vst3` は情報取得のみ、CLI/JACK に UI なし | 未対応 |
| macOS / Windows | 未検証 | 未検証 | macOS バンドルは明示的に非対応、Windows 未検証 |

補足:

- `plugwith` は情報表示専用で、音声処理は行わない。
- `plugwith-jack-client` は 1 プロセス 1 プラグイン。チェイン、複数インスタンス、オフラインレンダリングは未実装。
- `plugwith-vst2` / `plugwith-vst3` は 1 つの共有ライブラリにつき内部プラグイン 1 つ。複数使う場合は設定を変えた別名の `.so` を用意する。
- ラッパーは VST2 / VST3 / CLAP の内部プラグインをホストできるが、内部プラグインのフォーマットによって state・パラメータ・MIDI・エディタの対応範囲が異なる。

### 1.3 重要な制約

#### プラットフォーム・ビルド

- 実機検証は Linux のみ。macOS の VST2 `.vst` バンドル、Windows の `.dll`、macOS / Windows の VST3 / CLAP は未検証または非対応。
- Go 1.26 以降が必要（`go.mod` は `go 1.26.11`）。cgo が使える C / C++ コンパイラが必要。
- VST2 は cgo、VST3 は C++ shim、CLAP は `lib/clap` の C シムを使う。VST3 の C++ オブジェクトのため外部リンカが必要。
- `plugwith-jack-client` は JACK 2 の開発ファイルと `libjack` を必要とする。JACK サーバは自動起動せず（`NoStartServer`）、ポートも自動接続しない。
- `-gui` は X11 の `DISPLAY` が必要。X11 接続は pure Go の `github.com/jezek/xgb` を使う。
- CLAP / VST3 のヘッダは同梱済み。追加の SDL / JUCE 依存はない。
- VST3 のバンドル解決は Linux の `Contents/<machine>-linux/*.so` を前提とする。macOS / Windows のバンドルレイアウトには対応しない。
- CLAP の macOS バンドル（ディレクトリ）は `Preflight` で明示的に拒否する。Linux の `.clap` 共有ライブラリのみ対象。
- Nix の `checkPhase` は `"true"` で、`nix build` / `nix flake check` では Go テストが実行されない。

#### VST2 上流ライブラリ

- `pipelined.dev/audio/vst2` は `dlerror()` の戻り値を `free` する。`dlopen` / `dlsym` 失敗時にヒープが壊れ、プロセスが abort し得る。
- 上流の `Plugin.Close()` はコールバックマップの削除キーが誤っており、エントリが残る。
- 上流はホスト側に `AEffect` のフィールドを公開しない。`format/vst2/effect.go` の `unsafe` ミラーは 64 ビット環境専用で、マジック値が一致しなければ情報を諦める。
- 上流は `effEditTop` を export していないため、`PlugEditIdle + 1` の数値定義に依存する。
- 上流の plugin API は `-tags plugin` で有効になり、host API と排他。ラッパーは内部 VST2 をホストするため、plugin / host の両 API を同時に使えない部分を独自シムで補っている。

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
- ラッパー（`plugwith-vst2` / `plugwith-vst3`）は、内部 VST3 / CLAP のインスタンス作成から破棄までを 1 本の OS スレッドに固定していない。
- `clap.thread-check` は `pw_host_new` 時に記録した `pthread_self()` と比較する。ラッパーでは cgo コールバックのたびに同じ OS スレッドが保証されないため、プラグインから見ると「メインスレッドではない」状態になり得る。
- VST3 の `IRunLoop` は `IPlugFrame` 経由でのみ提供する。`IHostApplication` の host context 経由では提供しない。
- ホストが `IRunLoop` を提供しない場合、`plugwith-vst3` の内部エディタ idle は既定で無効。`PLUGWITH_VST3_IDLE_THREAD=1` で補助スレッドを使えるが、CLAP / JUCE ではメインスレッド規約違反により UI がフリーズすることがある。

#### GUI

- 対応プラットフォームは X11 のみ。Wayland ネイティブ、macOS、Windows のエディタ表示は未対応。
- `DISPLAY` がない場合は GUI を開けない。GUI を閉じると JACK クライアント全体が終了する。
- エディタを持たないプラグインに `-gui` を指定するとエラーになる。
- 埋め込み表示はホストの X11 親ウィンドウにプラグインの子ウィンドウを入れる方式。ホストは子ウィンドウを消去・再描画しない。描画はプラグイン自身のタイマーや run loop に依存する。
- VST2 は `effFlagsHasEditor` を持つプラグインのみ対応。`effEditGetRect` がサイズを返さない場合は 640x480 を既定値に使う。エディタ idle は約 60Hz。
- VST3 は `IEditController::createView("editor")` と `IPlugView::isPlatformTypeSupported("X11EmbedWindowID")` による埋め込みのみ。フローティング表示は未対応。`IPlugViewContentScaleSupport` があっても content scale 1.0 を通知するだけ。`IPlugView::onKeyDown` / `onWheel` は転送しない。
- CLAP は `clap.gui` の X11 API を使う。`get_preferred_api` があればその API / モードに従い、なければ埋め込みを試す。Wayland セッションでは Xwayland の埋め込みが黒くなる場合があるため、フローティング対応プラグインではフローティングを既定にする。
- CLAP の `get_resize_hints` によるリサイズヒント適用は未対応。`set_scale` は埋め込み時に 1.0 を通知する。フローティングウィンドウの transient、サイズ・位置の保存は未対応。
- 古い `clap-juce-extensions` を使うプラグイン（Odin2 など）は `clap_plugin_gui.show()` が false を返すことがある。子ウィンドウが作成済みなら表示を継続し、ラッパーでは 50ms 後に一度だけ `show()` を再試行する。
- 高 DPI スケーリング、GUI のサイズ・位置の保存は未対応。

#### state・パラメータ・MIDI

- CLI / JACK には state の保存・復元、プリセット管理、セッション復元、パラメータ操作 UI がない。
- ラッパーの state chunk は、ラッパー設定、VST2 内部プラグインの chunk、正規化パラメータ値を保存する。VST3 / CLAP 内部の完全な state（modulation、内蔵シーケンスなど）は保存せず、パラメータ値だけを復元する。
- ラッパーの state は内部プラグインのパス・ID を含む。state からの内部プラグイン切り替えは、設定済みのパス / ID との照合やユーザー確認がない。
- VST3 / CLAP のプログラム一覧・切り替えは、ラッパーでは未対応。VST2 ホストにはプログラム数 0 として見える。
- VST3 / CLAP のエディタで変更したパラメータは、VST2 / VST3 ホストへのオートメーション通知に反映されない。VST2 内部プラグインの変更は転送する。ホストからのパラメータ変更は内部プラグインへ渡る。
- VST3 の MIDI CC は `IMidiMapping` が返すパラメータに変換し、マップされていない CC は破棄する。note expression / chord / scale など MIDI 1.0 に変換できないイベントは破棄する。
- CLAP の入力は `clap_event_midi`（SysEx は `clap_event_midi_sysex`）固定。`clap_event_note` への変換は行わない。`CLAP_NOTE_DIALECT_CLAP` しか受け付けないプラグインにはノートが届かない。
- CLAP の `clap.params` / `clap.state` / `clap.latency` / `clap.tail` は互換用コールバックを公開するが、ホスト側のパラメータ一覧管理・state 永続化・レイテンシ補償は未実装。`rescan` / `clear` / `mark_dirty` / `changed` は no-op に近い。
- `clap.request_restart` はメインスレッドで deactivate / activate するが、`clap.request_process` は要求フラグを記録するだけで処理状態を変更しない。
- VST2 ラッパーの `effProcessEvents` は MIDI のみ転送し、SysEx 入力は破棄する。内部からの MIDI / SysEx 出力は VST2 ホストへ転送する。

#### その他の制約

- 1 つの VST3 モジュールが複数の audio module class を公開する場合、`info` は同じパスを持つ複数項目を表示する。`plugwith-jack-client` では `-plugin-id` で選択する必要があり、未指定で複数ある場合はエラーになる。
- 1 ファイルに複数プラグインを含む bundled CLAP では、同じ `path` を持つ JSON エントリが複数並ぶ。テキスト表示も `Path:` が複数回現れる。
- 複数の audio bus は JACK のチャンネル数へ合算して平坦化される。bus ごとの区別は JACK ポートに残らない。
- VST3 のモジュールは `ModuleExit` / `dlclose` 中の補助スレッドによるクラッシュを避けるため、probe 子プロセスと JACK クライアントではプロセス終了まで保持する。モジュールの明示的なアンロード・再ロードはできない。
- VST3 の `Info.LatencySamples` / `TailSamples` は `info` に表示できるが、JACK の遅延補償には使われない。
- 内部 VST2 の `AEffect` 入出力数は state 復元前に確定する必要がある。初回ロード時は環境変数か設定ファイルが必要。
- ラッパー設定は環境変数（`PLUGWITH_VST2_PLUGIN` / `PLUGWITH_VST3_PLUGIN` など）、明示設定ファイル（`PLUGWITH_*_CONFIG`、なければ共有ライブラリの隣の sidecar `<so>.conf` または `<stem>.conf`）、`-ldflags -X` の既定値の順にマージする。空のフィールドだけが下位から埋まる。現状は環境変数でプラグインを指定すると sidecar が読まれない（X-18）。
- `AEffect` とコールバック橋渡しの C シムは残る。上流の plugin API は `-tags plugin` と host 側 API が排他で、汎用 dispatcher や `audioMaster` 公開、`AEffect` アクセスもないため、完全置換できない。
- Linux のみ検証。Nix パッケージの c-shared ビルドと生成した `.so` のロードは、過去ログでは未実行。

### 1.4 上限値・固定値

| 項目 | 値 | 出典 |
| --- | --- | --- |
| スタンドアロン probe のタイムアウト | 30 秒 | `runtime/standalone/sandbox.go` |
| probe 子プロセスの出力保持 | 4096 バイト | `runtime/standalone/sandbox.go` |
| VST2 パラメータ / プログラム一覧 | 4096 件 | `format/vst2/inspect.go` |
| VST3 パラメータ / プログラム一覧 | 4096 件 | `lib/vst3/shim.cpp` |
| VST3 probe の 1 ブロック出力イベント | 256 件 | `lib/vst3/shim.cpp` |
| VST3 ラッパーの 1 ブロック出力イベント | 4096 件 | `runtime/vst3plugin/shim.cpp` |
| CLAP 1 ファイル内プラグイン数 | 4096 件 | `lib/clap/module.go` |
| CLAP features | 256 件 | `lib/clap/module.go` |
| CLAP 音声ポート | 256 件 | `lib/clap/instance.go` |
| CLAP 1 ブロックのイベント | 4096 件 | `lib/clap/events.go` |
| VST3 / CLAP の activate 最大ブロックの下限 | 8192 フレーム | `runtime/jack/vst3.go`, `runtime/jack/clap.go` |
| CLAP 停止待ち | 500ms | `runtime/jack/clap.go` |
| GUI / idle の Pump 間隔 | 16ms | `runtime/jack/clap.go`, `runtime/jack/vst3.go` |
| VST2 エディタ idle | 約 60Hz | `gui/x11/vst2.go` |
| 既定エディタサイズ | 640x480 | `gui/x11/x11.go` |
| ラッパーの state chunk | 64 MiB | `runtime/vst2plugin/state.go`, `runtime/vst3plugin/state.go` |
| ラッパーの state パラメータ数 | 65536 件 | 同上 |
| ラッパーの state 文字列 | 1 MiB | 同上 |
| ラッパーの MIDI イベント | 4096 件 | `runtime/vst2plugin/plugin.go`, `runtime/vst3plugin/bridge.go` |
| VST3 ラッパーのパラメータ / プログラム / 保留編集 | 4096 件 | `runtime/vst3plugin/shim.cpp`, `runtime/vst3plugin/bridge.go` |
| VST2 ラッパーの `effGetParamName` / `Display` / `Label` | 8 バイトで切り詰め | `runtime/vst2plugin/vst2defs.go` |

### 1.5 CLAP の実装状況と残課題

- CLAP の C ヘッダは `lib/clap/include/clap` に同梱している（MIT）。C ABI、header-only、エントリ名 `clap_entry` は vendor ヘッダと実装で確認済み。
- `lib/clap` には descriptor / bundled probe、entry / factory、`Open` / `Process`、audio-ports / note-ports、params / state、GUI、timer、thread-check がある。`format/clap` は既存の公開 API と JSON 形状を保つアダプタで、C を直接呼ばない。
- `plugwith info` は `Probe` がプラグインインスタンスを作らないため、descriptor のみを表示する。audio-ports / params / latency / state は `unknown` になる。
- `plugwith scan` の `.clap` 探索は未実装。明示 `.clap` はエラーになる。
- JACK は CLAP の音声処理と GUI に対応する。CLI / JACK の state 永続化、プリセット、レイテンシ補償は未実装。
- `format/clap.Instance` は `lib/clap.Instance` の audio-ports / note-ports / params を公開する。`Open` 後の `Info` は Inputs / Outputs / MIDI チャンネル数 / NumParams を埋める。CLI の `Probe` 経路は従来どおり descriptor のみで、インスタンスを作らない。
- macOS の `.clap` バンドルは `Preflight` で拒否する。Linux の `.clap` 共有ライブラリのみ対象。Windows は未検証。
- 残課題: `scan`、`info` の拡張、note dialect 変換、state / latency のホスト機能、macOS / Windows 対応。

### 1.6 優先順位

1. **High の安全性・ハング**: `X-17`（ラッパーのメインスレッド固定）、`X-02`（probe のタイムアウト）、`X-14`（state の任意パス）、`V2-01`（VST2 の `dlerror` abort）、`V2-11` / `CL-06`（オートメーション / GUI ライフサイクル）。
2. **互換性・主要機能**: `X-01`〜`X-05`、`X-12`〜`X-18`、`V3-01` / `V3-02` / `V3-05`。形式判定、scan、設定、state、メインスレッド、エディタ埋め込み。
3. **リアルタイム性・トランスポート**: `X-06`、`X-07`。xrun、テンポ同期、レイテンシ補償。
4. **GUI / state の残り**: リサイズヒント、スケーリング、VST3 フローティング、state の前方互換性。
5. **ビルド・CI・テスト**: `X-23`、`X-24`。Nix のテスト有効化、`.cpp` / `.nix` の CI 対象化、race / vet / fuzz。
6. **ドキュメント・デッドコード**: `DOC-*`、`X-09`〜`X-11`。

## 2. チェックリスト

凡例: `[ ]` は未完了。詳細な根拠と対応案は「3. 詳細な課題点」の同名 ID を参照する。同じ ID が複数の runtime に現れる場合は、その runtime にも影響するという意味。

### 2.1 ドキュメント

- [ ] **DOC-01** `README.md` の「既知の制限」を runtime 別に整理し、`plugwith` / `plugwith-jack-client` / `plugwith-vst2` / `plugwith-vst3` のどこを指すか明記する。
- [x] **DOC-02** `README.md` の VST3 / CLAP の state・パラメータ・レイテンシ記述を実装と一致させる。CLAP は「CLI / JACK の UI、state 永続化、レイテンシ補償が未対応」であり、パラメータ参照 API 自体は `lib/clap` / `format/clap` にある。
- [ ] **DOC-03** `README.md` の「今後の予定」から実装済み項目（VST3 のパラメータ収集など）を外し、未実装項目だけにする。
- [ ] **DOC-04** `README.md` の scan 制限に、VST3 の明示パスが「結果もエラーも出さず捨てられる」こと、CLAP の明示 `.clap` がエラーになることを追記する。
- [ ] **DOC-05** `README.md` の「1 つの共有ライブラリにつき 1 つの内部プラグイン」を「1 つの `.so` は 1 つの内部プラグイン設定を持つ。同じ設定で複数インスタンスは作れる」と正確に書く。
- [ ] **DOC-06** CLAP の現状（`info` は descriptor のみ、`scan` 未対応、state / latency / プリセット未実装）を README と利用者向け文書に反映する。
- [ ] **DOC-07** `README.md` のライセンス節にプロジェクト本体の `UNLICENSE`（パブリックドメイン）を明示し、`default.nix` の `meta.license` を設定する。
- [ ] **DOC-08** README / 利用者向け文書の重複・古い記述を整理し、本書を現状把握の基準にする。
- [ ] **DOC-09** VST3 の `Editor:` が probe では常に `no`、`Open` 後は edit controller の有無で `yes` になることを README に明記する。CLAP の `HasEditor` が X11 対応を意味しない点も書く。

### 2.2 実装

#### 2.2.1 横断

- [ ] **X-01** 形式判定を 1 箇所に集約し、standalone / JACK / ラッパーで同じパスが同じ形式になるようにする。
- [ ] **X-02** probe のタイムアウトを子プロセス・孫プロセス・fd 3 まで含めて確実にする。
- [ ] **X-03** `scan` を VST3 / CLAP に拡張するか、少なくとも「探索対象外」を結果に明示する。
- [ ] **X-04** `runInfo` / `runScan` のエラー件数、空行、`-short`、JSON 形状、不明 format を修正する。
- [ ] **X-05** 存在しないディレクトリを渡しても、他のディレクトリの走査を継続できるようにする。
- [ ] **X-06** リアルタイムスレッド内の割り当て・ロック・ログを削減する。
- [ ] **X-07** JACK transport / time info / レイテンシ補償を VST2 / VST3 / CLAP に配線する。
- [ ] **X-08** X11 の `PollForEvent` が恒久的にエラーを返した場合に無限ループせず、エディタを終了する。
- [ ] **X-09** `Hosted` 抽象の形式固有フィールドを整理し、JACK / ラッパーの共通処理を集約する。
- [ ] **X-10** 重複している MIDI 長、バージョン、カテゴリ、設定、state、形式判定のユーティリティを統合する。
- [ ] **X-11** デッドコードを削除し、`Bridge.Close` の `closed` など未使用・未設定のフラグを整理する。
- [ ] **X-12** `Open` / `Probe` / `ModulePath` の入口でパスを絶対化・正規化し、キャッシュキーと state のパスを統一する。
- [ ] **X-13** `VersionNumber` の位取りと `UniqueIDFor` の一意性を修正し、パス変更でホストの ID が変わらないようにする。
- [ ] **X-14** state chunk からの任意プラグイン・パスの再ロードを禁止、または設定済みパス / ID との照合を必須にする。
- [ ] **X-15** state のパラメータ復元を index 優先から ID 優先（VST2 は index）に変更する。
- [ ] **X-16** state 形式に前方互換性とチェックサムを追加し、`HasInner` の意味を実際の chunk の有無に合わせる。
- [ ] **X-17** ラッパーの内部 VST3 / CLAP のインスタンス生成から破棄までを 1 本の OS スレッドに固定する。
- [ ] **X-18** sidecar 設定を環境変数でプラグインを指定した場合にも読み、フィールド単位でマージする。
- [ ] **X-19** ラッパー内の CLAP / VST3 エディタに XEmbed の `EMBEDDED_NOTIFY`、子ウィンドウ map、フォーカス処理を追加する。
- [ ] **X-20** エディタの有無に関係なく、CLAP / VST3 の main-thread 要求と timer を処理するサービスを設ける。
- [ ] **X-21** VST2 dispatch / VST3 export の cgo 境界で panic を recover し、エラー値に変換する。
- [ ] **X-22** VST3 / CLAP / VST2 のモジュール・プラグインのライフサイクルを統一し、`KeepLoaded` / `KeepAlive` の共通オプションを設ける。
- [ ] **X-23** Nix / CI のビルド・テスト設定を修正する（`B-01`〜`B-09`）。
- [ ] **X-24** `runtime/standalone`、`runtime/pluginhost`、JACK 結合、X11、ラッパーの回帰テストを追加する（`T-01`〜`T-08`）。
- [ ] **X-25** 形式非依存の `Kind` から VST2 カテゴリへの変換で、不明を Effect ではなく Unknown にする。
- [ ] **X-26** CLI / JACK / ラッパーで `HasEditor` の意味を統一し、「controller がある」と「X11 view を作れる」を分ける。

#### 2.2.2 VST2

##### 共通（`format/vst2`）

- [ ] **V2-01** VST2 の in-process ロードで `dlerror` バグを踏まないようにする（子プロセス化、上流修正、自前ローダのいずれか）。
- [ ] **V2-02** `Preflight` が任意のディレクトリを VST2 として許可しないようにする。
- [ ] **V2-03** 32 ビット環境向けの `AEffect` ミラー、または上流の `AEffect` 公開 API への移行を検討する。
- [ ] **V2-04** 上流の `Plugin.Close` リークと `effEditTop` の数値依存を解消または追跡する。

##### スタンドアロン CLI

- [ ] **X-01** 任意ディレクトリを VST3 と誤判定する経路を修正する。
- [ ] **X-02** probe のハングを修正する。
- [ ] **X-04** JSON / エラー表示を修正する。
- [ ] **X-05** `scan` の存在しないディレクトリ処理を修正する。
- [ ] **V2-03** 32 ビット環境で `HeaderAvailable = false` になる場合の表示を明確にする。

##### JACK クライアント

- [ ] **V2-01** in-process ロードの abort リスクを解消する。
- [ ] **V2-05** `ProcessLevel` を process callback の前後で realtime / user に切り替える。
- [ ] **V2-06** VST2 エディタと audio thread の同時呼び出しを直列化する。
- [ ] **X-06** リアルタイムスレッド内の割り当て・ロック・ログを削減する。
- [ ] **X-07** JACK transport / time info / レイテンシ補償を追加する。
- [ ] **X-08** X11 エラー時の無限ループを修正する。
- [ ] **X-01** 形式判定の不整合を修正する。

##### VST2 ラッパー（`plugwith-vst2`）

- [ ] **X-14** state からの任意プラグイン再ロードを禁止する。
- [ ] **X-15** state のパラメータ復元を ID 優先にする。
- [ ] **X-16** state 形式の前方互換性と `HasInner` を修正する。
- [ ] **V2-01** 内部 VST2 の in-process ロード abort リスクを解消する。
- [ ] **X-18** sidecar 設定のマージ条件を修正する。
- [ ] **V2-07** state / 設定変更後に表示名・vendor・product をホストへ反映する。
- [ ] **V2-08** 内部 VST2 の `effEditOpen` / `effSetChunk` の失敗を検出して返す。
- [ ] **V2-09** `ParamDisplayAt` が値を無視する問題を修正する。
- [ ] **V2-10** 内部 VST2 への time info の虚偽回答を修正する。
- [ ] **V2-12** `Resume` 失敗を外側ホストへ伝える、または無音理由を明示する。
- [ ] **X-21** VST2 dispatch / VST3 export の panic を recover する。
- [ ] **X-25** 不明カテゴリを Effect にしない。
- [ ] **X-26** `HasEditor` の意味を統一する。

##### VST3 ラッパー（`plugwith-vst3`）

- [ ] **V2-11** VST3 ラッパーの編集キューを発生源・用途別に分け、`beginEdit` / `endEdit` を捨てないようにする。
- [ ] **X-14** state からの任意プラグイン再ロードを禁止する。
- [ ] **X-15** state のパラメータ復元を ID 優先にする。
- [ ] **X-16** state 形式の前方互換性と `HasInner` を修正する。
- [ ] **V2-01** 内部 VST2 の in-process ロード abort リスクを解消する。
- [ ] **X-18** sidecar 設定のマージ条件を修正する。
- [ ] **V2-08** 内部 VST2 の `effEditOpen` / `effSetChunk` の失敗を検出して返す。
- [ ] **V2-09** `ParamDisplayAt` が値を無視する問題を修正する。
- [ ] **V2-10** 内部 VST2 への time info の虚偽回答を修正する。
- [ ] **X-21** VST2 dispatch / VST3 export の panic を recover する。
- [ ] **X-25** 不明カテゴリを Effect にしない。
- [ ] **X-26** `HasEditor` の意味を統一する。

#### 2.2.3 VST3

##### 共通（`format/vst3`）

- [ ] **V3-01** `HasEditor` を「edit controller がある」ではなく「X11 view を作れる」で判定する。
- [ ] **V3-02** `ModulePath` のアーキテクチャ・補助ライブラリ選択を修正する。
- [ ] **V3-03** ラッパーが内部プラグインのレイテンシ・テール・output parameter changes を伝えるようにする。
- [ ] **V3-04** 再 activate 失敗後に無音のまま復帰しない状態を修正する。
- [ ] **X-12** パス正規化とモジュールキャッシュキーを統一する。
- [ ] **X-22** VST3 のモジュール保持方針を共通オプションにする。

##### スタンドアロン CLI

- [ ] **X-03** VST3 の `scan` と明示パス対応を追加する、または結果に「未対応」を明示する。
- [ ] **X-04** JSON / エラー表示を修正する。
- [ ] **X-12** `Probe` のパスを正規化する。
- [ ] **V3-01** `info` の `Editor: no` と `Open` 後の `HasEditor` の差を仕様として明記する。

##### JACK クライアント

- [ ] **V3-01** `-gui` の事前チェックと実際の `createView` の結果を一致させる。
- [ ] **V3-04** 再 activate 失敗を致命的状態として扱い、UI / ログ / クライアント停止で明示する。
- [ ] **X-06** リアルタイムスレッド内の割り当て・ロック・ログを削減する。
- [ ] **X-07** JACK transport / time info / レイテンシ補償を追加する。
- [ ] **X-08** X11 エラー時の無限ループを修正する。
- [ ] **X-12** モジュールパスの正規化を修正する。
- [ ] **X-22** モジュールのアンロード・再ロード方針を整理する。

##### VST2 ラッパー（`plugwith-vst2`）

- [ ] **V3-01** 内部 VST3 の `HasEditor` で VST2 ホストの editor フラグが誤らないようにする。
- [ ] **V3-03** 内部 VST3 のレイテンシ・テールを VST2 ホストへ伝える（現状は `effGetTailSize` が 0）。
- [ ] **X-14** state からの任意プラグイン再ロードを禁止する。
- [ ] **X-15** state のパラメータ復元を ID 優先にする。
- [ ] **X-16** state 形式の前方互換性と `HasInner` を修正する。
- [ ] **X-17** 内部 VST3 のメインスレッド固定を修正する。
- [ ] **X-18** sidecar 設定のマージ条件を修正する。
- [ ] **X-19** 内部 VST3 エディタの XEmbed 処理を追加する。
- [ ] **X-20** エディタなしでも VST3 の restart / run loop を処理する。
- [ ] **X-21** VST3 export の panic を recover する。
- [ ] **X-25** 不明カテゴリを Effect にしない。
- [ ] **X-26** `HasEditor` の意味を統一する。

##### VST3 ラッパー（`plugwith-vst3`）

- [ ] **V3-01** 内部 VST3 の `HasEditor` を X11 view の有無で判定する。
- [ ] **V3-03** 内部 VST3 のレイテンシ・テール・output parameter changes を VST3 ホストへ伝える。
- [ ] **V3-05** `SetState` で内部プラグインのロード失敗をパススルーで隠さない。
- [ ] **X-14** state からの任意プラグイン再ロードを禁止する。
- [ ] **X-15** state のパラメータ復元を ID 優先にする。
- [ ] **X-16** state 形式の前方互換性と `HasInner` を修正する。
- [ ] **X-17** 内部 VST3 のメインスレッド固定を修正する。
- [ ] **X-18** sidecar 設定のマージ条件を修正する。
- [ ] **X-19** 内部 VST3 エディタの XEmbed 処理を追加する。
- [ ] **X-20** エディタなしでも VST3 の restart / run loop を処理する。
- [ ] **X-21** VST3 export の panic を recover する。
- [ ] **X-25** 不明カテゴリを Effect にしない。
- [ ] **X-26** `HasEditor` の意味を統一する。

#### 2.2.4 CLAP

##### 共通（`lib/clap` / `format/clap`）

- [ ] **CL-01** descriptor / port_type の NULL チェックを追加する。
- [ ] **CL-02** `OpenOptions` の SampleRate / MinFrames / MaxFrames を実際に使うか、フィールドを削除する。
- [ ] **CL-03** process status、イベント数上限、note dialect の扱いを修正する。
- [x] **CL-04** `Open` 後に `Info` の MIDI / パラメータ情報を埋める（`NumPrograms` は CLAP に対応概念がないため nil）。
- [ ] **X-12** `Probe` / `Open` のパス正規化を統一する（`Open` は絶対パス、`Probe` は入力パスを保持）。
- [ ] **X-22** CLAP の `KeepAlive` / アンロード方針を VST3 と共通化する（`lib/clap.Instance` は自身のモジュール参照を所有する）。

##### スタンドアロン CLI

- [ ] **CL-09** CLAP の `info` を descriptor のみから拡張するか、その制限を明示する。
- [ ] **X-02** probe のハングを修正する。
- [ ] **X-03** CLAP の `scan` を実装する、または「未対応」を明示する。
- [ ] **X-04** JSON / エラー表示を修正する。
- [ ] **CL-01** NULL descriptor でクラッシュしないようにする。
- [ ] **X-12** `Probe` のパスを正規化する。

##### JACK クライアント

- [ ] **CL-03** note dialect を見て `clap_event_note` に変換する経路を追加する。
- [ ] **CL-08** `-gui` の事前チェックを `HasGUI` ではなく X11 対応で行う。
- [ ] **CL-10** 再 activate 失敗を致命的状態として扱う。
- [ ] **X-06** リアルタイムスレッド内の割り当て・ロック・ログを削減する。
- [ ] **X-07** JACK transport / time info / レイテンシ補償を追加する。
- [ ] **X-08** X11 エラー時の無限ループを修正する。
- [ ] **X-12** パス正規化を修正する。
- [ ] **X-22** CLAP のアンロード方針を整理する。

##### VST2 ラッパー（`plugwith-vst2`）

- [ ] **CL-05** 内部 CLAP の `Suspend` で `stop_processing` を audio thread に実行させる。
- [ ] **CL-06** 内部 CLAP GUI の create 前 / destroy 後 / `closed(was_destroyed)` を正しく扱う。
- [ ] **CL-07** CLAP の parameter module を Unit として扱わない。
- [ ] **X-14** state からの任意プラグイン再ロードを禁止する。
- [ ] **X-15** state のパラメータ復元を ID 優先にする。
- [ ] **X-16** state 形式の前方互換性と `HasInner` を修正する。
- [ ] **X-17** 内部 CLAP のメインスレッド固定を修正する。
- [ ] **X-18** sidecar 設定のマージ条件を修正する。
- [ ] **X-19** 内部 CLAP エディタの XEmbed 処理を追加する。
- [ ] **X-20** エディタなしでも CLAP の main-thread 要求 / timer を処理する。
- [ ] **X-21** CLAP export の panic を recover する。
- [ ] **X-25** 不明カテゴリを Effect にしない。
- [ ] **X-26** `HasEditor` の意味を統一する。

##### VST3 ラッパー（`plugwith-vst3`）

- [ ] **CL-05** 内部 CLAP の `Suspend` で `stop_processing` を audio thread に実行させる。
- [ ] **CL-06** 内部 CLAP GUI の create 前 / destroy 後 / `closed(was_destroyed)` を正しく扱う。
- [ ] **CL-07** CLAP の parameter module を Unit として扱わない。
- [ ] **X-14** state からの任意プラグイン再ロードを禁止する。
- [ ] **X-15** state のパラメータ復元を ID 優先にする。
- [ ] **X-16** state 形式の前方互換性と `HasInner` を修正する。
- [ ] **X-17** 内部 CLAP のメインスレッド固定を修正する。
- [ ] **X-18** sidecar 設定のマージ条件を修正する。
- [ ] **X-19** 内部 CLAP エディタの XEmbed 処理を追加する。
- [ ] **X-20** エディタなしでも CLAP の main-thread 要求 / timer を処理する。
- [ ] **X-21** CLAP export の panic を recover する。
- [ ] **X-25** 不明カテゴリを Effect にしない。
- [ ] **X-26** `HasEditor` の意味を統一する。

#### 2.2.5 ビルド・CI・テスト

- [ ] **B-01** `default.nix` の `checkPhase = "true";` を削除するか、`go test ./...` を実行する。
- [ ] **B-02** `default.nix` の VST3 バンドルパスを `x86_64-linux` 固定からホストアーキテクチャ依存にする。
- [ ] **B-03** `default.nix` の `version` と実行時 `Version` を `-ldflags -X` で一致させる。
- [ ] **B-04** `lib.cleanSource` の対象を整理し、ログ・ビルド成果物・一時ファイルを Nix ソースに含めない。
- [ ] **B-05** CI の path filter に `**/*.cpp`、`**/*.nix`、`**/*.md` などを追加する。
- [ ] **B-06** CI に `go vet ./...`、`go test -race ./...`、`nix build` を追加する。
- [ ] **B-07** `.gitignore` に `/result`、`*.log`、`.tmp-arion-*`、`*.vst3/`、`*.clap`、`*.conf` などを追加する。
- [ ] **B-08** `flake.nix` の `description = "infolista";` をプロジェクトの説明に更新する。
- [ ] **B-09** `go.mod` の `go 1.26.11` を `go 1.26` とし、必要なら `toolchain` でパッチ版を指定する。
- [ ] **T-01** `runtime/standalone` の `reorderArgs`、`probePlugin`、timeout、子プロセス失敗、JSON 形状、不明 format のテストを追加する。
- [ ] **T-02** `runtime/pluginhost` の `detectFormat`、`ApplyConfig`、`VersionNumber`、`UniqueIDFor`、`selectVST3Info` / `selectCLAPInfo` の異常系テストを追加する。
- [ ] **T-03** JACK の process / buffer / sample rate / shutdown を実 JACK またはモックで検証する結合テストを追加する。
- [ ] **T-04** X11 の接続、XEmbed、フォーカス、`PollForEvent` エラー、リサイズのテストを追加する。
- [ ] **T-05** ラッパーの sidecar + 環境変数、state の ID/index、ロード失敗時の state 復元、time info の回帰テストを追加する。
- [ ] **T-06** `cmd/plugwith-vst2` / `cmd/plugwith-vst3` の c-shared を実ホストからロードする結合テストを追加する。
- [ ] **T-07** state デコーダ、CLAP descriptor、VST2 event byteSize、MIDI メッセージ長の fuzz テストを追加する。
- [ ] **T-08** `go test -race` を CI に入れ、cgo / スレッド / GUI 周りの競合を検出する。

## 3. 詳細な課題点

### 3.1 横断課題

#### X-01 形式判定が 3 箇所に重複し、同じパスで結果が変わる（Medium）

- 根拠:
  - `runtime/standalone/sandbox.go` の `isCLAPPath` / `isVST3Path` / `formatOf`。拡張子と `LooksLikeVST3` で判定する。
  - `runtime/jack/run.go` の `detectFormat`。`.clap` / `.vst3` 拡張子を優先し、それ以外は VST2 → CLAP → VST3 の `Preflight` 順。
  - `runtime/pluginhost/pluginhost.go` の `detectFormat`。JACK と同じ VST2 → CLAP → VST3 順。
  - `format/vst2/preflight.go` は `st.IsDir()` なら無条件に `nil` を返す（macOS バンドルを想定）。
  - `format/vst3` の `LooksLikeVST3` は `lib/vst3` へ委譲され、`.vst3` 拡張子か `GetPluginFactory` を持つモジュールだけを許可する（移行で VST3 側は修正済み）。
- 内容: 同じパスでも `plugwith info`、`plugwith-jack-client`、ラッパーで形式判定が異なる。特に任意のディレクトリが、standalone では VST3、JACK / ラッパーでは VST2 と解釈される。VST2 側はディレクトリを許可するため、`vst2.Open` が `dlopen` して `dlerror` バグを踏み得る。
- 影響: 「info では読めるが JACK では読めない」、またはその逆。存在しないプラグインをディレクトリとしてロードしようとして abort する可能性がある。
- 対応案: `format.Detect` を 1 箇所に集約し、拡張子だけでなくバンドル構造・ELF シンボル・プラットフォームを共通に判定する。ディレクトリは形式固有の条件（`Contents/<machine>-linux` の実在、macOS バンドルの構造など）を満たす場合だけ許可する。

#### X-02 probe のタイムアウトが子プロセス・孫プロセス・fd 3 で破れる（High）

- 根拠: `runtime/standalone/sandbox.go` の `probePlugin`。`exec.CommandContext` は子プロセスを kill するが、`cmd.WaitDelay` を設定していない。`cmd.Stdout` / `cmd.Stderr` は `os/exec` のパイプコピーを伴い、結果用 fd 3 は `io.Copy` で読んでいる。`runErr := cmd.Run()` の後に `<-readDone` で待つ。
- 内容:
  - 子プロセスが helper プロセスを起動し、それが stdout / stderr / fd 3 を継承すると、子プロセスを kill してもパイプが閉じず、`cmd.Run` や `readDone` が戻らない。
  - `cmd.WaitDelay` がないため、`-timeout` を指定しても `plugwith info` / `scan` がハングし得る。
  - `probeResultWriter` は fd 3 が使えない場合に stdout へフォールバックする。隠しコマンド `__probe` を直接実行した場合、プラグイン出力が JSON を壊し得る。
- 影響: 壊れたプラグインの隔離という設計目的を満たせない。CI やユーザーのシェルがハングする。
- 対応案: `Cmd.WaitDelay` を設定する。`SysProcAttr.Setpgid` とプロセスグループ kill を使う。fd 3 の読み取りに期限を付ける。結果用 fd は継承されても親側で強制 close できる構造にする。隠しコマンドの stdout フォールバックを廃止するか、結果を別ファイル / 一時ファイルに書く。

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
  - `lib/clap/instance.go` の `ProcessFloat` / `ProcessDouble` は出力イベントのスライスを毎ブロック割り当てる。
  - `runtime/jack/clap.go` / `runtime/jack/vst3.go` / `runtime/jack/vst2.go` は audio thread からログ出力する。
- 影響: GC スパイク、ロック競合、ページフォールトによる xrun。README でも「厳密なリアルタイム性は保証しない」とされているが、現状は「通常サイズで動く」レベル。
- 対応案: バッファ・イベント領域を activate 時に事前確保し、audio thread では再利用する。ログは lock-free なリングバッファに積み、メインスレッドで出力する。JACK の buffer size callback で再確保する経路も、事前の最大サイズ確保に寄せる。

#### X-07 JACK に transport / time info / latency compensation がない（Medium）

- 根拠:
  - `runtime/jack/vst2.go` は `Host.TimeInfo` を設定しない。
  - `lib/vst3/shim.cpp` の `updateContext` はテンポ 120、4/4、再生位置を固定値にしている。
  - `format/clap` は `lib/clap` の `ProcessContext` を公開していない。
  - `format/vst3.Info.LatencySamples` / `TailSamples` はあるが、`runtime/jack` から参照されない。
- 影響: テンポ同期、トランスポート停止、レイテンシ補償、テール処理ができない。DAW 的な利用には不足する。
- 対応案: JACK transport を `Host.TimeInfo` / VST3 `ProcessContext` / CLAP transport に変換する。レイテンシを JACK のポート遅延としてホストへ報告する。

#### X-08 X11 の `PollForEvent` エラーで無限ループになる（Medium）

- 根拠: `gui/x11/vst2.go`、`gui/x11/vst3.go`、`gui/x11/clap.go` の `pumpEvents` は、`PollForEvent` がエラーを返すと `continue` で同じループを回り続ける。
- 内容: X11 接続が切れた場合にメインスレッドがビジー状態になる。
- 影響: JACK クライアントが CPU を 100% 使用し、GUI も終了できなくなる。
- 対応案: 同じエラーが連続したら `return true`（エディタ終了）にする。少なくとも `xgb.Err` の種別を見て致命的エラーを区別する。

#### X-09 形式ごとのホスト処理が並置され、共通抽象化がない（Low / Medium）

- 根拠: `runtime/jack/vst2.go`、`runtime/jack/vst3.go`、`runtime/jack/clap.go` が `runVST*Client` をそれぞれ実装する。`runtime/pluginhost/inner_vst2.go` / `inner_vst3.go` / `inner_clap.go` も同様。
- 影響: バグ修正（メインスレッド、停止処理、イベント変換、バッファ管理）を 3 箇所に反映する必要がある。実際に `clapHosted` と JACK CLAP で `stop_processing` の実装が異なる。
- 対応案: `ProcessHost` のような最小インターフェースを定義し、形式固有の差分だけを実装する。少なくともエディタの X11 埋め込み・MIDI 変換・停止処理は共通化する。

#### X-10 同じユーティリティが複数パッケージに重複している（Low）

- 根拠（例）:
  - `midiMessageLength`: `runtime/jack/vst2_midi.go`、`runtime/pluginhost/inner_vst2.go`、`runtime/vst2plugin/util.go`
  - `versionNumber` / `fnv32` / `vst2Category` / `copyASCII`: `runtime/pluginhost/pluginhost.go` と `runtime/vst2plugin/util.go`
  - `config.go` / `state.go`: `runtime/vst2plugin` と `runtime/vst3plugin` がほぼ同一
  - `allocFloats`: `runtime/jack/clap.go` と `runtime/jack/vst3.go`
  - 形式判定: 3 箇所（X-01）
- 影響: 一方だけ修正される（`X-25` の category、`X-18` の sidecar など）。コード量とテスト対象が増える。
- 対応案: 共通パッケージ（例: `internal/midi`、`internal/wrapperstate`、`format/detect`）へ集約する。

#### X-11 デッドコード・未使用 API・未設定フラグが残っている（Low）

- 根拠（例）:
  - `runtime/pluginhost/pluginhost.go` の `OpenVST2` / `OpenVST3` / `OpenCLAP` はテスト以外で使われない。
  - `runtime/pluginhost/pluginhost.go` の `ProbeDescription` は呼び出し元がない。
  - `runtime/pluginhost/pluginhost.go` の `CopyASCII` は未使用。
  - `runtime/vst2plugin/util.go` の `versionNumber` / `vst2Category` は未使用。
  - `runtime/vst2plugin/hosted.go` の `openVST2Hosted` / `openVST3Hosted` / `openCLAPHosted` はテストのみ。
  - `runtime/vst3plugin/bridge.go` の `initialized` は設定されるが読まれない。
  - `runtime/vst3plugin/bridge.go` の `Bridge.Close` は `closed` を true にしないため、`closed` ガードが実質機能しない。
- 影響: 読者が実際の経路を誤解する。変更時にデッドコードも更新してしまい、さらに分裂する。
- 対応案: 未使用 API を削除するか、実際に使う経路へ統合する。`Bridge.Close` は `closed` を必ず設定する。

#### X-12 形式判定・パスの絶対化が形式ごとに不統一（Medium）

- 根拠:
  - `format/vst2/instance.go` の `Open` は `filepath.Abs` する。
  - `format/clap.Open` は絶対パスを `lib/clap` に渡す。`format/clap.Probe` は渡されたパスを `Info.Path` に保持する。
  - `format/vst3/instance.go` の `Open` は `lib/vst3.Open` へ委譲し、モジュール解決は絶対パスで行う。
  - `format/vst3/preflight.go` の `ModulePath` は `lib/vst3` の絶対パス解決へ委譲する（移行で VST3 側は修正済み）。
  - `lib/vst3/shim.cpp` は絶対パスをキーにモジュールキャッシュを持つ。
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
  - `runtime/vst2plugin/plugin.go` の `setChunk` は `decodeWrapperState` の `Config.Plugin` / `PluginID` をそのまま `openHosted` に渡す。
  - `runtime/vst3plugin/bridge.go` の `SetState` は `state.Config.Plugin` をそのまま再ロードに使う。
- 内容: state chunk は VST2 ホストや DAW のプロジェクトファイルに保存される。信頼できない state を読み込むと、任意の共有ライブラリを `dlopen` させられる。パスや ID の許可リスト、sidecar 設定との照合、ユーザー確認がない。
- 影響: state ファイルを介した任意コード実行経路になり得る。少なくとも「別のプラグインへ勝手に切り替わる」という予期しない動作になる。
- 対応案: state からのプラグイン切り替えを禁止する、または設定済みのパス / ID と一致する場合だけ許可する。切り替えを許す場合も明示的なユーザー操作を要求する。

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

#### X-17 ラッパーの VST3 / CLAP メインスレッド契約が守られていない（High）

- 根拠:
  - `format/clap` / `lib/clap` は `Open` などの呼び出し側に `runtime.LockOSThread` を要求している。`Probe` は内部で probe 全体を固定する。
  - `format/vst3/instance.go` は `Instance` の作成・破棄をメインスレッドに固定するよう要求している（内部は `lib/vst3.Instance`）。
  - `runtime/pluginhost/inner_clap.go` は `clap.Open` を呼ぶが `LockOSThread` しない。
  - `runtime/pluginhost/inner_vst3.go` は `vst3host.Open` を呼ぶが `LockOSThread` しない。
  - `runtime/vst2plugin` / `runtime/vst3plugin` はホストの cgo コールバックからこれらを呼ぶ。
  - `runtime/jack/clap.go` / `runtime/jack/vst3.go` は `LockOSThread` している。
- 内容: Go の goroutine は OS スレッドに固定されないため、`Open` 時とその後の `Activate` / `OnMainThread` / `Timer` / `Close` が別の OS スレッドで実行され得る。`clap_host_thread_check` は `pw_host_new` 時に記録した `pthread_self()` と比較するだけなので、プラグインから見ると「メインスレッドではない」状態になる。
- 影響: CLAP プラグインの `clap: host-misbehaving` / `plugin-misbehaving`、UI フリーズ、最悪はプラグイン内部の assert やクラッシュ。VST3 でもメインスレッド前提のプラグインが壊れ得る。
- 対応案: ラッパーのプラグインインスタンス生成から破棄までを 1 本の OS スレッドに固定する。少なくとも `pluginhost` の VST3/CLAP バックエンドで `runtime.LockOSThread` の所有権を明確にし、`Close` まで解除しない設計にする。ホストのメインスレッド OS スレッドで実行されることを保証できない場合は、専用の OS スレッドに処理をディスパッチする。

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
  - `runtime/pluginhost/inner_clap.go` の `EditorIdle` は `editorOpen` のときだけ `OnMainThread` / `FireTimers` を呼ぶ。`TakeRequests` は外側にあるが、`EditorIdle` 自体が VST2 の `effIdle` / VST3 の view tick からしか呼ばれない。
  - `runtime/pluginhost/inner_vst3.go` の `EditorIdle` は `TakeRestartFlags` を先に処理するが、`RunLoop` / resize は `editorOpen` のときだけ。
  - `runtime/vst3plugin/shim.cpp` の `View::tick` は `attached_` な view がある場合だけ `goVST3EditorIdle` を呼ぶ。
- 影響: エディタを開いていない内部 CLAP / VST3 の `request_restart` / `request_callback` / timer が遅延または失われる。特に `plugwith-vst3` は VST3 ホストに汎用 idle がなく、エディタなしでは処理されない。
- 対応案: 外側ホストの idle / timer とは独立したメインスレッドサービスを設け、エディタの有無に関係なく `OnMainThread` / `FireTimers` / `TakeRequests` / `TakeRestartFlags` を回す。

#### X-21 VST2 dispatch / VST3 Go export に panic recover がない（High）

- 根拠:
  - `runtime/vst2plugin/bridge.go` の `goVST2Dispatch` は `plugin.dispatch` をそのまま呼ぶ。`goVST2ProcessFloat` / `goVST2ProcessDouble` には `recover` があるが、dispatch にはない。`goVST2SetParameter` / `goVST2GetParameter` にもない。
  - `runtime/vst3plugin/bridge.go` の `goVST3*` export は、呼び出し全体を `recover` で囲んでいない。
- 影響: `unsafe` の境界チェック漏れや nil アクセスで Go の panic が cgo 境界を越えると、ホストプロセス全体が異常終了する。VST2 の process だけが保護されている状態は不統一。
- 対応案: cgo export の最上位で `recover` し、エラー値（0 / false）へ変換する。panic の詳細はログに残す。

#### X-22 モジュール・プラグインのライフサイクルが形式ごとに不統一（Low / Medium）

- 根拠:
  - VST3: `lib/vst3/shim.cpp` のモジュールキャッシュはプロセス終了まで保持。`runtime/pluginhost/inner_vst3.go` は `KeepModuleLoaded: true`。
  - CLAP: `lib/clap.Module.Close` / `Instance.Close` が `deinit` と `dlclose` を行う。インスタンスはモジュールとは別にライブラリ参照を所有するため、`format/clap.Open` はモジュールをすぐ閉じても安全。
  - VST2: `format/vst2/instance.go` は `Close` で `vst.Close`、`runtime/pluginhost/inner_vst2.go` も同様。
- 影響: VST3 は「終了まで保持」、CLAP/VST2 は「Close でアンロード」という非対称な運用になり、プラグインの補助スレッドによるクラッシュリスクが形式ごとに異なる。CLAP には `KeepAlive` 相当のオプションがない。
- 対応案: `Probe` / `Open` に共通の `KeepLoaded` / `KeepAlive` オプションを設け、形式ごとのデフォルトとリスクをドキュメント化する。

#### X-23 ビルド・CI・リポジトリ（Low / Medium）

- **B-01** `default.nix` の `checkPhase = "true";` により、`nix build` / `nix flake check` で Go テスト、c-shared ビルドテスト、ネイティブフィクスチャテストが実行されない。
- **B-02** `default.nix` の VST3 バンドルパスが `Contents/x86_64-linux` 固定。aarch64 などでビルドしても `format/vst3.ModulePath` が探す `Contents/aarch64-linux` と一致しない。`meta.platforms = lib.platforms.linux` と矛盾する。
- **B-03** `default.nix` は `version = "2026.12.0"`、`runtime/standalone/run.go` と `runtime/jack/run.go` は `Version = "0.1.0-dev"`。Nix では `-ldflags -X` を設定していないため、`plugwith version` とパッケージバージョンが一致しない。
- **B-04** `lib.cleanSource ./.` は `.gitignore` を尊重しない。作業ツリーの `carla.log`、`Ildaeil.log`、`Surge.log`、`.tmp-arion-docker-compose*.yaml`、`plugwith-vst3.vst3/`、`result` などが Nix ソースに入り得る。flake の git source では追跡ファイルだけが使われるが、`nix-build default.nix` のように直接評価すると未追跡ファイルも含まれ得る。
- **B-05** `.github/workflows/test.yml` の `paths` は `**/*.c`、`**/*.h`、`**/*.go`、`go.mod`、`go.sum` のみ。`.cpp`（`lib/vst3/shim.cpp`、`runtime/vst3plugin/shim.cpp`）や `default.nix`、`flake.nix`、ドキュメントが対象外。
- **B-06** CI は `go test -v ./...` のみ。`go vet`、`go test -race`、Nix ビルドを実行しない。
- **B-07** `.gitignore` は `/plugwith`、`*.so`、`*.vst`、`*.dll` のみ。ログ、`result`、`.tmp-arion-*`、`plugwith-vst3.vst3/`、`plugwith-vst2.so.conf` などが未追跡のまま残りやすい。
- **B-08** `flake.nix` の `description = "infolista";` がプロジェクト名・説明と一致しない。
- **B-09** `go.mod` が `go 1.26.11` とパッチバージョン固定。1.26.0〜1.26.10 の環境でビルドできない。CI の `setup-go` もこのバージョンに依存する。

#### X-24 テスト・検証ギャップ（Medium）

- **T-01**: `runtime/standalone` にはテストファイルがない。`reorderArgs`、`probePlugin` の timeout / 子プロセス失敗 / JSON 形状 / `decodeProbeResponses` の不明 format が未検証。
- **T-02**: `runtime/pluginhost` にはテストファイルがない。`detectFormat`、`ApplyConfig`、`VersionNumber`、`UniqueIDFor`、`selectVST3Info` / `selectCLAPInfo` の異常系が未検証。
- **T-03**: `runtime/jack` はポート計画・イベントスライス・クライアント名の単体テストのみ。実 JACK サーバを必要とする process / buffer / sample rate / shutdown の結合テストがない。
- **T-04**: `gui/x11` はサイズ計算程度のテストのみ。X11 接続、XEmbed、フォーカス、`PollForEvent` エラー、リサイズのテストがない。
- **T-05**: ラッパーのテストは VST2 / VST3 / CLAP の正常系が中心。X-18（sidecar + 環境変数）、X-15（state の ID/index）、V3-05（ロード失敗時の state 復元）、V2-10（time info）の回帰テストがない。
- **T-06**: `cmd/plugwith-vst2` / `cmd/plugwith-vst3` のテストは c-shared のシンボル存在確認のみ。実際の VST2 / VST3 ホストからのロード、state、editor、複数インスタンスは未検証。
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

### 3.2 VST2

#### 3.2.1 共通（`format/vst2`）

##### V2-01 VST2 の `dlerror` 解放バグを in-process ロードで踏み得る（High）

- 根拠:
  - `format/vst2/preflight.go` は上流 `pipelined.dev/audio/vst2` が `dlerror` の戻り値を `free` し、失敗時にプロセスが abort すると明記している。
  - 上流 `pipelined.dev/audio/vst2 v0.11.0` の `vst_linux.go` の `dlerror()` は実際に `C.dlerror()` の戻り値を `C.free` している。
  - `format/vst2/instance.go` は `Preflight` 後に上流ローダでロードする。
  - `runtime/jack/vst2.go` と `runtime/pluginhost/inner_vst2.go` は実ホストプロセス内でロードする。
- 内容: `Preflight` は ELF と `VSTPluginMain` を見るだけで、依存ライブラリの未解決シンボルやロード時エラーは防げない。`dlopen` / `dlsym` が失敗すると上流の `dlerror` 解放バグでヒープが壊れ、JACK クライアントや DAW のプロセスごと落ちる。
- 影響: 壊れた VST2 プラグイン 1 個でホスト全体が abort する。CLI は子プロセスで隔離しているが、JACK とラッパーは隔離されていない。
- 対応案: VST2 のロードも子プロセス化する、上流を修正する、または自前の `dlopen` ラッパで `dlerror` を扱わないローダへ置き換える。当面は `Preflight` で依存関係の検証を強化する。

##### V2-02 `Preflight` が任意のディレクトリを VST2 として許可する（High）

- 根拠: `format/vst2/preflight.go` は `st.IsDir()` なら `return nil` を返す。`runtime/jack/run.go` と `runtime/pluginhost/pluginhost.go` の `detectFormat` は、拡張子のないパスで VST2 を最初に確認する。
- 内容: 任意のディレクトリが VST2 と判定され、`vst2.Open` が `dlopen` を試みる。失敗すると V2-01 の `dlerror` バグで abort し得る。standalone は `LooksLikeVST3` が任意のディレクトリを VST3 とするため、挙動が異なる（X-01）。
- 影響: `plugwith-jack-client /tmp` のような指定でプロセスが落ちる。ラッパーの設定ミスでも同じ経路に入る。
- 対応案: ディレクトリは macOS の `.vst` バンドルなど、形式固有の構造を持つ場合だけ許可する。Linux ではディレクトリを VST2 として許可しない。

##### V2-03 `AEffect` の unsafe ミラーは 64 ビット環境専用（Medium）

- 根拠: `format/vst2/effect.go` は `unsafe.Sizeof(uintptr(0)) != unsafe.Sizeof(int64(0))` なら `nil, false` を返す。マジック値 `VstP` が一致しない場合も読まない。
- 影響: 32 ビット環境では `HeaderAvailable = false` となり、入出力数・Unique ID・バージョンが「不明」になる。JACK の `makeVST2PortPlan` は `HeaderAvailable` が false だと起動エラーになる。
- 対応案: 上流が `AEffect` を公開するよう働きかける、32 ビット用のレイアウトを追加する、または 64 ビットのみサポートと明記する。

##### V2-04 上流の `Plugin.Close` リークと `effEditTop` の数値依存（Low）

- 根拠:
  - 上流 `pipelined.dev/audio/vst2 v0.11.0` の `host_callback.go` の `Plugin.Close` は `delete(callbacks.mapping, unsafe.Pointer(p))` を使うが、登録キーは `*C.CPlugin`（`p.p`）であるため、エントリが残る。
  - `effEditTop` は上流で未 export のため、`gui/x11/vst2.go` が `PlugEditIdle + 1` の数値で定義している。
- 影響: プラグインのロード・アンロードを繰り返すとコールバックマップがリークする。上流の opcode 値が変わるとエディタが壊れる。
- 対応案: 上流修正を追跡する、または自前の VST2 シムで Close / effEditTop を扱う。

#### 3.2.2 スタンドアロン CLI

VST2 の `info` と `scan` は 3 形式の中で最も成熟している。VST2 固有の新規欠陥は確認できないが、次の横断課題の影響を受ける。

- **X-01**: standalone は任意のディレクトリを VST3 と判定するため、VST2 のディレクトリバンドルを扱えない。
- **X-02**: probe のタイムアウトが孫プロセス / fd 3 で破れる。
- **X-04**: エラー件数、空行、`-short`、JSON 形状。
- **X-05**: `scan` の存在しないディレクトリ。
- **V2-03**: 32 ビット環境では `HeaderAvailable = false` となり、入出力数・Unique ID が「不明」になる。
- V2-01 の `dlerror` abort は子プロセス内で起きるため、CLI 本体は落ちない。ただし子プロセスの異常終了は `probe process failed` としてしか見えない。

#### 3.2.3 JACK クライアント

##### V2-05 JACK の VST2 ホストが `ProcessLevel` を realtime のまま固定する（Medium）

- 根拠: `runtime/jack/vst2.go` の `start` で `r.host.ProcessLevel = vst2.ProcessLevelRealtime` を設定し、その後 `ProcessLevelUser` に戻さない。`process` の前後でも切り替えない。
- 影響: プラグインが GUI や idle から `audioMasterGetCurrentProcessLevel` を問い合わせても「リアルタイム処理中」と誤認する。プラグインによっては realtime 専用の処理を idle 中に行い、クラッシュや誤動作の原因になる。
- 対応案: process callback の前後で realtime / user を切り替える。`runtime/pluginhost/inner_vst2.go` の `processFloatInner` は `defer` で戻しているので、同じ方式に揃える。

##### V2-06 VST2 エディタと audio thread のスレッド安全性をホストが保証していない（Medium）

- 根拠:
  - `gui/x11/vst2.go` の `VST2Editor.run` はエディタ専用 goroutine で `Dispatch` を呼ぶ。
  - `format/vst2/instance.go` / `format/vst2/host.go` の `Instance` に排他はなく、GUI と audio の同時呼び出しを制御しない。
  - `runtime/jack/vst2.go` の `process` は audio thread から同じ plugin を呼ぶ。
- 影響: VST2 のスレッドモデルに依存する。GUI と process の同時呼び出しを許さないプラグインでクラッシュ・状態破壊が起き得る。
- 対応案: 少なくとも GUI と process の同時呼び出しを避けるロックを `format/vst2.Instance` に持たせる。ただしリアルタイム性とのトレードオフを明記する。GUI 側の Dispatch を audio thread と同じ mutex で直列化する方法もある。

##### V2-05 / V2-06 以外の JACK 課題

- **X-06**: audio thread 内のバッファ再確保、ログ、mutex。
- **X-07**: `Host.TimeInfo` がなく、テンポ同期・トランスポート・レイテンシ補償がない。
- **X-08**: VST2 エディタの `PollForEvent` 無限ループ。
- **X-01 / V2-01 / V2-02**: 形式判定と `dlerror` abort。
- **X-22**: VST2 は Close でアンロードする。VST3 の「終了まで保持」と方針が異なる。

#### 3.2.4 VST2 ラッパー（`plugwith-vst2`）

##### V2-07 state / 設定変更が表示名に反映されない（Medium）

- 根拠: `runtime/vst2plugin/plugin.go` の `setChunk` は `p.cfg.Name` / `Vendor` / `Product` を書き換えるが、`needReload` でない場合は `p.name` / `p.vendor` / `p.product` を再計算しない。
- 影響: state で名前を変更しても、VST2 ホストに表示される名前は古いまま。state と表示の不整合。
- 対応案: 設定変更後に `refreshIdentity` と `writeEffect` を呼ぶ。ただしホストへの `audioMasterUpdateDisplay` / `IOChanged` の扱いを決める。

##### V2-08 内部 VST2 の editor 操作の失敗が無視される（Medium）

- 根拠:
  - `runtime/pluginhost/inner_vst2.go` の `OpenEditor` / `CloseEditor` / `EditorIdle` は `Dispatch` の戻り値を無視する。`OpenEditor` は常に `nil` を返す。
  - `SetChunk` は `Dispatch` の結果を使わず、常に `nil` を返す。VST2 の `effSetChunk` は成功時も 0 を返すことが多く、戻り値だけでは失敗を検知できない。
- 影響: 内部 VST2 プラグインが editor を開けなくても、ラッパーは VST2/VST3 ホストに成功を返す。state の復元失敗も成功扱いになる。
- 対応案: `effEditOpen` の戻り値（0/1）を確認し、失敗を呼び出し元へ返す。state は `effSetChunk` の戻り値に依存せず、復元後のパラメータ・chunk の読み戻しで検証する。

##### V2-09 `ParamDisplayAt` が値を無視する（Medium）

- 根拠: `runtime/pluginhost/inner_vst2.go` の `ParamDisplayAt(index, value)` は `ParamDisplay(index)` に委譲し、渡された値を捨てる。
- 影響: `plugwith-vst3` が内部 VST2 プラグインをラップした場合、VST3 ホストの `getParamStringByValue` が「現在値の表示」を返す。オートメーション値の表示が不正になる。
- 対応案: VST2 には任意値の表示 API がないため、一時的に `SetParamValue` して `ParamValueName` を取得し、元に戻す。負荷や副作用を許容できない場合は「現在値のみ対応」と明示する。

##### V2-10 内部 VST2 に time info を「あり」と答えるが、`Bridge` は TimeInfo を提供しない（Medium）

- 根拠:
  - `runtime/pluginhost/inner_vst2.go` は `TimeInfoFunc` を常に設定する（`callbacks.TimeInfo == nil` なら nil を返す）。
  - `format/vst2/host.go` は `TimeInfoFunc != nil` なら `sendVstTimeInfo` に 1 を返す。
  - `runtime/vst3plugin/bridge.go` の `Bridge.callbacks` に `TimeInfo` がない。
  - `runtime/vst2plugin/plugin.go` は外側 VST2 ホストの time info 対応を確認せず、`receiveVstTimeInfo` に常に 1 を返す。
- 影響: `plugwith-vst3` が内部 VST2 プラグインをホストする場合、内部プラグインは time info が利用可能と判断するが、実際には常に NULL を受け取る。テンポ同期やトランスポート表示が壊れる。`plugwith-vst2` でも外側ホストが time info を提供しない場合に同じ虚偽の回答になる。
- 対応案: `Bridge.callbacks` に `TimeInfo` を追加するか、外側ホストが time info を提供しない場合は `TimeInfoFunc` を設定しない（`sendVstTimeInfo` を 0 にする）。

##### V2-12 VST2 ラッパーの `Resume` 失敗が外側ホストへ伝わらない（Medium）

- 根拠: `runtime/vst2plugin/plugin.go` の `resumeLocked` は失敗をログして `p.active` を false のままにし、`dispatch(opMainsChanged)` は 0 を返す。
- 影響: 外側 VST2 ホストはプラグインが active になったと判断するが、実際には process が早期 return して無音になる。原因がホストから見えない。内部が VST3 / CLAP の場合に `Resume` が失敗し得る。内部 VST2 の `Resume` は上流 API がエラーを返さないため、この経路では検知できない。
- 対応案: `opMainsChanged` の戻り値だけに頼らず、`p.active` が false の間は process で無音を返す理由をログに残す。可能なら `audioMasterIOChanged` などのホスト通知で状態を伝える。

##### その他の VST2 ラッパー課題

- **X-14 / X-15 / X-16**: state の任意パス、ID/index、前方互換性。
- **V2-01**: 内部 VST2 の in-process ロード abort。
- **X-18**: sidecar と環境変数のマージ。
- **X-21**: VST2 dispatch の panic。
- **X-25 / X-26**: カテゴリ不明、`HasEditor`。

#### 3.2.5 VST3 ラッパー（`plugwith-vst3`）

##### V2-11 VST3 ラッパーのパラメータ編集キューを audio と UI が奪い合う（High）

- 根拠:
  - `runtime/vst3plugin/bridge.go` の `callbacks` は内部プラグインの `Automate` / `BeginEdit` / `EndEdit` / `UpdateDisplay` を 1 本の `edits` キューへ入れる。
  - `takeEdit` は先頭から 1 件ずつ取り出し、残りを毎回 `copy` する。
  - `runtime/vst3plugin/shim.cpp` の `Component::process` 側の `flushParameterEdits` がキューを消費するが、`kind != 1` は捨てる。
  - `Controller::flushEdits` 側も同じキューを消費する。
- 内容: component と controller が `IConnectionPoint` で接続されている場合、audio スレッドの `process` と GUI スレッドの `flushEdits` が同じキューを競合して取り出す。`process` 側が先に取ると `beginEdit` / `endEdit` / `updateDisplay` が捨てられ、`performEdit` が output parameter changes として出るか、GUI 側の `performEdit` として出るかがタイミング次第になる。
- 影響: オートメーションのジェスチャー境界が失われる。ホストに通知されるパラメータ変更の経路が不安定になる。パラメータ変更の順序が保証されない。`takeEdit` の O(n²) コピーも編集が多い場合に audio スレッドを圧迫する。
- 対応案: 編集イベントを発生源（component 用 / controller 用）と用途別に分ける。少なくとも `beginEdit` / `endEdit` は捨てず、どちらか一方の消費者に固定する。リングバッファで O(1) 取り出しにする。

##### その他の VST3 ラッパー課題

- **X-14 / X-15 / X-16**: state。
- **V2-01**: 内部 VST2 の in-process ロード abort。
- **X-18**: sidecar。
- **V2-08 / V2-09 / V2-10**: 内部 VST2 の editor / SetChunk / ParamDisplayAt / time info。
- **X-21**: VST2 dispatch / VST3 export の panic。
- **X-25 / X-26**: カテゴリ不明、`HasEditor`。
- **X-19 / X-20**: 内部 VST3 / CLAP のエディタ埋め込みと main-thread 要求。VST2 内部には適用されない。

### 3.3 VST3

#### 3.3.1 共通（`format/vst3`）

##### V3-01 `HasEditor` が「コントローラがある」だけで true になる（Medium）

- 根拠:
  - `lib/vst3/shim.cpp` の `hasEditor()` は `controller_ != nullptr` を返す。
  - `format/vst3/gui.go` の `Instance.HasEditor` は `lib/vst3.Instance.HasEditor` へ委譲する。
  - `runtime/pluginhost/inner_vst3.go` の `HasEditor` もその値を公開する。
  - `runtime/vst2plugin/plugin.go` は VST2 の `PluginHasEditor` フラグに反映する。
- 内容: `IEditController` は存在しても `createView("editor")` が X11 view を返さないプラグインがある。`Probe` は常に false だが、`Open` 後は true になるため、`-gui` の事前チェックや VST2 ホストの editor フラグが実態とずれる。
- 影響: `-gui` を付けると起動後に「editor がない」エラーになる。VST2 ホストが `effEditOpen` を呼んで失敗する。
- 対応案: `createView` を実際に試すか、少なくとも `isPlatformTypeSupported` 相当の判定をキャッシュする。失敗時に `HasEditor` を false に戻す。

##### V3-02 `ModulePath` がアーキテクチャ・補助ライブラリを誤選択し得る（Medium）

- 根拠: `lib/vst3/preflight.go` の `ModulePath` は、現在のアーキテクチャの `Contents/<machine>-linux` を優先し、その後 `Contents/*-linux/<stem>.so` と `Contents/*-linux/*.so` を glob する。
- 影響: マルチアーキテクチャのバンドルでは別アーキテクチャの `.so` を選び得る。バンドル内に helper の `.so` があると、それを VST3 モジュールとしてロードしようとする。
- 対応案: 現在の `GOARCH` に対応する `Contents/<machine>-linux` だけを候補にし、stem が一致する `.so` を優先する。候補が複数ある場合はエラーにする。

##### V3-03 ラッパーが内部プラグインのレイテンシ・テール・output parameter changes を伝えない（Medium）

- 根拠:
  - `runtime/vst3plugin/shim.cpp` の `getLatencySamples()` は常に 0、`getTailSamples()` は常に `kNoTail`。
  - `lib/vst3/shim.cpp` は `outputChanges_` をプラグインに渡すが、`format/vst3` は `process` 後にそれを読んでいない（`lib/vst3` には `OutputParameterChanges` がある）。
  - `runtime/pluginhost/pluginhost.go` の `Hosted` インターフェースに latency / tail がない。
- 影響: VST3 ホスト側の遅延補償・テール処理ができない。プラグインが `outputParameterChanges` で返す変更（内部オートメーションなど）が失われる。
- 対応案: `Hosted` に latency / tail を追加し、`format/vst3` / `format/clap` から取得する。`outputChanges_` を読み取って VST3 ホストへ返す。VST2 ラッパーの `effGetTailSize` も同様に内部値へ対応させる。

##### V3-04 再 activate 失敗後に無音のまま復帰しない（Medium）

- 根拠:
  - `runtime/jack/vst3.go` の `reactivate` は、新しいレートで `Activate` に失敗し、変更前のレートへの復帰も失敗すると `active=false` のままログだけ出す。
  - `runtime/pluginhost/inner_vst3.go` の `reconfigureLocked` / `EditorIdle` も、再 activate 失敗をログするだけ。
- 影響: JACK は process callback を呼び続けるが、プラグインは inactive のため無音またはエラーになる。ユーザーには原因が分からない。
- 対応案: 再 activate 失敗を致命的状態として扱い、JACK クライアントを停止するか、UI / ログで明示する。変更前のレート復帰に失敗した場合は処理を再開しない。

#### 3.3.2 スタンドアロン CLI

- **X-03**: `scan` の VST3 対応がない。明示 VST3 パスは結果にもエラーにもならない。
- **X-04**: JSON / エラー件数 / `-short`。
- **X-12**: `Probe` / `Open` のパス正規化。
- **V3-01**: `info` の `Editor:` は probe では常に `no`。`Open` 後の `HasEditor` は controller の有無で `yes` になる。README / 出力の説明を統一する。
- VST3 モジュールをプロセス終了まで保持する設計（X-22）は、CLI の probe 子プロセスでは意図的なクラッシュ回避策。`KeepModuleLoaded` / `KeepProbeAlive` の意味をドキュメント化する。

#### 3.3.3 JACK クライアント

- **V3-01**: `-gui` の事前チェックが `Info.HasEditor`（controller の有無）で、`CreateView` の成功を保証しない。
- **V3-04**: 再 activate 失敗後の無音。
- **X-06**: `processBlock` のスライス割り当て、`lib/vst3.ProcessFloat` / `ProcessDouble` の `C.malloc`、ログ。
- **X-07**: `updateContext` の固定テンポ / 4/4、JACK transport の不在、レイテンシ補償の不在。
- **X-08**: VST3 エディタの `PollForEvent` 無限ループ。
- **X-12**: モジュールパスの正規化とキャッシュキー。
- **X-22**: モジュールを終了まで保持する。JACK クライアントの終了時にも `dlclose` しない。
- **X-06 / X-07** の影響で、VST3 の `IRunLoop` や `ProcessContext` を必要とするプラグインは制約を受ける。

#### 3.3.4 VST2 ラッパー（`plugwith-vst2`）

- **V3-01**: 内部 VST3 の `HasEditor` が controller の有無で true になり、VST2 ホストの `PluginHasEditor` が実態とずれる。
- **V3-03**: 内部 VST3 のレイテンシ・テールが VST2 ホストへ伝わらない。`effGetTailSize` は 0。
- **X-14 / X-15 / X-16**: state。
- **X-17**: 内部 VST3 のメインスレッド固定。
- **X-18**: sidecar。
- **X-19**: 内部 VST3 エディタの XEmbed。
- **X-20**: エディタなしの restart / run loop。
- **X-21**: VST3 export の panic。
- **X-25 / X-26**: カテゴリ不明、`HasEditor`。
- **X-22**: VST3 モジュールの保持方針。

#### 3.3.5 VST3 ラッパー（`plugwith-vst3`）

- **V3-01**: 内部 VST3 の `HasEditor`。
- **V3-03**: 内部 VST3 のレイテンシ・テール・output parameter changes。
- **V3-05**: `SetState` が内部プラグインのロード失敗をパススルーで隠す。
  - 根拠: `runtime/vst3plugin/bridge.go` の `ensureHostLocked` はロード失敗時に `NewNull` を設定してエラーを返さない。`SetState` は設定変更後に `b.host = nil` として `ensureHostLocked()` を呼び、その後 true を返す。
  - 影響: state が要求した内部プラグインのロードに失敗しても、VST3 ホストには state 復元成功と見える。実際は 2 in / 2 out のパススルーで動作し、音が変わらない。
  - 対応案: `SetState` では `NewNull` へのフォールバックを禁止し、ロードエラーを false として返す。初回ロードのフォールバックと state 復元を分離する。
- **X-14 / X-15 / X-16**: state。
- **X-17**: 内部 VST3 のメインスレッド固定。
- **X-18**: sidecar。
- **X-19**: 内部 VST3 エディタの XEmbed。
- **X-20**: エディタなしの restart / run loop。
- **X-21**: VST3 export の panic。
- **X-25 / X-26**: カテゴリ不明、`HasEditor`。
- **X-22**: VST3 モジュールの保持方針。

### 3.4 CLAP

#### 3.4.1 共通（`lib/clap` / `format/clap`）

##### CL-01 descriptor / port_type の NULL チェックがない（High）

- 根拠:
  - `lib/clap/module.go` の `describeDescriptor` は `id`、`name`、`vendor`、`url`、`manual_url`、`support_url`、`version`、`description` を `C.GoString` で読む。必須の id / name が空の descriptor はスキップする。
  - `lib/clap/instance.go` の `readAudioPortsLocked` は `info.port_type` を `C.GoString` で読む。
- 内容: CLAP の descriptor は任意の文字列ポインタを返せる。NULL が返ると `C.GoString(nil)` で不正メモリアクセスになる。`describe` の必須フィールド検証は `C.GoString` の後なので遅い。
- 影響: 不正な CLAP プラグインでラッパー / ホストがクラッシュする。standalone は子プロセスで隔離できるが、ラッパーは隔離されない。
- 対応案: C シムまたは Go 側で NULL チェック付きの文字列変換ヘルパを使い、必須フィールドが NULL なら descriptor を無効として扱う。`port_type` も NULL を許容する。

##### CL-02 `format/clap.OpenOptions` の SampleRate / MinFrames / MaxFrames は Activate 引数で上書きされる（Low）

- 根拠: `format/clap.Open` は値に既定値を入れて `lib/clap.OpenOptions` へ渡すが、実際の有効値は `Activate(sampleRate, minFrames, maxFrames)` の引数で決まる。`SampleRate()` は Open 直後だけ OpenOptions の値を返す。
- 影響: API 利用者が `OpenOptions` で activate 設定を指定できると誤解する。`runtime/pluginhost/inner_clap.go` も `SampleRate` / `MaxFrames` を渡しているが、実際は `Activate` で別の値を使う。
- 対応案: フィールドを削除するか、`Open` 内で activate まで行う設計に統一する。少なくともドキュメントを修正する。

##### CL-03 process status / イベント数 / note dialect の扱いが不完全（Medium）

- 根拠:
  - `lib/clap/instance.go` の `processLocked` は `CLAP_PROCESS_ERROR` 以外の status を区別せず、`CONTINUE_IF_NOT_QUIET` / `SLEEP` でも残りブロックを処理する。`format/clap.Process` は status を int32 で返すだけ。
  - 入出力イベントリストは `lib/clap.MaxEventsPerBlock`（4096 件）固定。`pushAll` は表現できないイベントをスキップし、最初のエラーを返す。
  - 入力は `clap_event_midi` 固定。
  - `runtime/pluginhost/inner_clap.go` と `runtime/jack/clap.go` は note-ports の dialect を見ずに MIDI を送る。
- 影響: `CLAP_NOTE_DIALECT_CLAP` しか受け付けないプラグインにノートが届かない。イベントが多いと無言で欠落する。tail / sleep 系の status を無視して余分な processing を行う。
- 対応案: note port の `supported_dialects` を見て `clap_event_note` に変換する経路を追加する。status ごとの処理を実装し、イベント上限を超えた場合はログまたはエラーにする。

##### CL-04 `format/clap.Info` の Open 後の能力情報（解決済み）

- `format/clap.Open` は `lib/clap.Instance.Info()` と `ParameterCount()` から `Inputs` / `Outputs` / `MIDIInputChannels` / `MIDIOutputChannels` / `NumParams` / `HasEditor` を埋める。`NumPrograms` は CLAP に対応概念がないため nil のまま。
- 影響: なし。`format/clap.Open` の `Info` だけで MIDI / パラメータ数を判断できる。`NumPrograms` は CLAP に対応概念がないため nil のまま。

#### 3.4.2 スタンドアロン CLI

##### CL-09 CLAP の `info` が descriptor のみで、拡張情報を表示しない（Medium）

- 根拠: `runtime/standalone/clap.go` の `probeCLAPInProcess` は `clap.ProbeWith` を呼ぶ。`format/clap.ProbeWith` は `lib/clap.Module` の descriptor だけを列挙し、プラグインインスタンスを作らない。
- 内容: そのため `Probe` の `Inputs` / `Outputs` / `MIDIInputChannels` / `NumParams` / `NumPrograms` は nil、`HasEditor` は false になる。`Open` 経路では `format/clap.Open` が能力情報を埋める。
- 影響: CLAP の `plugwith info` だけでは、音声ポート数・パラメータ数・MIDI・レイテンシ・state 対応を判断できない。
- 対応案: 子プロセス内で安全にインスタンスを作る opt-in の `ProbeInstance` を追加する、または `info` の出力に「descriptor のみ」と明示する。`scan` 対応（X-03）と合わせて設計する。

- **X-02**: probe のタイムアウト / ハング。
- **X-03**: `scan` の CLAP 対応がない。明示 `.clap` は `CLAP scanning is not implemented yet` エラー。
- **X-04**: JSON / エラー件数。
- **CL-01**: NULL descriptor でクラッシュしない。
- **X-12**: `Probe` のパス正規化。
- **X-22**: `Probe` は `dlclose` する。VST3 の「終了まで保持」と方針が異なる。

#### 3.4.3 JACK クライアント

##### CL-08 `-gui` の事前チェックが `HasGUI` だけで、X11 対応を確認しない（Low / Medium）

- 根拠: `runtime/jack/clap.go` の `runCLAPClient` は `cfg.gui && !inst.HasGUI()` だけを確認する。`format/clap.Instance.HasGUI` は `lib/clap.Instance.HasGUI`（`clap.gui` 拡張の有無）を返し、X11 API の対応は見ない。実際の `gui/x11/clap.go` の `CLAPEditor.start` は `GUISupported(clap.GUIApiX11, ...)` を確認し、非対応ならエラーを返す。
- 影響: `-gui` を付けた起動が、プラグインのロード・JACK 接続の後に「X11 GUI 非対応」で失敗する。事前に分かる失敗を遅らせている。
- 対応案: `-gui` の事前チェックで `GUISupported(clap.GUIApiX11, false)` または floating を確認する。`Info.HasEditor` の意味（X-26）も合わせて整理する。

##### CL-10 CLAP の再 activate 失敗後に処理を続ける（Medium）

- 根拠: `runtime/jack/clap.go` の `reactivate` は、`Activate` に失敗すると `paused=false` に戻して処理を続ける。`lib/clap.Instance` は `Deactivate` 後に `active=false` のまま。`runtime/pluginhost/inner_clap.go` の `reconfigureLocked` / `EditorIdle` も、再 activate 失敗をログするだけで `active=false` のままになる。
- 影響: JACK / ラッパーは process callback を呼び続けるが、プラグインは inactive のため `Process` がエラーを返すか無音になる。ログは `sizeWarning` で一度しか出ないため、原因が分かりにくい。
- 対応案: 再 activate 失敗を致命的状態として扱い、JACK クライアントを停止するか、UI / ログで明示する。変更前のレート復帰に失敗した場合は処理を再開しない。ラッパーでは外側ホストへ inactive を通知する方法も検討する。

- **CL-03**: 入力が `clap_event_midi` 固定で、note dialect 変換がない。`CLAP_NOTE_DIALECT_CLAP` のみのプラグインにノートが届かない。
- **X-06**: `clapInputs` / `clapOutputs` のスライス割り当て、イベント変換、ログ。
- **X-07**: transport / time info / レイテンシ補償がない。
- **X-08**: CLAP エディタの `PollForEvent` 無限ループ。
- **X-12**: `Open` は Abs するが、`Probe` は入力パスをそのまま保持する。
- **X-22**: `lib/clap.Instance` は `Close` で `deinit` / `dlclose` する。`format/clap.Open` はモジュールを先に閉じてもインスタンスを維持できる。

#### 3.4.4 VST2 ラッパー（`plugwith-vst2`）

##### CL-05 `clapHosted` が main thread からの `Suspend` で `stop_processing` を呼ばない（Medium）

- 根拠:
  - `runtime/pluginhost/inner_clap.go` の `Suspend` は `inst.Deactivate()` を呼ぶだけ。
  - `lib/clap/instance.go` の `deactivateLocked` は `pwclap_audio_thread_is_active()` が false のとき `stop_processing` を呼ばない。
- 影響: ラッパーが VST2/VST3 ホストの `setActive(false)` から停止した場合、CLAP プラグインは `stop_processing` を受け取らない。CLAP の仕様に反し、プラグインによっては次回 activate 時に状態が壊れる。
- 対応案: JACK ランタイムの `stopAudioProcessing` と同様に、audio thread に stop を要求して完了を待つ。またはラッパー側の audio スレッドで停止処理を実行する。

##### CL-06 CLAP GUI のホストコールバックが create 前・destroy 後を考慮していない（High）

- 根拠:
  - `runtime/pluginhost/inner_clap.go` の `CheckEditorSize` は `editorOpen` を見ずに `AdjustGUISize` を呼ぶ。
  - `lib/clap/gui.go` の `AdjustGUISize` は `clap_plugin_gui.adjust_size` を直接呼ぶ。GUI 未作成または floating では呼ばない。
  - `runtime/pluginhost/inner_clap.go` の `EditorIdle` は `closed` の `WasDestroyed=true` を `editorOpen=false` にせず、`hide` / `show` 要求も一部しか処理しない。
  - その後 `Close` / `CloseEditor` が destroy 済み GUI に対して `HideGUI` を呼び得る。
- 内容: CLAP の `can_resize` / `adjust_size` / `set_size` は `create()` 後だけ有効で、`closed(was_destroyed=true)` はホストが `destroy()` を呼ぶ必要がある。現在のラッパーは外側 VST3 ホストの `checkSizeConstraint` などから create 前に `adjust_size` を呼び得る。
- 影響: `clap: host-misbehaving`、プラグインによっては assert / クラッシュ。GUI を閉じた後の再表示や destroy で不正な状態遷移になる。
- 対応案: `editorOpen` を単一の状態機械にし、`create` 前のサイズ問い合わせはキャッシュ値だけ返す。`closed` の `was_destroyed` に応じて destroy / 非表示を正しく分岐する。`hide` / `show` 要求を外側ホストのウィンドウ操作へ反映する。

##### CL-07 CLAP の `ParamInfo.Module` をパラメータの単位として扱っている（Low）

- 根拠: `runtime/pluginhost/inner_clap.go` は `clap_param_info.module` を `ParamInfo.Unit` に代入し、`ParamLabel` でも `info.Module` を返す。
- 影響: VST2/VST3 ホストに表示されるパラメータの単位がモジュール名になる。`value_to_text` の表示と組み合わせると不自然な表示になる。
- 対応案: `Unit` は `value_to_text` から取得するか空にする。モジュール名は別フィールドとして保持する。

##### CL-05 / CL-06 / CL-07 以外の VST2 ラッパー課題

- **X-14 / X-15 / X-16**: state。
- **X-17**: 内部 CLAP のメインスレッド固定。
- **X-18**: sidecar。
- **X-19**: 内部 CLAP エディタの XEmbed。
- **X-20**: エディタなしの main-thread 要求 / timer。
- **X-21**: CLAP export の panic。
- **X-25 / X-26**: カテゴリ不明、`HasEditor`。
- **CL-01 / CL-03 / CL-04**: NULL、note dialect、Info。
- **X-22**: CLAP のアンロード方針。

#### 3.4.5 VST3 ラッパー（`plugwith-vst3`）

- **CL-05**: `Suspend` の `stop_processing`。
- **CL-06**: GUI ライフサイクル。
- **CL-07**: parameter module を Unit にしない。
- **X-14 / X-15 / X-16**: state。
- **X-17**: 内部 CLAP のメインスレッド固定。
- **X-18**: sidecar。
- **X-19**: 内部 CLAP エディタの XEmbed。
- **X-20**: エディタなしの main-thread 要求 / timer。
- **X-21**: CLAP export の panic。
- **X-25 / X-26**: カテゴリ不明、`HasEditor`。
- **CL-01 / CL-03 / CL-04**: NULL、note dialect、Info。
- **X-22**: CLAP のアンロード方針。

### 3.5 ドキュメント

#### DOC-01 / DOC-02 README の既知の制限と state / パラメータ記述

- `README.md` の「既知の制限」は `plugwith` / `plugwith-jack-client` / ラッパーのどこを指すかが曖昧。
- 「CLAP の state、パラメータ、レイテンシには未対応」と、`format/clap` にパラメータ参照 / `QueueParameter` があることが読み手に矛盾して見える。正確には「CLI / JACK の UI、state 永続化、レイテンシ補償が未対応」。
- VST3 の state 保存とホスト側からの明示的なパラメータ設定は、`format/vst3` には `SetParameterValue` があるが、CLI / JACK から使う経路がない。README の記述は CLI / JACK 経路を指すと明記する。
- VST3 の `Editor:` は probe では常に `no`。`Open` 後は controller の有無で `yes` になる。CLAP の `HasEditor` は X11 API 対応を意味しない。

#### DOC-03 / DOC-04 README の今後の予定と scan 制限

- 「今後の予定」には、既に実装済みの VST3 のパラメータ収集などと未実装の項目が混在している。
- `README.md` の scan 制限は VST2 のみであることは正しいが、`runScan` の VST3 明示パスが「結果もエラーも出さない」こと、CLAP の明示 `.clap` がエラーになることを書いていない。
- `plugwith paths` が VST2 の既定パスのみを表示することも明記する。

#### DOC-05 「1 つの共有ライブラリにつき 1 つの内部プラグイン」

- 同じ設定で複数インスタンスを作れることと混同しやすい。正確には「1 つの `.so` は 1 つの内部プラグイン設定を持つ。同じ設定で複数インスタンスは作れる。異なる内部プラグインを使うには別名の `.so` が必要」。

#### DOC-06 CLAP の現状

- README と利用者向け文書に、CLAP の `info` が descriptor のみであること、`scan` が未対応であること、state / latency / プリセットが未実装であることを明記する。
- JACK の CLAP 音声処理と GUI は対応済みであること、macOS バンドルは非対応で Windows は未検証であることも書く。
- `format/clap.Open` は audio-ports / params を収集するが、CLI の `info` は `Probe`（descriptor のみ）を使うため `unknown` になる。実装漏れではなく現在のスコープであることを説明する。

#### DOC-07 ライセンス

- `README.md` のライセンス節は同梱ヘッダの MIT には触れるが、プロジェクト本体の `UNLICENSE`（パブリックドメイン）を明示していない。
- `default.nix` の `meta.license` もない。`UNLICENSE` と同梱ヘッダの MIT を区別して書く。

#### DOC-08 ドキュメントの重複整理

- README / 利用者向け文書には、同じ制約やサポート範囲が複数箇所に重複している。本書を基準に整理し、古い記述や実装と一致しない記述を残さない。
- 特に CLAP の state / パラメータ / レイテンシ、VST3 の `Editor:`、ラッパーの state の説明は、実装の現在の挙動に合わせる。

#### DOC-09 `HasEditor` の説明

- VST3 の `HasEditor` は「edit controller がある」と「X11 view を作れる」が混ざっている。CLAP の `HasEditor` は拡張の有無で、X11 対応ではない。README / `info` の説明をこの区別に合わせる。

## 4. 実装順序の提案

1. **安全性・ハングの解消**
   - X-02（probe timeout）
   - X-14（state の任意パス）
   - V2-01 / V2-02（VST2 の `dlerror` abort とディレクトリ誤判定）
   - X-17（ラッパーのメインスレッド固定）
2. **オートメーション / GUI の破綻修正**
   - V2-11（VST3 ラッパーの編集キュー）
   - CL-05 / CL-06（CLAP の停止処理と GUI ライフサイクル）
   - V3-01 / X-26（`HasEditor`）
3. **形式判定・scan・設定・state の整合性**
   - X-01 / X-03 / X-04 / X-05 / X-12 / X-13 / X-15 / X-16 / X-18
   - V3-02（ModulePath）
   - V3-05（SetState のロード失敗）
4. **リアルタイム性・トランスポート**
   - X-06 / X-07
   - V2-05（ProcessLevel）
   - V2-06（VST2 の GUI / audio 排他）
5. **GUI の残り**
   - X-08（PollForEvent）
   - X-19（ラッパーの XEmbed）
   - X-20（エディタなしの main-thread サービス）
   - CL-07（parameter module）
   - V3-03（レイテンシ / テール / output parameter changes）
6. **ビルド・CI・テスト**
   - X-23（B-01〜B-09）
   - X-24（T-01〜T-08）
7. **ドキュメント・デッドコード**
   - DOC-01〜DOC-09
   - X-09 / X-10 / X-11

## 5. 参照ファイル

- 実行時:
  - `cmd/plugwith/main.go`, `cmd/plugwith-jack-client/main.go`, `cmd/plugwith-vst2/main.go`, `cmd/plugwith-vst3/main.go`
  - `runtime/standalone/*.go`
  - `runtime/jack/*.go`
  - `runtime/pluginhost/*.go`
  - `runtime/vst2plugin/*`, `runtime/vst3plugin/*`
  - `gui/x11/*.go`
- フォーマット:
  - `format/clap/*.go`, `lib/clap/*.go`, `lib/clap/shim.c`
  - `format/vst2/*.go`
  - `format/vst3/*.go`, `lib/vst3/*.go`, `lib/vst3/shim.cpp`
  - `lib/clap/include`, `lib/vst3/include`
- ビルド・CI:
  - `default.nix`, `flake.nix`, `.github/workflows/test.yml`, `.gitignore`, `go.mod`
- ドキュメント:
  - `README.md`, `docs/current-tasks.md`
