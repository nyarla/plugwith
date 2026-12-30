# plugwith / pwnet 機能仕様と実装状況

- 対象: ローカル実行形態の plugwith と、ネットワーク実行形態の pwnet
- 判定基準: 現行リポジトリのコードとテスト、`README.md`、`docs/network/spec.md`、
  `docs/network/draft.md`、`docs/network/runbook.md`
- プラットフォーム: 本リポジトリで検証済みなのは Linux ネイティブのみ

本書は `docs/network/` の仕様・試案・実行手順に散在する機能情報を、
「現在の仕様」「将来的に実装する機能」「非目標」の軸で整理し直したものである。

pwnet は NET-001〜NET-018 の PoC 実装まで完了しているが、PoC の非目標を
そのまま「予定なし」とはみなさない。`docs/network/draft.md` の実装フェーズ
0〜6 と `docs/network/spec.md` の PoC 後要望を最終的な機能実装のゴールとし、
現行コードとの差分で「実装済み」「未実装」「予定なし」を判定する。

| 区分 | 意味 |
| --- | --- |
| 実装済み | 現行コードに実装があり、Linux 上で単体テスト・結合テストにより確認されている |
| 未実装 | 最終ゴールに含まれるが、現行コードに未実装または未検証のもの |
| 予定なし | `docs/network/spec.md` / `docs/network/draft.md` の v1 非目標、または現行の実装ゴールに含めないもの |

---

## 1. plugwith（ローカル実行形態）

### 1.1 共通基盤

plugwith は 4 つの実行形態を持つ。

| 実行形態 | 役割 | 主な実装 |
| --- | --- | --- |
| `plugwith` | プラグイン情報の表示・走査・既定パス表示 | `runtime/standalone` |
| `plugwith-jack-client` | プラグインを JACK クライアントとして実行 | `runtime/jack` |
| `plugwith-vst2` | VST2 ホストから読み込むラッパープラグイン | `runtime/vst2plugin` |
| `plugwith-vst3` | VST3 ホストから読み込むラッパープラグイン | `runtime/vst3plugin` |

共通部分として次を実装している。

- **形式判定**: `format.Detect` が `.clap` / `.vst3` 拡張子、VST3 バンドル、
  共有ライブラリのエントリポイントから VST2 / VST3 / CLAP を判定する。
  standalone / JACK / ラッパーの内部ロードは同じ判定を使う。
- **探索**: `format.DiscoverPlugins` がディレクトリと明示パスの候補を集める。
  `.vst3` バンドルは 1 プラグインとして扱い、内部の `.so` を二重に列挙しない。
- **形式非依存の内部ホスト抽象**: `runtime/pluginhost.Hosted` が内部 VST2 /
  VST3 / CLAP の読み込み・パラメータ・state・処理・エディタ・latency / tail・
  transport を共通操作として提供する。ラッパーと `pwnet-plugin-host` は
  この抽象を使う。
- **メインスレッド規律とオーディオスレッド分離**: `runtime/pluginhost` は
  `runtime.LockOSThread` したプロセス共有メインスレッドを持ち、非オーディオ
  操作をディスパッチする。オーディオ処理は呼び出し元のオーディオスレッドで
  実行し、メインスレッドを待たない。
- **X11 GUI**: `gui/x11` が VST2 / VST3 / CLAP の X11 ウィンドウ、XEmbed、
  フォーカス移動、VST3 の Linux `IRunLoop`、CLAP の GUI タイマーを扱う。
- **ロギング**: `logging` が `debug` / `info` / `warn` / `error` の 4 段階と
  標準出力・ファイル追記、環境変数・CLI フラグによる設定を提供する。
  `plugwith-jack-client`、`plugwith-vst2`、`plugwith-vst3` が利用する。
- **同梱ヘッダ**: VST3 / CLAP のヘッダを同梱し、外部 SDK への依存を持たない。

### 1.2 実行形態ごとの現状の仕様

#### `plugwith`（スタンドアロン CLI）

- サブコマンド: `info`、`scan`、`paths`、`version`。`plugwith <plugin>` は
  `info` の短縮形。
- `info` / `scan` は `-json`（常に配列）、`-short`、`-debug`、`-timeout`
  に対応する。`-timeout` の既定は 30 秒で、0 は無効。
- プラグインごとに自分自身を `__probe` 子プロセスとして起動して調査する。
  子プロセス・プロセスグループ・fd 3 の期限を管理し、クラッシュやハングで
  CLI 本体が落ちないようにする。
- `scan` はディレクトリを再帰走査し、VST2 拡張子、`.vst3` バンドル、
  `.clap` を探す。明示パスは拡張子に関係なく調べる。存在しないパスは警告して
  残りの走査を継続する。
- `paths` は現在の OS の VST2 既定ディレクトリを表示する。
- **形式別の情報取得深度**:
  - VST2: インスタンスを作り、名前・ベンダー・カテゴリ・入出力・MIDI・
    パラメータ一覧・プログラム一覧・latency / tail・ケイパビリティを取得する。
  - VST3: audio module class ごとにインスタンスを作り、bus、パラメータ、
    プログラム一覧、latency / tail などを取得する。probe では
    `createView` を呼ばないため `Editor:` は常に `no`。
  - CLAP: descriptor のみを読む。音声ポート数、パラメータ数、programs、
    latency / tail は `unknown`（JSON では `descriptorOnly: true`）。
    インスタンスを作る深い probe は未実装。
- 1 ファイルに複数プラグインを含む VST3 / CLAP では、同じパスを持つ項目を
  複数出力する。
- 音声処理・パラメータ編集・state 保存・GUI 表示は行わない。

#### `plugwith-jack-client`

- ファイルから形式を自動判定し、VST2 / VST3 / CLAP を JACK クライアントとして
  実行する。`-plugin-id` で VST3 の audio module class や bundled CLAP の
  プラグインを選択できる。
- **ポート構成**:
  - VST2: カテゴリ・シンセフラグから Instrument / Effect / Generator を判定し、
    `audio_in_*` / `audio_out_*` / `midi_in` / `midi_out` を作る。
    MIDI 入力は `effProcessEvents` と SysEx に対応する。
  - VST3: audio bus の合計チャンネルから `audio_in_*` / `audio_out_*` を作り、
    aux audio 入力を `sidechain_in_*` とする。event bus の入力・出力を
    `midi_in` / `midi_out` にまとめる。複数 event bus の区別は残らない。
  - CLAP: `clap.audio-ports` のチャンネル合計から音声ポートを作り、
    `clap.note-ports` の入力・出力を `midi_in` / `midi_out` にする。
    `clap.audio-ports` を持たない場合は音声ポートを作らない。
- **音声処理**: JACK のサンプルレート・バッファサイズをプラグインへ通知する。
  VST2 / VST3 はプラグインの float / double 対応に応じて処理精度を選び、
  CLAP は既定 float32、`-double` 指定時に全 audio port が 64-bit 対応の場合だけ
  float64 を使う。VST3 / CLAP は JACK バッファが最大ブロックを超える場合に
  1 サイクルを複数の `process` に分割する。
- **MIDI**: JACK MIDI と各形式の MIDI 表現を変換する。
  - VST2 は MIDI / SysEx を入出力する。
  - VST3 は MIDI 1.0 に変換できる note / poly pressure / CC / SysEx などを扱い、
    note expression / chord / scale などは破棄する。MIDI CC は `IMidiMapping`
    が返すパラメータに変換し、未マップの CC は破棄する。
  - CLAP は生の `clap_event_midi`（SysEx は `clap_event_midi_sysex`）を使い、
    `clap_event_note` への変換は行わない。MIDI 1.0 に変換できる出力イベントを
    JACK MIDI へ送る。
- **state**: `-state <file>` で起動前復元、`-save-state <file>` で終了時保存に
  対応する。ラッパー内 state 形式は形式名を含む 64 MiB 上限の独自エンベロープ。
  VST2 は bank / program chunk、VST3 は component / controller state、
  CLAP は `clap.state` を保存・復元する。
- **transport とレイテンシ**: JACK transport を VST2 `TimeInfo`、
  VST3 `ProcessContext`、CLAP transport へ変換する。latency / tail を取得して
  JACK 出力ポート遅延や VST2 `AEffect.initialDelay` に反映する。
- **GUI**: `-gui` で VST2 / VST3 / CLAP の X11 エディタを開く。CLAP は
  `-gui-floating` / `-gui-embedded` を持ち、Wayland セッションでは
  フローティングを優先する。X11 の `DISPLAY` がない場合は GUI を開けない。
- **再起動・要求処理**: VST3 の `restartComponent` と CLAP の
  `request_restart` / parameter rescan / clear / flush / latency / tail /
  port rescan などをメインスレッドで処理する。`request_process` は要求を
  記録するだけで処理状態は変更しない。
- **ログ**: `PLUGWITH_JACK_CLIENT_LOG_LEVEL` / `PLUGWITH_JACK_CLIENT_LOG_FILE`、
  共通の `PLUGWITH_LOG_*`、`-log-level` / `-log-file` / `-debug` に対応する。
  オーディオスレッドの警告は lock-free リングに蓄積し、service tick で出力する。
- パラメータ操作 UI、プリセット管理、複数プラグインのチェイン、オフライン
  レンダリングは持たない。ポートの自動接続、サンプルレート変換も行わない。

#### `plugwith-vst2`（VST2 ラッパー）

- VST2 プラグインとして読み込まれ、内部で VST2 / VST3 / CLAP のいずれか 1 つを
  `runtime/pluginhost.Hosted` 経由でホストする。
- 内部プラグインは環境変数 `PLUGWITH_VST2_*`、明示設定ファイル
  `PLUGWITH_VST2_CONFIG`、sidecar `<so>.conf` / `<stem>.conf`、`-ldflags -X`
  の既定値の順にマージして選ぶ。環境変数が最優先で、空のフィールドだけを
  下位から補う。
- 1 つの共有ライブラリは 1 つの内部プラグイン設定を持つ。同じ設定で複数の
  外側インスタンスを作れ、異なる内部プラグインを使うには別名の `.so` が必要。
- 音声処理は float32 / float64 の両方を受け付け、内部プラグインの対応に応じて
  変換する。
- MIDI 入力は `effProcessEvents` の MIDI を転送するが、SysEx 入力は破棄する。
  内部プラグインの MIDI / SysEx 出力は `audioMasterProcessEvents` で外側へ
  転送する。
- パラメータとプログラムは内部プラグインの形式に応じて公開する。VST3 内部の
  program list と program change パラメータ、CLAP 内部のパラメータを扱い、
  CLAP にはプログラムがない。
- state chunk はラッパー設定、内部プラグインの完全 state、正規化パラメータ値を
  長さ付き TLV と CRC32 で保存する。未知フィールドは読み飛ばし、旧形式も読める。
  記録されたパス・ID を現在設定と照合し、一致しない state は丸ごと拒否する。
  state から内部プラグインを切り替えることはできない。
- 内部プラグインの process 中オートメーションを `audioMasterAutomate` として
  外側へ転送する。
- エディタは X11 のみ対応し、外側ホストの親ウィンドウへ内部 VST3 / CLAP を
  XEmbed で埋め込む。内部 VST3 / CLAP のインスタンス生成から破棄までは
  `runtime/pluginhost` の専用メインスレッドで行う。
- ログは `PLUGWITH_VST2_LOG_LEVEL` / `PLUGWITH_VST2_LOG_FILE`、共通の
  `PLUGWITH_LOG_*`、`PLUGWITH_VST2_DEBUG` で設定する。
- 設定が見つからない場合や内部プラグインの読み込み失敗時は、2 in / 2 out のパススルー
  プラグインとして読み込まれ、理由をログへ出す。

#### `plugwith-vst3`（VST3 ラッパー）

- VST3 プラグインとして読み込まれ、内部で VST2 / VST3 / CLAP のいずれか 1 つを
  `runtime/pluginhost.Hosted` 経由でホストする。設定の探索・マージ順は
  `plugwith-vst2` と同じで、環境変数は `PLUGWITH_VST3_*` を使う。
- VST3 の audio bus は入力・出力それぞれ 1 本に平坦化し、内部プラグインの
  チャンネル数を公開する。MIDI 入力・出力がある場合は event bus を作る。
  sidechain / aux 入力や複数 event bus の区別は外側に残らない。
- 処理は float32 / float64 に対応し、内部プラグインの片方対応時は変換する。
- VST3 からの note / poly pressure / MIDI CC / SysEx を内部 MIDI 入力へ変換し、
  内部 MIDI 出力を VST3 event へ戻す。内部 VST2 のオートメーションは VST3 の
  パラメータ変更として外側へ通知する。
- パラメータは内部プラグインの安定 ID を ParamID として公開し、安定 ID を
  持たない VST2 内部は index を使う。プログラム一覧は `IUnitInfo` の program
  list として公開し、VST3 / VST2 内部の program change を切り替えられる。
  CLAP 内部にはプログラムがない。複数 program list は先頭のリストだけを公開する。
- state は VST3 の component / controller state に保存し、設定・内部完全 state・
  正規化パラメータ値を含む TLV + CRC32 形式を使う。記録されたパス・ID を現在
  設定と照合し、一致しない state は拒否する。
- エディタは X11 のみ対応し、外側 VST3 ホストの親ウィンドウへ内部 VST2 /
  VST3 / CLAP エディタを渡す。内部 CLAP / VST3 のタイマーと main-thread 要求は
  16ms のメインスレッドサービスで処理する。VST3 controller の gesture は
  別の 16ms サービスから `IComponentHandler` へ配信する。
- 外側ホストが Linux の `IRunLoop` を提供する場合は外側 view の tick も使う。
  提供しない場合は外側 view の tick を既定で無効にし、必要時のみ
  `PLUGWITH_VST3_IDLE_THREAD=1` で補助スレッドを使う。
- ログは `PLUGWITH_VST3_LOG_LEVEL` / `PLUGWITH_VST3_LOG_FILE`、共通の
  `PLUGWITH_LOG_*`、`PLUGWITH_VST3_DEBUG` で設定する。
- 設定が見つからない場合や内部プラグインの読み込み失敗時は、2 in / 2 out のパススルー
  プラグインとして読み込まれる。

### 1.3 実行形態別の機能比較表

| 機能 | `plugwith` CLI | `plugwith-jack-client` | `plugwith-vst2` | `plugwith-vst3` |
| --- | --- | --- | --- | --- |
| 対象プラグイン形式 | VST2 / VST3 / CLAP を調査 | VST2 / VST3 / CLAP を実行 | 内部で VST2 / VST3 / CLAP をホスト | 内部で VST2 / VST3 / CLAP をホスト |
| 情報表示・走査 | `info` / `scan` / `paths` | なし（起動情報を表示） | なし | なし |
| 音声処理 | なし | あり | あり（外側 VST2 ホストへブリッジ） | あり（外側 VST3 ホストへブリッジ） |
| float32 / float64 | 情報のみ | float32、条件付きで float64（CLAP は `-double`） | 両対応・内部と変換 | 両対応・内部と変換 |
| MIDI 入力 / 出力 | 情報のみ | VST2 / VST3 / CLAP の対応範囲で変換 | 入力 MIDI（SysEx 入力は破棄）、出力 MIDI / SysEx | VST3 event（note / CC / SysEx）と内部 MIDI を変換 |
| パラメータ一覧 | VST2 / VST3 は表示、CLAP は不明 | 内部 API あり、操作 UI なし | 外側 API に公開 | 外側 API に公開 |
| プログラム一覧・切替 | VST2 / VST3 は表示、CLAP は概念なし | 内部 API あり、操作 UI なし | VST2 API として公開 | `IUnitInfo` / program change として公開 |
| state 保存・復元 | なし | `-state` / `-save-state` | VST2 state chunk | VST3 component / controller state |
| latency / tail | 表示（CLAP は `unknown`） | JACK 出力遅延・VST2 `initialDelay` へ反映 | latency / tail を外側へ公開 | latency / tail を外側へ公開 |
| transport / time info | なし | JACK transport を各形式へ変換 | 外側 VST2 の time info を内部へ提供 | 外側 VST3 `ProcessContext` と内部を変換 |
| X11 エディタ | なし | `-gui`（VST2 / VST3 埋め込み、CLAP 埋め込み・フローティング） | 外側 VST2 エディタとして表示 | 外側 VST3 エディタとして表示 |
| ログ設定 | `-debug`（プラグイン dispatch 表示） | 環境変数・共通設定・CLI フラグ | 環境変数・共通設定・`*_DEBUG` | 環境変数・共通設定・`*_DEBUG` |
| 内部プラグインのメインスレッド固定 | probe ごとに専用スレッド | JACK 用スレッド固定 | `pluginhost` 共有メインスレッド | `pluginhost` 共有メインスレッド |
| 複数インスタンス | パスごとに別プロセス probe | 1 プロセス 1 プラグイン | 同じ設定で複数外側インスタンス可 | 同じ設定で複数外側インスタンス可 |

### 1.4 プラグイン形式別の機能比較表

| 機能 | VST2 | VST3 | CLAP |
| --- | --- | --- | --- |
| `plugwith info` | インスタンスを作って能力情報を取得 | インスタンスを作って能力情報を取得（`Editor:` は常に `no`） | descriptor のみ（`descriptorOnly: true`、インスタンスを作らない） |
| `plugwith scan` | 対応（プラットフォームの拡張子を再帰探索） | 対応（`.vst3` バンドルを 1 件として再帰探索、明示パスも可） | 対応（`.clap` を再帰探索、明示パスも可） |
| `plugwith paths` | OS ごとの VST2 既定パス | なし | なし |
| JACK 音声処理 | 対応 | 対応 | 対応 |
| JACK float64 | プラグイン対応時に選択 | プラグイン対応時に選択 | `-double` 指定かつ全 audio port が 64-bit 対応時のみ |
| JACK X11 エディタ | 対応（埋め込みのみ） | 対応（埋め込みのみ） | 対応（埋め込み / フローティング、Wayland ではフローティング優先） |
| JACK MIDI 入力 | 対応（MIDI / SysEx） | 対応（MIDI 1.0 に変換可能なイベントのみ、CC は `IMidiMapping` のみ） | 生の `clap_event_midi` / SysEx のみ（note dialect 変換なし） |
| JACK MIDI 出力 | 対応（MIDI / SysEx） | 対応（MIDI 1.0 に変換可能なイベントのみ） | 対応（MIDI 1.0 に変換可能なイベントのみ） |
| パラメータ一覧 | `info` で表示（最大 4096 件） | `info` で表示（最大 4096 件） | `Open` 後は取得可能。`info` / `Probe` は不明 |
| プログラム一覧 | `info` で表示（最大 4096 件） | `info` / `Probe` と `Open` 後の API で取得可能 | 概念なし（`NumPrograms` は常に nil） |
| プログラム切り替え | VST2 ホスト / ラッパーで対応 | `format/vst3.Instance.SetProgram` とラッパーで対応。CLI / JACK に UI なし | 概念なし |
| パラメータ操作 UI | なし | なし | なし |
| state 保存・復元 | JACK の `-state` / `-save-state`、ラッパーは bank / program chunk | JACK の `-state` / `-save-state`、ラッパーは component / controller state | JACK の `-state` / `-save-state`、ラッパーは `clap.state` |
| ラッパー経由の state | VST2 内部は bank / program chunk、VST3 / CLAP 内部は完全 state | VST2 内部は bank / program chunk、VST3 / CLAP 内部は完全 state | VST2 内部は bank / program chunk、VST3 / CLAP 内部は完全 state |
| latency / tail | `Info`・`info` で表示、JACK 出力遅延と VST2 `AEffect.initialDelay` | `info` で表示、JACK 出力遅延とラッパーの latency / tail | `Open` 後の `Info` と `info` で表示（descriptor-only は unknown）、JACK 出力遅延 |
| transport / time info | JACK transport / 外側 VST2 time info を `Host.TimeInfoFunc` へ設定 | JACK transport / 外側 VST3 `ProcessContext` を変換 | JACK transport / 外側ホストの transport を変換 |
| output parameter changes | VST3 / CLAP 内部の変更を `audioMasterAutomate` へ転送 | 内部変更を `outputParameterChanges` へ転送 | 内部変更を `ProcessResult.ParameterChanges` で受ける |
| ラッパーのメインスレッド固定 | 対応（`runtime/pluginhost` 共通メインスレッド） | 対応（`runtime/pluginhost` 共通メインスレッド） | 対応（`runtime/pluginhost` 共通メインスレッド） |
| モジュール保持 | `KeepLoaded` で保持可能。JACK / ラッパーは終了まで保持 | 終了まで保持（`KeepModuleLoaded` / `KeepLoaded`） | `KeepModuleLoaded` / `KeepLoaded` を公開。JACK / ラッパーは保持 |
| プラットフォーム | Linux ネイティブで検証。非 Linux のローダは未実装 | Linux の `.vst3` バンドルのみ対応。Windows / macOS のバンドルは未対応 | Linux の `.clap` 共有ライブラリのみ対応。macOS バンドルは明示的に非対応 |

補足:

- すべての形式で、ラッパーは 1 つの共有ライブラリにつき 1 つの内部プラグイン
  設定を持つ。複数の内部プラグインを同時に使うには別名の `.so` を用意する。
- 内部プラグインの bus は `Hosted` で平坦化される。VST3 の sidechain / aux や
  複数 event bus の区別はラッパーの外側には残らない。
- VST3 ラッパーのエディタ上で行われた VST3 / CLAP 内部のパラメータ変更は、
  現在は外側 VST3 ホストへのオートメーション通知に反映されない
  （内部 VST2 の変更は転送する）。
- パラメータ・プログラム一覧は 4096 件、state chunk は 64 MiB を上限とする。

### 1.5 将来的に実装する機能

README の「今後の予定」と現行コードの残課題から、最終ゴールとして実装対象に
なっているものは次のとおり。

| 機能 | 現状と目標 |
| --- | --- |
| 処理インターフェースの共通化 | `runtime/pluginhost.Hosted` は導入済みだが、`runtime/jack` は VST2 / VST3 / CLAP の処理ループを形式別に並置している。共通化を進める |
| CLAP の深い probe とパラメータ収集 | `plugwith info` は現状 descriptor のみ。opt-in でインスタンスを作る probe と、CLAP のパラメータ数・一覧、latency / tail の表示を追加できるようにする |
| プリセット管理とパラメータ操作 UI | CLI / JACK でパラメータを一覧・編集・保存できる UI とプリセット管理を追加する |
| MIDI プログラム・ベンド情報の扱い | JACK / CLI で MIDI program change や bend などの扱いを拡充する |
| VST3 / CLAP GUI のスケーリング・リサイズヒント | VST3 の content scale、CLAP の `get_resize_hints`、高 DPI やウィンドウサイズ・位置の保存へ対応する |
| CLAP note dialect の変換 | 現在は raw MIDI 固定。note port の dialect を見て `clap_event_note` と MIDI 1.0 を変換できるようにする |
| 複数プラグインのチェイン | JACK クライアントで複数プラグインを直列・並列に接続するチェインを扱えるようにする |
| オフラインレンダリング | WAV 入出力によるオフライン処理を実装する |
| Windows / macOS のローダとバンドル対応 | VST2 の PE / Mach-O / バンドル、VST3 / CLAP の OS 別バンドルとローダを追加する。pwnet のクロスプラットフォーム・プラグインホストと共通の基盤になる |
| ラッパーのパリティ残項目 | VST3 ラッパーのエディタ由来パラメータ変更の外側オートメーション通知など、形式間の残る差を埋める |

### 1.6 非目標

現行のローカル plugwith において、実装ゴールに含めないもの。

- **`plugwith` での音声処理・パラメータ操作・state 保存・GUI 表示**:
  スタンドアロン CLI は情報表示・走査専用とする。
- **JACK クライアント独自のパラメータ / プリセット操作 UI**:
  パラメータ操作はプラグイン自身のエディタに委ね、ホスト独自 UI は作らない。
- **JACK ポートの自動接続とサンプルレート変換**:
  接続は利用者が `jack_connect` / patchbay で行い、サンプルレート不一致は
  エラーとする。リサンプリングは別機能とする。
- **厳密なリアルタイム保証**:
  事前確保と lock-free ログで割り当て・ロックを減らすが、割り当てゼロ・
  レイテンシ保証・優先度制御は行わない。
- **1 つの共有ライブラリでの複数内部プラグイン同居、state からの内部プラグイン
  切り替え**: 内部プラグインは設定で 1 つに固定し、state に記録されたパス・ID が
  設定と不一致なら拒否する。
- **X11 以外のローカル GUI と非 Linux のローカル音声バックエンド**:
  Wayland ネイティブ、macOS / Windows のエディタ表示や CoreAudio / WASAPI /
  ASIO などのローカル音声入出力は現行ローカル plugwith の対象外とする。
- **VST2 ラッパーでの SysEx 入力転送**: 現行の VST2 ラッパーは入力 SysEx を
  破棄し、MIDI のみ転送する。

---

## 2. pwnet（ネットワーク実行形態）

### 2.1 最終ゴール

`docs/network/draft.md` の実装フェーズを最終ゴールの軸とする。

| フェーズ | 内容 |
| --- | --- |
| 0 | 制御プロトコル JSON、WebSocket、UDP 音声コーデック、設定・CLI の基盤 |
| 1 | Linux PoC: 4 プロセス、CLAP `gain` 1 プラグイン、1 音声ストリーム、疑似入出力、loopback 検証 |
| 2 | Linux 基盤: パラメータ、state、MIDI、JACK ブリッジ、IPC 共有グループ基盤 |
| 3 | Wine prefix 上の Windows プラグイン実行（PoC 後最優先） |
| 4 | 複数デーモンの連携（フェデレーション、カタログ同期、クロスデーモン制御） |
| 5 | ネイティブ Windows / macOS プラグインホスト |
| 6 | グラフと品質（複数インスタンス、fan-out、ホスト間接続、ジッタ・ドリフト対策、統計・レイテンシ表示） |

これに加えて、`docs/network/spec.md` の PoC 後要望として「Wine 優先」、
「Linux / Windows / macOS のプラグインを複数デーモン越しに使う」、
「プラグイン間 IPC 共有グループ」が最終ゴールに含まれる。

### 2.2 現行実装の全体像

現行の pwnet は NET-001〜NET-018 の Linux ネイティブ PoC と、
`docs/tasks/done/2026-12-30_001_plugin-with-network.md` の PWN-001〜PWN-405 を完了している。

- 実行ファイル: `pwnet-daemon`、`pwnet-agent`、`pwnet-plugin-host`、
  `pwnetctl`、`pwnet-jack`。
- パッケージ: `network/proto`（制御 JSON）、`network/transport`（WebSocket）、
  `network/audio`（UDP 音声コーデック）、`network/config`（設定・CLI）、
  `network/fixture`（`gain` フィクスチャ・ゴールデン）、
  `network/pluginhost`（ローカル IPC と子プロセス管理）、
  `network/agent`、`network/daemon`、`network/ctl`、`network/loopback`。
- `pwnet-plugin-host` は `runtime/pluginhost.Hosted` を使う。
  `pwnet-daemon` / `pwnet-agent` はプラグインのネイティブコードを直接ロードしない。
- loopback 自動テストと異常系テストは実装済みで成功している。
  実 LAN の 2 マシン間手動確認は任意確認であり、未実施として記録されている。
- PWN-101〜PWN-105 でエージェントカタログ・形式省略解決・任意プラグインの
  読み込み・実ポート/メタデータ中継を一般化し、PWN-201〜PWN-204 でパラメータ
  操作と変更通知、PWN-301〜PWN-305 で非対称チャネルを含む連続音声ストリーム、
  PWN-306〜PWN-310 で MIDI ストリーム、PWN-401〜PWN-404 で `pwnet-jack` の
  制御シーケンス・JACK ブリッジ・検証用パラメータ操作・結合テストと runbook を
  実装した。PWN-405 でドキュメント、`default.nix` のビルド対象、最終受け入れ
  確認を更新した。最終ゴールに対して未実装の機能は 2.4 の一覧を参照する。

### 2.3 実装済み機能

| 分野 | 機能 | 現状 |
| --- | --- | --- |
| プラグイン実行 | 任意 VST2 / VST3 / CLAP の選択と実行 | PWN-101〜PWN-105 でエージェントカタログの形式省略解決・パス/ID 選択、VST2 / VST3 / CLAP の任意プラグイン 1 つの読み込み、実ポート・名前・ベンダー・latency / tail・精度・MIDI ポートのメタデータ返却、形式別テストフィクスチャを実装した。VST3 / CLAP は `path` + `id` で選択でき、VST2 の `id` は拒否する。ネイティブコードをロードするのはプラグインホストだけで、エージェント/デーモンは実ポートに基づく検証と中継を行う |
| 制御プロトコル | 共通 JSON エンベロープ v1 | `v` / `type` / `id` / `replyTo` / `sessionId` / `ok` / `payload` / `result` / `error` を検証する。未知フィールドは無視し、既知のメッセージ種別と固定エラーコードを扱う |
| 制御プロトコル | hello / welcome / heartbeat | ノード登録、役割（`ctl` / `agent`）、能力、UDP エンドポイント、カタログ、ノード ID・デーモン ID の割り当て、ハートビート要求・応答 |
| WebSocket トランスポート | 接続・要求応答・イベント | `/v1/control`、JSON text frame のみ、既定 8 MiB 上限、要求 ID 対応付け、タイムアウト、順序付きイベントとバックプレッシャー、切断・ポリシー違反時の接続終了、ハンドラ panic のエラー応答化 |
| WebSocket トランスポート | サーバ保護 | 同一ホストからの Origin を既定で受理し、クロスオリジンは明示設定時のみ許可する。平文 `ws://` の信頼できる LAN 前提 |
| UDP 音声コーデック | 音声パケットのエンコード・デコード | 32 バイト固定ヘッダ、float32 planar LE、`PWDP` マジック、version / media / flags / streamId / sequence / frames / payloadLen / samplePos。サンプルレート・送受信方向別チャネル数（`SendChannels` / `ReceiveChannels`、従来の対称 `Channels` も互換）・パケット長・MTU 上限を設定可能（PWN-301） |
| UDP 音声コーデック | 入力検証 | 切り詰め・マジック不一致・未知 media / flags・不正 frames / payloadLen・version 不一致・未知ストリーム・上限超過をエラーにし、パニックや過大割り当てを起こさない。音声デコーダは audio media のみ受理し、MIDI media は音声として拒否する |
| UDP MIDI コーデック | MIDI パケットのエンコード・デコード | PWN-306 で `media = midi` のイベント列（`u16 frameOffset`、`u16 length`、`u8 data[length]`）と `DefaultMIDIConfig` / `DefaultMIDICodec` / `EncodeMIDI` / `AppendMIDI` / `DecodeMIDI` / `DecodeMIDIInto` を実装した。32 バイトヘッダと MTU 上限を共有し、`payloadLen` の完全一致、`frameOffset < frames`、`length > 0`、イベント境界、MIDI 1.0 の通常メッセージ長・7 ビットデータ・SysEx の `0xF0`〜`0xF7` を検証する。上限超過 SysEx は分割せずエラーとし、`DecodeMIDIInto` はイベント配列とデータバッファを再利用する |
| 設定・CLI | 各プロセスの設定とフラグ | デーモン・エージェント・プラグインホスト・コントロールクライアント・`pwnet-jack` の既定値、CLI フラグ、音声パラメータ上書き、UDP ポート範囲、URL・アドレス検証、位置引数・数値上限の検証。`pwnet-jack` は `-plugin` / `-plugin-id` / `-format` / `-name` / `-frames-per-packet` / `-param` / ログフラグに対応する |
| 設定・CLI | ログ設定 | `pwnet-daemon` / `pwnet-agent` / `pwnet-plugin-host` / `pwnet-jack` が `logging` を使い、コマンド別環境変数（`PWNET_DAEMON_*` / `PWNET_AGENT_*` / `PWNET_PLUGIN_HOST_*` / `PWNET_JACK_*`） → `PWNET_LOG_*` → `PLUGWITH_LOG_*`、CLI フラグ優先で設定する。プラグインホストは標準出力を IPC 専用にし標準エラー出力へログを出す |
| フィクスチャ | CLAP `gain` 検証基盤 | 共通ビルダー、固定入力波形 `ramp-pair-v1`、ゴールデン JSON と比較関数。loopback テストの期待値に使う |
| ローカル IPC | エージェント ↔ プラグインホスト | stdin / stdout の 1 行 1 JSON フレーミング（既定 64 KiB）、`ready` / `ping` / `shutdown` / `instance.create` / `instance.destroy` / `stream.open` / `stream.start` / `stream.close` / `param.list` / `param.get` / `param.set` / `event.param_changed` / `event.stream_state` / `error`、タイムアウト、stderr 末尾保持、異常終了検知、強制終了を含む後始末 |
| プラグインホスト | 任意プラグインの読み込みと処理 | `Hosted` 経由で VST2 / VST3 / CLAP の任意プラグイン 1 つを選択して読み込み、固定メインスレッドでライフサイクルを実行し、実チャネル数（非対称・0 チャネル方向を含む）と MIDI ポートを保持する。PWN-301 でストリームごとの非対称チャネル・`framesPerPacket` 設定と方向別コーデックを使い、PWN-303 で単調時計に基づく連続処理ポンプ、入力不足時の無音補完、連続した出力パケット送出、プラグインブロック単位への分割・結合、UDP 送信エラー継続と処理エラー時の `event.stream_state` 通知を実装した。PWN-307 で音声 1 本・MIDI 1 本のストリームを同時に保持し、インスタンス UDP エンドポイントを共有するディスパッチャと、最後のストリームを閉じた際のソケット解放を実装した。PWN-308 でインスタンス共有の処理ポンプに MIDI 入力を組み込み、`ProcessFloatWithMIDI` へのフレームオフセット付きイベント受け渡し、MIDI 出力イベントのパケット化、再配置バッファ・非同期送信キュー・統計と停止時破棄を実装した。パラメータ初期値は明示設定する（PWN-102） |
| エージェント | 登録とカタログ公開 | 設定された許可パスから `format.Detect` で `clap` / `vst2` / `vst3` を判定したカタログを作り、`hello` で公開する。プラグインのネイティブコードはロードしない。ハートビート、イベント受信、接続断・キャンセル時の後始末 |
| エージェント | プラグインホスト管理 | 許可カタログと照合したプラグインだけを選択し、プラグインホストを子プロセスとして起動・監視する。単一インスタンスと音声 1 本・MIDI 1 本のストリームを中継し、起動・要求・停止のタイムアウト、ハング時の強制終了、クラッシュ検知と `event.instance_lost` / `event.stream_state` 通知、セッション終了時の破棄を行う |
| デーモン | ノード・セッション・インスタンス管理 | WebSocket サーバ、ノード ID 割り当て、ハートビートタイムアウトによる切断、ノードへの要求・イベント送信、セッション作成・終了と所有者検査、インスタンス作成・破棄の中継と ID 割り当て、スナップショット取得、異常時のクリーンアップ |
| デーモン | メディア別接続・ストリーム管理 | 標準経路のコントロールクライアント → プラグインホスト接続について、ストリーム ID 割り当て、エンドポイント解決、`stream.open` → `stream.start` → `stream.close` の順序制御、ロールバック、`connection.create` / `connection.remove`、失敗時のベストエフォート停止、イベント転送を行う。PWN-301 で接続先/接続元の実ポートから非対称・片方向 0 チャネルを解決し、解決後チャネルでの MTU 検証とストリーム `framesPerPacket` の伝達を実装した。PWN-307 で音声と MIDI を同時に 1 本ずつ接続でき、同一インスタンス・同一メディアの重複を `connection_conflict` として拒否する |
| コントロールクライアント | 制御シーケンス | `hello`、`session.create`、`instance.create`（`-format` / `-plugin` / `-plugin-id` とローカル検出・カタログ解決、任意 `-target-node-id`）、`-list-params`、ストリーム開始前の `-param` 適用、`connection.create`、`-duration` 維持（`-log-param-changes` 指定時のみ `event.param_changed` を stderr 表示）、`connection.remove`、`session.close`、異常終了時も含むクリーンアップ |
| コントロールクライアント | 疑似入出力 | 固定波形 `ramp-pair-v1` の 4 パケットを 1 回送信し、返送パケットの送信元・ストリーム ID・連番・サンプル位置を検証して蓄積する。`PseudoOutput` 取得・待機、`-output` による JSON 保存 |
| コントロールクライアント | 汎用音声ストリーム I/O | PWN-304 で疑似入出力を固定容量リングの汎用音声ストリーム I/O から分離した。`StreamConfig`（入力/出力チャネル数、`framesPerPacket`、送受信エンドポイント、リング容量、順序待ち時間）を `CreateConnection` に渡し、`WriteAudio` / `ReadAudio`（およびチャネル配列版）で非ブロッキングに音声フレームを読み書きできる。送信側は入力不足時に `FlagSilence` 付き無音パケットを連続送信し、受信側はストリーム ID・送信元・連番・サンプル位置・ペイロード長を検証し、重複・古い・順序外パケットの破棄、一定時間後の欠落補完、入出力リングのアンダーフロー/オーバーフロー統計を保持する |
| コントロールクライアント | 汎用 MIDI ストリーム I/O | PWN-309 で `StreamConfig.Media` による音声/MIDI の汎用ストリームと共有 UDP 受信ディスパッチャを追加し、音声と MIDI を同時に 1 本ずつ開閉できるようにした。`WriteMIDI` / `ReadMIDI` は事前確保した固定容量のサンプル位置順リングとイベント出力リングを使い、送信側は `framesPerPacket` ブロックへイベントをまとめてイベントがあるブロックだけ送信する。SysEx を含む MIDI 1.0 検証、ペイロード上限超過・範囲外エラー、受信側の順序入れ替え・重複・古いパケット・欠落・キュー溢れ・SysEx・送信エラー統計を保持し、片方の `connection.remove` では他方のストリームと UDP ソケットを維持して最後にまとめて解放する |
| 音声処理 | 連続音声ストリームとパケット化 | PWN-301 で非対称チャネル・片方向 0 チャネル・ストリーム別 `framesPerPacket` の交渉と方向別コーデック、PWN-302 で受信ループと処理ポンプの分離・入力順序バッファ、PWN-303 で単調時計に基づく `framesPerPacket` 周期の連続処理ポンプ・欠落ブロックの無音補完・連続出力パケット化・プラグインブロックとの分割/結合・共通 `startSamplePos` フレームクロックを実装した。送信エラーは統計に記録して継続し、プラグイン処理エラーはストリームを停止してエージェントへ `event.stream_state`（failed）を通知する。ジッタバッファの動的調整・クロックドリフト補正は未実装 |
| 音声処理 | 順序・損失処理 | PWN-302 で固定容量の入力順序バッファを実装した。`streamId` / `sequence` / `samplePos` / `frames` と送信元を検証し、重複・古いパケット・未来すぎるパケットの破棄、順序入れ替えの並べ替え、上限超過時の最古要素の破棄、欠落ブロックの無音補完と `FlagSilence` / `FlagDiscontinuity` 付与、受信統計（received / accepted / dropped / stale / duplicate / reordered / lost / overflow / processed / output / send-errors など）の保持とストリーム終了時ログ出力を行う。ジッタバッファ目標値の動的設定やクロックドリフト補正は未実装 |
| MIDI | MIDI ストリーム | PWN-306 で UDP の `media = midi` パケットコーデック（イベント列、フレームオフセット、長さ制限、MIDI 1.0 メッセージ検証、MTU 上限）を実装した。PWN-307 で制御プレーン・デーモン・エージェント・プラグインホストの MIDI ストリーム開閉・音声との同時ストリーム管理・共有 UDP エンドポイント・MIDI ポート検証を実装した。PWN-308 でプラグインホストの共有処理ポンプによる MIDI 入力バッファ（順序入れ替え・重複/古い/欠落統計）と `ProcessFloat` の MIDI イベント入出力、MIDI 出力パケット化・非同期送信キュー・送信エラー統計を実装した。PWN-309 で ctl の `WriteMIDI` / `ReadMIDI` / `MIDIStreamStats`、音声との同時ストリーム管理、順序入れ替え・重複・古いパケット・欠落・上限超過の検証を実装した。PWN-310 で VST2 / VST3 / CLAP の MIDI パススルー・MIDI 専用プラグイン・MIDI ポートなしプラグイン・音声 + MIDI 同時ストリームと共通 `samplePos` 軸・不正 MIDI・順序入れ替え/重複/欠落・途中停止/クラッシュ/切断後のクリーンアップを loopback 結合テストで検証し、途中参加ストリームの `startSamplePos` をデーモン/ctl に伝搬させた。PWN-402 で JACK MIDI と pwnet MIDI ストリームのブリッジを実装した。パケット形式・同期・ストリーム仕様は `spec.md` の PWN-001 節で確定済み |
| コントロールクライアント | JACK ブリッジ（`pwnet-jack`） | PWN-401 で `cmd/pwnet-jack` / `runtime/pwnet-jack` の CLI・設定・制御シーケンス（JACK 接続とサンプルレート取得、セッション/インスタンス作成、実ポートに応じた JACK 音声/MIDI ポート登録と activate、音声/MIDI `connection.create`、起動失敗時ロールバック、イベント・JACK shutdown 時の終了）と薄い JACK インターフェースを実装した。PWN-402 で JACK の process callback と pwnet 音声/MIDI ストリームのリアルタイムブリッジを実装した: 事前確保した固定容量リング、JACK バッファと `framesPerPacket` の分割・結合、非対称・0 チャネル・MIDI 専用プラグイン、MIDI の同一 `samplePos` 軸での入出力スケジュール、リング溢れ時の最古データ破棄、SysEx 上限超過の警告・統計、xrun・ネットワーク損失・latency / tail の周期/終了ログ、サンプルレート変更時のエラー終了と shutdown/制御失敗時のクリーンアップを実装した。JACK の process callback は割り当て・ロック・ネットワーク待ち・ログ出力を行わない。PWN-403 で起動時のパラメータ一覧取得・`-param` 設定・実行中の `event.param_changed` ログ（重複明示）を追加した。PWN-404 で偽 JACK + 実デーモン/エージェント/プラグインホストの結合テスト（VST2 / VST3 / CLAP の音声・MIDI 往復、パラメータ設定の音声反映、終了後クリーンアップ）と、実 JACK での手動確認手順を追加した。transport 変換と `-state` / `-save-state` は未実装 |
| パラメータ | `param.list` / `param.get` / `param.set` と変更通知 | プラグインホスト・エージェント・デーモン・`ctl.Client` で VST2 / VST3 / CLAP のパラメータ一覧・取得・設定・表示値取得に対応する（PWN-201〜203）。PWN-204 で VST2 の index ベース ID・VST3 / CLAP の安定 ID・VST3 の program change パラメータを 3 形式のテストで固定し、NaN/Inf・範囲外・読み取り専用・未知 ID・構文不正・セレクタ不一致のエラーコードとメッセージ、既定値と現在値の区別、同時 set/get、再接続後の再取得、CLAP rescan / VST3 restart 後の一覧再取得と古い ID 拒否、処理中のパラメータ設定と `-race` を検証した。PWN-403 で `pwnet-jack` の起動時一覧ログ・`-param` 設定・`event.param_changed` ログ（重複明示）と、`pwnetctl` の `-format` / `-list-params` / `-param`・`-log-param-changes` による変更イベント表示・起動時設定エラー終了を実装した |
| 異常系・検証 | 音声ストリーム loopback 結合テストと異常系 | プラグインのロード失敗、プラグインホストのクラッシュ、不正な制御メッセージ、制御タイムアウト、ハング時の強制終了、子プロセス・UDP ポート・TCP 待ち受けの残留確認を loopback 結合テストで確認する。PWN-305 で `loopback.BuildPluginFixture` により VST2 / VST3 / CLAP のフィクスチャを任意選択できるようにし、非対称チャネル・0 入力/0 出力・異なる `framesPerPacket`・連続処理・パラメータ設定による出力変化・汎用ストリーム経路の gain ゴールデン一致を実プロセス loopback で検証する。PWN-310 で MIDI パススルー（3 形式、CC/SysEx を含む）、MIDI 専用・MIDI ポートなしプラグイン、音声 + MIDI 同時ストリームの共通サンプル位置、不正 MIDI ペイロード、順序入れ替え・重複・欠落、MIDI ストリーム途中停止・クラッシュ・クライアント切断後の後始末を追加した。不正パケット・別送信元・重複・順序入れ替え・欠落パケット、ストリーム途中停止、プラグインホストクラッシュ、クライアント切断、制御タイムアウトの後にプラグインホスト子プロセス・UDP ポート・TCP 待ち受け・作業ファイルが残らないことも確認する |
| ドキュメント | 実行手順とビルド | `docs/network/runbook.md` にビルド、4 プロセス起動、CLI 操作、loopback テスト、任意の LAN 手順、既知の制限を記載する。PWN-404 で `pwnet-jack` のビルド、デーモン / エージェント / `pwnet-jack` の起動、`jack_lsp` / `jack_connect` による非自動接続、VST2 / VST3 / CLAP・非対称・無入力・MIDI 専用・SysEx 制限・サンプルレート不一致・終了後残留確認、`pwnetctl` 疑似入出力との使い分けを追記した。PWN-405 で README / features / spec / runbook の実装状況と制限を最終更新し、`cmd/pwnet-jack` を `default.nix` のビルド対象へ追加し、全ビルド・テスト・`go vet` の最終受け入れ結果を記録した |

### 2.4 未実装機能（最終ゴールに対して未実装）

| 分野 | 機能 | 最終ゴール上の位置と現状の差分 |
| --- | --- | --- |
| 音声処理 | クロックドリフトとレイテンシ品質表示 | PWN-402 で latency / tail、xrun、リングのオーバーラン/アンダーラン、ネットワーク損失をログで確認できるようにした。バッファ量監視による動的調整、フレーム挿入・間引きによるクロックドリフト補正、統計・品質表示は未実装 |
| MIDI | MIDI 2.0・CLAP note dialect 変換 | ワイヤは MIDI 1.0 の生メッセージと SysEx まで対応する。MIDI 2.0、CLAP note dialect と MIDI 1.0 の変換は未実装（現行タスクの非スコープ） |
| カタログ | プラグイン探索・詳細カタログ・再探索 | 現在は設定された許可パスの `format.Detect` のみで、ID は空、実行環境・アーキテクチャ・ポート数・種別などを収集しない。プラグインルート探索、probe 子プロセスの分離、`catalog.publish` / `catalog.query` / `catalog.rescan` を実装する |
| 実行環境 | 実行環境の定義・公開・選択 | `proto.Environment` の型はあるが、エージェントの環境設定・環境カタログ・`environment.list` ・`target.environment` の解決は未実装で、現在は `environment_unavailable` を返す |
| 実行環境 | Wine prefix 上の Windows プラグイン | Windows 版プラグインホストを Wine prefix 内で起動し、Windows 版 VST2 / VST3（必要なら CLAP）を読み込む経路は未実装。prefix・アーキテクチャ選択、wineserver の扱い、ヘッドレス実行、環境ごとのカタログが必要 |
| 実行環境 | ネイティブ Windows / macOS プラグインホスト | OS 別ローダ、PE / Mach-O / バンドル解決、VST3 の OS 別境界、OS 別 IPC 共有ドメイン、対象 OS ごとのビルドと CI は未実装。現行 `lib/*` は Linux 前提部分がある |
| state | `state.save` / `state.load` | プラグイン state の保存・復元、サイズ上限（既定 8 MiB、`state_too_large`）、JSON base64 転送、復元失敗時のロールバック、環境間互換性の扱いは未実装 |
| コントロールクライアント | JACK ブリッジの transport 変換・state 保存復元 | PWN-401〜PWN-404 で JACK クライアント・音声/MIDI ブリッジ・パラメータ操作・結合テスト・runbook を実装した。JACK transport の変換と `-state` / `-save-state` は未実装 |
| コントロールクライアント | 実行環境・対象デーモンの指定 | `-target-node-id` はあるが、実行環境（OS / runtime / Wine prefix など）やデーモンを指定してカタログから解決する CLI と制御は未実装 |
| グラフ | 複数インスタンス・複数ストリーム | デーモン・エージェント・プラグインホストは 1 インスタンスにつき音声 1 ストリームと MIDI 1 ストリームの同時利用まで対応する（PWN-307）が、1 エージェント 1 インスタンスの制限と複数インスタンス・fan-out は未実装。複数インスタンス、汎用の複数ストリーム、fan-out を実装する |
| グラフ | ホスト間接続とグラフ制約 | プラグインホスト同士の接続、エージェントをまたぐ接続、チャンネル数一致・fan-in 禁止・循環禁止などのグラフ検証、セッションリビジョン管理、失敗時のグラフ全体のロールバック、`session.start` / `session.stop` 相当の明示制御は未実装 |
| グラフ | グラフ記述 CLI / セッションファイル | コントロールクライアント CLI の v1 スコープ（1 プラグイン + JACK ブリッジか、セッションファイルでグラフ全体を記述するか）は未確定で、グラフ全体を扱う CLI は未実装 |
| IPC 共有 | IPC 共有グループ | `separate` 既定のプロセス分離は現在の 1 インスタンス 1 ホストで実現しているが、`shared-process`（1 ホストに複数インスタンス）、`shared-ipc-domain`（同じ Wine prefix / OS IPC 名前空間）、`ipcPolicies`、配置制約、グループのライフサイクル、`ipc_group_unavailable` / `ipc_group_conflict` の本格的な検証は未実装 |
| フェデレーション | 複数デーモンの連携 | `federation.hello` / `federation.welcome`、ピア設定、`federation.catalog.sync`、`node.list` / `environment.list` / `catalog.query`、入口デーモンとインスタンス所有者デーモンの役割分担、クロスデーモンの要求転送・ストリーム配布、ピア切断時の fail-closed は未実装 |
| 制御 | 冪等性・再送・結果照会 | 要求 ID による応答対応はあるが、冪等キーによる二重生成防止、タイムアウト後の結果照会、再試行規則は未実装 |
| 制御 | リソース上限と状態上限の設定 | 制御メッセージ上限（8 MiB）とローカル IPC 上限（64 KiB）は設定可能だが、state 上限、1 エージェントあたり最大インスタンス数、1 セッションあたり最大ストリーム数などの設定・検証は未実装 |
| 検証 | 実 LAN の 2 マシン間確認 | 実装機能ではないが、任意の手動確認は未実施。loopback 自動テストのみ成功している |

### 2.5 予定なし機能（v1 非目標・現行ゴール外）

| 分野 | 機能 | 位置づけ |
| --- | --- | --- |
| ネットワーク範囲 | インターネット越え、NAT 越え、WAN 向け輻輳制御 | `spec.md` / `draft.md` の v1 非目標。信頼できる LAN または閉域を前提とする |
| セキュリティ | 制御・音声の暗号化、証明書ベース認証、ユーザー管理 | v1 非目標。平文 `ws://` と平文 UDP を使い、誤接続防止の平文共有トークンも現行計画にはない |
| 同期 | サンプル精度の跨マシン同期、ネットワーク経由のトランスポート同期保証 | v1 非目標。`samplePos` は送信側の連続サンプル位置を表すが、跨マシンのサンプル精度補償は行わない |
| GUI | プラグイン GUI のリモート転送、プラグインホスト上での GUI 表示 | v1 非目標。ネットワーク用プラグインホストはヘッドレスとし、GUI を初期化必須とするプラグインは対象外 |
| デーモン | デーモンによる音声中継、フェイルオーバー、状態レプリケーション、合意形成、自動フェイルオーバー | v1 非目標。デーモンは制御のみを扱い、UDP 音声はノード間で直接送る |
| デーモン | デーモンの永続化と再接続時のセッション復元 | v1 はメモリのみ + fail-closed。デーモン再起動でセッションは失われ、ノードは再登録する |
| フェデレーション | 多段転送、動的ディスカバリ、ディレクトリ / 階層型フェデレーション | v1 は設定済みピア間の直接転送（全メッシュ前提）のみ |
| プラグイン管理 | プラグインの自動配布、自動更新、オフラインレンダリング | v1 非目標。エージェントの許可パスとカタログを正とする |
| 障害復旧 | プラグインホストの自動再起動、セッションの自動復旧 | v1 は自動再生成しない。クラッシュ・タイムアウトは `instance_lost` / `stream_state` として通知し、明示的に再作成する |
| ローカル音声 | Windows / macOS 上のローカル音声バックエンド（CoreAudio / WASAPI / ASIO など） | 現行ゴール外。まずプラグインホスト側のプラグイン読み込みと Linux + JACK ブリッジを対象にする |
| データプレーン | マルチキャスト配送 | v1 はユニキャストのみ。fan-out は送信側が受信先ごとにストリームを複製する |
| データプレーン | float64 wire、サンプル形式交渉、適応リサンプラ、サンプルレート変換 | 現行ゴール外。wire は float32 planar 固定とし、サンプルレート不一致は拒否する。クロックドリフトはフレーム挿入・間引きで扱う想定 |
| state 転送 | WebSocket binary frame による chunk 転送 | 現行ゴールは JSON base64（上限 8 MiB）。巨大 state 向けの binary chunk は必要になった場合の将来拡張 |
| オートメーション | サンプル精度のオートメーション | v1 のパラメータ変更は制御プレーンで扱う。高頻度オートメーション用の UDP イベントストリームは将来課題 |
| IPC 共有 | 複数エージェント・複数 Wine prefix・複数デーモン・複数セッションをまたぐ IPC 共有グループ | v1 は同一セッション・同一エージェント・同一実行環境に限定する。分散 IPC ブリッジやセッションをまたぐ永続グループは対象外 |
| IPC 共有 | 同一プラグインホスト内のプロセス内バッファによるローカルエッジ最適化 | v1 はグループ内外を問わず UDP ストリームで統一し、ローカル最適化は将来課題 |
| リアルタイム性 | 厳密なリアルタイム保証（割り当てゼロ、レイテンシ保証、優先度制御） | `draft.md` の前提どおり保証しない。通常のバッファサイズで動作することを目標とする |
| 接続処理 | ネットワーク断からの自動復帰・セッション引き継ぎ | v1 は再接続を新しい接続として `hello` からやり直し、既存セッションは復元しない |

### 2.6 実装前に確定が必要な論点

PWN-001 で確定済みの項目は `docs/network/spec.md` の「任意プラグイン実行・
パラメータ・音声/MIDI ストリーム仕様（PWN-001 で確定）」を参照する（UDP パケットの
損失・順序入れ替え時の扱い、プラグイン選択、パラメータ API、音声・MIDI ストリーム）。

`docs/network/spec.md` と `docs/network/draft.md` の未確定事項として、次が残る。

- UDP ソケットの所有方式（プラグインホストごと / ノード共有 / ストリームごと）
- state 転送方式と上限（JSON base64 / binary chunk）
- Wine prefix の選択方法、アーキテクチャ対応、プラグインホストの粒度と IPC 共有
- IPC 共有グループの構成、ポリシー決定元、音声エッジの扱い
- Windows / macOS のプラグインホストのビルド方式とプラットフォーム別ローダ
- 複数デーモンの構成、所有者モデル、ピア障害時の扱い
- クロスプラットフォームの UDP 到達性（直接 UDP / 中継 / VPN 前提）
- クロックドリフト・ジッタ対策の方式（フレーム挿入・間引き / 適応リサンプラ）
- デーモンの永続化・障害復旧方針
- コントロールクライアント CLI の v1 スコープ（1 プラグイン + JACK / セッションファイル）
- リモート GUI の扱いと各フェーズの受け入れ条件

---

## 3. 根拠となる主なファイル

- `README.md`: ローカル plugwith の使い方、形式別機能、既知の制限、今後の予定
- `docs/network/spec.md`: NET-001〜NET-018 の確定仕様、PoC 後の要望・非目標・未確定事項
- `docs/network/draft.md`: 最終ゴールの設計試案、プロトコル、データプレーン、実行環境、IPC 共有、フェデレーション、実装フェーズ
- `docs/network/runbook.md`: PoC の実行手順、loopback テスト結果、既知の制限
- `docs/tasks/done/2026-12-27_001_current-tasks.md`: ローカル plugwith の形式別サポート状況と残課題
- `format/*`、`runtime/standalone`、`runtime/jack`、`runtime/pluginhost`、
  `runtime/vst2plugin`、`runtime/vst3plugin`、`gui/x11`、`logging`:
  ローカル plugwith の実装
- `network/*`、`runtime/pwnet-*`、`cmd/pwnet-*`:
  pwnet の実装
