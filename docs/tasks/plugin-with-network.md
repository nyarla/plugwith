# 任意プラグイン実行・pwnet-jack 実装タスクリスト

- 対象: `docs/network/features.md` の現行実装（NET-001〜NET-018 PoC）からの差分
- ステータス: PWN-001, PWN-002, PWN-003, PWN-101, PWN-102, PWN-103, PWN-104, PWN-105, PWN-201, PWN-202, PWN-203, PWN-204, PWN-301, PWN-302, PWN-303, PWN-304, PWN-305, PWN-306, PWN-307, PWN-308, PWN-309, PWN-310, PWN-401, PWN-402, PWN-403, PWN-404 完了、PWN-405 以降は未着手
- 関連文書: `docs/network/features.md`、`docs/network/spec.md`、`docs/network/draft.md`、`docs/network/runbook.md`
- 対象コード: `network/proto`、`network/config`、`network/pluginhost`、`network/agent`、`network/daemon`、`network/ctl`、`network/audio`、`runtime/pwnet-plugin-host`、`runtime/pwnet-agent`、`runtime/pwnet-daemon`、`runtime/pwnetctl`、`cmd/pwnet-*`、`runtime/pluginhost`

## 目的とスコープ

現行 pwnet は CLAP の `gain` フィクスチャ向けに固定された単一プラグイン・単一同期（1 パケット受信ごとに処理して返送）の PoC 経路である。
本タスクリストでは、これを次の範囲で一般化する。

1. **任意プラグインの読み込みと実行**: エージェントが許可した VST2 / VST3 / CLAP プラグインを、形式・パス・必要ならプラグイン ID を指定して 1 つ読み込み、実プラグインのチャネル構成で実行する。
2. **パラメータの送受信**: インスタンスのパラメータ一覧・現在値・表示値の取得、正規化値の設定、およびプラグインが処理中に発生したパラメータ変更イベントの通知をネットワーク越しに行う。
3. **音声データのやり取り**: 入出力チャネル数が異なるプラグインや 0 チャネルの方向を含め、制御クライアントとプラグインホスト間で連続した float32 音声ストリームを送受信する。サンプルレートはセッションと一致させ、サンプルレート変換は行わない。
4. **MIDI の送受信**: `Hosted` が扱う MIDI イベント（VST2 / VST3 / CLAP）を UDP の `media = midi` ストリームで送受信し、プラグインの処理ブロック内のサンプル位置に対応付ける。音声ストリームと MIDI ストリームは独立したストリームとして扱い、1 インスタンスに対して同時に使用できるようにする。
5. **`cmd/pwnet-jack`**: 上記を実プラグインで確認するための JACK クライアント。JACK の音声入出力ポートおよび MIDI 入出力ポートと pwnet の音声・MIDI ストリームを橋渡しし、パラメータの初期設定と変更イベントの確認を行う。

### 今回の非スコープ

- Wine prefix、Windows / macOS プラグインホスト、OS 別ローダ、クロスプラットフォームのバンドル対応
- 複数デーモンのフェデレーション、複数インスタンス・fan-out・ホスト間接続・IPC 共有グループ
- 一般的な多ストリーム/多接続グラフ（本スコープでは 1 インスタンスにつき音声 1 ストリームと MIDI 1 ストリームまでを対象とする）
- MIDI 2.0、CLAP の note dialect 変換（`clap_event_note` と MIDI 1.0 の相互変換）、プラグイン形式ごとの MIDI 変換器の新規拡張。ワイヤ上は MIDI 1.0 の生メッセージ列とし、既存の `runtime/pluginhost` / 形式アダプタの変換範囲に従う
- state 保存・復元（`state.save` / `state.load`）、プリセット管理、ラッキーな GUI / エディタ表示、リモート GUI
- サンプルレート変換、適応リサンプラ、厳密なリアルタイム保証、ネットワーク経由のトランスポート同期
- JACK ポートの自動接続、プラグイン独自 UI の代替となるホスト UI
- 既存 PoC の疑似入出力・`ramp-pair-v1` ゴールデン検証の削除（互換性を維持する）

## 現状の差分（実装の起点）

現行コードで今回のスコープに必要な変更が入る箇所:

- `network/ctl` / `runtime/pwnetctl`: `pwnetctl` が `proto.PluginSelection{Format: proto.FormatCLAP}` を固定している。`CtlConfig` に形式指定がない。
- `runtime/pwnet-plugin-host`: `runtime/pluginhost.Hosted` は使っているが、Gain パラメータ ID `1` を `-6 dB` に設定する固定処理と、設定済みチャネル数（2 in / 2 out）との一致検査がある。プラグイン ID を渡していない。
- `runtime/pluginhost`: `Open` は VST2 / VST3 / CLAP を形式判定し、VST3 / CLAP の `PluginID` 選択、パラメータ情報・state・latency / tail・MIDI 能力を既に公開している。`Hosted` のパラメータ値は正規化値 `[0, 1]`。`ProcessFloat` / `ProcessDouble` はブロック内のサンプルオフセット付き `MIDIEvent` を入出力でき、`CanReceiveMIDI` / `CanSendMIDI` を公開する。
- `network/pluginhost`: ローカル IPC は `instance.create` / `stream.open` などが単一インスタンス・単一ストリーム前提で、パラメータ要求・MIDI ストリーム設定・プラグイン起点のイベントがない。
- `network/proto`: `event.param_changed` の型と `MediaMIDI` の値はあるが、`param.list` / `param.get` / `param.set`、MIDI ポート数を含む実ポート情報、非対称チャネル用のストリーム設定がない。`connection.create` にメディア種別がない。
- `network/daemon` / `network/agent`: `InstanceCreate` のチャネル数を `config.Audio.Channels` と比較して拒否し、MIDI も拒否している。インスタンスごとの実ポート反映、MIDI ストリームの中継、パラメータ中継が必要。
- `network/audio`: 音声パケットは float32 planar 固定で、1 ストリームのチャネル数は単一。`media = midi` は予約だけでデコード・エンコードできない。送受信ループはプラグインホストの受信 1 パケットにつき 1 回処理して返送する同期経路で、連続処理・パケット分割/結合・順序/欠落処理・MIDI イベントのサンプル位置管理がない。
- `network/ctl/audio.go`: 疑似入力波形の送信と受信蓄積がテスト用に一体化しており、JACK ブリッジから使える汎用の音声・MIDI ストリーム API がない。
- `runtime/jack`: VST2 / VST3 / CLAP の MIDI 変換（JACK MIDI との相互変換、SysEx、VST3 の `IMidiMapping` 経由の CC など）と `internal/midi` のヘルパーがあり、MIDI 仕様・変換の参照実装として再利用できる。
- `cmd/pwnet-jack` は存在しない。

## 設計上の前提（PWN-001 で確定する）

実装着手前に次を仕様として確定し、`docs/network/spec.md` と該当パッケージのコメントに反映する。タスク本文では暫定案を示す。

1. **プラグイン選択**: `PluginSelection` は `format`（`vst2` / `vst3` / `clap`）+ `path` + 任意の `id` を基本とする。`format` が空の場合はデーモンがエージェントカタログから一意に解決する。VST2 では `id` を無視または拒否する。VST3 / CLAP の複数プラグインを含むファイルでは `path` と `id` の両方で選択できるようにする。ID のみの選択はカタログに ID がある場合だけ許可する。
2. **インスタンスメタデータ**: `instance.create` の結果に少なくとも形式、名前、ベンダー、プラグイン ID、入力/出力音声チャネル数、MIDI ポート数、latency / tail、サポート精度、サンプルレート、フレームサイズを含める。値が不明な場合は明示できる表現にする（既存の proto 互換性に注意）。
3. **パラメータの識別と値**:
   - パラメータ値は `Hosted` と同じく正規化値 `[0, 1]` を基本とし、表示値・表示単位・ステップ数・自動化可否・読み取り専用を返す。`param.set` は有限値を要求し、範囲外・読み取り専用・未知 ID をエラーにする。
   - `parameterId` はインスタンス内で安定した文字列とする。暫定案は VST2 が `index:<n>`、VST3 / CLAP が `id:<Hosted の安定 ID>`。応答には `index` と `parameterId` の両方を含め、要求ではどちらかを指定できるようにする。イベントは `parameterId` を使う。
   - ホストからの `param.set` とプラグイン起点の変更がループしないよう、通知の発生元と重複の扱いを決める。
4. **音声ストリーム**:
   - wire 形式は既存の float32 planar 固定を維持する。プラグインが double のみ対応する場合もプラグインホスト内で変換する。
   - 1 本の接続で、制御クライアント → プラグインの入力チャネル数とプラグイン → 制御クライアントの出力チャネル数を独立させる。片方向が 0 チャネルのプラグイン（ジェネレータ / 無出力エフェクトなど）を許す。
   - サンプルレートはセッションと一致必須。`framesPerPacket` は接続/ストリーム単位で指定でき、プラグインの処理ブロックおよび JACK のバッファサイズと独立して分割・結合する。MTU 上限を超える設定は拒否する。
   - プラグインホストはストリーム開始後、単調時計で `framesPerPacket` 単位に処理する連続ポンプを持つ。入力が不足したら無音を補い、古い・重複・順序外のパケットは破棄して統計を持つ。出力は受信の有無にかかわらず連続して送る。
   - JACK ブリッジでは JACK の process callback 内で割り当て・ロック・ネットワーク待ちをしない。JACK バッファと UDP パケットの間は固定容量リングで橋渡しし、必要なら JACK 側でパケット分割/結合する。
5. **MIDI ストリーム**:
   - ストリームは音声と MIDI で別種別とし、`connection.create` / `stream.open` の `media` で区別する。1 インスタンスに対して音声ストリームと MIDI ストリームを同時に 1 本ずつ開けるようにする（音声なし・MIDI なしのプラグインでは該当するストリームを開かない）。
   - MIDI パケットは `docs/network/draft.md` の `media = midi` ペイロード形式に従う。固定 32 バイトヘッダの後ろに `u16 frameOffset`、`u16 length`、`u8 data[length]` のイベント列を置き、`frameOffset < frames`、`payloadLen` とイベント列の長さの一致、MTU 上限を検証する。SysEx を含む MIDI 1.0 の生メッセージを扱い、1 パケット上限を超えるイベントは分割せずエラーまたは送信不可として扱う。
   - MIDI イベントは音声と同じ `samplePos` 軸上のサンプルオフセットを持つ。プラグインホストの処理ポンプは音声ブロックに対応する MIDI イベントを `Hosted.ProcessFloat` の `[]pluginhost.MIDIEvent` へ渡し、処理結果の出力イベントを対応する出力 MIDI パケットへ変換する。MIDI のみのプラグインでも処理ポンプが動作するよう、MIDI ストリーム開始時にフレームクロックを進める。
   - 形式ごとの変換は既存の `runtime/pluginhost` / `runtime/jack` の範囲を再利用する（VST2 は MIDI / SysEx、VST3 は MIDI 1.0 に変換可能なイベントと `IMidiMapping` 済み CC、CLAP は raw MIDI / SysEx）。MIDI ポートを持たないプラグインへの MIDI 接続は `port_not_found` などで拒否する。
   - JACK ブリッジの MIDI もオーディオと同様に callback 内で割り当て・ロック・待機をせず、固定容量リングで JACK MIDI イベントと UDP イベントを橋渡しする。
6. **スレッド規律**: プラグインのネイティブコードをロードするのはプラグインホストだけとする。`Hosted` の非オーディオ操作は既存のメインスレッドディスパッチを通し、オーディオスレッドからパラメータ変更通知・ログ・IPC 書き込みでブロックしない。

## タスク一覧

| ID | タスク | 優先度 | 依存 |
| --- | --- | --- | --- |
| PWN-001 | プロトコル・ストリーム・パラメータ仕様の確定 | High | なし |
| PWN-002 | 制御プロトコル（`network/proto`）の拡張 | High | PWN-001 |
| PWN-003 | ローカル IPC（`network/pluginhost`）とプラグインホスト設定の拡張 | High | PWN-001 |
| PWN-101 | エージェントカタログとプラグイン選択の汎用化 | High | PWN-002 |
| PWN-102 | プラグインホストの任意プラグイン読み込み | High | PWN-003 |
| PWN-103 | インスタンスメタデータ・実ポート・latency 情報の返却 | High | PWN-002, PWN-102 |
| PWN-104 | エージェント・デーモン中継の汎用化 | High | PWN-002, PWN-101, PWN-103 |
| PWN-105 | 3 形式のテストフィクスチャ整備（非対称チャネル・パラメータ・MIDI） | Medium | なし |
| PWN-201 | プラグインホストのパラメータ API | High | PWN-003, PWN-102 |
| PWN-202 | 制御プレーンのパラメータ API と ctl クライアント | High | PWN-002, PWN-201 |
| PWN-203 | プラグイン起点パラメータ変更イベントの伝搬 | High | PWN-202 |
| PWN-204 | パラメータ操作の異常系・3 形式検証 | Medium | PWN-202, PWN-203 |
| PWN-301 | 非対称チャネル・ストリーム設定交渉 | High | PWN-002, PWN-103 |
| PWN-302 | プラグインホスト受信バッファ（順序・重複・欠落・統計） | High | PWN-103, PWN-301 |
| PWN-303 | プラグインホスト連続処理ポンプと出力パケット化 | High | PWN-302 |
| PWN-304 | ctl の実ストリーム API とパケット I/O | High | PWN-301, PWN-303 |
| PWN-305 | 音声ストリームのループバック結合テスト・異常系 | High | PWN-302, PWN-303, PWN-304 |
| PWN-306 | `network/audio` の MIDI パケットコーデック | High | PWN-001 |
| PWN-307 | 制御プレーン・エージェント・デーモンの MIDI ストリーム対応 | High | PWN-002, PWN-103, PWN-301, PWN-306 |
| PWN-308 | プラグインホストの MIDI 入力処理・出力イベント生成 | High | PWN-201, PWN-302, PWN-303, PWN-307 |
| PWN-309 | ctl の MIDI ストリーム API | High | PWN-304, PWN-306, PWN-307 |
| PWN-310 | MIDI ストリームのフィクスチャ・ループバック結合テスト・異常系 | High | PWN-105, PWN-308, PWN-309 |
| PWN-401 | `cmd/pwnet-jack` の CLI・設定・制御シーケンス | High | PWN-202, PWN-304, PWN-309 |
| PWN-402 | JACK クライアントと pwnet 音声・MIDI ストリームのブリッジ | High | PWN-308, PWN-401 |
| PWN-403 | 検証用パラメータ操作（`pwnetctl` / `pwnet-jack`） | Medium | PWN-202, PWN-401 |
| PWN-404 | `pwnet-jack` の自動テストと手動 runbook | Medium | PWN-402, PWN-403, PWN-310 |
| PWN-405 | ドキュメント・ビルド・最終受け入れ確認 | Medium | 全タスク |

---

## Phase 0: 仕様と共通プロトコル

### PWN-001: プロトコル・ストリーム・パラメータ仕様の確定

- **優先度**: High
- **依存**: なし
- **状態**: 完了（確定仕様は `docs/network/spec.md` の「任意プラグイン実行・パラメータ・音声/MIDI ストリーム仕様（PWN-001 で確定）」）
- **作業**:
  - [x] 「設計上の前提」の未確定点を確定する: プラグイン選択の解決規則、`parameterId` のエンコード、未対応/読み取り専用パラメータのエラーコード、パラメータ変更通知の重複・間引き・キュー溢れ時の方針。
  - [x] 音声ストリームの方向・チャネル数・`framesPerPacket`・`sampleRate`・パケット順序/欠落時の扱いを状態遷移付きで整理する。0 入力または 0 出力のストリームを許すか、最小 1 チャネル必須とするかを明記する。
  - [x] MIDI ストリームの `media` 値、ペイロード形式（`frameOffset` / `length` / `data` のイベント列）、SysEx を含む長さ・MTU の上限、音声ストリームとの `samplePos` 同期、音声なしプラグインでのクロック進行、同時に開ける音声/MIDI ストリーム数を確定する。
  - [x] `docs/network/spec.md` に今回追加する制御メッセージ、エラーコード、非対称チャネル、パラメータ正規化値、MIDI パケット、イベントの流れを追記する。必要なら `docs/network/features.md` の未実装項目に印を付ける。
  - [x] 既存の `docs/network/runbook.md` の gain フィクスチャ手順と互換性を保つ注意点を整理する。
- **完了条件**:
  - [x] 実装者が `network/proto` / `network/pluginhost` のフィールド名とバリデーションを一意に決められる。
  - [x] 非スコープ（state、MIDI 2.0、note dialect 変換、複数インスタンス、グラフ、GUI）に踏み込まないことが文書化されている。

### PWN-002: 制御プロトコル（`network/proto`）の拡張

- **優先度**: High
- **依存**: PWN-001
- **状態**: 完了
- **作業**:
  - [x] `network/proto/protocol.go` にパラメータ要求・応答のメッセージ種別を追加する（例: `param.list`、`param.get`、`param.set`）。`event.param_changed` は既存型を拡張するか、追加フィールドを省略可能にして互換性を保つ。
  - [x] `network/proto/payloads.go` に型と検証を追加する:
    - パラメータ一覧要求/結果（`instanceId`、`index`、`parameterId`、名前、短縮名、モジュール、単位、正規化値、表示値、デフォルト値、ステップ数、自動化可否、読み取り専用）
    - パラメータ取得/設定要求（`instanceId` と `parameterId` または `index`、設定値は有限な正規化値）
    - 設定結果（設定後の値と表示値、または設定不要時の応答）
  - [x] `PluginSelection.Format` を空許可にする場合は、カタログ由来の解決とバリデーション規則を追加する。`CatalogEntry` に ID / 名前 / 形式を保持する方針を確定する。
  - [x] `InstanceCreate` / `InstanceInfo` を実プラグイン向けに拡張する: 形式、プラグイン ID、ベンダー、実チャネル数、MIDI ポート数、latency / tail、精度、サンプルレート、フレームサイズ（既存フィールドと後方互換な追加方法を選ぶ）。
  - [x] `ConnectionCreate` / `StreamOpen` に、入力チャネル数と出力チャネル数を独立指定できるフィールドを追加する（既存の対称 `Channels` との優先関係・検証を明確にする）。`media = audio` と `media = midi` を正式に扱い、MIDI ストリームでは音声チャネル数 0 を許容して `framesPerPacket` / `sampleRate` を必須にする。`connection.create` でもメディア種別を指定できるようにする（または既存フィールドから一意に決まる規則を定義する）。
  - [x] 既存のエラーコードで足りないものを追加する場合、`network/proto/protocol.go` の一覧とテストを更新する。
- **完了条件 / テスト**:
  - [x] `network/proto` の単体テストで、新メッセージの正常系、未知フィールド無視、必須フィールド欠落、NaN/Inf、範囲外、未知の形式/ID、非対称チャネルの境界値、既存メッセージの後方互換を検証する。
  - [x] `go test ./network/proto ./network/audio -count=1` が成功する。

### PWN-003: ローカル IPC（`network/pluginhost`）とプラグインホスト設定の拡張

- **優先度**: High
- **依存**: PWN-001
- **状態**: 完了
- **作業**:
  - [x] `network/config.PluginHostConfig` にプラグイン形式/ID 相当の設定を追加し、`ParsePluginHost` / `pluginHostArgs` に反映する。既存の `-plugin` 必須バリデーションを、インスタンス生成要求でプラグインを渡す方式にする場合は後方互換な既定値として扱う。
  - [x] `network/pluginhost.InstanceCreate` を拡張し、プラグイン選択（形式・パス・ID）と音声設定（サンプルレート、希望フレームサイズ）をローカル IPC で渡せるようにする。`InstanceInfo` に PWN-103 で返すメタデータを追加する。
  - [x] `network/pluginhost.StreamOpen` に非対称チャネルとストリームごとの `framesPerPacket`、MIDI メディアを追加する。`StreamOpenResult` と検証規則を更新し、音声ストリームと MIDI ストリームを同時に保持できるようにする。
  - [x] ローカル IPC にパラメータ要求（一覧・取得・設定）と、プラグインホストからエージェントへの非同期イベント（パラメータ変更）を追加する。イベントは要求/応答の ID 体系と衝突しない形式にし、`Process` の読み取りループで配送できるようにする。
  - [x] `network/pluginhost.Process` にイベント受信コールバック/チャネルを追加し、タイムアウト・終了・プロトコル違反時の挙動を既存と統一する。
  - [x] `runtime/pwnet-plugin-host/pluginhost.go` のローカル IPC ハンドラを新メッセージに対応させる（実処理は PWN-102 / PWN-201 で行う）。
- **完了条件 / テスト**:
  - [x] `network/pluginhost` のプロトコルテストとプロセステストで新メッセージの検証・エラー応答・イベント配送・終了処理を確認する。
  - [x] 既存の起動・ready・ping・shutdown・異常終了テストが壊れない。

---

## Phase 1: 任意プラグインの読み込み・実行基盤

### PWN-101: エージェントカタログとプラグイン選択の汎用化

- **優先度**: High
- **依存**: PWN-002
- **状態**: 完了
- **作業**:
  - [x] `network/agent/catalog.go` の `BuildCatalog` を維持しつつ、カタログエントリの形式・名前・パス・ID の扱いを pwnet の選択規則に合わせる。`format.Detect` で VST2 / VST3 / CLAP を判定できる既存経路を使い、エージェント本体でネイティブコードをロードしない。
  - [x] `network/agent/instance.go` の `selectAllowedPlugin` / `validateInstanceRequest` を更新する:
    - `format` 未指定時はカタログから一意に解決する（曖昧/不一致はエラー）。
    - パス許可済みの場合は VST3 / CLAP のプラグイン ID をそのままプラグインホストへ渡せるようにする。
    - カタログに ID がないプラグインは ID のみの選択を拒否し、パス併用を案内する。
  - [x] `InstanceCreate` のチャネル数チェックをエージェント設定値との比較から、プラグインの実ポートに基づく検証へ移行する。セッションのサンプルレートとの一致は維持する。
  - [x] MIDI ポートを `InstanceInfo.Ports.MidiIn` / `MidiOut` として公開し、MIDI ストリーム要求は対応する MIDI ポートがあるプラグインだけに許可する。
- **完了条件 / テスト**:
  - [x] エージェントの単体テストで VST2 / VST3 / CLAP の各形式、形式省略の一意解決、曖昧/未許可/存在しないパス、プラグイン ID 併用を検証する。
  - [x] エージェントがプラグインのネイティブコードを直接ロードしていないことをテストまたはコード構造で確認できる。

### PWN-102: プラグインホストの任意プラグイン読み込み

- **優先度**: High
- **依存**: PWN-003
- **状態**: 完了
- **作業**:
  - [x] `runtime/pwnet-plugin-host/plugin.go` から gain フィクスチャ固有の処理（Gain ID `1`、`-6 dB` 初期値、チャネル数 2/2 の固定検査）を削除する。
  - [x] `runtime/pluginhost.Open` に `pluginhost.Config{Plugin: path, PluginID: id}` と実際の `OpenOptions`（サンプルレート、ブロックサイズ、最大ブロックフレーム）を渡す。形式判定は既存の `format.Detect` / `pluginhost.Open` に委ねる。
  - [x] 実プラグインの `Describe()` から入力/出力チャネルを取得し、0 チャネル方向・非対称チャネルを許容する。バッファ検証を実チャネル数に合わせる。`CanReceiveMIDI()` / `CanSendMIDI()` もインスタンス情報として保持する。
  - [x] `Resume()` 前後に必要なメインスレッドサービス（`EditorIdle` 等）を、gain 専用の回避策ではなく汎用のライフサイクル処理として維持する。CLAP/VST3 の restart/rescan 要求で破綻しないことを確認する。
  - [x] 読み込み・activate 失敗時にプラグインを確実に閉じる既存の `closeWithError` 経路を維持し、任意プラグインでもリソースを残さない。
  - [x] プラグイン ID 未指定・存在しない ID・VST2 での ID 指定などのエラーをローカル IPC の構造化エラーへ変換する。
- **完了条件 / テスト**:
  - [x] VST2 / VST3 / CLAP の既存テストフィクスチャを 1 つずつ読み込み、既定のパラメータ設定なしでインスタンス作成できる。
  - [x] チャネル数が異なるフィクスチャ（PWN-105）を読み込める。
  - [x] プラグイン読み込み失敗・activate 失敗・不正 ID でプロセスが残留しない。

### PWN-103: インスタンスメタデータ・実ポート・latency 情報の返却

- **優先度**: High
- **依存**: PWN-002, PWN-102
- **状態**: 完了
- **作業**:
  - [x] `runtime/pwnet-plugin-host.PluginInstance.Info()` を実プラグインの値で埋める: 形式、プラグイン ID、名前、ベンダー、入力/出力チャネル数、MIDI 入力/出力能力、latency / tail、float32/float64 対応、サンプルレート、フレームサイズ。
  - [x] `Hosted.Latency()` / `Tail()` の `ok` が false の場合のプロトコル表現を確定する（不明を 0 と区別できるフィールドまたは省略）。
  - [x] エージェントの `managedInstance` にインスタンスの実ポート・メタデータを保持し、`stream.open` のチャネル検証と `instance.create` 応答に使う。
  - [x] デーモンの `instanceState` に必要なメタデータを保持し、`InstanceInfo` の応答へ引き継ぐ。
  - [x] `pwnet-jack` が JACK ポートを登録できるよう、入力/出力チャネル数と MIDI ポート数（`CanReceiveMIDI` / `CanSendMIDI` に基づく入力/出力の有無）を独立して返す。
- **完了条件 / テスト**:
  - [x] 3 形式の各フィクスチャで `instance.create` の応答に実ポート数・名前・latency / tail が入る。
  - [x] 非対称チャネルフィクスチャで `AudioIn` と `AudioOut` が異なる値として返る。
  - [x] デーモン/エージェントをまたいだ `InstanceInfo` のフィールド欠落・不正値がエラーになるテストがある。

### PWN-104: エージェント・デーモン中継の汎用化

- **優先度**: High
- **依存**: PWN-002, PWN-101, PWN-103
- **状態**: 完了
- **作業**:
  - [x] `network/agent/instance.go` の `startPluginHostLocked` / `validateInstanceRequest` / `handleInstanceCreate` / `handleStreamOpen` を更新し、インスタンスごとのプラグイン選択・サンプルレート・フレームサイズ・チャネル数をプラグインホストへ渡す。グローバルな `cfg.Audio.Channels` を必須にしない。
  - [x] `network/daemon/session.go` の `handleInstanceCreate` から設定チャネル数との比較・MIDI 拒否を外し、セッションのサンプルレート一致は維持する。返却された実ポート（音声・MIDI）をセッション状態へ保存する。
  - [x] `network/daemon/connection.go` の `connection.create` / `stream.open` / `stream.start` / `stream.close` を非対称チャネル・メディア種別・接続ごとのフレームサイズに対応させる。接続先インスタンスの実ポートと接続要求の整合性を検証する。具体的な MIDI ストリームの中継・同時接続処理は PWN-307 で行う。
  - [x] `InstanceSelection` の形式省略解決をデーモン側で行い、エージェントへは確定した形式を転送する。ターゲットノード指定・プラグインカタログ照合・セッション所有者検査を維持する。
  - [x] デーモン/エージェントのログに形式・パス・ID・実チャネル数を出し、既存の削除・失敗時ロールバック経路を保つ。
- **完了条件 / テスト**:
  - [x] デーモン/エージェントの結合テストで VST2 / VST3 / CLAP の `instance.create` が通り、実チャネル数に応じた `connection.create` が成功する。
  - [x] セッションサンプルレート不一致、未許可プラグイン、誤ったチャネル数、未知インスタンスが既存のエラーコードで拒否される。
  - [x] インスタンス作成失敗・プラグインホスト異常終了時の `event.instance_lost` / `event.stream_state` とクリーンアップが維持される。

### PWN-105: 3 形式のテストフィクスチャ整備

- **優先度**: Medium
- **依存**: なし
- **状態**: 完了
- **作業**:
  - [x] 既存の `lib/clap/testdata/gain.c`、`lib/vst3/testdata/gain.cpp`、`lib/vst2/testdata/plugin.c`（および `format/*/testdata`）の能力を確認し、任意プラグイン検証に足りないフィクスチャを追加する。
  - [x] 非対称チャネル（例: 1 in / 2 out、2 in / 1 out、0 in / 2 out）を決定的に処理する小規模フィクスチャを、VST2 / VST3 / CLAP で用意する。必要なら既存フィクスチャにモードを追加する。
  - [x] パラメータの ID / index / 正規化値 / 表示値 / 読み取り専用 / ステップ数が分かるフィクスチャと、処理中に output parameter change を発生させるフィクスチャまたはモードを用意する。
  - [x] MIDI 入力イベントを既知の規則で出力へ反映するフィクスチャ（例: MIDI パススルー、ノート番号/CC の変換、SysEx のパススルー）を VST2 / VST3 / CLAP で用意する。音声入出力を持たない MIDI 専用モードまたは MIDI と音声を併用できるモードを含める。
  - [x] 既存の `network/fixture` の `ramp-pair-v1` ゴールデンを壊さない。新規フィクスチャはテストからのみビルドし、`-short` の扱いを既存に合わせる。
- **完了条件 / テスト**:
  - [x] テストビルドが VST2 / VST3 / CLAP の各検証シナリオで再利用できる。
  - [x] 追加フィクスチャが既存の `-short` テストを遅くしない。

---

## Phase 2: パラメータの送受信

### PWN-201: プラグインホストのパラメータ API

- **優先度**: High
- **依存**: PWN-003, PWN-102
- **状態**: 完了
- **作業**:
  - [x] `runtime/pwnet-plugin-host.PluginInstance` にパラメータ一覧・取得・設定のメソッドを追加し、`Hosted.NumParams` / `ParamInfo` / `ParamValue` / `SetParamValue` / `ParamDisplay` / `ParamDisplayAt` / `CanAutomate` を使う。ロックとストリーム処理の関係を既存の `ProcessFloat` / `Close` と整合させる。
  - [x] 安定 `parameterId` と `index` の対応を実装する。要求が `parameterId` と `index` の両方を持つ場合の優先順位・不一致の扱いを PWN-001 の決定に従う。
  - [x] 正規化値の範囲検証、NaN/Inf 拒否、読み取り専用パラメータの設定拒否、未知パラメータのエラーを実装する。
  - [x] `param.list` / `param.get` / `param.set` のローカル IPC ハンドラを実装し、プラグインホストのエラーを構造化エラーへ変換する。
  - [x] プラグインのパラメータ一覧が activate 後や rescan 後に変化する場合の再取得規則を決め、古い ID の要求を安全に拒否する。
- **完了条件 / テスト**:
  - [x] 3 形式のフィクスチャで一覧・取得・設定・表示値取得ができる。
  - [x] 読み取り専用、範囲外、NaN/Inf、未知 ID、インスタンス未作成で適切なエラーになる。
  - [x] パラメータ操作中・オーディオ処理中にデータ競合がない（`-race` を含む単体テスト）。

### PWN-202: 制御プレーンのパラメータ API と ctl クライアント

- **優先度**: High
- **依存**: PWN-002, PWN-201
- **状態**: 完了
- **作業**:
  - [x] `network/agent/instance.go` の要求ハンドラに `param.list` / `param.get` / `param.set` を追加し、ローカル IPC のパラメータ API へ中継する。
  - [x] `network/daemon` にパラメータ要求のハンドリングを追加する。セッション所有者検査、デーモンインスタンス ID からエージェント側インスタンス ID への変換、エージェントへの転送、エラー/タイムアウト処理を実装する。
  - [x] `network/ctl` にパラメータ API（コンテキスト付き `ListParams` / `GetParam` / `SetParam`）を追加し、応答の型検証と結果のコピーを実装する。
  - [x] `event.param_changed` を `ctl.Client` のイベント処理に追加し、利用者向けのコールバックまたはチャネルで通知を取得できるようにする（既存の `Events` オプションとの整合性を保つ）。
  - [x] 要求の並行実行・連続実行・クライアント切断時のクリーンアップを既存の制御シーケンスと矛盾なく扱う。
- **完了条件 / テスト**:
  - [x] デーモン/エージェント/ctl の単体・結合テストで、3 形式のインスタンスに対する一覧取得・値設定・再取得が成功する。
  - [x] 他セッションのインスタンス、別ノード、未知インスタンス、タイムアウト、プラグインホスト異常終了で適切なエラーになる。
  - [x] 既存の `session.create` / `connection.create` / 疑似入出力のテストが壊れない。

### PWN-203: プラグイン起点パラメータ変更イベントの伝搬

- **優先度**: High
- **依存**: PWN-202
- **状態**: 完了
- **作業**:
  - [x] `runtime/pwnet-plugin-host` の処理ループで `Hosted.TakeOutputParameterChanges()` を回収し、インスタンスの安定 `parameterId` と値へ変換する。
  - [x] オーディオ処理スレッドからローカル IPC へ直接書き込まないよう、固定容量のリング/キューに変更を積み、専用の非オーディオ goroutine が `event.param_changed` としてエージェントへ送る。溢れた場合の方針（古い変更を捨てる、同一 ID を最新値にまとめる等）を PWN-001 に従って実装する。
  - [x] エージェントの `Process` イベント受信からデーモンへイベントを転送し、デーモンがセッション所有者とインスタンス ID を照合して `event.param_changed` をクライアントへ配信する。
  - [x] `param.set` 応答とイベント通知の順序・重複についてテスト可能な挙動を定める。必要なら設定直後の同一値通知を抑止する。
  - [x] プラグイン変更イベントの配送で制御プレーンの読み取りループやオーディオ処理をブロックしない。イベント送信失敗時はログに留め、音声処理を継続する。
- **完了条件 / テスト**:
  - [x] フィクスチャから発生させた output parameter change がプラグインホスト → エージェント → デーモン → ctl まで届く。
  - [x] キュー満杯時、接続切断時、プラグイン破棄時にオーディオ処理がブロック・クラッシュしない。
  - [x] イベント配送を含む経路で `event.param_changed` の型検証とセッション範囲チェックが効く。

### PWN-204: パラメータ操作の異常系・3 形式検証

- **優先度**: Medium
- **依存**: PWN-202, PWN-203
- **状態**: 完了
- **作業**:
  - [x] VST2 の index ベース識別、VST3 / CLAP の安定 ID ベース識別、プログラムチェンジパラメータなどの能力差をテストで固定する。
  - [x] 有限値チェック、範囲外、読み取り専用、既定値と現在値の区別、表示値の取得、同時 set/get、再接続後の再取得を検証する。
  - [x] CLAP のパラメータ再スキャンや VST3 の restart/rescan 要求があるフィクスチャで、一覧再取得と古い ID の拒否を確認する。
  - [x] パラメータ設定中のオーディオ処理結果が破綻しないこと、`go test -race` で競合がないことを確認する。
- **完了条件 / テスト**:
  - [x] 3 形式それぞれのパラメータ API テストが成功する。
  - [x] エラーコードとメッセージが利用者にとって区別可能で、テストで固定されている。

---

## Phase 3: 任意プラグインの音声ストリーム

### PWN-301: 非対称チャネル・ストリーム設定交渉

- **優先度**: High
- **依存**: PWN-002, PWN-103
- **状態**: 完了
- **作業**:
  - [x] `network/daemon` の `handleConnectionCreate` 周辺で、接続元/接続先の実ポートから入力チャネル数と出力チャネル数を解決し、`ConnectionCreate` / `StreamOpen` に伝える。片方向 0 チャネルを許す場合も接続として成立するよう状態遷移を整理する。
  - [x] `network/agent` の `handleStreamOpen` と `network/pluginhost.StreamOpen` のチャネル検証を、設定値ではなくインスタンスの実ポートと要求値の整合性で行う。
  - [x] `network/audio` のコーデック設定を送受信方向で独立に扱えるようにする。受信側チャネル数と送信側チャネル数が異なる場合でも、パケットの `frames` / `samplePos` / `payloadLen` 検証と MTU 上限検証が正しく動くようにする。
  - [x] `StreamOpen` のサンプルレートはセッションおよびプラグインのサンプルレートと一致必須とし、不一致は既存の `sample_rate_mismatch` で拒否する。`framesPerPacket` はストリーム設定値を使い、MTU を超える場合は設定時点で拒否する。
  - [x] 既存の `Channels` 対称設定を使うテスト・クライアントとの互換性を維持する。
- **完了条件 / テスト**:
  - [x] 2 in / 2 out、1 in / 2 out、2 in / 1 out、0 in / 2 out の各構成で接続・ストリーム開始・停止ができる（フィクスチャがある構成）。
  - [x] チャネル数不一致、0 in / 0 out、サンプルレート不一致、フレームサイズ過大が明確なエラーになる。
  - [x] 既存の対称 2ch 経路のテストが通る。

### PWN-302: プラグインホスト受信バッファ（順序・重複・欠落・統計）

- **優先度**: High
- **依存**: PWN-103, PWN-301
- **状態**: 完了
- **作業**:
  - [x] `runtime/pwnet-plugin-host/stream.go` の「受信パケットごとに即処理」から、受信ループと処理ポンプを分離する。受信した音声パケットを `streamId` / `sequence` / `samplePos` / `frames` で検証し、入力順序バッファへ入れる。
  - [x] 重複パケット破棄、古いパケット破棄、順序入れ替えの並べ替え、欠落時の無音補完を実装する。バッファ上限超過時は最も古いデータを落として統計を更新する。
  - [x] 受信統計（受信数、破棄数、欠落数、重複数、順序入れ替え数、キュー溢れ数）を保持し、ログまたはローカル IPC から取得できるようにする。
  - [x] 入力チャネル数 0 のストリームでは受信を待たず、出力チャネル数 0 のストリームでは受信データを処理して出力を送らないようにする。
  - [x] ストリーム停止・閉塞・プラグイン破棄時に受信 goroutine を確実に終了させ、UDP ソケットとバッファを解放する。
- **完了条件 / テスト**:
  - [x] 疑似 UDP 送信またはテスト用クロックで、順序入れ替え・重複・欠落・古いパケット・バッファ溢れの各ケースを検証する。
  - [x] 受信ループがプラグイン処理や停止処理を待ち続けない。
  - [x] 不正パケット・別ストリーム・別送信元を破棄し、既存のセキュリティ検証を維持する。

### PWN-303: プラグインホスト連続処理ポンプと出力パケット化

- **優先度**: High
- **依存**: PWN-302
- **状態**: 完了
- **作業**:
  - [x] ストリーム開始後、単調時計に基づいて `framesPerPacket` 単位でプラグインを呼び出す処理ポンプを実装する。入力バッファが不足したら無音で埋め、出力チャネルがある場合は連続して `sequence` / `samplePos` を進めた出力パケットを送信する。
  - [x] プラグインの処理ブロックサイズと `framesPerPacket` が異なる場合の分割・結合、入力/出力チャネル数の違い、float64 対応プラグインの内部変換を扱う。事前確保したバッファを再利用し、通常の処理経路で不要な割り当てを増やさない。
  - [x] プラグイン処理エラー・UDP 送信エラー・停止要求時の挙動を定め、致命的エラーをエージェントへ通知できるようにする。送信エラーで処理ポンプ全体を即停止するかは PWN-001 の方針に従う。
  - [x] プラグインのメインスレッド操作（パラメータ設定、停止、再起動要求の処理）と処理ポンプの同期を設計し、`ProcessFloat` や `Close` とデッドロックしないことを確認する。
  - [x] ログ出力を処理経路から直接行わず、既存のロックフリー/非オーディオ経路の考え方に従って統計・警告をまとめて出す。
- **完了条件 / テスト**:
  - [x] テスト用クロックとパケット送信フックで、一定時間処理を回したときの出力パケット数・サンプル位置・フレーム数の連続性を検証する。
  - [x] 入力途絶時に無音が出力され、処理が止まらない。停止時にタイムアウトなく goroutine が終了する。
  - [x] gain フィクスチャのゴールデン結果が既存の期待値と一致する。

### PWN-304: ctl の実ストリーム API とパケット I/O

- **優先度**: High
- **依存**: PWN-301, PWN-303
- **状態**: 完了
- **作業**:
  - [x] `network/ctl/audio.go` の疑似入出力を、テスト用の疑似ソース/シンクと汎用ストリーム I/O に分離する。`pwnetctl` の既存疑似入出力・`PseudoOutput`・`-output` の挙動は維持する。
  - [x] `ctl.Client` にストリーム設定（入力/出力チャネル数、`framesPerPacket`、送受信エンドポイント）と、呼び出し側が音声フレームを読み書きできる API を追加する。JACK の process callback から使えるよう、読み書きは非ブロッキングまたは短時間で戻り、事前確保バッファとリングを使う。
  - [x] UDP 受信側でストリーム ID・送信元・連番・サンプル位置・ペイロード長を検証し、順序外・重複・古いパケットを破棄して統計を持つ。受信した音声フレームを出力リングへ渡す。
  - [x] UDP 送信側で入力リングから `framesPerPacket` 単位のパケットを組み立て、`samplePos` と `sequence` を連続させる。入力が不足した場合は送信を止めるか無音パケットを送るかを PWN-001 に従って実装する。
  - [x] `connection.create` / `stream.start` / `stream.stop` / 切断時の UDP ソケットと goroutine のライフサイクルを整理し、疑似入出力と実ストリームが競合しないようにする。
  - [x] ストリーム停止・切断・セッション終了時に、読み書き API が安全に失敗値を返すようにする。
- **完了条件 / テスト**:
  - [x] `pwnetctl` の既存 loopback テストとゴールデンがそのまま成功する。
  - [x] 実ストリーム API の単体テストで、任意フレーム数の分割/結合、入力/出力リングのアンダーフロー/オーバーフロー、パケット欠落・重複の扱いを確認する。
  - [x] `-race` でストリーム API と切断処理の競合がない。

### PWN-305: 音声ストリームのループバック結合テスト・異常系

- **優先度**: High
- **依存**: PWN-302, PWN-303, PWN-304
- **状態**: 完了
- **作業**:
  - [x] 既存の `network/loopback` ハーネスを拡張し、VST2 / VST3 / CLAP の各プラグインフィクスチャを任意選択して実行できるようにする。
  - [x] 非対称チャネル、0 入力、0 出力、異なる `framesPerPacket`、連続処理、パラメータ設定による出力変化を loopback で検証する。
  - [x] 不正パケット、重複・順序入れ替え・欠落、ストリーム途中停止、プラグインホストクラッシュ、クライアント切断、タイムアウト、後始末（プロセス・UDP ポート・TCP 待ち受けの残留なし）を確認する。
  - [x] 既存の `gain` フィクスチャのゴールデン比較テストを維持し、新規経路でも同じ期待値が得られることを確認する。
  - [x] テストは実 JACK サーバ / 実 X11 サーバなしで実行でき、`-short` ではネイティブフィクスチャビルドを既存方針どおり省略する。
- **完了条件 / テスト**:
  - [x] `CGO_LDFLAGS=-L/lib go test ./network/... ./runtime/pwnet-... ./cmd/pwnet-... -count=1` が成功する。
  - [x] `-short` テストと `go vet` が成功する。
  - [x] 異常系テストでゾンビプロセス、待ち受けソケット、goroutine リークが残らない。

---

## Phase 4: MIDI の送受信

### PWN-306: `network/audio` の MIDI パケットコーデック

- **優先度**: High
- **依存**: PWN-001
- **状態**: 完了
- **作業**:
  - [x] `network/audio/packet.go` / `codec.go` に `media = midi` のパケット型とエンコード・デコード API を追加する。`docs/network/draft.md` のペイロード形式（`u16 frameOffset`、`u16 length`、`u8 data[length]` の繰り返し）を実装する。
  - [x] 32 バイトの既存ヘッダを共有し、`media = midi`、`frames`、`payloadLen`、`sequence`、`samplePos`、`flags` の検証を行う。`frameOffset < frames`、`length > 0`、イベント列の境界、`payloadLen` の一致、MTU 上限を検証し、切り詰め・過大長でパニックや過大割り当てを起こさない。
  - [x] `Data` は MIDI 1.0 の生メッセージ列（1〜3 バイトの通常メッセージおよび SysEx）を扱う。1 パケットのペイロード上限を超える SysEx は v1 では送信不可としてエラーにし、フラグメント化は行わない。
  - [x] 受信側でイベントを呼び出し元バッファへデコードできるようにし、通常のリアルタイム経路で不要な割り当てを増やさない。
  - [x] 既存の音声パケット API とゴールデン形式を変更しない。`MediaMIDI` を「予約値」として拒否する既存テストを新しい仕様に合わせて更新する。
- **完了条件 / テスト**:
  - [x] 音声パケットの既存テストがすべて成功する。
  - [x] MIDI パケットの正常系（複数イベント、frameOffset、SysEx、空でない最小ペイロード）、不正ヘッダ、不正 length、境界外 frameOffset、上限超過 SysEx、切り詰め、未知ストリーム、MTU 超過の単体テストがある。
  - [x] エンコード→デコードのラウンドトリップでイベント順序・フレームオフセット・データが保存される。

### PWN-307: 制御プレーン・エージェント・デーモンの MIDI ストリーム対応

- **優先度**: High
- **依存**: PWN-002, PWN-103, PWN-301, PWN-306
- **状態**: 完了
- **作業**:
  - [x] `network/proto` の `ConnectionCreate` / `StreamOpen` / `StreamOpenResult` を MIDI メディアに対応させる。MIDI ストリームは音声チャネル数 0 を許容し、`sampleRate` と `framesPerPacket` を必須にする。`media` 未指定時の後方互換規則を PWN-001 に従って明確にする。
  - [x] `network/daemon` の接続管理で、1 インスタンスに対して音声ストリームと MIDI ストリームを同時に 1 本ずつ開けるようにする（少なくともメディアごとに 1 ストリームを許し、同一メディアの重複は `connection_conflict` とする）。既存の接続作成・削除・ロールバック・イベント通知をメディアごとのストリーム管理へ対応させる。
  - [x] `network/daemon` / `network/agent` の MIDI 接続検証で、対象インスタンスの `Ports.MidiIn` / `Ports.MidiOut` と接続方向・要求を照合する。MIDI ポートを持たないプラグインへの MIDI 接続は `port_not_found` などで拒否する。
  - [x] `network/agent` の `managedInstance.streams` 管理を単一ストリーム前提から、音声と MIDI の同時ストリーム管理へ変更する。`stream.open` で `media = midi` をプラグインホストへ渡し、`stream.start` / `stream.close` / インスタンス破棄時の停止処理を両メディアに適用する。
  - [x] `network/pluginhost` のローカル IPC で `StreamOpen.Media = "midi"` を受理し、プラグインホストが MIDI ストリームを開けるようにする。`StreamOpen` のバリデーションで音声と MIDI の必須フィールドを分ける。
  - [x] 既存の音声単一ストリームのテストを、音声 + MIDI の同時オープンと片方だけのオープンを扱えるよう更新する。削除・失敗時のロールバックで片方のストリームが残らないことを確認する。
- **完了条件 / テスト**:
  - [x] 音声 + MIDI の同時接続で `connection.create` → `stream.open` → `stream.start` → `stream.close` → `connection.remove` が成功する。
  - [x] MIDI 非対応プラグインへの MIDI 接続、チャネル数不正、同一メディアの二重オープンが明確なエラーになる。
  - [x] デーモン/エージェント/プラグインホストの単体・結合テストで、MIDI ストリームの失敗・タイムアウト・クラッシュ時のクリーンアップが確認できる。
  - [x] 既存の音声のみの loopback テストが壊れない。

### PWN-308: プラグインホストの MIDI 入力処理・出力イベント生成

- **優先度**: High
- **依存**: PWN-201, PWN-302, PWN-303, PWN-307
- **作業**:
  - [x] `runtime/pwnet-plugin-host` のストリーム処理に MIDI 入力バッファを追加する。MIDI パケットを `streamId` / `sequence` / `samplePos` / `frames` / `frameOffset` で検証し、到着順の入れ替えを吸収して音声処理ポンプのフレーム位置へ対応付ける。重複・古いイベント・欠落の統計を持つ。
  - [x] 音声処理ポンプが `framesPerPacket` のブロックを処理するとき、対応する `samplePos` 区間の MIDI イベントを `[]pluginhost.MIDIEvent` として `Hosted.ProcessFloat` に渡す。`MIDIEvent.Frame` はブロック先頭からのオフセットに変換し、範囲外・順序外のイベントを安全に扱う。
  - [x] `ProcessFloat` の戻り値の出力 MIDI イベントを収集し、対応する `samplePos` と `frameOffset` を持つ MIDI 出力パケットへ変換して送信する。出力 MIDI がないブロックでは無駄なパケットを送らないか、空パケットを送るかを PWN-001 の方針に従って実装する。
  - [x] 音声入力/出力が 0 チャネルの MIDI 専用プラグインでも処理ポンプが動作するよう、MIDI ストリーム開始時にフレームクロックを進める。音声ストリームと MIDI ストリームの同時実行では、両方を同じサンプル位置軸で処理する。
  - [x] MIDI 入力イベントのキュー・出力イベントの送信を、オーディオ/MIDI 処理スレッドから直接ブロックせず行う。容量超過・送信エラー・プラグイン破棄時の扱いを定め、統計として記録する。
  - [x] 形式差は `runtime/pluginhost.Hosted` の既存変換に委ね、VST2 の MIDI / SysEx、VST3 の MIDI 1.0 対応範囲と `IMidiMapping` 済み CC、CLAP の raw MIDI / SysEx の制限をログ・統計で確認できるようにする。
- **完了条件 / テスト**:
  - [x] テスト用 MIDI フィクスチャで、入力 MIDI イベントが正しいフレームオフセットでプラグインに渡り、出力イベントが正しい `samplePos` / `frameOffset` の MIDI パケットになる。
  - [x] 音声 + MIDI 同時ストリームで両方の `samplePos` が一致し、片方だけのプラグインでも動作する。
  - [x] MIDI イベントの順序入れ替え・重複・欠落・キュー溢れ・停止時に、オーディオ処理がブロック・クラッシュしない。
  - [x] 3 形式（VST2 / VST3 / CLAP）の MIDI フィクスチャで出力イベントを確認する。

### PWN-309: ctl の MIDI ストリーム API

- **優先度**: High
- **依存**: PWN-304, PWN-306, PWN-307
- **状態**: 完了
- **作業**:
  - [x] `network/ctl` の汎用ストリーム API をメディア種別に対応させ、MIDI の送受信 API を追加する。イベントは `samplePos`（または送信時のフレーム位置）とブロック内 `frameOffset`、MIDI データを持ち、事前確保したバッファ・リングで JACK の process callback から非ブロッキングに読み書きできるようにする。
  - [x] MIDI 送信側で、入力されたイベントをサンプル位置順に並べ、`framesPerPacket` ごとの MIDI パケットへエンコードして送る。1 パケットの上限を超える SysEx や範囲外オフセットをエラーにし、送信失敗を統計化する。
  - [x] MIDI 受信側で送信元・`streamId`・`sequence`・`samplePos`・`frameOffset`・`length` を検証し、順序入れ替え・重複・古いイベントを破棄または並べ替えて出力キューへ渡す。
  - [x] `connection.create` / `stream.start` / `stream.close` のライフサイクルを MIDI ストリームでも統一し、既存の疑似入出力・音声ストリーム API と競合しないようにする。
  - [x] MIDI 統計（送信/受信イベント数、破棄数、順序入れ替え数、SysEx 数、送信エラー数）を取得できるようにする。
- **完了条件 / テスト**:
  - [x] MIDI ストリーム API の単体テストで、複数イベントのパケット化・分割、`frameOffset` の境界、SysEx、順序入れ替え・重複・欠落・上限超過を検証する。
  - [x] 音声と MIDI の両ストリームを同時に開いて送受信でき、切断時に両方の UDP/goroutine が解放される。
  - [x] `-race` で MIDI 送受信 API と切断処理に競合がない。

### PWN-310: MIDI ストリームのフィクスチャ・ループバック結合テスト・異常系

- **優先度**: High
- **依存**: PWN-105, PWN-308, PWN-309
- **状態**: 完了
- **作業**:
  - [x] PWN-105 で追加した MIDI フィクスチャを使い、VST2 / VST3 / CLAP の MIDI 入力→プラグイン→MIDI 出力を loopback で検証する。ノートオン/オフ、CC、SysEx のパススルーまたは既知変換を確認する。
  - [x] 音声 + MIDI の同時ストリーム、MIDI 専用（音声入出力なし）プラグイン、音声のみで MIDI ポートなしのプラグインを検証する。
  - [x] 不正な MIDI ペイロード（切り詰め、frameOffset 範囲外、length 不一致、未知ストリーム、SysEx の上限超過）、イベント順序入れ替え・重複・欠落、ストリーム途中停止、プラグインホストクラッシュ、クライアント切断、後始末（プロセス・UDP ポート・TCP 待ち受けの残留なし）を確認する。
  - [x] MIDI イベントの `samplePos` / `frameOffset` が音声ブロックのサンプル位置と一致し、音声と MIDI の同時処理でタイムラインがずれないことを検証する。
  - [x] 既存の音声 `gain` ゴールデン比較テストと `-short` の挙動を維持する。
- **完了条件 / テスト**:
  - [x] `CGO_LDFLAGS=-L/lib go test ./network/... ./runtime/pwnet-... ./cmd/pwnet-... -count=1` が成功する。
  - [x] MIDI を含むループバック・異常系テストが実 JACK / 実 X11 なしで成功する。
  - [x] 異常系テストでプロセス・ソケット・goroutine の残留がない。

---

## Phase 5: `cmd/pwnet-jack` の実装プラン

`cmd/pwnet-jack` は、pwnet の制御クライアントとしてデーモンへ接続し、1 つの任意プラグインを読み込んで、JACK の音声・MIDI ポートと pwnet の音声・MIDI ストリームを橋渡しする検証用クライアントとする。
既存の `plugwith-jack-client` のようなローカルプラグイン直接ロードや GUI 表示は行わない。プラグインは常にエージェント経由の別プロセスで動く。

### PWN-401: `cmd/pwnet-jack` の CLI・設定・制御シーケンス

- **優先度**: High
- **依存**: PWN-202, PWN-304, PWN-309
- **状態**: 完了
- **作業**:
  - [x] `cmd/pwnet-jack/main.go` と実装パッケージ（例: `runtime/pwnet-jack`）を追加し、`network/config` に `pwnet-jack` 用の設定/フラグを追加する。既存の `logging` と環境変数プレフィックス方針に従う。
  - [x] 想定フラグを実装する:
    - `-daemon-url`、`-node-id`、`-target-node-id`
    - `-plugin <path>`、`-plugin-id <id>`、`-format vst2|vst3|clap`（省略時はカタログ/ローカル情報から解決）
    - `-name <JACK client name>`、`-frames-per-packet <frames>`（MTU に収まるよう既定値と検証を設定）
    - `-param <id>=<value>`（PWN-403）、`-log-level` / `-log-file` / `-debug`、`-version`
  - [x] 起動順序を実装する: JACK クライアントを開いてサンプルレートを取得 → `session.create`（JACK のサンプルレート）→ `instance.create` → `instance.create` 結果の実ポート確認 → JACK の音声/MIDI ポート登録 → 音声ストリーム（音声ポートがある場合）と MIDI ストリーム（MIDI 入力/出力がある場合）の `connection.create` → ストリーム開始 → 終了時に接続削除・セッション終了・リソース解放。
  - [x] 起動途中の失敗（プラグイン未発見、ロード失敗、サンプルレート不一致、JACK 接続失敗、ポート登録失敗、音声または MIDI のストリーム開始失敗）で、作成済みのインスタンス・接続・JACK ポート・UDP ソケットをロールバックして終了する。
  - [x] `SIGINT` / `SIGTERM`、JACK shutdown、制御接続切断、`event.instance_lost` / `event.stream_state failed` を検知して安全に終了する。ポート自動接続は行わない。
  - [x] `runtime/pwnetctl` / `network/config` の既存フラグ・挙動と衝突しないよう、共通化できる設定処理だけを共有する。
- **完了条件 / テスト**:
  - [x] `CGO_LDFLAGS=-L/lib go build -o pwnet-jack ./cmd/pwnet-jack` が成功する。
  - [x] フラグ解析・必須チェック・形式解決・起動失敗時ロールバックの単体テストがある。
  - [x] ダミー制御サーバに対して想定順序で要求を送り、終了時にクリーンアップすることをテストできる。

### PWN-402: JACK クライアントと pwnet 音声・MIDI ストリームのブリッジ

- **優先度**: High
- **依存**: PWN-308, PWN-401
- **状態**: 完了
- **作業**:
  - [x] JACK 依存を薄いインターフェース（ポート登録、process/sample-rate/buffer-size/shutdown コールバック、ポート名、JACK MIDI バッファの読み書きなど）で包み、テストでは偽 JACK 実装を使えるようにする。実装は既存 `github.com/xthexder/go-jack` を利用する。
  - [x] インスタンスの実ポート数に応じて `audio_in_N` / `audio_out_N` を登録し、MIDI 入力/出力能力に応じて `midi_in` / `midi_out` を登録する。入力/出力チャネル数が 0 の方向は音声ポートを作らず、MIDI 非対応の方向は MIDI ポートを作らない。音声ポートも MIDI ポートもないプラグインは起動エラーまたは警告として扱う。
  - [x] JACK のサンプルレートがセッションと異なる場合は起動を拒否する。サンプルレート変更コールバックでは再サンプリングせず、エラー終了または明示的な停止として扱う（PWN-001 の方針に従う）。
  - [x] JACK の process callback をリアルタイム安全にする: 割り当て・ロック・チャネル送信・ログ出力を行わず、事前確保した入出力リングへコピーするだけにする。JACK バッファが `framesPerPacket` より大きい場合は複数パケットへ分割し、小さい場合はリングを介して結合する。出力リングが空のときは無音を書く。
  - [x] JACK MIDI の process callback では、`midi_in` のイベントを読み取ってフレーム位置付きで MIDI 入力リングへ積み、MIDI 出力リングのイベントをその JACK サイクルのフレーム位置へスケジュールして `midi_out` へ書く。音声と同じサンプル位置軸を使い、音声バッファと MIDI イベントの時間関係を維持する。MIDI のみのプラグインでも process callback がクロックを進める。
  - [x] ネットワーク側の goroutine が入力リングからパケットを生成して送信し、受信パケットを検証して出力リングへ入れる。音声と MIDI の両方で容量溢れ時に古いデータを落として統計を更新し、JACK callback をブロックしない。SysEx のサイズ上限を超える MIDI イベントは送信せず警告・統計とする。
  - [x] プラグインの latency / tail を取得できた場合、JACK の対応 API があれば出力ポート遅延へ反映し、なければ起動ログまたは周期統計に含める。
  - [x] JACK xrun、リングアンダーラン、ネットワーク損失、プラグイン遅延の統計をログで確認できるようにする（オーディオスレッド外から集計・出力）。
- **完了条件 / テスト**:
  - [x] 偽 JACK の process callback を連続実行し、既知の入力波形がプラグインを経由して出力リングへ戻ることを検証する。
  - [x] JACK の MIDI 入力イベントがプラグインを経由して `midi_out` へ戻り、音声と MIDI のイベントが同じサンプル位置軸で処理されることを検証する。
  - [x] JACK バッファサイズと `framesPerPacket` の大小関係、非対称チャネル、0 入力/0 出力、MIDI 専用プラグインでリングとパケット化が破綻しない。
  - [x] callback 内でブロッキングや無制限のメモリ確保が起きないことをテストまたはコードレビューで確認する。
  - [x] JACK shutdown と制御プレーン失敗の両方から、デッドロックなく終了できる。

### PWN-403: 検証用パラメータ操作（`pwnetctl` / `pwnet-jack`）

- **優先度**: Medium
- **依存**: PWN-202, PWN-401
- **状態**: 完了
- **作業**:
  - [x] `pwnet-jack` の起動時にインスタンスのパラメータ一覧を取得し、名前・ID・値・単位などをログへ出せるようにする（過剰な出力はログレベルで抑制）。`-param <id>=<value>` で起動時に正規化値を設定し、設定失敗は起動エラーにする。
  - [x] `pwnet-jack` 実行中に `event.param_changed` を受け取ったら、ID・値・表示値をログへ出す。ホストからの設定との重複通知を抑止または明示する。
  - [x] `runtime/pwnetctl` の固定 `Format: FormatCLAP` を廃止し、`-format` / カタログ解決 / `-plugin-id` を任意プラグインで使えるようにする。検証用に `-param <id>=<value>` と `-list-params`（または同等の読み取り専用表示）を追加する場合は、既存の疑似入出力シーケンスを壊さない。
  - [x] パラメータ設定を音声処理開始前と開始後のどちらで反映するかを文書化し、テストで固定する。
- **完了条件 / テスト**:
  - [x] `pwnetctl` と `pwnet-jack` の両方で、3 形式のプラグインに対して一覧取得・値設定・変更イベント確認ができる。
  - [x] 起動時設定失敗、未知 ID、読み取り専用パラメータで明確なエラー終了になる。
  - [x] `pwnetctl` の既存フラグと疑似入出力ゴールデンが壊れない。

### PWN-404: `pwnet-jack` の自動テストと手動 runbook

- **優先度**: Medium
- **依存**: PWN-402, PWN-403, PWN-310
- **状態**: 完了
- **作業**:
  - [x] 実 JACK サーバなしで、偽 JACK + 実デーモン/エージェント/プラグインホスト（または loopback ハーネス）を使う結合テストを追加する。JACK の process callback を定期的に呼び、音声と MIDI が往復し、パラメータ設定が音声結果へ反映されることを確認する。
  - [x] 実 JACK での手動確認手順を `docs/network/runbook.md` に追記する:
    - `CGO_LDFLAGS=-L/lib go build -o pwnet-jack ./cmd/pwnet-jack`
    - `pwnet-daemon` / `pwnet-agent -plugin ...` / `pwnet-jack ...` の起動例
    - `jack_lsp` / `jack_connect` で音声ポートと `midi_in` / `midi_out` を確認・接続する手順（自動接続しない前提）
    - VST2 / VST3 / CLAP の各例、非対称/無入力プラグイン、MIDI 専用プラグイン、SysEx・MIDI 1.0 の制限、サンプルレート不一致時のエラー、終了後の残留確認
  - [x] 既存の `pwnetctl` 疑似入出力手順と新経路の使い分けを記載する。
- **完了条件 / テスト**:
  - [x] 自動テストは実 JACK / 実 X11 なしで成功する。
  - [x] runbook のコマンド例と実際のフラグ名・出力が一致している。

### PWN-405: ドキュメント・ビルド・最終受け入れ確認

- **優先度**: Medium
- **依存**: 全タスク
- **作業**:
  - [ ] `README.md`、`docs/network/features.md`、`docs/network/spec.md`、`docs/network/runbook.md` を今回の実装に合わせて更新する。実装済み/未実装の区分（特に任意プラグイン実行、パラメータ、連続音声ストリーム、MIDI ストリーム、`pwnet-jack`）を明示する。
  - [ ] `cmd/pwnet-jack` を必要なビルド定義（`flake.nix` / `default.nix` / CI のビルド対象など、リポジトリで列挙されている場合）へ追加する。
  - [ ] 既存の `plugwith` / `plugwith-jack-client` / VST2 / VST3 ラッパー / `pwnetctl` のビルドとテストに回帰がないことを確認する。
  - [ ] 次の検証コマンドを実行し、結果を記録する:
    - `CGO_LDFLAGS=-L/lib go build -o pwnet-jack ./cmd/pwnet-jack`
    - `CGO_LDFLAGS=-L/lib go test ./... -count=1`
    - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`
    - `CGO_LDFLAGS=-L/lib go vet ./...`
  - [ ] 非スコープ（Wine、Windows / macOS、MIDI 2.0、CLAP note dialect 変換、state、複数インスタンス、グラフ、フェデレーション、IPC 共有）を実装対象に混入させていないことを確認する。
- **完了条件**:
  - [ ] 上記コマンドが成功し、既存の loopback / ゴールデン / 異常系テストも成功する。
  - [ ] 任意の VST2 / VST3 / CLAP プラグインを 1 つ選び、`pwnet-jack` で音声と MIDI を往復させ、パラメータを設定・変更通知で確認できることを runbook に沿って再現できる。

## 作業順序の目安

1. **最優先（縦に通す最小変更）**: PWN-001 → PWN-002 / PWN-003 → PWN-102 / PWN-103 / PWN-104 → PWN-301 → PWN-302 / PWN-303 → PWN-304。
2. **プラグイン任意化の受け入れ**: PWN-101 / PWN-105 → PWN-201 → PWN-202 → PWN-203 / PWN-204。
3. **MIDI の縦通し**: PWN-306 → PWN-307 → PWN-308 / PWN-309 → PWN-310。
4. **検証ツール**: PWN-401 → PWN-402 → PWN-403 → PWN-404。
5. **仕上げ**: PWN-305 → PWN-310 → PWN-405。
