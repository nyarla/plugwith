# plugwith ネットワーク機能ドメイン仕様

- ステータス: PoC（NET-001〜NET-018）と `docs/tasks/done/2026-12-30_001_plugin-with-network.md` の PWN-001〜PWN-405（任意プラグイン実行・パラメータ・連続音声ストリーム・MIDI ストリーム・`pwnet-jack`・ドキュメント/ビルド/最終受け入れ確認）は実装・完了済み。その他の PoC 以降はドラフト（要望・仮定・未確定を含む）
- 参照リビジョン: `fadb9cf`（2026-12-27 時点）
- 関連文書: `docs/network/features.md`（機能一覧・実装状況）、`docs/network/draft.md`（試案）、`docs/network/PoC.md`（PoC ドメイン仕様）、`docs/network/runbook.md`（実行手順）

本仕様は、plugwith のネットワーク対応について現時点で合意または仮置きした
ドメイン仕様をまとめる。プロトコルの詳細、設計の比較、将来案の詳細は
`docs/network/draft.md` を参照する。

現行コードベースでは NET-001〜NET-018 の Linux ネイティブ PoC と PWN-001〜PWN-405 の
任意プラグイン実行・パラメータ・音声/MIDI ストリーム・`pwnet-jack` が
`network/`、`runtime/pwnet-*`、`cmd/pwnet-*` に実装されている。loopback の
自動テストと異常系テストは実装済みで、実 LAN の 2 マシン間確認は任意の
未実施項目として `docs/network/runbook.md` に記録している。PoC 後の最終ゴールと
現行実装の差分は `docs/network/features.md` を参照する。

## 目的と主体

### 決定済み（PoC）

- **主体**: plugwith の開発者。
- **検証したいこと**: Linux ネイティブ環境で、デーモンを経由したプラグインの
  読み込み・制御と、UDP による音声の往復が成立するかを検証する。
- **利用方法**: 開発者が CLI と自動テストで確認する。利用者向けの UX や GUI は
  作らない。
- **この仕様がないと困ること**: ネットワーク対応の制御手順・UDP 音声経路・
  プロセス分離の実現可能性を、Wine 対応や複数デーモン対応へ進む前に
  確認できない。

### 要望（PoC 後）

- PoC の後は、Linux 上で Wine prefix を選んで Windows 版プラグインを
  読み込む経路を優先的に実現する。
- 最終的に Linux / Windows / macOS のプラグインを扱えるようにする。
- 複数のデーモンを連携させ、コントロールクライアントからは 1 つのネットワークとして
  統一的に扱えるようにする。例えば Linux のコントロールクライアントが、Wine 上の
  Windows プラグインと macOS 上のプラグインを同時に読み込み、接続できる。
- 特定のプラグインがプラグイン同士の IPC 空間を共有する必要がある場合に
  対応できるようにする。

## 用語集

| 用語 | 定義 | 分類 |
| --- | --- | --- |
| デーモン | WebSocket を待ち受け、ノード登録、セッション・インスタンス・接続・ストリームの管理とコマンドの中継を行う制御プロセス。音声データは中継しない | 決定 |
| エージェント | エージェントプロセス。プラグインカタログを管理し、プラグインホストの起動・監視・終了を行う | 決定 |
| プラグインホスト | エージェントが起動する別プロセス。1 つのプラグインインスタンスを読み込み、音声処理と UDP 送受信を行う。IPC 共有グループでは複数インスタンスをホストすることがある | 決定 |
| コントロールクライアント | CLI プロセス。デーモンへプラグイン読み込みと接続を要求し、疑似入出力で音声を送受信する | 決定 |
| インスタンス | プラグインホスト上で生成された 1 つのプラグインインスタンス | 決定 |
| ストリーム | 1 つの接続に対応する片方向の UDP 通信 | 決定 |
| セッション | インスタンスとストリームの集合およびそのライフサイクルを管理する単位 | 決定 |
| 疑似入出力 | JACK や実音声デバイスを使わず、既知のテスト信号・ファイル・メモリ上のデータでコントロールクライアントの音声入力と出力を模擬する仕組み | 決定 |
| CLAP gain フィクスチャ | `lib/clap/testdata/gain.c` の既存テスト用 CLAP プラグイン | 決定 |
| 実行環境 | プラグインホストを動かす環境。Linux ネイティブ、Wine prefix、Windows ネイティブ、macOS ネイティブなど | 仮定 |
| デーモン連携（フェデレーション） | 複数のデーモンが相互に接続し、ノード・カタログ・セッション操作を統一ビューで扱う仕組み | 仮定 |
| IPC 共有グループ | プラグイン同士が同一プロセス内のグローバル、共有メモリ、名前付きオブジェクトなどの IPC 空間を共有する必要があるインスタンス群 | 仮定 |

## スコープ

### 対象

#### PoC（決定）

- Linux ネイティブ環境のみを対象とする。
- 4 プロセス構成とする。
  - デーモン
  - エージェント
  - プラグインホスト（プラグインを読み込む別プロセス）
  - コントロールクライアント
- PoC の最小構成として、1 つのプラグインインスタンスと 1 本の音声ストリームを
  扱う。
- 最初に通すプラグインは CLAP の既存 `gain` フィクスチャ 1 つのみとする。
- コントロールクライアントは JACK を使わず、疑似入出力で音声を送受信する。
- 制御は WebSocket、音声は UDP で送る。
- 自動テストは同一マシン内の loopback UDP で行う。実 LAN の 2 マシン間確認は
  任意の手動確認とする。

#### PoC 後（要望・仮定）

- Wine prefix 上の Windows プラグインの実行（PoC 後の優先課題）。
- 複数デーモンの連携と、Linux コントロールクライアントからのクロスプラットフォーム
  プラグイン利用。
- ネイティブ Windows / macOS プラグインホスト。
- プラグイン間 IPC 共有グループ。
- MIDI ストリーム、パラメータ、state、JACK ブリッジ、複数ストリーム・
  複数インスタンス・ホスト間接続。
- 上記の詳細な設計は `docs/network/draft.md` の試案に従う（未確定を含む）。

### 非目標

#### PoC（決定）

- **Wine、Windows / macOS プラグインホスト**: PoC 後の優先課題であり、今回は Linux
  ネイティブの最小経路を検証するため。
- **複数デーモンのフェデレーション**: 単一デーモンで制御と UDP 経路の
  成立を確認してから扱うため。
- **IPC 共有グループ**: 最初は 1 インスタンス 1 プラグインホストの分離を前提とするため。
- **MIDI、パラメータ、state、GUI、JACK ブリッジ**: 音声ストリームとプロセス
  分離の検証を優先するため。
- **複数ストリーム、fan-out、循環グラフ**: 1 プラグイン・1 ストリームの最小
  構成に絞るため。
- **ジッタバッファ調整、クロックドリフト補正、再送**: loopback での最小経路
  確認を優先するため。
- **認証、暗号化、NAT 越え、永続化、自動再起動**: 信頼できる LAN 前提の PoC
  であり、最小構成を優先するため。
- **利用者向け UI**: 開発者が CLI と自動テストで検証するため。

#### v1 全体（仮定）

- インターネット越え、NAT 越え、WAN 向けの輻輳制御。
- 制御・音声の暗号化、証明書ベース認証、ユーザー管理。
- サンプル精度の跨マシン同期。
- プラグイン GUI のリモート転送。
- デーモンによる音声中継・フェイルオーバー、状態レプリケーション・
  合意形成・自動フェイルオーバー。
- プラグインの自動配布、自動更新、オフラインレンダリング。
- Windows / macOS 上でのローカル音声バックエンド（CoreAudio / WASAPI /
  ASIO など）の実装。

## 入出力

| 種別 | 内容 | 由来 / 行き先 | 境界の外側か |
| --- | --- | --- | --- |
| 制御要求・応答（PoC） | WebSocket 上の JSON メッセージ（接続登録、セッション作成、プラグイン読み込み、接続作成、ストリーム制御、終了） | コントロールクライアント / エージェント ↔ デーモン | いいえ |
| ローカル制御 IPC（PoC） | プラグインホストの起動、プラグイン読み込み、インスタンス破棄、ストリーム設定の指示 | エージェント → プラグインホスト | いいえ |
| 音声データ（PoC） | 1 本のストリームの音声フレームを載せた UDP パケット | コントロールクライアント ↔ プラグインホスト | いいえ |
| テスト用疑似入力（PoC） | 既知の波形・テスト信号 | テストハーネス → コントロールクライアント | いいえ |
| テスト用疑似出力（PoC） | 受信した音声フレーム | コントロールクライアント → テストハーネス | いいえ |
| プラグイン音声（PoC） | ストリームから受け取った音声をプラグインへ渡し、処理結果をストリームへ返す | プラグインホスト内の CLAP gain フィクスチャ | いいえ |
| エージェント設定（PoC） | 使用するプラグインフィクスチャのパス、待ち受けポートなど | 運用者 → エージェント | はい |
| ログ・エラー出力（PoC） | 制御エラー、プロセス終了、試験結果 | 各プロセス → 開発者・テストハーネス | はい |
| デーモン間制御（PoC 後） | ピア接続、カタログ同期、クロスデーモンの要求転送 | デーモン ↔ デーモン | いいえ |
| 将来の制御・データ（PoC 後） | パラメータ、state、MIDI、複数ストリームの設定とデータ | コントロールクライアント / エージェント / プラグインホスト間 | いいえ |

## 制御プレーン PoC メッセージ仕様（NET-001 で確定）

制御プレーンの JSON メッセージ型と検証規則は `network/proto` に実装し、
デーモン・エージェント・コントロールクライアントで共有する。

### 共通エンベロープ

エンベロープは次のフィールドを持つ。

| フィールド | 必須 | 内容 |
| --- | --- | --- |
| `v` | はい | プロトコルバージョン。整数 `1` のみ受け付ける |
| `type` | はい | メッセージ種別。既知の種別のみ受け付ける |
| `id` | はい | 送信ノード内で一意な空でないメッセージ ID |
| `replyTo` | 応答時 | 応答先の要求 `id` |
| `sessionId` | セッション操作時 | セッション ID。`session.close`、`instance.*`、`connection.*`、`stream.*`、`event.*` で必須 |
| `ok` | 応答時 | 応答の成否。要求・イベントでは省略する |
| `payload` | 要求・イベント時 | 型付きペイロード。JSON オブジェクトでなければならない |
| `result` | 成功応答時 | 型付き結果。`ok: true` のとき必須の JSON オブジェクト |
| `error` | 失敗応答時 | `{"code": "...", "message": "..."}`。`ok: false` のとき必須 |

要求・イベントは `ok` / `replyTo` / `result` / `error` を持たない。応答は
`ok` を持ち、`ok: true` なら `result` のみ、`ok: false` なら `error` のみを
持つ。応答に `payload` を含めず、要求・イベントに `result` / `error` を
含めない。`error` 種別は `ok: false` と `error` を持ち、`replyTo` は任意とする。
`welcome` と `heartbeat.ack` は応答専用の種別であり、要求として送れない。
`docs/network/draft.md` にある `session.start` / `session.stop` / `stream.ready` は
PoC のタスク一覧に含まれないため、NET-001 のメッセージ型には含めない。

### メッセージ種別と型

| 種別 | 要求・イベントの Go 型 | 成功応答の結果型 |
| --- | --- | --- |
| `hello` | `Hello` | `welcome` の `Welcome` |
| `welcome` | （応答専用） | `Welcome` |
| `heartbeat` | `Heartbeat` | `heartbeat.ack` の `HeartbeatAck` |
| `heartbeat.ack` | （応答専用） | `HeartbeatAck` |
| `session.create` | `SessionCreate` | `SessionCreated` |
| `session.close` | `SessionClose` | `SessionClosed` |
| `instance.create` | `InstanceCreate` | `InstanceInfo` |
| `instance.destroy` | `InstanceDestroy` | `InstanceDestroyed` |
| `connection.create` | `ConnectionCreate` | `ConnectionInfo` |
| `connection.remove` | `ConnectionRemove` | `ConnectionRemoved` |
| `stream.open` | `StreamOpen` | `StreamOpenResult` |
| `stream.start` | `StreamStart` | `StreamStartResult` |
| `stream.close` | `StreamClose` | `StreamCloseResult` |
| `event.instance_lost` | `EventInstanceLost` | （イベント） |
| `event.stream_state` | `EventStreamState` | （イベント） |
| `event.param_changed` | `EventParamChanged` | （イベント） |
| `error` | （エラー専用） | — |

`hello` の要求は `role`（`ctl` / `agent`）、任意の能力・UDP エンドポイント・
カタログを持つ。`welcome` の結果は `nodeId` を必須とする。`session.create` は
正の `sampleRate` を必須とする。`instance.create` は `plugin`（`format` と
`id` または `path`）を必須とする。`connection.create` は `source` /
`destination` のエンドポイント参照を必須とする。`stream.open` は正の
`streamId`、`media`（`audio` / `midi`）、`sampleRate`、`framesPerPacket` と、
音声ストリームでは正の `channels` を必須とする。`stream.start` と
`stream.close` は正の `streamId` を必須とする。イベントは対象の
`instanceId` / `streamId` と、必要に応じて状態・エラー・パラメータ情報を持つ。
`event.param_changed` はプラグイン処理中に発生したパラメータ変更をプラグインホスト → エージェント → デーモン → セッション所有者の順で配送する（PWN-203）。
`event.stream_state` の `packetsReceived` / `packetsLost` は任意の統計フィールド
として定義する。
PWN-001 で追加する `param.list` / `param.get` / `param.set`、非対称チャネル・
MIDI メディア・追加メタデータ・パラメータ変更イベントの正確な契約は、後述の
「任意プラグイン実行・パラメータ・音声/MIDI ストリーム仕様（PWN-001 で確定）」
に定義する（実装は PWN-002 以降）。

### 検証とエラー

- 不正な JSON、JSON オブジェクト以外の入力、フィールド型の不一致、必須
  フィールド欠落、`payload` / `result` の型不一致、応答フィールドの矛盾は
  `invalid_message` を返す。
- `v` が `1` 以外の整数なら `unsupported_version` を返す。
- 未知の `type` は `unsupported_message` を返す。
- エラーは常に `{"code", "message"}` の構造化された `Error` に変換し、
  呼び出し側はデコード結果をエラー応答へ変換できる。不正入力でパニック
  させず、プロセスを落とさない。
- 未知のフィールドはエンベロープ・ペイロード・結果・エラーの各階層で
  無視する（将来の追加フィールドとの互換性のため）。未知フィールドは
  再エンコード時には保持しない。
- エラーコードは固定の文字列（`invalid_message`、`unsupported_version`、
  `unsupported_message`、`unknown_session`、`unknown_instance`、
  `plugin_not_found`、`plugin_load_failed`、`environment_unavailable`、
  `architecture_mismatch`、`sample_rate_mismatch`、`port_not_found`、
  `connection_conflict`、`udp_unreachable`、`ipc_group_unavailable`、
  `ipc_group_conflict`、`timeout`、`node_unavailable`、`peer_unavailable`、
  `state_too_large`、`permission_denied`）を使う。PWN-001 でパラメータ用に
  `parameter_not_found`、`parameter_read_only`、`invalid_parameter_value` を
  追加確定する（実装は PWN-002）。

## 制御プレーン WebSocket トランスポート（NET-002 で確定）

制御プレーンの WebSocket 接続、JSON text frame の送受信、要求応答の
対応付け、タイムアウト、イベント受信は `network/transport` に実装し、
デーモン・エージェント・コントロールクライアントで共有する。

### 採用ライブラリとビルド

- 採用ライブラリ: `github.com/coder/websocket` v1.8.17。
- ライセンス: ISC（寛容なオープンソースライセンス）。
- 本パッケージ以外の実行時依存は追加されない。Go 1.26 以降を要求し、
  本リポジトリの Go バージョンと一致する。
- `go.mod` / `go.sum` に追加し、`default.nix` の `vendorHash` を更新した。
  CI は既存の Go modules 取得でビルドでき、追加のシステム依存は不要。
- 候補比較: `gorilla/websocket` も RFC 6455 対応・追加依存なしだが、
  `coder/websocket` のコンテキスト対応 API と `http.Handler` 統合、
  ISC ライセンス、Go 1.26 対応を評価して採用した。

### 接続とフレーム

- エンドポイントは `ws://<host>:<port>/v1/control`（PoC は平文 `ws://`）。
  サーバは `/v1/control` 以外のパスを 404 で拒否する。`ServerOptions.Path`
  で受理パスを差し替えられ、空のときは `DefaultPath`（`/v1/control`）を使う。
- 生成するメッセージ ID の既定接頭辞は `DefaultIDPrefix`（`msg-`）。
  `ClientOptions.IDPrefix` / `ServerOptions.IDPrefix` で差し替えられる。
- 制御メッセージは JSON の text frame のみを送受信する。binary frame は
  無効メッセージとして扱う。
- 1 メッセージの受信上限は既定 8 MiB（`DefaultMaxMessageBytes`）。
  設定で変更でき、超過は無効メッセージとして扱う。
- サーバは既定で同一ホストからの接続（Origin 検証）のみ受け付ける。
  クロスオリジンを許可する設定は `ServerOptions.OriginPatterns` または
  `ServerOptions.InsecureSkipVerify` を明示した場合のみ有効にする。
- トランスポートの書き込みタイムアウト既定値は 10 秒
  （`transport.DefaultWriteTimeout`）とする。
- メッセージのエンコード・デコードと検証は `network/proto` を使う。

### 要求応答・タイムアウト・イベント

- 要求・応答は `network/proto` の共通エンベロープと `id` / `replyTo` で
  対応付ける。トランスポートが接続内で一意な `id` を採番し、複数の
  同時要求を送信しても応答を要求元へ正しく返す。
- 応答の `ok: false` はトランスポートエラーではなく `network/proto` の
  `*proto.Error` として要求元へ返す。
- タイムアウトは呼び出し側の `context` または要求ごとのタイムアウトで
  指定する。期限切れは `ErrTimeout`（`context.DeadlineExceeded` も含む）を
  返し、待機中の要求を削除する。呼び出し側の context がキャンセル済み・
  期限切れの場合は送信前にそのエラー（期限切れは `ErrTimeout`）を返し、
  接続は維持する。実際のフレーム送信にはトランスポート所有の
  `WriteTimeout` を使い、送信中に `WriteTimeout` を超えた場合は部分フレーム
  送出の可能性があるため接続を閉じる。期限切れ後に届いた遅延応答は破棄し、
  接続は継続して利用できる。
- サーバもコントロールクライアントも、相手から送られた要求をハンドラで処理できる。
  ハンドラは型付き結果または `*proto.Error` を返し、未登録・不正な結果は
  構造化エラー応答にする。ハンドラの panic はプロセスを落とさずエラー
  応答へ変換する。`ServerOptions.ConnHandler` / `ClientOptions.ConnHandler`
  （`transport.ConnRequestHandler`）を指定すると、要求を受け取った
  `*transport.Conn` を引数に受け取れる。`Handler` と併用した場合は
  `ConnHandler` を優先する。
- イベントは要求と同じエンベロープで応答なしに送信し、受信側では
  到着順に `Conn.Events()` の channel へ届ける（既定バッファ 64、設定可能）。
  バッファが満杯のときは受信ループを待機させてバックプレッシャーをかけ、
  イベントを落とさない。この間は同一接続の要求応答も停止するため、購読側は
  `Events()` を継続して読むか、イベントが不要になったら接続を閉じる必要が
  ある。接続終了時に channel を閉じる。
- 対応する要求が存在しない応答（タイムアウト後の遅延応答など）は破棄する。
- PoC は信頼できる LAN 前提で認証を行わないため、同一接続上の相手が
  `replyTo` を偽装した応答を送ることは既知の制約として許容する。

### エラーと切断

- `ErrDisconnected`: 接続断、相手からの切断、または送受信失敗。待機中の
  要求はこのエラーで解除される。
- `ErrInvalidMessage`: text frame 以外、JSON 不正、プロトコル検証失敗、
  サイズ超過。該当接続を WebSocket のポリシー違反で閉じるが、プロセスと
  サーバの他の接続は維持する。不正メッセージでパニックしない。
- `ErrTimeout`: 要求の期限切れ。
- `Conn.Close()` は待機中の要求を `ErrDisconnected` で解除し、WebSocket の
  クローズハンドシェイク（正常終了時はピアが `StatusNormalClosure` を
  観測する）を行う。冪等に呼び出せる。
- サーバは接続を追跡し、コンテキストキャンセルや `Shutdown` で待ち受けと
  全接続を閉じる。

## UDP 音声パケット仕様（NET-003 で確定）

PoC のデータプレーンでコントロールクライアントとプラグインホストが共有する UDP 音声パケットは
`network/audio` に実装する。デフォルト値は次のとおりで、`network/audio.Config`
と `Codec` により後から差し替えられる。`DefaultConfig()`、`DefaultCodec()`、
パッケージ関数はこのデフォルト値を使う。

### デフォルトパラメータ

| 項目 | デフォルト値 |
| --- | --- |
| サンプルレート | 48000 Hz |
| チャンネル数 | 2 |
| `framesPerPacket` | 128 |
| サンプル形式 | float32 planar（リトルエンディアン） |
| ヘッダ長 | 32 バイト |
| 音声ペイロード長 | 1024 バイト（128 × 2 × 4） |
| 1 パケット長 | 1056 バイト（ヘッダ込み） |
| UDP パケット上限 | 1200 バイト（IP フラグメントを避ける既定上限） |
| パケット形式バージョン | 1 |
| マジック | ASCII `PWDP` |

- `Config` の項目は `SampleRate`、`Channels`、`FramesPerPacket`、
  `MaxPacketSize`、`Version`、`Magic`。`NewCodec(config)` は設定を検証して
  `Codec` を返し、`Codec.Config()` で設定のコピーを取得できる。
- 32 バイトのヘッダ配置と float32 planar（リトルエンディアン）のサンプル
  形式はワイヤ形式として固定であり、`Config` では変更しない。
- 派生サイズは `Config.PayloadSize()` / `PacketSize()` / `MaxPayloadSize()`
  で取得できる。`MaxPacketSize` は `HeaderSize` より大きく
  `HeaderSize + 65535` 以下であること、
  `FramesPerPacket * Channels * 4 <= MaxPayloadSize()` であることを要求する。
- サンプルレートとチャンネル数は UDP ヘッダに含めない。制御プレーンで
  合意したストリーム設定を `Config` に反映する。PoC はデフォルト値を使う。
- 1 パケットの `frames` は設定された `FramesPerPacket` と一致しなければ
  ならない。音声サンプルはチャンネル優先の planar で
  `ch * frames + frame` の順に並べる。

### ヘッダとペイロード

数値はすべてリトルエンディアン。全パケットは 32 バイトの固定ヘッダと
可変長ペイロードからなる。

| オフセット | サイズ | フィールド | 内容 |
| --- | --- | --- | --- |
| 0 | 4 | `magic` | `Config.Magic`（デフォルトは `"PWDP"`） |
| 4 | 1 | `version` | `Config.Version`（デフォルトは `1`、0 は設定不正） |
| 5 | 1 | `media` | `1` = audio、`2` = midi（音声デコーダは `1`、MIDI デコーダは `2` のみ受理） |
| 6 | 2 | `flags` | bit0 = discontinuity、bit1 = silence。他のビットは 0 のみ受理 |
| 8 | 8 | `streamId` | 制御プレーンが割り当てたストリーム ID（0 は不正） |
| 16 | 4 | `sequence` | ストリームごとのパケット連番。uint32 でラップする |
| 20 | 2 | `frames` | このパケットが覆うフレーム数。設定の `FramesPerPacket` と一致 |
| 22 | 2 | `payloadLen` | ペイロードのバイト数。設定の `MaxPayloadSize()` 以下（デフォルトは `1168`） |
| 24 | 8 | `samplePos` | ペイロード先頭フレームのソース時刻（サンプル位置） |

音声ペイロードは次の planar float32（各サンプル 4 バイト、リトルエンディアン）
とする。

```
ch0[0..frames-1] ch1[0..frames-1] ... chN-1[0..frames-1]
```

- 音声では `payloadLen == frames * channels * 4` でなければならない。
- `streamId` / `sequence` / `samplePos` / `flags` はコーデックが保持する。
  連番の連続性、サンプル位置の順序、重複・欠落の判定は受信側のストリーム
  処理で扱い、NET-003 のコーデックでは検証しない。

### 検証とエラー

- `network/audio` は `Config` / `NewCodec` / `DefaultConfig` /
  `DefaultCodec`、`Codec.ValidateHeader` / `EncodeHeader` / `DecodeHeader` /
  `EncodeAudio` / `AppendAudio` / `DecodeAudio` / `DecodeAudioInto` を
  提供する。パッケージ関数（`EncodeHeader` など）は `DefaultCodec()` を
  使う。`DecodeAudio` は受信側が扱う期待 `streamID` を受け取る。
  PWN-306 で `DefaultMIDIConfig` / `DefaultMIDICodec` / `Codec.EncodeMIDI` /
  `Codec.AppendMIDI` / `Codec.DecodeMIDI` / `Codec.DecodeMIDIInto` と対応する
  パッケージ関数を追加した。`Config.Media` は `audio` / `midi` を選び、ゼロ値は
  既存の音声設定リテラルとの互換のため `MediaAudio` として扱う。
- 切り詰めヘッダ、マジック不一致、未知の `media`、未知の `flags`、
  0 の `streamId` / `frames`、`frames` の設定不一致、`payloadLen` の不一致、
  ペイロードの切り詰め、余分な末尾バイト、`MaxPacketSize` / payload 上限超の
  パケットは `ErrInvalidPacket` として拒否する。
- パケットの `version` が設定された `Config.Version` と異なる場合は
  `ErrUnsupportedVersion`、期待 `streamID` と異なるパケットは
  `ErrUnknownStream` を返す。
- 不正な `Config`（0 のサンプルレート・チャンネル数・`framesPerPacket`・
  `Version`、4 バイトでない `Magic`、`HeaderSize` 以下の `MaxPacketSize`、
  `HeaderSize + 65535` を超える `MaxPacketSize`、`MaxPayloadSize()` を
  超えるペイロード）や期待 `streamID` が 0 のデコードは
  `ErrInvalidConfig` を返す。`NewCodec` は不正な設定を拒否し、nil や
  zero-value の `Codec` のメソッドも `ErrInvalidConfig` を返す。
- 検証はサンプル領域の確保より前に完了する。受理するペイロードは
  `MaxPayloadSize()` 以下かつ `payloadLen` フィールドの上限 65535 バイト
  以下なので、デコード時のサンプル割り当ては最大 16383 要素に収まる
  （デフォルト設定では最大 292 要素）。`DecodeAudioInto` は十分な容量の
  呼び出し側スライスを再利用する。
- 不正パケットではパニックせず、未初期化の `AudioPacket` とエラーを返す。
  エンコード失敗時は `AppendAudio` の出力先を変更しない。
- 音声デコーダは `media = 1`（audio）のみ受理し、MIDI パケットは拒否する。
  MIDI コーデックのペイロード・MIDI メッセージ検証とバッファ再利用は
  「MIDI ストリーム」節および PWN-306 の実装に従う。

## PoC 設定と CLI 引数（NET-004 で確定）

デーモン、エージェント、プラグインホスト、コントロールクライアントの 4 プロセス
設定型、既定値、検証、CLI 引数解析は `network/config` に実装し、各
実行ファイルで共有する。PoC の設定方法は JSON 設定ファイルではなく CLI
フラグのみとする（Go 標準の `flag.FlagSet` を使い、`-flag value` と
`-flag=value` を受け付ける）。`ParseDaemon` / `ParseAgent` / `ParsePluginHost` /
`ParseCtl` が既定値へフラグを適用し、検証を通った設定だけを返す。

- `-h` / `--help` は `flag.ErrHelp` を返す（終了コードは呼び出し側で扱う）。
- 未知のフラグや数値として不正なフラグ値は `flag.FlagSet` のエラーになる。
- 位置引数が残る場合は `ErrUnexpectedArgs` を返す。
- 解析・検証に失敗した場合はゼロ値の設定とエラーを返し、プロセス起動前に
  失敗させる。

### 設定型と既定値

| 型 | フィールド | 既定値 | 必須・備考 |
| --- | --- | --- | --- |
| `AudioConfig` | `SampleRate` / `Channels` / `FramesPerPacket`、任意で `MaxPacketSize` / `Version` / `Magic` | `48000` Hz / `2` ch / `128` frames、任意項目のゼロ値は `network/audio` の既定値（`1200` bytes / `1` / `PWDP`） | 全プロセス共通。`Config` の差し替え値を CLI から渡せる |
| `UDPConfig` | `BindHost` / `PortMin` / `PortMax` | `127.0.0.1` / プラグインホスト `20000`–`20099`（コントロールクライアントは `20100`–`20199`） | 待ち受けホストと包含ポート範囲 |
| `DaemonConfig` | `ListenAddr`, `Audio`, `Logging` | `127.0.0.1:7070`, 上記音声既定値, `logging.DefaultConfig()`（`info`） | `ListenAddr` は WebSocket 待ち受けアドレス。`Logging` は不正なレベルを `ErrInvalidConfig` で拒否する |
| `AgentConfig` | `DaemonURL`, `NodeID`, `PluginHostPath`, `PluginPaths`, `UDP`, `Audio`, `Logging` | `ws://127.0.0.1:7070/v1/control`, `agent-1`, `pwnet-plugin-host`, なし, プラグインホスト UDP 範囲, 音声既定値, `logging.DefaultConfig()`（`info`） | `PluginPaths` は 1 つ以上必須。`Logging` は不正なレベルを `ErrInvalidConfig` で拒否する |
| `PluginHostConfig` | `PluginPath`, `UDP`, `Audio`, `MaxFrameBytes`, `Logging` | なし, プラグインホスト UDP 範囲, 音声既定値, `0`（プラグインホスト既定の 64 KiB）, `logging.DefaultConfig()`（`info`） | `PluginPath` は必須。`MaxFrameBytes` は正の値をローカル IPC 上限として使う。`Logging` は不正なレベルを `ErrInvalidConfig` で拒否する |
| `CtlConfig` | `DaemonURL`, `NodeID`, `UDP`, `Audio`、任意で `PluginPath` / `PluginID` / `TargetNodeID` / `Duration`（NET-014 で追加）、`OutputPath`（NET-016 で追加） | 上記 URL, `ctl-1`, コントロールクライアント UDP 範囲, 音声既定値, 空 / 空 / 空 / `0` / 空 | `PluginPath` / `PluginID` の少なくとも一方はコントロールクライアント実行時の制御シーケンスで必須。`OutputPath` は疑似出力 JSON の保存先 |

デーモンの設定が受け付ける制御 WebSocket パスは既定の `/v1/control` に
固定する（トランスポート自体は `ServerOptions.Path` で差し替え可能）。
プラグインホストとコントロールクライアントの UDP 既定範囲は loopback の自動テストで衝突しない
よう分ける。
`DefaultAudioConfig` / `DefaultPluginHostUDPConfig` / `DefaultCtlUDPConfig` と
各プロセスの `Default*Config` が既定値を提供する。`DefaultAgentConfig` は
プラグイン許可パスが空、`DefaultPluginHostConfig` はプラグイン指定が空なので、
そのままでは `ErrMissingField` で無効になる。

### CLI フラグ

| プロセス | フラグ |
| --- | --- |
| デーモン | `-listen`, `-log-level`, `-log-file`, 音声フラグ |
| エージェント | `-daemon-url`, `-node-id`, `-plugin-host`, `-plugin`（複数回指定可）, `-log-level`, `-log-file`, `-udp-host`, `-udp-port-min`, `-udp-port-max`, 音声フラグ |
| プラグインホスト | `-plugin`, `-max-frame-bytes`, `-log-level`, `-log-file`, `-udp-host`, `-udp-port-min`, `-udp-port-max`, 音声フラグ |
| コントロールクライアント | `-daemon-url`, `-node-id`, `-plugin`, `-plugin-id`, `-target-node-id`, `-duration`, `-output`, `-udp-host`, `-udp-port-min`, `-udp-port-max`, 音声フラグ |

音声フラグは `-sample-rate` / `-channels` / `-frames-per-packet` と、
任意の `-max-packet-size` / `-packet-version` / `-magic`。任意の 3 フラグは
`0` または空文字で `network/audio` の既定値を使う。`-max-frame-bytes` は
プラグインホストのローカル IPC フレーム上限（`0` で `DefaultMaxFrameBytes`）を指定する。
各フラグの既定値は上表のとおり。`-plugin` はエージェントでは許可プラグイン
パスの列挙（指定順を保持）、プラグインホストでは読み込む 1 プラグインのパスを表す。
PoC のコントロールクライアントは NET-004 時点では接続先・ノード ID・UDP・音声設定のみを
設定型で扱い、プラグイン選択は NET-014 の制御操作で扱う。NET-014 でコントロールクライアント
制御用の任意フラグ `-plugin` / `-plugin-id` / `-target-node-id` / `-duration` を
追加した（`-duration` はストリーム開始から停止までの待ち時間、既定 `0`）。
NET-016 で疑似出力 JSON の保存先を指定する `-output` を追加した。
`-plugin` / `-plugin-id` はコントロールクライアント実行時に少なくとも一方が必要である。
PWN-403 で `-format vst2|vst3|clap`、`-list-params`、`-param <parameterId|index:n>=<value>`、
`-log-param-changes` を追加し、形式省略時はローカルで `format.Detect` できればその形式、
できなければデーモンがエージェントカタログから解決する。
ログ設定はコマンド別の環境変数（`PWNET_DAEMON_LOG_*` / `PWNET_AGENT_LOG_*` /
`PWNET_PLUGIN_HOST_LOG_*`）を最初に読み、未指定の項目はグループ共通の
`PWNET_LOG_LEVEL` / `PWNET_LOG_FILE`、さらに共通の `PLUGWITH_LOG_LEVEL` /
`PLUGWITH_LOG_FILE` にフォールバックする。`-log-level` / `-log-file` は環境変数より
優先する。環境変数のログレベルが不正でも、`-log-level` を明示した場合は CLI の
値を優先して環境変数側のエラーにしない。`pwnet-plugin-host` のログの既定出力先は
標準エラー出力で、`-log-file` を指定するとファイルへ追記する。

### 検証とエラー

- 待ち受けアドレスは `host:port` 形式で、ホストが空でなく、数値ポートが
  `1`–`65535`、ホストが解決可能（`net.ResolveTCPAddr`）であること。IPv6 は
  `[::1]:7070` のようにブラケット表記する。
- `DaemonURL` は `ws` / `wss`、ホストと明示的な数値ポート `1`–`65535`、
  パスが `/v1/control` と完全一致し、解決可能で、ユーザー情報・クエリ・
  フラグメントを持たないこと。
- `UDPConfig` はバインドホストが空でなく解決可能（IPv6 はブラケットなしの
  ホスト値）、`PortMin` / `PortMax` が `1`–`65535` で `PortMin <= PortMax`
  であること。範囲は単一ポート（min == max）も許可する。
- `AudioConfig` は `network/audio` のデフォルトコーデック制約（正の
  サンプルレート・チャンネル数・フレーム数、ペイロードが `MaxPayloadSize`
  以下）を満たすこと。任意の `MaxPacketSize` / `Version` / `Magic` を
  指定した場合は、その値で検証した `network/audio.Config` の制約に従う。
- 必須文字列（`NodeID`, `PluginHostPath`, `PluginPaths` の各要素、`PluginPath`）は
  空白のみを不可とし、パスは NUL、ID は NUL・改行を含まないこと。
  `CtlConfig.OutputPath` は空を許容するが、空でない場合は空白のみや NUL を含む
  パスを設定エラーで拒否する。
  プラグイン・プラグインホストのパスがファイルシステム上に実在するかは設定検証では
  確認せず、起動時のプロセス起動・プラグイン読み込みでエラーにする。
- CLI の数値フラグは `uint64` として解釈してから上限（`uint32` / `uint16`）を
  検証し、桁あふれで巻き戻さない。
- 検証エラーは `ErrInvalidConfig` / `ErrMissingField` / `ErrInvalidAddress` /
  `ErrInvalidPortRange` / `ErrInvalidAudio` / `ErrUnexpectedArgs` をラップし、
  フィールド名と不正値をメッセージに含める。不正設定・不正引数でパニック
  しない。

## CLAP `gain` フィクスチャと期待出力（NET-005 で確定）

PoC の受け入れテストで比較するプラグインフィクスチャ、固定入力、初期
パラメータ、ゴールデン出力、比較方法を `network/fixture` と
`internal/clapfixture` に固定する。

### フィクスチャのビルド

- 使用するフィクスチャは `lib/clap/testdata/gain.c` のデフォルトビルド
  （追加の `PWCLAP_*` マクロなし）で、プラグイン形式は `clap`、プラグイン ID は
  `jp.nyarla.plugwith.gain` とする。
- 共通ビルダー `internal/clapfixture` が `lib/clap/include` と
  `lib/clap/testdata` をリポジトリルートから解決し、出力先ディレクトリへ
  `.clap` 共有ライブラリをビルドする。`CC` 環境変数が未設定なら `cc` を使う。
- コンパイル引数は既存テストと同じ
  `-std=c11 -shared -fPIC -O0 -Wall -Wextra -Werror -I <repo>/lib/clap/include`
  にフィクスチャ固有フラグ、ソース、`-lm` を付ける。Linux ネイティブのみを
  対象とする。
- `lib/clap`、`format/clap`、`network/fixture` のテストはこの共通ビルダーを
  使う。`network/fixture.BuildGainCLAP(dir)` は出力先ディレクトリを受け取り、
  ビルドした `gain.clap` のパスを返す。

### 固定パラメータと入力波形

| 項目 | 固定値 |
| --- | --- |
| サンプルレート | 48000 Hz |
| チャンネル数 | 2 |
| `framesPerPacket` / 処理ブロックサイズ | 128 フレーム |
| 処理ブロック数 | 4 |
| 合計フレーム数 | 512 フレーム |
| 初期パラメータ | ID `1`（Gain）= `-6` dB、その他はフィクスチャ既定値 |
| MIDI / transport / process context | 使用しない |

入力波形は `ramp-pair-v1` と呼び、全 512 フレームについて次の式で生成する。
チャンネル優先の planar 配置 `Samples[ch*Frames+frame]` とする。

```
ramp(frame) = float32(frame - 256) / float32(256)
channel 0   = ramp(frame)
channel 1   = ramp((frame + 128) mod 512)
```

分母が 2 の冪なので各入力サンプルは float32 で正確に表現され、同じ入力は
環境によらず再現できる。`network/fixture.InputSamples()` が全フレーム、
`InputBlock(block)` / `BlockSamples(samples, block)` が 1 パケット分の
planar サンプルを返す。

### ゴールデン出力と比較

- 固定入力と初期パラメータに対する期待出力を
  `network/fixture/testdata/gain_golden.json` にゴールデンデータとして保存する。
  ファイルには形式・プラグイン ID・波形名・音声パラメータ・初期 Gain・許容誤差と、
  512 フレーム分の期待サンプル（チャンネル優先 planar、float32）を記録する。
- `network/fixture.LoadGolden()` はゴールデンを読み込み、メタデータが固定契約と
  一致すること、サンプル数が `2 * 512` であること、全サンプルが有限であることを
  検証する。`Golden.Block(block)` は 1 パケット分の期待サンプルを返す。
- `network/fixture.CompareSamples(actual, want)` が受け入れテスト用の比較関数で、
  サンプル数を完全一致させ、各サンプルが有限であり
  `|actual - want| <= 1e-6`（絶対誤差、`network/fixture.Tolerance`）を満たすことを
  要求する。フレーム数・チャンネル数・順序の不一致と NaN / Inf は許容しない。
- フィクスチャ出力の再現テストでは、`gain.clap` を 48000 Hz、min/max とも
  128 フレームで activate し、Gain を `-6` dB に設定して 128 フレームずつ
  4 ブロック処理した結果をゴールデンと比較する。
- ゴールデンを再生成する場合は
  `go test ./network/fixture -run TestGainFixtureMatchesGolden -update` を実行し、
  実フィクスチャ出力と固定メタデータを `testdata/gain_golden.json` へ書き出す。

## 任意プラグイン検証用フィクスチャ（PWN-105）

PWN-105 では既存の `lib/clap/testdata/gain.c`、`lib/vst3/testdata/gain.cpp`、
`lib/vst2/testdata/plugin.c` にコンパイル時モードを追加し、テストからのみ
ビルドする共有フィクスチャとして再利用できるようにした。既存の音声・
パラメータのデフォルト挙動と `network/fixture` の `ramp-pair-v1` ゴールデンは
変更しない。VST2 の `internal/vst2fixture` がビルドする共有バリアントは
MIDI エコーを有効にし、ソース単体のデフォルトビルドは従来どおり記録のみとする。

| 用途 | CLAP (`internal/clapfixture`) | VST3 (`internal/vst3fixture`) | VST2 (`internal/vst2fixture`) |
| --- | --- | --- | --- |
| 基本 2 in / 2 out、パラメータ、MIDI パススルー | `gain` | `gain` | `plugin` |
| 1 in / 2 out | `gain-asym-1in-2out` | `gain-asym-1in-2out` | `plugin-asym-1in-2out` |
| 2 in / 1 out | `gain-asym-2in-1out` | `gain-asym-2in-1out` | `plugin-asym-2in-1out` |
| 0 in / 2 out（ジェネレータ） | `gain-asym-0in-2out` | `gain-asym-0in-2out` | `plugin-asym-0in-2out` |
| 2 in / 0 out（無出力エフェクト） | `gain-asym-2in-0out` | `gain-asym-2in-0out` | `plugin-asym-2in-0out` |
| MIDI 専用（音声 0 in / 0 out） | `gain-midi-only`（`gain-noaudio` と同構成） | `gain-midi-only` | `plugin-midi-only` |
| 処理中の output parameter change | `gain-param-step` | `gain-param-step` | `plugin-param-step` |
| MIDI CC パススルー（VST3） | デフォルトで raw MIDI をエコー | `gain-midi-cc`（CC 7 / ch 0） | デフォルトで MIDI / SysEx をエコー |

- 非対称構成のうち 0 in / N out は、入力付きチャンネルがない方向として
  既知の定数 `0.25` に Gain を掛けた値を全出力チャンネルへ出す。N in / 1 out や
  1 in / 2 out では同じインデックスの入力チャンネルだけを使い、対応する入力が
  ない出力チャンネルは無音とする。
- パラメータは既存の `gain` / `plugin` が ID・index・正規化値・表示値・
  読み取り専用（CLAP / VST3）・ステップ数（整数範囲 / switch / list）を
  持つ。`*-param-step` は処理ブロックごとにパラメータを変化させて
  output parameter change を発生させる。PWN-204 の再スキャン検証用に、
  CLAP の `gain` は `PWCLAP_PARAM_DROP_AFTER_PROCESS` が設定されていると
  最初の処理ブロックで末尾パラメータを隠して `CLAP_PARAM_RESCAN_ALL` を
  要求し、VST3 の `gain` は `PW_VST3_FIXTURE_DROP_LAST_ON_TRIGGER` が
  設定されていると Trigger（ID 2）の設定で末尾パラメータを隠して
  `restartComponent` を要求する。既定ビルドのパラメータ構成は変えない。
- MIDI は既存の `gain` / `gain` / `plugin` がノート・CC（VST2 / CLAP）・
  SysEx を入力イベントのフレーム位置のまま出力へエコーする。VST3 の
  `gain-midi-cc` は `IMidiMapping` で CC 7（channel 0）をパラメータ ID 1 に
  割り当て、入力 CC 7 を同じ値の CC 7 出力へ変換する。
- 新しいフィクスチャはネイティブビルドを伴うテストからのみ使用し、
  `-short` では既存方針どおりビルドと検証をスキップする。

## プラグインホストプロセスとローカル制御 IPC（NET-006 で確定）

プラグインホストの実行ファイル `cmd/pwnet-plugin-host`（実行名の既定は
`pwnet-plugin-host`）のプロセスアプリケーション（`Main` / `Run`、
起動・終了ライフサイクル）は `runtime/pwnet-plugin-host`（Go パッケージ名
`pwnetpluginhost`）に、ローカル制御 IPC のフレーミング・メッセージ型・
エージェント側のプロセス管理は `network/pluginhost` に実装する。
`cmd/pwnet-plugin-host` は `cmd/plugwith` と同様に `Main(os.Args[1:])`
を呼び出して終了コードを返す。NET-006 では設定検証・起動完了通知・制御
コマンド処理・終了処理の土台を実装し、NET-007 でローカル IPC の
`instance.create` / `instance.destroy` とプラグインの読み込み・音声処理を、
NET-008 でプラグインホストの UDP 音声ストリームと `stream.open` / `stream.start` /
`stream.close` を追加した。

### フレーミングとエンベロープ

- エージェントとプラグインホストは、プラグインホストの stdin / stdout パイプ上で
  UTF-8 JSON の 1 行 1 フレームをやり取りする（LF 終端、LF 直前の CR は受理して
  取り除く）。stderr はログ・起動エラー用で IPC には使わない。
- 1 フレームの上限は既定 64 KiB（`pluginhost.DefaultMaxFrameBytes`、末尾 LF を
  除いたバイト数。CRLF の CR は含む）。上限は `PluginHostConfig.MaxFrameBytes` /
  `runtime/pwnet-plugin-host.Options.MaxFrameBytes` / プラグインホスト CLI の
  `-max-frame-bytes` / エージェントの `ProcessOptions.MaxFrameBytes` で
  差し替えられ、エージェントは解決した同じ値をプラグインホストへ渡す。上限超過
  フレームは行末まで読み捨てて `invalid_message` エラーを返し、次のフレーム
  処理を継続する。書き込み側も上限超過、または生の CR / LF を含むフレームを
  拒否する。上限を設定する場合はエラー応答フレームを書き出せる大きさにする
  必要がある（既定値では十分）。
- エンベロープは `network/proto` と同様のフィールド名を使う:
  `v`（必須、整数 `1` のみ）、`type`（必須）、`id`（必須、空でない送信側一意
  ID）、`replyTo`（応答時）、`ok`（応答時）、`payload`（要求・イベント時）、
  `result`（成功応答時）、`error`（失敗応答時、`proto.Error` の
  `{code, message}`）。未知フィールドは無視し、再エンコード時は保持しない。
- 要求・イベントは `ok` / `replyTo` / `result` / `error` を持たず、
  `payload` は JSON オブジェクトでなければならない。応答は `ok` と
  `replyTo` を持ち、`ok: true` は `result` のみ、`ok: false` は `error` のみを
  持つ。`error` 種別は `ok: false` と `error` を持ち、`replyTo` は任意とする。
- 不正な JSON、オブジェクト以外、フィールド型不一致、必須フィールド欠落、
  明示的な `null`、矛盾した応答フィールドは `invalid_message`、`v` が `1`
  以外なら `unsupported_version`、未知の `type` なら `unsupported_message` を
  `proto.Error` として返す。エラーコードは `network/proto` の固定コードを使う。

### メッセージ種別

| 種別 | 方向・用途 | `payload` / `result` |
| --- | --- | --- |
| `ready` | プラグインホスト → エージェントの起動完了通知 | `{"pid": <正の PID>, "udpEndpoint": {"host": "...", "port": <1-65535>}}` |
| `ping` | エージェント → プラグインホストの疎通確認要求 | payload `{}`、成功結果 `{"pid": <正の PID>}` |
| `shutdown` | エージェント → プラグインホストの終了要求 | payload `{"reason": "..."}`（省略可）、成功結果 `{"state": "stopped"}` |
| `instance.create` | エージェント → プラグインホストのプラグイン読み込み要求 | payload `{}`、成功結果 `{"name": "...", "inputs": <n>, "outputs": <n>, "sampleRate": <Hz>, "framesPerPacket": <n>, "state": "created", "udpEndpoint": {...}}`（`udpEndpoint` は省略可） |
| `instance.destroy` | エージェント → プラグインホストのプラグイン破棄要求 | payload `{}`、成功結果 `{"state": "stopped"}` |
| `stream.open` | エージェント → プラグインホストのストリーム準備要求 | payload `{"streamId": <正>, "media": "audio", "channels": <n>, "sampleRate": <Hz>, "framesPerPacket": <n>}`（`media` / 音声項目は省略可）、成功結果 `{"streamId": <正>, "state": "created", "udpEndpoint": {...}}` |
| `stream.start` | エージェント → プラグインホストのストリーム開始要求 | payload `{"streamId": <正>}`、成功結果 `{"streamId": <正>, "state": "started"}` |
| `stream.close` | エージェント → プラグインホストのストリーム停止要求 | payload `{"streamId": <正>, "reason": "..."}`（`reason` は省略可）、成功結果 `{"streamId": <正>, "state": "stopped"}` |
| `error` | プラグインホスト → エージェントのエラー応答・通知 | `error: {"code", "message"}` |

`ready` はエージェントからの要求としては受理せず、`ping` / `shutdown` /
`instance.create` / `instance.destroy` / `stream.open` / `stream.start` /
`stream.close` はプラグインホストからのイベント・要求としては受理しない。`error` 応答の `replyTo` は
要求 ID、不正フレームなど要求 ID を復元できない場合は省略する。プラグインホストが
生成するメッセージ ID は既定で `plugin-host-<連番>`（`pwnetpluginhost.Options.IDPrefix`
で接頭辞を変更可能）、エージェント側の要求 ID は既定で `req-<連番>`
（`pluginhost.ProcessOptions.RequestIDPrefix` で接頭辞を変更可能）とする。
プラグインホストが `ready` / `ping` で報告する PID は既定で `os.Getpid()` とし、
`pwnetpluginhost.Options.PID` で差し替えられる。

### プラグインホスト起動・終了

- プラグインホストは `network/config` の `ParsePluginHost` で CLI フラグ（`-plugin`、
  `-max-frame-bytes`、`-log-level`、`-log-file`、`-udp-host`、`-udp-port-min`、
  `-udp-port-max`、音声フラグ）を解析・検証し、起動直後に `ready` 通知を stdout へ
  書き出してから制御ループに入る。`-h` / `--help` は終了コード `0`、設定・引数
  エラーは stderr にエラーを出して終了コード `2`、実行時エラーは終了コード `1`
  で終了する。ログは共通 `logging` パッケージで出力し、
  `PWNET_PLUGIN_HOST_LOG_LEVEL` / `PWNET_PLUGIN_HOST_LOG_FILE`（フォールバックは
  `PWNET_LOG_*`、`PLUGWITH_LOG_*`）と `-log-level` / `-log-file` で設定する
  （既定は `info`・標準エラー出力。標準出力はローカル IPC 専用のためログを混ぜない）。`debug` は
  起動設定・要求受信・応答書き込み・プラグイン読み込み・ストリーム操作・音声
  パケット処理・受信ループの詳細ログ、`info` は UDP バインド・`ready` 通知・
  インスタンスとストリームの作成 / 開始 / 停止・`shutdown` と停止のイベント、
  `warn` は不正なローカル IPC・インスタンス / ストリーム操作の失敗・プラグイン
  読み込みや終了の失敗・音声パケットや受信ループ・後始末の失敗の警告、`error` は
  設定 / 起動失敗・ローカル IPC の読み書き失敗・`shutdown` の致命的な終了失敗を
  出力する。
  `pwnetpluginhost.Options.Logger` でロガーを差し替えられ、未指定時は出力しない。
  `runtime/pwnet-plugin-host` の `runCLIWithOptions` は `logging.New` でロガーを
  作り、設定・ログファイルのエラーは CLI で終了コード 2 とする。
- `ping` は成功応答を返す。`shutdown` は成功応答を書いてフラッシュした後に
  終了コード `0` で終了する。stdin の EOF も正常終了として扱う。
- 復帰可能な不正フレーム・不正メッセージにはエラーを返して制御ループを継続する。
  部分フレームのまま EOF になった場合はエラー通知を書いて `ErrTruncatedFrame`
  を返して終了する。stdin/stdout の致命的な I/O エラーはプロセスを異常終了
  させる。
- エージェント側の `network/pluginhost.Process`（`StartProcess`）は
  `config.PluginHostConfig` からプラグインホスト CLI 引数を組み立て、別プロセスとして
  起動して stdin / stdout パイプを接続する。起動から既定 5 秒以内の `ready`
  を待ち、タイムアウトは `ErrTimeout` とする。
- `Process.Request` は `id` / `replyTo` で応答を対応付け、呼び出し側 context に
  期限がなければ既定 5 秒でタイムアウトする（`ErrTimeout` と
  `context.DeadlineExceeded` を包含）。`ok: false` 応答は `*proto.Error` と
  して返す。
- プロセスの早期終了・シグナル終了など想定外の終了は `ErrProcessExited` を
  返し、エラーメッセージに終了状態と stderr の末尾（既定 64 KiB、
  `ProcessOptions.StderrCaptureBytes` で変更可能）を含める。待機中の要求も
  同じ終了エラーで解除し（正常終了時も `ErrProcessExited`）、ハングさせない。
- `Process.Close` は stdin を閉じて EOF による正常終了を待ち、既定 5 秒で
  終了しない場合は kill して回収する。`Shutdown` は `shutdown` 要求の成功応答と
  プロセス終了を待ち、タイムアウト時は kill して残留プロセスを残さない。
  起動失敗後の回収は `ProcessOptions.AbortTimeout`（未指定は `ShutdownTimeout`）で
  制限する。`StartTimeout` / `RequestTimeout` / `ShutdownTimeout` /
  `AbortTimeout` は既定 5 秒。

## プラグインホストでの CLAP プラグイン読み込みと音声処理（NET-007 で確定）

プラグインホストは設定されたプラグインを `runtime/pwnet-plugin-host`（パッケージ名
`pwnetpluginhost`）の `PluginInstance` で扱う。読み込み・activate・終了は
ローカル IPC の `instance.create` / `instance.destroy`、プラグインホスト終了
（`shutdown` または stdin EOF）に連動する。`ready` 通知の時点ではプラグインを
まだロードせず、設定検証と制御ループの起動だけを行う。

### 読み込み境界

- プラグインホストは `runtime/pluginhost.Hosted` と `pluginhost.Open` を使い、
  `format/clap` や `lib/clap` を直接呼ばない。形式別の読み込み実装を
  プラグインホスト側へ増やさず、既存の `Hosted` 抽象（VST2 / VST3 / CLAP 共通）に
  読み込み・パラメータ・activate・処理・Close を委譲する。PWN-102 で任意の
  VST2 / VST3 / CLAP プラグインを設定またはローカル IPC の選択で読み込めるように
  なり、複数プラグインを含む CLAP / VST3 モジュールではプラグイン ID を必須にした。
- Open / Describe / Resume（activate）/ Close は `runtime/pluginhost` の
  プロセス共有固定メインスレッド（`runtime.LockOSThread` した専用 goroutine）
  で実行される。SetParamValue はメインスレッドで待たず、CLAP では
  オーディオ安全キューへ積まれて次の `ProcessFloat` 呼び出し時に
  `CLAP_EVENT_PARAM_VALUE` として適用される。オーディオ処理 `ProcessFloat`
  は呼び出し元のオーディオスレッドで実行し、メインスレッドへディスパッチして
  待たない。プラグインのタイマー・`on_main_thread` などの定期処理は
  `pluginhost` のメインスレッドサービスが行う。
- `pluginhost.Open` には `PluginHostConfig.Audio` のサンプルレートと
  `framesPerPacket` をブロックサイズ / 最大ブロックサイズとして渡す。
  `Hosted.Resume` が固定メインスレッド上で activate し、成功後は
  `framesPerPacket` 以下の float32 ブロックを処理できる。モジュールは
  `KeepLoaded` せず、`Close` で deactivate・destroy・CLAP entry の deinit と
  dlclose まで行う。PWN-102 で選択された形式・パス・ID（VST3 / CLAP）を
  `pluginhost.Open` に渡し、複数プラグインを含むモジュールで ID 未指定・
  存在しない ID の場合は構造化エラーにして途中のモジュールを解放する。

### インスタンス生成と音声処理

- `instance.create` は設定またはローカル IPC の選択で指定された
  `PluginHostConfig.PluginPath`（と形式・プラグイン ID）を読み込み、
  プラグインの実入力・出力チャンネル数を取得する。PWN-102 以降は
  `PluginHostConfig.Audio.Channels` との一致を要求せず、0 チャネル方向や
  非対称チャネルを許容する。`Hosted.CanReceiveMIDI()` / `CanSendMIDI()` は
  インスタンス情報の MIDI ポート数へ写像する。
- PWN-102 で gain フィクスチャ固有の初期パラメータ設定（Gain ID `1` を
  `-6 dB` にする処理）を除去した。プラグインのパラメータは `param.set` で
  明示設定する。既存 PoC の loopback / ゴールデンテストは `pwnetctl
  -param id:1=0.35` で Gain を明示設定して同じ期待値を検証する。
- インスタンス生成に成功すると、ローカル IPC の成功結果としてプラグイン名、
  入力・出力チャンネル数、サンプルレート、`framesPerPacket`、状態
  `created` を返す。`Resume`（activate）の前後に `EditorIdle` を呼び、
  activate 中の restart / rescan やメインスレッド要求をインスタンス返却前に
  適用・drain する。これにより周期メインスレッドサービスが音声処理中に
  suspend handshake を開始して出力バッファが未更新のまま返るのを防ぐ。
  存在しないパス・不正なプラグイン・init / activate 失敗・プラグイン選択の
  不備は構造化エラー（選択検証は `invalid_message`、読み込み・activate 失敗は
  `plugin_load_failed`）に変換し、途中まで開いたプラグインを Close して
  モジュールを解放する。プラグインホストは終了せず制御ループを継続し、
  後続の `ping` や `shutdown` を処理できる。同じプラグインホストで既に
  インスタンスがある状態の `instance.create` は `invalid_message` とする。
- `PluginInstance.ProcessFloat(frames, inputs, outputs)` は float32 planar
  （チャンネル優先）の入出力スライスを受け取り、`frames > 0`、入出力とも
  実チャネル数ちょうど、各チャンネルが必要フレーム数以上であることを
  検証して `Hosted.ProcessFloat` に渡す。PWN-308 で `ProcessFloatWithMIDI` を
  追加し、ブロック内オフセット付き `[]pluginhost.MIDIEvent` を入力・出力
  できるようにした。入力イベントの範囲外フレームはクランプし、空データは
  破棄する。処理はオーディオスレッド上で行われ、失敗時はエラーを返す。
  呼び出し側が事前に確保したバッファを再利用でき、通常の処理経路で追加の
  バッファ割り当てを行わない。
- `instance.destroy`、`shutdown`、stdin EOF のいずれでもアクティブな
  インスタンスを `Hosted.Close` で閉じ、モジュールと関連リソースを解放する。
  `instance.destroy` は破棄後の状態 `stopped` を返し、インスタンスが無い
  状態での `instance.destroy` は `unknown_instance` を返す。`shutdown` は
  先にインスタンスを閉じてから成功応答を書いて終了する。Close に失敗した
  場合は `plugin_load_failed` のエラー応答を返し、`shutdown` では終了コード
  1 で終了する。

## プラグインホストの UDP 音声ストリーム（NET-008 で確定）

プラグインホストは `runtime/pwnet-plugin-host` で UDP ソケットを所有し、
`PluginHostConfig.UDP` の範囲と音声設定を使ってコントロールクライアントの音声パケットを
受信・プラグイン処理・返送する。ローカル IPC の `stream.open` /
`stream.start` / `stream.close` と、エージェント側の
`Process.StreamOpen` / `Process.StreamStart` / `Process.StreamClose` で
制御する。

### UDP ソケットとエンドポイント報告

- プラグインホストは `ready` 通知を書く前に `PluginHostConfig.UDP.BindHost` で
  `PortMin`〜`PortMax` の範囲を昇順に試し、最初に空いているポートへ
  バインドする。範囲内に空きポートが無い場合は起動エラーとする。
- 待ち受けエンドポイントは `ready` の `udpEndpoint` として必須で報告する。
  `instance.create` 成功結果にも現在ソケットが開いていれば
  `udpEndpoint` を含める。`stream.open` 成功結果は常に現在の
  `udpEndpoint` を含める。
- PWN-307 では 1 インスタンスにつき音声 1 本・MIDI 1 本のストリームが同じ
  UDP エンドポイントを共有できる。最後の開いているストリームを `stream.close`
  したときにソケットを閉じ、その後もう一度 `stream.open` すると同じ範囲から
  空きポートを再割り当てし、その結果で新しいエンドポイントを報告する。
  `instance.destroy` は開いている全ストリームを先に閉じ、ソケットも解放する。
  `shutdown` と stdin EOF は開いている全ストリーム・UDP ソケット・インスタンスを
  すべて解放する。

### ストリーム制御とパケット処理

- `stream.open` はアクティブなプラグインインスタンスを必要とし、無い場合は
  `unknown_instance` を返す。PWN-307 では 1 インスタンスにつき音声 1 本・MIDI
  1 本を同時に開ける。同じメディアまたは同じ `streamId` の重複は
  `connection_conflict` を返す。`media` は空または `"audio"` / `"midi"` を受け付け、
  MIDI では音声チャネル 0 と正の `sampleRate` / `framesPerPacket` を必須にする。
  音声の `channels` / `sampleRate` / `framesPerPacket` が 0 の場合はプラグインホスト
  設定値またはインスタンス値を用い、非 0 の場合はインスタンスと一致しなければ
  ならない。サンプルレート不一致は `sample_rate_mismatch`、MIDI ポートを持たない
  プラグインへの MIDI ストリームは `port_not_found`、その他の構造・設定不一致は
  `invalid_message` を返す。
- `stream.open` は状態 `created` で受信バッファ・入出力サンプルバッファ・
  送信パケットバッファを事前確保し、`stream.start` で状態 `started` にして
  処理ポンプと共有 UDP ディスパッチャを開始する。開いていない・開始済みの
  ストリームに対する操作は `invalid_message` を返す。`stream.close` は状態
  `stopped` を返す前に受信・処理 goroutine の終了を待ち、対象ストリームのバッファを
  解放する（共有 UDP ソケットは最後のストリームを閉じたときに解放する）。
- `PluginHostConfig.Audio` から `network/audio` の `Config` / `Codec` を構築する。
  受信パケットは `DecodeAudioInto` で設定済み `streamId` 向けに検証・デコード
  し、magic / version / media / flags / streamId / frames / payloadLen /
  ペイロード長 / 末尾データの不正、および `MaxPacketSize` 超は返送せず破棄して
  受信ループを継続する。不正パケットで追加入力割り当てやパニックは起こさない。
- 受理したパケットは事前確保した float32 planar バッファで
  `PluginInstance.ProcessFloat` に渡し、処理結果を同じ `streamId` /
  `sequence` / `samplePos` / `frames` / `flags` のパケットに詰めて、受信元の
  UDP エンドポイントへ返送する。受信は 1 goroutine・1 パケットずつ順番に処理し、
  パケット経路で追加のバッファ割り当てを行わない。UDP の損失・順序入れ替えに
  対する補正や再送は PoC では実装しない。

## エージェントの WebSocket 登録とカタログ公開（NET-009 で確定）

エージェントは `network/agent`（パッケージ名 `agent`）に実装し、
`runtime/pwnet-agent`（パッケージ名 `pwnetagent`）のアプリケーションと
`cmd/pwnet-agent` から起動する。NET-009 ではデーモンへの登録・
カタログ公開・ハートビート・切断時の後始末までを扱い、プラグインホスト起動と
ローカル IPC 中継は NET-010 で追加する。

### 設定とカタログ

- `AgentConfig` の `DaemonURL`、`NodeID`、`PluginPaths`、`PluginHostPath`、
  `UDP`、`Audio` を検証して使う。制御接続先は `DaemonURL`、`hello` の
  `name` は `NodeID`、公開カタログは `PluginPaths` の許可リストだけから
  作る。`UDP` の範囲はプラグインホスト起動時に使う設定として保持し、NET-009 の
  エージェント自身は UDP ソケットを開かないため `hello.udpEndpoint` は
  省略する。`AgentConfig.Logging` は既定で `logging.DefaultConfig()`
  （`info`・標準出力）を持ち、不正なログレベルは `ErrInvalidConfig` で拒否する。
  `config.ParseAgent` は `PWNET_AGENT_LOG_LEVEL` / `PWNET_AGENT_LOG_FILE`
  （フォールバックは `PWNET_LOG_*`、`PLUGWITH_LOG_*`）を読み込み、
  `-log-level` / `-log-file` で上書きできる。
- カタログは `agent.BuildCatalog` が設定順に作成し、各パスを
  `format.Detect` で判定して `clap` / `vst2` / `vst3` を設定する。
  `name` はパスのベース名から拡張子を除いた値、`path` は設定されたパスを
  そのまま使う。エージェントはプラグインのネイティブコードをロードせず、
  `id` は空のまま公開する。ネットワークから届いたパスや ID でカタログを
  追加・変更することはない。
- `hello` の `capabilities` はカタログに含まれる形式を重複なく設定順で
  並べた値（PoC では `clap`）とする。

### 登録・ハートビート・終了

- `agent.Start` は `network/transport` で `DaemonURL` へ接続し、最初の要求
  として `hello`（`role: agent`、`name: NodeID`、`capabilities`、`catalog`）を
  送る。成功応答の `welcome.nodeId` を登録後のノード ID、`daemonId` を
  デーモン ID として保持する。登録が失敗した場合は接続を閉じて後始末し、
  `ErrRegistration` をラップしたエラーを返してハングしない。
- 登録後は `DefaultHeartbeatInterval`（1 秒）ごとに `heartbeat` を送り、
  登録後のノード ID を `nodeId` に設定する。1 回の応答待ちは
  `DefaultHeartbeatTimeout`（3 秒）で、`heartbeat.ack` が返らない場合は
  `ErrHeartbeatTimeout`（`transport.ErrTimeout` と
  `context.DeadlineExceeded` を包含）で終了する。エラー応答などタイムアウト
  以外の失敗は `ErrHeartbeatFailed` で終了する。`Options` で間隔・タイムアウト・
  `hello` の要求タイムアウト・接続タイムアウト・ID 接頭辞（既定 `agent-`）を
  差し替えられる。負の値は `ErrInvalidOptions` とする。
- エージェントはデーモンからの要求を `Options.Handler` で処理し、
  イベントは `Options.Events` へ到着順に渡す（未指定でも読み捨てて受信
  ループを止めない）。未登録の要求や不正な結果は `network/transport` の
  共通規則で構造化エラー応答になる。
- デーモンとの接続断、ハートビート失敗、`Close`、または `Start` / `Run` に
  渡したコンテキストのキャンセルで、エージェントは接続を閉じ、ハート
  ビート・イベント処理を停止し、`Done` を閉じる。正常な `Close` と
  コンテキストキャンセルでは `Err` は nil、接続断・ハートビート失敗では
  それぞれのエラーになる。`Close` は冪等で、終了済みでもハングしない。
- `cmd/pwnet-agent` は `config.ParseAgent` で CLI フラグを解析し、
  `-h` / `--help` は終了コード 0、設定・引数エラーは stderr 出力で終了コード
  2、登録・接続・ハートビートの実行時エラーは stderr 出力で終了コード 1 と
  する。SIGINT / SIGTERM では接続を閉じて正常終了する。
- ログは共通 `logging` パッケージで出力し、`PWNET_AGENT_LOG_LEVEL` /
  `PWNET_AGENT_LOG_FILE`（フォールバックは `PWNET_LOG_*`、`PLUGWITH_LOG_*`）と
  `-log-level` / `-log-file` で設定する（既定は `info`・標準出力）。`debug` は
  カタログ構築・接続・hello・ハートビート・
  イベント受信・プラグインホスト操作・要求処理の詳細ログ、`info` は接続・
  登録・停止・インスタンス / ストリーム / セッションのイベント、`warn` は
  不正要求・プラグインホストの起動失敗や異常終了・要求失敗・通知失敗などの
  警告、`error` は設定・接続 / 登録失敗・接続断やハートビート失敗による停止
  などのエラーを出力する。`agent.Options.Logger` でロガーを差し替えられる
  （未指定時は出力しない）。`runtime/pwnet-agent` の `runCLIWithOptions` /
  `Run` は `logging.New` でロガーを作り、設定・ログファイルのエラーは CLI で
  終了コード 2 とする。

## エージェントのプラグインホスト起動・監視とローカル IPC 中継（NET-010 で確定）

PWN-101 でプラグイン選択の形式省略解決、カタログ ID が空の VST3 / CLAP への
`path` + `id` 転送、実ポートに基づくチャネル検証、MIDI ポート公開へ一般化した。
確定仕様は「任意プラグイン実行・パラメータ・音声/MIDI ストリーム仕様（PWN-001 で
確定）」と PWN-101 のログを参照する。

エージェントは `network/agent` の `Supervisor` がデーモンからの
`instance.create` / `instance.destroy` / `stream.open` / `stream.start` /
`stream.close`（およびセッション終了時の `session.close`）を処理し、設定済みの
プラグインホスト実行ファイルを子プロセスとして起動・監視する。PWN-307 では
1 エージェントにつき 1 インスタンスを扱い、そのインスタンスで音声 1 本・MIDI 1 本の
ストリームを同時に中継する。

### インスタンス生成とプラグイン選択

- `instance.create` の `plugin` は、設定 `PluginPaths` から作ったカタログと照合する。
  `format` 省略時はカタログから一意に解決し、一致が 0 件なら `plugin_not_found`、
  複数件なら `invalid_message` とする。カタログの `id` は空なので ID のみの選択は
  `plugin_not_found` とし、`path` を併用して選ぶ。VST3 / CLAP では `path` と
  併用した `id` をそのままプラグインホストへ転送する。ネットワークから届いた
  未許可のパスは `plugin_not_found` として拒否し、プラグインホストを起動しない。
- `sampleRate` が非 0 で設定値と異なる場合は `sample_rate_mismatch` とする。
  `channels` の各フィールドは 0 を制約なしとし、非 0 の値はプラグインホストが返した
  実ポートと照合する。不一致は `invalid_message` とし、読み込んだプラグインを閉じて
  インスタンスを残さない。`target.nodeId` は設定 `NodeID` または `welcome` で
  割り当てられたノード ID のみ許可し、それ以外は `node_unavailable`、
  `target.environment` は PoC で非対応のため `environment_unavailable` とする。
  既にアクティブなインスタンスがある状態での `instance.create` は
  `connection_conflict` とする。
- エージェントは `pluginhost.StartProcess` で `AgentConfig.PluginHostPath` を子プロセスとして
  起動し、`PluginHostConfig` に選択した許可パスを `PluginPath`、`AgentConfig.UDP` を
  `UDP`、`AgentConfig.Audio` を `Audio` として渡す。プラグインホストの `ready` 後に
  `Process.CreateInstance` でローカル IPC の `instance.create` を中継する。
- 成功時は `InstanceInfo` として、生成した `instanceId`（既定 `inst-<連番>`、
  `Options.InstanceIDPrefix` で変更可）、登録後の `nodeId`、プラグインホストが `ready` /
  `instance.create` で報告した `udpEndpoint`、プラグインの入出力チャンネル数
  `ports`、状態 `created` を返す。
- プラグインホスト起動失敗、`ready` 前の終了、`instance.create` の失敗は
  `plugin_load_failed`（タイムアウトは `timeout`）としてエラー応答し、起動途中・
  読み込み失敗のプラグインホストプロセスを停止して回収する。インスタンスが無い状態へ戻り、
  後続の要求を受け付けられる。

### ストリーム・破棄の中継

- `stream.open` / `stream.start` / `stream.close` はアクティブなインスタンスの
  `sessionId` と一致することを確認し、該当プラグインホストへローカル IPC で中継する。
  プラグインホストからの構造化エラー（`invalid_message`、`sample_rate_mismatch`、
  `connection_conflict`、`udp_unreachable` など）はそのまま `proto.Error` として返す。
- アクティブなインスタンスが無い場合は `unknown_instance`、セッション ID 不一致は
  `unknown_session` とする。PWN-307 では 1 インスタンスにつき音声 1 本・MIDI 1 本を
  同時に開け、同じメディアの二重オープンと `streamId` の重複は
  `connection_conflict` とする。MIDI ポートを持たないプラグインへの MIDI
  `stream.open` は `port_not_found` とする。開いていない・開始済みのストリームへの
  `stream.start` / `stream.close` は `invalid_message` とする。
- 成功応答はプラグインホストの結果を `StreamOpenResult`（`state: created`）、
  `StreamStartResult`（`state: started`）、`StreamCloseResult`（`state: stopped`）に
  変換して返す。`stream.close` 後はエージェントのストリーム管理から対象ストリームを
  削除し、プラグインホストは最後のストリームが閉じられたときに UDP ソケットを閉じる。
- `instance.destroy` は `instanceId` と `sessionId` を照合し、該当プラグインホストへ
  `instance.destroy` を中継した後、`shutdown` でプラグインホストを正常終了させ、プロセス終了を
  待って `InstanceDestroyed{state: stopped}` を返す。存在しない・破棄済みの
  インスタンスは `unknown_instance`、セッション不一致は `unknown_session` とする。
- エージェントが `session.close` を受けた場合、そのセッションのアクティブな
  インスタンスを同様に破棄・プラグインホスト終了し、`SessionClosed{state: stopped}` を返す
  （対象インスタンスが無いセッションでも成功として `stopped` を返す）。
- エージェントの `Close`、コンテキストキャンセル、デーモン接続断では、アクティブな
  プラグインホストを `shutdown` で正常終了させ、タイムアウト時は強制終了して子プロセスと
  UDP ソケットを残さない。

### 監視・クラッシュ通知・タイムアウト

- エージェントはインスタンスごとのプラグインホストプロセスの終了を監視する。正常終了を
  期待していない終了（クラッシュ、シグナル強制終了、想定外の終了）を検知すると、
  そのインスタンスと関連ストリームを破棄し、自動再起動は行わない。デーモンへ
  `event.instance_lost`（インスタンスの `sessionId`、`instanceId`、
  `code: node_unavailable`、終了エラーを含む `message`）を送り、開いていた各
  ストリームには `event.stream_state`（`state: failed`、同じエラー）を送る。
  破棄後は同じ `instanceId` の `instance.destroy` が `unknown_instance` になり、
  明示的な `instance.create` は再び受け付けられる。
- `Options` の `PluginHostStartTimeout`（既定 5 秒）、`PluginHostRequestTimeout`
  （既定 5 秒）、`InstanceCreateTimeout`（既定 10 秒）、`PluginHostShutdownTimeout`
  （既定 5 秒）で各待ち時間を変更できる。負の値は `ErrInvalidOptions` とする。
  ハング時のタイムアウト強制終了は PoC に含める。起動待ち・`instance.create`・
  ストリーム操作のタイムアウト超過や要求中のプラグインホスト異常終了では、プラグインホストを
  強制終了してインスタンス・ストリームを破棄し、要求元へ `timeout` または
  `node_unavailable` を返す。要求処理中にインスタンスを破棄した場合は
  `event.instance_lost` も通知する。常時監視のハング検出や自動再起動は行わない。
- エージェント組み込みの要求処理は上記のインスタンス・ストリーム・セッション終了要求を
  扱い、それ以外のデーモン起点要求は `Options.Handler` へ委譲する
  （未指定なら `unsupported_message`）。

## デーモンの WebSocket サーバとノード登録（NET-011 で確定）

デーモンの待ち受け・ノード登録・死活監視・ノードへのメッセージ送信は
`network/daemon`（Go パッケージ名 `daemon`）に実装し、アプリケーションは
`runtime/pwnet-daemon`（Go パッケージ名 `pwnetdaemon`）、実行ファイルは
`cmd/pwnet-daemon` とする。NET-011 ではデーモンがエージェントと
コントロールクライアントの WebSocket 接続を受け付け、登録・ハートビート・切断を管理し、
登録済みノードへ要求やイベントを送れるようにするところまでを扱う。
セッション・インスタンスの中継は NET-012 で追加し、接続・ストリームの中継は
NET-013 以降で追加する。

### サーバとライフサイクル

- `config.ParseDaemon` で `DaemonConfig`（待ち受けアドレスと音声設定）を
  解析・検証し、`daemon.Start(ctx, cfg, opts)` が `cfg.ListenAddr` を
  `net.Listen("tcp", ...)` して `network/transport` の WebSocket サーバを
  バックグラウンドで起動する。`daemon.Run(ctx, cfg, opts)` は起動後に
  サーバ終了までブロックする。
- `daemon.NewServer(opts)` はオプションを検証して未起動の `*daemon.Server`
  を作り、`Server.Serve(ctx, ln)` は任意の `net.Listener` 上でブロックして
  待ち受ける。`Start` は `Serve` をバックグラウンド起動する。`Addr()` は
  待ち受けアドレス、`URL()` は `ws://<addr>/v1/control` を返す。
- `Server.Close()` は待ち受け・全接続・監視 goroutine を閉じて完了を待つ。
  冪等で、終了済みでもハングしない。`Done()` は終了後に閉じられ、`Err()` は
  正常な `Close` または親コンテキストのキャンセルでは nil、待ち受け失敗など
  の異常終了ではそのエラーを返す。`Wait(ctx)` は終了または `ctx` まで待つ。
- `Options` は `DaemonID`（既定 `daemon-1`）、`NodeIDPrefix`（既定 `node-`）、
  `HeartbeatTimeout`（既定 5 秒）、`IDPrefix`（既定 `daemon-`）、`Handler`、
  `Events`、`EventBuffer`、`MaxMessageBytes`、`WriteTimeout` を持つ。負の
  タイムアウト・バッファ・メッセージ上限は `ErrInvalidOptions` で拒否する。
- 不正な `ListenAddr`・空の待ち受けアドレスなどは `config` の検証エラー
  として起動前に失敗する。待ち受けポートが使用中の場合など `net.Listen` 失敗
  はエラーとして返し、サーバや goroutine を残さない。

### 登録とノード ID

- WebSocket 接続ごとに、最初の要求として `hello` を受ける。接続はそれまで
  未登録であり、`hello` 前の要求は `hello is required` の `invalid_message`
  として拒否する。`hello` の `role`・能力・UDP エンドポイント・カタログは
  `network/proto` の検証に従い、コントロールクライアント（`ctl`）とエージェント
  （`agent`）の両方を登録できる。
- デーモンは接続ごとに一意なノード ID を割り当て、`hello.Name` は表示・
  照合用の名前として保持するだけでノード ID には使わない。既定のノード ID は
  登録順の `node-1`, `node-2`, ... で、`Options.NodeIDPrefix` で接頭辞を
  変更できる。同じ名前での再接続は新しいノード ID を受け取る。
- `hello` への成功応答 `welcome` は割り当てた `nodeId` と `daemonId`
  （`Options.DaemonID`）を返す。登録済みの接続で再度 `hello` を送ると
  `invalid_message` になり、元の登録は維持する。終了処理中の登録は
  `node_unavailable` を返す。
- 登録内容は `Node` スナップショット（`ID`, `Role`, `Name`, `Capabilities`,
  `UDPEndpoint`, `Catalog`, `ConnectedAt`, `LastSeen`）として `Server.Nodes()`
  と `Server.Node(id)` から取得できる。`Nodes()` は登録順で、返却する
  スライス・エンドポイントはコピーであり、呼び出し側の変更はサーバ状態へ
  影響しない。ノード削除後は `Node(id)` が false を返す。

### ハートビート・死活監視・切断

- 登録済みノードからの `heartbeat` 要求は、`NodeID` が空か割り当て済み
  ノード ID と一致する場合だけ受理し、`LastSeen` を更新して
  `heartbeat.ack` を返す。未登録接続や別ノード ID のハートビートは
  `invalid_message` を返し、接続は維持する。
- デーモンは登録ノードの `LastSeen` を監視し、`HeartbeatTimeout`（既定
  5 秒）を超えてハートビートがないノードを登録から削除して接続を閉じる。
  監視は `HeartbeatTimeout / 4`（最小 1 ms、最大 250 ms）周期で行う。
- WebSocket 接続の切断・読み取り失敗・コントロールクライアント側の `Close` でも、
  その接続のノードを登録から削除する。再接続は新しい WebSocket 接続として
  `hello` からやり直し、新しいノード ID を受け取る。

### ノードへのメッセージ送信と要求処理

- `Server.Request(ctx, nodeID, type, sessionID, payload)` は登録済みノードへ
  `network/transport` の要求を送り、`id` / `replyTo` で対応付けられた応答を
  待つ。プロトコルの失敗応答は `*proto.Error` のまま返す。
- `Server.SendEvent(ctx, nodeID, type, sessionID, payload)` は登録済みノードへ
  イベントを送る。
- 存在しないノードまたは削除済みノードへの送信は `ErrUnknownNode`、接続が
  すでに終了しているノードへの送信は `ErrNodeDisconnected`（送信中に切断した
  場合は `transport.ErrDisconnected` も包含）を返す。エラー後もデーモンと
  他の接続は動作を継続し、パニックやプロセス終了を起こさない。
- `hello` / `heartbeat` 以外の登録済みノードからの要求は、デーモン組み込みの
  セッション・インスタンス処理（NET-012）を除き、`Options.Handler`
  （`daemon.NodeRequestHandler`）へ、要求時点の `Node` スナップショットと
  要求コンテキストを渡して委譲する。未指定なら `unsupported_message` を
  返す。ハンドラの panic は `network/transport` が `invalid_message` 応答へ
  変換し、接続とサーバは維持する。
- ノードから送られたイベントは到着順に読み出され、`Options.Events(nodeID, msg)`
  へ渡す。`nodeID` は送信元の登録ノード ID（未登録時は空）で、購読者が
  いない場合も読み捨てて受信ループを止めない。`Options.Events` は接続ごとの
  読み出し goroutine から呼ばれ、コールバックが待機するとその接続のイベント
  処理が止まる。`Server.Close()` はコールバックの完了を待たない。

### CLI

- `cmd/pwnet-daemon` は `config.ParseDaemon` で `-listen`、`-log-level` /
  `-log-file`、音声フラグを解析し、SIGINT / SIGTERM ではサーバを閉じて
  終了コード 0 で終了する。
- `-h` / `--help` は終了コード 0、設定・引数エラーは stderr 出力で終了コード
  2、待ち受け・実行時エラーは stderr 出力で終了コード 1 とする。
- ログは共通 `logging` パッケージで出力し、`PWNET_DAEMON_LOG_LEVEL` /
  `PWNET_DAEMON_LOG_FILE`（フォールバックは `PWNET_LOG_*`、`PLUGWITH_LOG_*`）と
  `-log-level` / `-log-file` で設定する（既定は `info`・標準出力）。`debug` は
  リクエスト・ハートビート・イベント転送などの
  詳細ログ、`info` は待ち受け・停止・接続・ノード登録・セッション /
  インスタンス / 接続のイベント、`warn` はタイムアウト・不正要求・ロールバック
  などの警告、`error` は待ち受け失敗やサーバ異常終了などのエラーを出力する。
  `daemon.Options.Logger` でロガーを差し替えられる（未指定時は出力しない）。
- `runtime/pwnet-daemon` は `Main`、`runCLI` / `runCLIWithOptions`、
  `Run(ctx, args, opts, stderr)` を提供し、テストから短い設定・任意の
  `daemon.Options` で起動できる。

## デーモンのセッションとインスタンス管理（NET-012 で確定）

デーモンは `session.create` / `session.close` と `instance.create` /
`instance.destroy` を組み込みで処理し、セッション・インスタンスの状態と
エージェントへの中継を管理する。処理はサーバと対象ノードの間で
`network/transport` の要求 ID 対応付けを使い、コントロールクライアントへの応答は元の
要求の `replyTo` に対応付けて返す。

### セッション

- `session.create` は登録済みのコントロールクライアントだけが送れる
  （エージェントからは `permission_denied`）。`sampleRate` はデーモンの音声
  設定（`Options.Audio`、`Start` は未指定時に `DaemonConfig.Audio` を使う）と
  一致しなければ `sample_rate_mismatch` を返す。成功時はセッション ID（既定
  接頭辞 `s-`、`Options.SessionIDPrefix` で変更可）を割り当て、名前・所有者
  ノード ID・サンプルレートを保持して状態 `configuring` の
  `SessionCreated` を返す。
- セッション操作は所有者コントロールクライアントだけが行える。存在しない、または停止済みの
  セッションへのインスタンス操作は `unknown_session`、他コントロールクライアントからの
  操作は `permission_denied` とする。
- `session.close` は対象セッションのインスタンスを保持している、または結果
  不明の `instance.create` の後始末が未完了のエージェントへ `session.close` を
  転送し、各インスタンスを `stopped`、セッションを `stopped` にして
  `SessionClosed{state: stopped}` を返す。インスタンスを一度も作成しておらず
  未完了の後始末も無いセッションではエージェントへ送らない。停止済みセッションへの
  `session.close` は成功として `stopped` を返す。エージェントがすでに切断・
  削除済みの場合はそのノードを無視し、クリーンアップ要求がタイムアウトや
  構造化エラーになった場合はセッションとインスタンスを `failed` にして
  エラーを返す（再試行可能）。
- セッションは `configuring` から、ノードの `event.stream_state`（`started`）
  または NET-013 の `stream.start` 成功で `running` へ遷移する。
  `event.instance_lost` またはエージェントの切断で `failed` へ遷移し、
  `session.close` のクリーンアップ完了で `stopped` になる。
- `Server.Sessions()` と `Server.Session(id)` は作成順・インスタンス作成順の
  コピーした `Session` / `Instance` スナップショットを返す。停止済みセッションも
  サーバ終了までスナップショットとして保持する（PoC では終了時に削除しない）。
- コントロールクライアント接続が切断すると、そのコントロールクライアントが所有する未停止セッションを
  自動的に閉じる（理由 `control client disconnected`）。エージェント接続が切断すると、
  そのエージェント上の未停止インスタンスを `failed`、所属セッションを `failed`
  にし、所有者コントロールクライアントへ `event.instance_lost`（`code: node_unavailable`、
  インスタンス ID はデーモン割り当て ID）を通知する。

### インスタンス

- `instance.create` は所有者コントロールクライアントのアクティブなセッション（`configuring`
  または `running`）に対して処理する。`sampleRate` が 0 ならセッションの値で
  補い、非 0 でセッションと異なる場合は `sample_rate_mismatch` を返す。
  PWN-104 で設定チャネル数との比較と MIDI 指定の一括拒否を撤去した。
  `channels` の非 0 フィールドは返却されたプラグインの実ポート（音声・MIDI）と
  照合し、不一致は `invalid_message` とする。実ポートはセッション状態へ保存する。
- 対象エージェントは `target.nodeId`（登録ノード ID または `hello.name`）で
  指定でき、省略時は登録順で最初にプラグインを持つエージェントを選ぶ。
  `target.nodeId` が存在しない・エージェントでない場合は `node_unavailable`、
  `target.environment` は PoC 非対応のため `environment_unavailable` とする。
  プラグイン選択は対象エージェントのカタログと `format` と指定された `path` /
  `id` で照合する。PWN-104 で形式省略時の一意解決と曖昧さの `invalid_message`、
  一致なしの `plugin_not_found` をデーモン側でも行い、確定した形式・パス・ID を
  エージェントへ転送する。エージェントが 1 台もなければ `node_unavailable` を返す。
- エージェントへはセッション ID と検証・補完済みの `InstanceCreate` を転送する。
  成功時はエージェントが返したローカルなインスタンス ID を保存し、デーモンで
  一意なインスタンス ID（既定接頭辞 `inst-`、`Options.InstanceIDPrefix`）を
  割り当てて `InstanceInfo`（対象ノード ID、UDP エンドポイント、ポート、状態
  `created`）を返す。返却する `nodeId` が対象ノードと異なる・状態が
  `created` 以外などの不正な結果は `invalid_message` として後始末する。
- エージェントが返した構造化エラーはそのままコントロールクライアントへ返し、インスタンスを
  登録しない。転送のタイムアウトや接続断など結果不明の失敗では、対象実行
  ノードへ `session.close` を `Options.CleanupTimeout` 内でベストエフォート
  送信して結果不明のインスタンスを破棄し、`timeout` または
  `node_unavailable` を返す。いずれの場合もデーモンにインスタンスを残さない。
- `instance.destroy` はセッション内のデーモン割り当て ID を照合し、対象
  エージェントへは保存したエージェント側のインスタンス ID を指定して
  `instance.destroy` を転送する。成功時は状態 `stopped` と
  `InstanceDestroyed{state: stopped}` を返す。返却された ID・状態が一致
  しない場合は `invalid_message` とする。存在しない・停止済みのインスタンスは
  `unknown_instance` とする。転送エラーは構造化エラーを透過し、エージェント側の
  `unknown_instance` ではローカル状態を `stopped`、タイムアウト・ノード不在では
  `failed` に整合させてセッション終了時のクリーンアップ対象に残す。
- インスタンス状態は生成時に `created`、ストリーム開始イベントまたは
  NET-013 の開始成功で `started`、`instance.destroy`・`session.close` の
  クリーンアップ完了で `stopped`、`event.instance_lost`・エージェント切断・
  転送タイムアウトで `failed` とする。

### イベント転送とオプション

- エージェントから届いた `event.instance_lost` は、送信元エージェントと
  エージェント側 ID が一致する未停止インスタンスがある場合だけ、ID をデーモン
  ノード割り当て ID に書き換え、インスタンスとアクティブなセッションを
  `failed` にしてからセッション所有者コントロールクライアントへ転送する。一致する
  インスタンスが無いイベントは状態を変更せず転送もしない。`event.stream_state`
  の `started` はセッションが `configuring` / `running` のときだけセッションを
  `running`、対象ノード上の `created` インスタンスを `started` に更新して
  転送する。その他のイベントも既存セッションがあれば所有者へ転送する。
  `Options.Events` コールバックは組み込み処理の後にも呼ばれる。
- `Options` に `RequestTimeout`（既定 20 秒）、`CleanupTimeout`（既定 15 秒）、
  `SessionIDPrefix`、`InstanceIDPrefix`、`Audio` を追加する。負のタイムアウトや
  不正な `Audio` は `ErrInvalidOptions` で拒否し、`Audio` のゼロ値は既定音声
  設定として扱う。
- 組み込み処理は `hello` / `heartbeat` / `session.*` / `instance.*` /
  `connection.*` に優先し、それ以外の要求だけを `Options.Handler` へ委譲する。

## デーモンの接続とストリーム管理（NET-013 で確定）

デーモンは `connection.create` / `connection.remove` を組み込みで処理し、
UDP 音声ストリームの ID 割り当て、両端のエンドポイント解決、`stream.open` /
`stream.start` / `stream.close` の順序制御、接続状態とクリーンアップを
`network/daemon` で管理する。処理はサーバと対象ノードの間で
`network/transport` の要求 ID 対応付けを使い、コントロールクライアントへの応答は元の
要求の `replyTo` に対応付けて返す。

### 接続とストリームの状態

- 接続は `source`（送信側）と `destination`（受信側）のエンドポイント参照、
  解決したノード ID・インスタンス ID・UDP エンドポイント、音声パラメータ、
  状態 `created` / `started` / `stopped` / `failed` を持つ。`stream.open`
  成功後に `created` として登録し、`stream.start` 成功で `started` にする。
  失敗時はエラーを保持して `failed` になる。
- `Server.Connections()` / `Server.Connection(id)` は作成順の接続スナップショット
  （`Connection`）を返し、`Session` スナップショットの `Connections` にも
  そのセッションの接続を含める。返却するスライスとエンドポイントはコピーで
  あり、呼び出し側の変更はサーバ状態へ影響しない。
- 接続 ID は既定接頭辞 `conn-`（`Options.ConnectionIDPrefix` で変更可）、
  ストリーム ID はデーモン内で一意な正の 64 ビット値（1 始まり）を割り当てる。
  ストリーム ID は作成処理中に予約し、`connection.create` が成立しなかった場合や
  ロールバックした場合は接続状態を残さず予約を解放する。正常に登録された
  接続は `connection.remove`、セッション終了、または失敗後のクリーンアップで
  削除する。`event.stream_state` の `stopped` や失敗イベントで状態が変わった
  記録は、明示的な削除またはセッション終了までスナップショットに残る。

### `connection.create`

- 所有者コントロールクライアントだけがアクティブなセッション（`configuring` / `running`）
  に対して送れる。エージェントや他コントロールクライアントは `permission_denied`、存在しない・
  停止済み・失敗済みセッションは `unknown_session` とする。PWN-307 では 1 インスタンスに
  つき音声 1 接続と MIDI 1 接続を同時に開ける。同じインスタンス・同じメディアの
  アクティブな接続（`created` / `started`）がある状態の作成は `connection_conflict`
  とする。
- `sampleRate` は 0 のときセッションの値を使い、非 0 でセッション／対象
  インスタンスの値と異なる場合は `sample_rate_mismatch` を返す。PWN-104 で
  `audioIn` / `audioOut` の独立指定（省略時は旧 `channels`、さらに省略時は
  デーモンの音声設定）と `media` 種別に対応し、接続ごとの `framesPerPacket`
  （0 のときデーモンの音声設定）を独立して扱う。音声チャネルは対象インスタンスの
  実ポートと照合し、不一致は `invalid_message`、音声ポートなしは
  `port_not_found` とする。MIDI は対象インスタンスの MIDI ポートと方向を
  照合し、ポートなし・方向不足は `port_not_found` とする。PWN-307 で MIDI ストリームも
  音声と同じ制御手順で中継・開始・停止でき、音声と MIDI を同時に接続できる。
- `source` / `destination` の `EndpointRef` は次のように解決する。PoC の標準経路は
  コントロールクライアントを `source`、プラグインホスト上のインスタンスを `destination` とする
  コントロールクライアント→プラグインホストである（逆方向はコントロールクライアントが `stream.open` / `stream.start` を
  受け、エージェント側も `stream.start` を受けられる場合のみ成立し、PoC の
  結合テスト対象外とする）。
  - `instanceId` は同じセッションの未停止インスタンス（`created` / `started`）
    を参照し、エンドポイントはインスタンス作成結果の `udpEndpoint` を使う。
    存在しない・停止済み・失敗済みインスタンスは `unknown_instance`、
    インスタンスに UDP エンドポイントが無い場合は `udp_unreachable` とする。
    `nodeId` も指定された場合はインスタンスの所有ノードと一致しなければ
    `invalid_message` とする。
  - `nodeId` は登録済みの生存ノードをノード ID、次に `hello.name` で照合する。
    コントロールクライアントはセッション所有者本人のみ許可し、他コントロールクライアントは
    `permission_denied` とする。エージェントを指定した場合は同じセッションの
    未停止インスタンスがあり、そのインスタンスにエンドポイントがあれば使う。
    インスタンスが無い、またはインスタンスのエンドポイントが無い場合は
    `hello.udpEndpoint` を使う。
  - ノードが見つからない・切断済みの場合は `node_unavailable`、ノードまたは
    インスタンスに UDP エンドポイントが無い場合は `udp_unreachable` を返す。
    接続失敗時の `port` 文字列は PoC では照合に使わない。
  - `source` と `destination` が同じノード・インスタンス・エンドポイントを
    指す場合は `invalid_message` とする。
- ストリーム ID を予約した後、受信側（`destination`）のノードへ
  `stream.open` を送る。ペイロードは割り当てた `streamId`、正規化した `media`
  （`audio` / `midi`）、音声では `audioIn` / `audioOut`（対称時は互換の
  `channels` も設定）、`sampleRate`、`framesPerPacket`、送信側エンドポイント
  `sendEndpoint`、受信側エンドポイント `receiveEndpoint` を持つ。
- `stream.open` が構造化エラーを返した場合はそのエラーをそのまま返し、
  ロールバックの `stream.close` は送らない。タイムアウト・接続断・ノード不在・
  不正な結果（`streamId` 不一致、`created` 以外の状態）の場合は、受信側へ
  ベストエフォートの `stream.close` を送って予約を解放し、エラーを返す。
  状態が空（省略）の結果は指定省略として許容する。いずれの場合も接続状態を
  登録しない。
- `stream.open` 成功後、接続を `created` で登録してから、送信側と異なる受信側
  （`destination`）へ `stream.start` を送り、成功後に送信側（`source`）へ
  `stream.start` を送る。受信側を先に開始することで、送信側の最初の UDP
  パケットを取りこぼさない。受信側と送信側が同じノードの場合は 1 回だけ送る。
  受信側の `stream.start` が失敗した場合は受信側だけへベストエフォートの
  `stream.close` を送り、接続を削除してエラーを返す。送信側の `stream.start`
  が構造化エラーを返した場合は受信側だけへ、タイムアウト・接続断・不正な結果
  時は両端へベストエフォートの `stream.close` を送り、登録した接続を削除して
  エラーを返す。開始失敗時にセッションを作成中から実行中へ進めない。
- `stream.start` 成功時（`state` は空または `started`）は接続を `started` にし、セッションが `configuring` なら
  `running` へ、接続に関与するデーモン割り当てインスタンスが `created` なら
  `started` へ遷移させ、`ConnectionInfo{connectionId, streamId, state: started}`
  を返す。
- ロールバックやベストエフォートの `stream.close` は `Options.CleanupTimeout`
  で区切り、応答の `streamId` と `state` を検証する。通常の
  `stream.open` / `stream.start` / `stream.close` 要求は
  `Options.RequestTimeout` で区切る。

### `connection.remove` とクリーンアップ

- `connection.remove` は所有者コントロールクライアントがアクティブなセッション内の接続 ID
  を指定して送る。停止済みセッションは `unknown_session`、存在しない・別
  セッションの接続 ID は `unknown_instance` とする。
- 停止時は送信側（`source`）へ `stream.close` を送り、続いて受信側
  （`destination`）へ `stream.close` を送る。各応答の `streamId` と
  `state`（空または `stopped`）を検証し、ノード不在・切断・エージェント側の
  `unknown_instance` / `unknown_session` はすでに閉じているものとして扱う。
  片側が成功した場合はその側を閉じ済みとして記録し、再試行では残りの側だけを
  閉じる。両側が閉じれば接続を削除して `ConnectionRemoved{connectionId}` を返す。
  失敗時は接続を `failed` にしてエラーを返し、再試行できる。
- `stream_state` イベントで既に `stopped` になっている接続は、追加の
  `stream.close` を送らずに削除する。
- `session.close` とコントロールクライアント切断による自動クローズは、エージェントへ
  `session.close` を転送する前にそのセッションの接続を閉じる。接続の
  クローズに失敗した場合はエージェントへ `session.close` を送らず、セッションと
  未停止インスタンスを `failed` にしてエラーを返す。再試行では残っている側の
  接続を閉じてから `session.close` を転送する。
- `instance.destroy` は対象インスタンスに関与する接続を先に閉じてから実行
  ノードへ `instance.destroy` を転送する。接続クローズに失敗した場合は
  インスタンスを破棄せずエラーを返す。
- `event.instance_lost` は対象インスタンスを使う接続を `failed` にして
  イベントのエラーを保持し、両端へベストエフォートの `stream.close` を送る。
  `event.stream_state` は同じセッション・ストリーム ID を持ち、イベント送信元
  ノード（未登録の空ノード ID は除く）が接続の送信側または受信側ノードと一致
  する場合に状態を反映する（`started` は `created` から、`failed` はエラー付きで
  `failed`、`stopped` は `stopped`）。一致する接続の `failed` イベントでは
  アクティブなセッションも `failed` にする。
- エージェント切断・ハートビートタイムアウトでは、そのエージェントが関与する
  未失敗・未停止の接続を `failed` にし、セッションを `failed` にする。
  所有者コントロールクライアントへ `event.stream_state`（`failed`、`node_unavailable`）を
  通知して残っている側へベストエフォートの `stream.close` を送り、続けて
  既存の `event.instance_lost` 通知とセッション失敗処理を行う。

### オプションとハンドラ

- `Options` に `ConnectionIDPrefix`（既定 `conn-`）を追加する。
- 組み込み処理は `connection.create` と `connection.remove` を扱い、それ以外の
  要求（`stream.open` / `stream.start` / `stream.close` を含む）は
  `Options.Handler` へ委譲する。デーモンからノードへ送る
  `stream.open` / `stream.start` / `stream.close` は上記のとおり組み込みで行う。

## コントロールクライアント CLI の制御シーケンス（NET-014 で確定）

コントロールクライアントの制御プレーンは `network/ctl`、CLI アプリケーションは
`runtime/pwnetctl`、実行ファイルは `cmd/pwnetctl` とする。
NET-014 ではセッション作成から接続・ストリーム開始・停止・終了までの制御
シーケンスを扱い、疑似入出力と UDP 音声送受信は NET-015 に分ける。

### 接続・ライフサイクル・ハンドラ

- `config.ParseCtl` は既存の接続先・ノード ID・UDP・音声フラグに加え、
  任意の `-plugin`（選択パス）、`-plugin-id`（選択 ID）、`-format`
  （`vst2` / `vst3` / `clap`、空はローカル検出またはカタログ解決）、
  `-target-node-id`（エージェント ID または `hello.name`）、`-duration`
  （ストリーム維持時間、既定 `0`、負値は検証エラー）、`-output`（疑似出力 JSON の
  保存先、既定空）、`-list-params`（パラメータ一覧の読み取り専用表示）、
  `-param`（正規化値設定、複数指定可）、`-log-param-changes`
  （`-duration` 中の `event.param_changed` を stderr へ表示、既定無効）を受け付ける。`CtlConfig` の該当フィールドは
  空または `0` を既定とし、`Validate` は指定された値の形式、明示的な VST2 指定での
  `-plugin-id` 禁止、負の `Duration`、空でない `OutputPath` の妥当性を検証する。
  ローカル検出で VST2 と判定された場合の `-plugin-id` 併用も実行開始前に拒否する。
  コントロールクライアント実行時は `-plugin` / `-plugin-id` の少なくとも一方を
  必須とする。
- `ctl.Start(ctx, cfg, opts)` は設定検証後、`cfg.UDP` の範囲から空き UDP
  ソケットを 1 つバインドしてローカルエンドポイントとし、デーモンへ
  `network/transport` で接続して最初の要求 `hello`（`role: ctl`、
  `name: NodeID`、`capabilities: ["audio"]`、`udpEndpoint`）を送る。
  `welcome.nodeId` を割り当てノード ID、`daemonId` をデーモン ID として
  保持する。登録失敗時は接続と UDP ソケットを閉じ、`ErrRegistration` を
  ラップして返す。
- 登録後は `DefaultHeartbeatInterval`（1 秒）ごとに `heartbeat` を送り、
  応答待ちは `DefaultHeartbeatTimeout`（3 秒）でタイムアウトする。イベントは
  到着順に読み出し、`Options.Events` へ渡す。接続断・ハートビート失敗・
  `Close`・親コンテキストのキャンセルで接続・UDP ソケット・goroutine を解放し、
  `Done` を閉じる。正常終了は `Err` nil、異常終了はそのエラーを返す。
- `Options` は `HeartbeatInterval` / `HeartbeatTimeout` / `RequestTimeout`
  （既定 10 秒）/ `ConnectTimeout`（既定 5 秒）/ `CleanupTimeout`（既定 5 秒）/
  `IDPrefix`（既定 `ctl-`）/ `Handler` / `Events` / `EventBuffer` /
  `MaxMessageBytes` / `WriteTimeout` を持つ。負のタイムアウト・バッファ・
  メッセージ上限は `ErrInvalidOptions` で拒否する。
- デーモンからコントロールクライアントへ送られる要求のうち `stream.open` /
  `stream.start` / `stream.close` は組み込みで処理し、それ以外は
  `Options.Handler` へ委譲する（未指定は `unsupported_message`）。
  - `stream.open` は音声パラメータを設定と照合し（サンプルレート不一致は
    `sample_rate_mismatch`、チャンネル数・フレーム数不一致は
    `invalid_message`）、既にストリームがあれば `connection_conflict`、
    成功時は状態 `created` を返す。
  - PoC 標準経路ではコントロールクライアントが送信側なので、デーモンは `stream.open`
    なしで `stream.start` を送る。開いていないストリームへの `stream.start` は
    ソース側ストリームとして状態 `started` で受理する。既存ストリームと ID が
    異なれば `connection_conflict`、既に開始済みなら `invalid_message`。
  - `stream.close` は一致するストリームを閉じて状態 `stopped` を返す。
    ストリームが無い・ID が一致しない場合は `unknown_instance` を返し、
    デーモンの停止処理では既に閉じたものとして扱われる。
- イベント処理はアクティブなセッション／インスタンス／ストリームに該当する
  `event.instance_lost` と `event.stream_state`（`failed`）を `Failures()`
  チャネルへ通知する。`Client` は `NodeID` / `DaemonID` / `LocalEndpoint` /
  `SessionID` / `Instance` / `Connection` / `ActiveStreamID` のスナップショット
  取得メソッドと、`CreateSession` / `CreateInstance` / `CreateConnection` /
  `RemoveConnection` / `DestroyInstance` / `CloseSession` / `Cleanup` を提供する。
- `CreateSession` は設定のサンプルレートで `session.create` を送り、返却状態が
  空または `configuring` であることを確認する。`CreateInstance` はセッションと
  設定の音声パラメータを指定して `instance.create` を送り、プラグイン選択と任意の
  `target` を渡す。`CreateConnection` は送信元を割り当てコントロールクライアント ID、
  宛先をデーモン割り当てインスタンス ID、音声パラメータを設定値として
  `connection.create` を送り、状態が空または `started` であることを確認する。
  いずれも返却 ID・状態を検証し、失敗時にローカル状態へ登録しない。
- `RemoveConnection` は `connection.remove` でストリームを停止し、成功時に
  接続と一致するストリームをクリアする。`CloseSession` は `session.close` を
  送り、成功時にセッション・インスタンス・接続・ストリームをクリアする。
  `Cleanup` は残っている接続停止とセッション終了を `CleanupTimeout` 内で順に
  ベストエフォート実行し、正常終了・異常終了・キャンセルのいずれでも実行中の
  セッションと接続を残さない。クリーンなキャンセルや `Close` 時は接続を閉じる
  前に同じクリーンアップを実行し、接続断時はデーモンのコントロールクライアント切断
  クリーンアップに任せる。

### CLI 操作と終了コード

- `cmd/pwnetctl` は `config.ParseCtl` でフラグを解析し、次の順に
  制御シーケンスを実行する。
  1. `hello` 登録（UDP エンドポイント報告を含む）
  2. `session.create`
  3. `instance.create`（`-format` / `-plugin` / `-plugin-id`、任意で
     `-target-node-id`。形式省略時はローカル検出またはエージェントカタログで
     解決する）
  4. `-list-params` が指定されている場合は `param.list` を取得し、`ParamInfo`
     配列を JSON として標準出力へ出す（`instance.create` 直後、`-param` 適用前）
  5. `-param <parameterId|index:n>=<value>` が指定されている場合は指定順に
     `param.set` を送る。設定はすべてストリーム開始より前（音声・MIDI 処理開始前）に
     反映し、失敗時は操作名・セレクタ・構造化エラーを stderr に出して終了コード 1 で
     クリーンアップする
  6. `connection.create`（デーモンが受信側へ `stream.open`、コントロールクライアントへ
     `stream.start` を送る）
  7. `-duration` が正ならストリーム状態を維持し、イベント失敗・接続断・
     キャンセルを監視する。`-log-param-changes` が有効な場合だけ、受けた
     `event.param_changed` を
     `pwnetctl: param_changed id=... [index=...] value=... display=...` として stderr へ出す
     （既定では成功時の stderr を空に保つ）
  8. `connection.remove`（ストリーム停止）
  9. `session.close`（インスタンス・プラグインホストの破棄を含む）
  10. `-output` が指定されている場合は、クリーンアップ後に疑似出力 JSON を
      保存してから制御接続を閉じる
- 通常終了・異常終了のどちらでも、残っている接続とセッションをクリーンアップ
  してから制御接続と UDP ソケットを閉じる。親コンテキストのキャンセル
  （SIGINT / SIGTERM を含む）時はクリーンアップ後に正常終了する。
- `-h` / `--help` は終了コード 0、フラグ・設定・必須プラグイン選択のエラーは
  stderr 出力で終了コード 2、実行時・制御・タイムアウト・イベント失敗は
  stderr 出力で終了コード 1 とする。エラーメッセージには失敗した操作
  （`session.create` / `instance.create` / `connection.create` など）と
  構造化エラー内容を含める。
- `runtime/pwnetctl` は `Main`、`runCLI` / `runCLIWithOptions`、
  `Run(ctx, args, opts, stderr)` を提供し、テストから任意の `ctl.Options`
  （タイムアウト等）で実行できる。

## コントロールクライアントの疑似入出力と UDP 音声送受信（NET-015 で確定）

コントロールクライアントの UDP 音声ソケット送受信、固定疑似入力、疑似出力の蓄積・取得は
`network/ctl` に実装する。NET-014 の制御接続で割り当てたコントロールクライアント UDP
ソケットと、`instance.create` が返したインスタンスの UDP エンドポイントを使い、
PoC 標準経路（コントロールクライアント → プラグインホストインスタンス）の音声パケットを扱う。

### ソケットと疑似入出力の開始・終了

- コントロールクライアントは `ctl.Start` で `CtlConfig.UDP` の範囲から空き UDP
  ソケットを 1 つバインドし、そのエンドポイントを `hello.udpEndpoint` として
  報告する。音声コーデックと `audio.Config` は `CtlConfig.Audio`（任意の
  `MaxPacketSize` / `Version` / `Magic` 上書きを含む）から構築する。
- コントロールクライアントが送信側となる `stream.start` を受理したとき（`stream.open` を
  経ないソース側ストリームを含む）、アクティブなコントロールクライアント UDP ソケットと
  アクティブなインスタンスの `udpEndpoint` があれば疑似入出力を開始する。
  手動テスト用などでソケット・インスタンスエンドポイントが無い場合は制御だけを
  継続する。標準経路の送信先はインスタンスの `udpEndpoint` とし、UDP ソケットの
  送信元検証にも同じエンドポイントを使う。
- 疑似入出力はストリームごとに 1 つだけ存在する。`stream.close`、
  `connection.remove` 成功、`instance.destroy` 成功、`session.close` 成功、
  `Cleanup`、`Close`、接続断・ハートビート失敗・キャンセルでは、送信処理と
  受信 goroutine を停止し、コントロールクライアント UDP ソケットを閉じ、goroutine の終了を
  待ってから最終スナップショットを保存する。停止は冪等で、停止済みでも
  ハングしない。PoC では 1 コントロールクライアント 1 ストリームのため、停止後に同じ
  制御接続で新しいストリームを開くことは想定しない。

### 固定疑似入力

- PoC の疑似入力は `network/fixture` の固定波形 `ramp-pair-v1`（48000 Hz、
  2 チャンネル、128 フレーム、4 ブロック = 512 フレーム）とする。設定音声が
  この固定パラメータと一致する場合、疑似入出力開始時に 4 パケットを 1 回だけ
  送信する。`sequence` は `0`〜`3`、`samplePos` は `block * framesPerPacket`
  （`0`, `128`, `256`, `384`）、`flags` は `0`、サンプルは `fixture.InputBlock(block)`
  （チャンネル優先 planar、float32）とする。固定パラメータと一致しない設定では
  疑似入力パケットを送信しない（受信処理は行う）。
- 実時間の周期送信、60 秒連続再生、再送、ループ再生は実装しない。送信は
  `framesPerPacket` 単位の 4 パケットを開始時に流し、応答を待って蓄積する。
  送信失敗は制御接続を失敗させず、`SendErrors` に記録して残りの送信・受信を
  継続する。

### 受信検証・疑似出力・取得 API

- 受信側は設定 `MaxPacketSize + 1` バイトのバッファで受信し、送信元 IP・ポートが
  アクティブなインスタンスの `udpEndpoint` と一致すること、`network/audio` の
  コーデックでアクティブな `streamId` 向けにデコードできること、`frames` が
  設定値と一致すること、`sequence` と `samplePos` が受信済みフレーム数から
  期待される連続値であることを確認する。不正パケット、送信元不一致、未知の
  ストリーム、重複・順序外れ・サンプル位置不一致は `Dropped` に数えて破棄し、
  受信ループを継続する。パニックや過大な割り当てを起こさない。
- 受理したパケットはチャンネルごとに事前確保したバッファへ順に追加し、
  疑似出力をチャンネル優先 planar（`Samples[ch*Frames+frame]`）で蓄積する。
  出力スナップショットは `PseudoOutput` 型で、`StreamID`、`SampleRate`、
  `Channels`、`FramesPerPacket`、`Packets`、`Frames`、`Samples`、`Sent`、
  `SendErrors`、`Dropped` を持つ。
- `Client.PseudoOutput()` は現在または直近のストリームの疑似出力スナップショット
  を返す。返す `Samples` はコピーであり、呼び出し側が変更しても内部状態に
  影響しない。ストリーム停止後も最終スナップショットは次のストリーム開始まで
  取得できる。
- `Client.WaitPseudoOutput(ctx, frames)` は `frames` フレーム以上の疑似出力が
  蓄積されるか、`ctx` の終了、コントロールクライアント終了まで待つ。負の `frames` は
  `ErrInvalidPseudoFrames`、蓄積が目標未満のままコントロールクライアントが終了した場合は
  `ErrPseudoOutputIncomplete`（コントロールクライアントの終了エラーがある場合は併記）を返す。
- `cmd/pwnetctl` / `runtime/pwnetctl` は既存の CLI フラグと
  制御シーケンスを維持し、ストリーム開始後の `-duration` 維持中に上記の
  疑似入出力を実行する。NET-015 では新しい CLI フラグを追加しない（疑似出力
  ファイル用の `-output` は NET-016 で追加、後述）。

## PoC loopback 結合テスト（NET-016 で確定）

Linux ネイティブ環境で 4 プロセスを loopback 上に起動し、PoC 正常系の
制御・音声往復・終了処理を自動検証するハーネスとテストは `network/loopback`
に実装する。

### プロセスハーネスとテスト

- `loopback.BuildBinaries` は `cmd/pwnet-daemon` /
  `cmd/pwnet-agent` / `cmd/pwnet-plugin-host` /
  `cmd/pwnetctl` を一時ディレクトリへビルドする。テストは Linux
  のみで実行し、`-short` と C コンパイラ利用不可の環境では skip する。
  `network/fixture` のネイティブ CLAP `gain` フィクスチャとゴールデン出力を
  使う。
- デーモン、エージェント、エージェントが起動する実プラグインホスト、
  コントロールクライアントを、それぞれ別の OS プロセスとして起動する。ハーネスは
  `/proc` で PID・親子関係・ソケット FD を観測し、4 プロセス（とハーネス
  自身）の PID がすべて異なること、プラグインホストがエージェントの直接の子プロセスで
  あることを検証する。
- デーモンの待ち受けは `127.0.0.1` の空き TCP アドレス、プラグインホストと
  コントロールクライアントの UDP は `127.0.0.1` の空き UDP ポート（それぞれ専用の
  単一ポート範囲）をハーネスが割り当てる。ループバック以外のネットワークや
  実 JACK / X11 サーバを必要としない。
- エージェントの登録完了を観測してからコントロールクライアントを起動する。登録と
  コントロールクライアント起動が競合し `node_unavailable` になった場合は、期限内に
  コントロールクライアントを再試行して登録完了を待つ。
- コントロールクライアント CLI で `session.create`、`instance.create`（CLAP `gain` を
  `-plugin` と `-target-node-id` で選択）、`connection.create`、`stream.start`、
  `-duration` 維持、`connection.remove`、`session.close` を順に実行し、正常
  終了コード 0 を確認する。
- コントロールクライアントの `-output` が保存した疑似出力 JSON を読み込み、
  `SampleRate` / `Channels` / `FramesPerPacket` / `Packets` / `Frames` /
  `Sent` / `SendErrors` / `Dropped` と、`fixture.CompareSamples` による
  ゴールデン全サンプル（フレーム数・チャンネル数・順序・許容誤差を含む）を
  検証する。
- コントロールクライアント終了後にプラグインホスト PID が消え、プラグインホスト／コントロールクライアントの UDP
  ポートが解放され、エージェントの子プロセスが空であることを確認する。続けて
  エージェントとデーモンへ SIGTERM を送り、終了コード 0 で終了して全
  プロセス・TCP 待ち受け・UDP ポートが残らないことを確認する。

### コントロールクライアント CLI の疑似出力ファイル

- `config.CtlConfig.OutputPath` とコントロールクライアント CLI の `-output`
  フラグ（省略可）を追加する。空ならファイルを書かず、空でない場合は前後
  空白のみや NUL を含むパスを設定エラーで拒否する。
- `runtime/pwnetctl` は制御シーケンス終了後（成功・失敗・キャンセルの
  いずれもクリーンアップ後に制御接続を閉じる前）に `Client.PseudoOutput()`
  のスナップショットを JSON で保存する。書き込み失敗はクリーンアップ後に
  実行時エラー（終了コード 1）として報告する。
- JSON のフィールドは `streamId` / `sampleRate` / `channels` /
  `framesPerPacket` / `packets` / `frames` / `samples` / `sent` /
  `sendErrors` / `dropped` とし、`samples` はチャンネル優先 planar
  （`Samples[ch*Frames+frame]`）の float32 配列とする。

## 異常系・終了処理の結合テスト（NET-017 で確定）

PoC の最小限の異常系と終了処理を loopback 上で検証する結合テストは
`network/loopback/failure_test.go`、ハング時のタイムアウト強制終了の追加
ケースは `network/agent/supervisor_pluginhost_test.go` に実装する。外部の JACK /
X11 サーバや実 LAN を必要とせず、`-short` と C コンパイラ利用不可の環境では
loopback テストを skip する。

### プラグインのロード失敗

- エージェントの許可カタログに存在しないパス（存在しない `.clap` パス）と、
  内容が不正な `.clap` ファイルをそれぞれ設定し、コントロールクライアント CLI から
  `instance.create` を要求する。
- コントロールクライアントは終了コード 1 で終了し、stderr に `instance.create` と
  `plugin_load_failed` を含める。失敗した要求でもプラグインホストはいったん起動される
  ため、PID ファイルで起動を観測し、要求後にプラグインホストが消滅してエージェントの
  子プロセスが空になること、プラグインホスト／コントロールクライアントの UDP ポートが解放される
  ことを確認する。エージェントとデーモンは落ちず、後続要求を受け付けられる。

### プラグインホストのクラッシュ

- 実プラグインホストで音声ストリームを開始した後、テストからプラグインホストへ `SIGKILL` を
  送る。テスト側の `network/ctl` はデーモンへ接続し、
  `CreateSession` / `CreateInstance` / `CreateConnection` の成功でストリーム
  開始を確定してからクラッシュさせる。
- エージェントは終了を検知し、`event.stream_state`（`state: failed`、
  `code: node_unavailable`）と `event.instance_lost`（`code: node_unavailable`）
  を送る。デーモンはインスタンスを照合してセッションを `failed` にし、
  両イベントをコントロールクライアントへ転送する。コントロールクライアントは `Failures()` でエラーを
  受け取り、`stream.close` またはクリーンアップでローカルストリームをクリア
  する。
- コントロールクライアントの `Cleanup` 後は接続・セッション・インスタンス・ストリームが
  クリアされ、プラグインホスト消滅、エージェントの子プロセス空、プラグインホスト／コントロールクライアント
  UDP ポート解放を確認する。プラグインホストの自動再起動は行わない。

### 不正な制御メッセージ

- 実デーモン・エージェントを起動した状態で、コントロールクライアント未登録の接続から
  `heartbeat` を送ると `invalid_message` の構造化エラーが返り、同じ接続での
  `hello` は成功する。`session.create` のサンプルレート不一致は
  `sample_rate_mismatch` を返し、同じ接続で正しい値の `session.create` は
  成功する。
- raw WebSocket から不正な JSON、未知のメッセージ種別、未対応バージョン、
  binary frame を送ると、該当接続は `StatusPolicyViolation` で閉じられるが、
  デーモン・エージェントのプロセスは生存し、新しい接続の `hello` と制御が
  継続できる。不正メッセージは接続単位で拒否し、他接続やプロセスを落とさない。

### 制御タイムアウトとハング時の強制終了

- 実デーモン・エージェントを起動し、`network/ctl` の `RequestTimeout` を
  200ms としてセッション作成後にエージェントへ `SIGSTOP` を送り、
  `instance.create` を要求するとコントロールクライアントへ `ErrTimeout`（タイムアウト）が
  返る。デーモンとエージェントは生存し、`SIGCONT` 後にセッションを
  クリーンアップすると、遅れて作成されたインスタンスとプラグインホストが破棄され、
  UDP ポートとプロセスが残らない。
- `network/agent` の結合テストでは、実プラグインホストを `SIGSTOP` してハングさせ、
  短いタイムアウト設定で次を確認する。
  - 起動待ちタイムアウト（`ready` 前）と `instance.create` タイムアウトで、
    `timeout` エラーを返し、プラグインホストを強制終了して子プロセスを残さない。
  - `stream.open` / `stream.close` の要求タイムアウトで `timeout` エラーと
    `event.stream_state` / `event.instance_lost` を返し、プラグインホストを強制終了して
    UDP ポートを解放する。
  - `instance.destroy` とエージェント終了（`Close`）の停止タイムアウトで、
    プラグインホストを強制終了し、プロセスと UDP ポートを残さない。
- タイムアウト後の遅延応答は破棄され、結果不明のインスタンスはセッション
  終了クリーンアップで破棄する。プロセスは落とさない。

### 後始末・残留確認の共通方針

- 各ケースでコントロールクライアント終了後にエージェントの子プロセスが空、プラグインホストと
  コントロールクライアントの UDP ポートが解放済みであることを確認する。続けてエージェントと
  デーモンを `SIGTERM` で終了し、全プロセス・TCP 待ち受け・UDP ポートが
  残らないことを確認する。
- テストが用意した作業ディレクトリに、テスト入力（プラグインホスト PID ファイルなど）
  以外の一時ファイルやソケットが残らないことを確認する。ハーネスの一時ビルド
  ディレクトリはテストプロセス終了時に削除する。
- PoC の自動テストでは UDP パケットの損失・順序入れ替えを意図的に発生させない。
  PoC 当時の判断では扱いを未確定としていたが、PWN-001 で破棄・無音補完・
  固定容量バッファでの並べ替え・統計更新として確定した（「任意プラグイン実行・
  パラメータ・音声/MIDI ストリーム仕様（PWN-001 で確定）」参照）。

## PoC 実行手順と LAN 手動確認（NET-018 で確定）

PoC のビルド方法、4 プロセスの起動方法、コントロールクライアント CLI の操作例、loopback
自動テストの実行方法、任意の LAN 2 マシン手動確認手順、既知の制限、実施結果を
`docs/network/runbook.md` に記載する。第三者はこの文書の手順だけで PoC を
再現・確認できる。

### ビルドと実行手順

- 実行ファイル（`cmd/pwnet-daemon` / `cmd/pwnet-agent` / `cmd/pwnet-plugin-host` /
  `cmd/pwnetctl` / `cmd/pwnet-jack`）と、検証に使う CLAP `gain` または任意の
  VST2 / VST3 / CLAP フィクスチャをビルドし、デーモン・エージェントを
  手動で起動する。プラグインホストはエージェントが `-plugin-host` に指定された実行ファイルを
  `instance.create` 時に子プロセスとして起動する。コントロールクライアント CLI は
  `hello` から `session.close` までを実行し、`pwnetctl` は `-output` に疑似出力 JSON を
  保存でき、`pwnet-jack` は JACK の音声/MIDI ポートと pwnet ストリームをブリッジする。
  `cmd/pwnet-jack` は `default.nix` のビルド対象にも含める（PWN-405）。
- loopback の自動テストは `CGO_LDFLAGS=-L/lib go test ./network/loopback -count=1 -v`
  で実行し、通常の全パッケージテストは `CGO_LDFLAGS=-L/lib go test ./... -count=1`、
  `-short` 時はネイティブフィクスチャと loopback テストを skip する。実 JACK /
  X11 サーバや実 LAN は不要である。

### 任意の LAN 2 マシン手動確認と結果

- マシン A でデーモン・エージェント・プラグインホスト、マシン B でコントロールクライアントを動かし、
  マシン A への TCP 7070 と UDP 20000–20099、マシン B への UDP 20100–20199 を
  許可する。`-udp-host` に指定した値がそのまま広告されるため、両マシンとも
  相手から到達可能な個別の LAN IP を指定する。
- コントロールクライアントの `-plugin` はエージェントのカタログ登録パスと完全一致させる。
  マシン B にプラグインファイル自体は不要である。
- この手動確認は任意であり、PoC の合否条件には含めない。実施結果（未実施の
  場合はその旨と理由）は `docs/network/runbook.md` の「実施結果」に記録する。
  2026-12-24 時点では loopback 自動テストは成功、実 LAN 2 マシン間確認は未実施と
  記録している。

### 既知の制限

- Linux ネイティブのみで、Wine / Windows / macOS プラグインホストは対象外。
- 複数デーモンのフェデレーション、IPC 共有グループは対象外。
- 1 プラグインインスタンス（音声 1 ストリーム・MIDI 1 ストリームまで）で、
  複数インスタンス・汎用の複数ストリーム・fan-out・循環グラフは対象外。
  PoC 当時の形式固定（CLAP `gain`）と Gain パラメータ ID `1` の暗黙設定は
  PWN-102 / PWN-403 で形式指定・カタログ解決・明示パラメータ設定へ一般化済み。
- 認証・暗号化・NAT 越え・永続化・自動再起動・state 保存/復元・GUI・
  ジッタバッファの動的調整・クロックドリフト補正・再送は対象外。受信側の固定容量
  バッファによる順序入れ替え・重複/古いパケット破棄・欠落補完と統計は
  PWN-302 / PWN-308 の範囲で実装済み。信頼できる LAN 上での利用に限定する。

## 任意プラグイン実行・パラメータ・音声/MIDI ストリーム仕様（PWN-001 で確定）

この節は `docs/tasks/done/2026-12-30_001_plugin-with-network.md` の PWN-001 で確定した仕様である。
PoC 後の任意 VST2 / VST3 / CLAP プラグイン実行、パラメータ操作、非対称音声
ストリーム、MIDI ストリーム、`cmd/pwnet-jack` の前提を定める。仕様は PWN-002〜
PWN-405 で段階的に実装・検証済みであり、実装状況の要約は
`docs/network/features.md`、検証記録は `docs/network/runbook.md` と
`docs/logs/` を参照する。

### 対象と非スコープ

対象:

- エージェントが許可した 1 つの VST2 / VST3 / CLAP プラグインを、カタログから
  形式・パス・任意のプラグイン ID で選んでプラグインホストに読み込む。
- インスタンスの実メタデータ（形式・名前・ベンダー・ID・実音声チャネル数・
  MIDI ポート数・latency / tail・精度・サンプルレート・フレームサイズ）を返す。
- 正規化値 `[0, 1]` のパラメータ一覧・取得・設定と、プラグイン起点の変更通知。
- 1 インスタンスにつき音声 1 ストリームと MIDI 1 ストリームを同時に扱える、
  非対称チャネル・連続処理の UDP ストリーム。
- `media = midi` の生 MIDI 1.0 イベント列と、音声と同じ `samplePos` 軸での
  処理・パケット化。
- 上記を実プラグインで確認する `cmd/pwnet-jack` と ctl の汎用ストリーム API。

非スコープ（今回実装しない）:

- state 保存・復元（`state.save` / `state.load`）、プリセット管理、リモート GUI・
  エディタ表示。
- Wine prefix、Windows / macOS プラグインホスト、OS 別ローダ、クロスプラットフォーム
  のバンドル対応。
- 複数デーモンのフェデレーション、複数インスタンス、fan-out、ホスト間接続、
  IPC 共有グループ、一般的な多ストリーム/多接続グラフ。
- MIDI 2.0、CLAP の note dialect（`clap_event_note` と MIDI 1.0）変換、形式ごとの
  新しい MIDI 変換器の追加。形式ごとの変換は既存 `runtime/pluginhost` / `runtime/jack`
  の範囲を再利用する。
- サンプルレート変換・適応リサンプラ・厳密なリアルタイム保証・ネットワーク経由の
  トランスポート同期・JACK ポートの自動接続。
- wire の float64 化・サンプル形式交渉。wire は float32 planar 固定とする。
- 既存 PoC の疑似入出力・`ramp-pair-v1` ゴールデン検証の削除。

### 共通規約と追加エラーコード

- JSON フィールドは既存どおり camelCase とし、未知フィールドはエンベロープ・
  payload・result の各階層で無視する。型不一致・必須欠落・不正値は
  `invalid_message`、未知のメッセージ種別は `unsupported_message` とする。
- 追加する固定エラーコード:

| コード | 条件 |
| --- | --- |
| `parameter_not_found` | 未知の `parameterId` / `index`、または rescan / restart 後に消えたパラメータ |
| `parameter_read_only` | 読み取り専用パラメータへの `param.set` |
| `invalid_parameter_value` | `param.set` の値が NaN / Inf、または `[0, 1]` 外 |

- プラグイン選択でカタログに一致しない場合は `plugin_not_found`、形式・ID・
  パスの指定不備やカタログ上の曖昧さは `invalid_message`、プラグインの
  読み込み・activate 失敗は `plugin_load_failed` とする。
- ストリームのポート不一致は音声チャネル不一致を `invalid_message`、存在しない
  MIDI ポート・方向を `port_not_found` とする。同一メディアの二重ストリームは
  `connection_conflict`、サンプルレート不一致は `sample_rate_mismatch` とする。

### プラグイン選択とカタログ

- `proto.CatalogEntry` は `format`（必須、`vst2` / `vst3` / `clap`）、`path`、`id`、
  `name` を持つ。
  - `id` はそのカタログ内で安定したプラグイン ID 文字列とする。VST2 は常に空とし、
    VST3 / CLAP はカタログが取得できた場合だけ設定する。取得できない・不明な
    場合は空とする。ID のみの選択はカタログに非空の `id` がある場合だけ許可する。
    `path` と `id` を併用し、カタログの `id` が空の場合は、`id` をカタログ照合に
    使わずプラグインホストへ転送してプラグイン側で検証する。
  - `name` は表示用であり、選択のキーにしない。
  - `path` はエージェントの許可パスに登録された文字列そのものとする。選択要求の
    `path` はカタログの `path` と完全一致（前後空白も含めて同一）で照合する。
- `proto.PluginSelection` のフィールド:

| フィールド | 必須 | 内容 |
| --- | --- | --- |
| `format` | 任意 | `vst2` / `vst3` / `clap`。空はカタログから一意に解決する |
| `path` | 任意 | カタログの `path` と完全一致する文字列。`path` と `id` の少なくとも一方が必要 |
| `id` | 任意 | カタログの `id`。VST2 では指定禁止 |

- 検証:
  - `format` が非空なら上記 3 値のいずれかとする。
  - `path` / `id` は指定するなら空でない文字列とし、`path` に NUL を含めない。
  - `path` と `id` の両方が空なら `invalid_message` とする。
  - `format = vst2` で `id` が非空なら `invalid_message` とする。VST2 の ID 指定は
    無視せず拒否する。
- 解決規則はデーモンがエージェントカタログに対して行い、エージェントも同じ規則で
  再検証する:
  1. カタログ項目を、指定された `format` / `path` / `id` のすべて（空の指定は
     ワイルドカード）と一致するものに絞る。ただし `path` を併用し、カタログ項目の
     `id` が空の場合は、指定された `id` を照合に使わず要求値を確定値として
     プラグインホストへ転送する。
  2. 一致が 0 件なら `plugin_not_found` とする。ID のみの指定でカタログに ID が
     ない場合も `plugin_not_found` とし、メッセージで `path` 併用を案内する。
  3. 一致が 2 件以上なら曖昧として `invalid_message` とする。`format` / `path` /
     `id` の追加を求める。同じ `path` に複数の VST3 / CLAP クラスがある場合は
     `id` が必須になる。
  4. 一致が 1 件なら、その項目の `format` / `path` と（あれば）`id` を確定値と
     して `InstanceCreate` に詰め、エージェントとプラグインホストへ転送する。
     `format` を省略した要求でも、以降は確定した形式だけを扱う。
- ローカル IPC の `instance.create` は次のフィールドを持つ:

```json
{
  "plugin": {"format": "vst3", "path": "/path/plugin.vst3", "id": "..."},
  "sampleRate": 48000,
  "framesPerPacket": 128
}
```

  - `plugin` は任意とする。省略、または全フィールドが空の場合は、プラグインホスト
    起動設定の `-plugin`（と PWN-003 で追加する形式 / ID 設定）を旧クライアント互換の
    既定値として使う。
  - `plugin` のいずれかを指定する場合は `format` と `path` を必須にする。
    `format` は `vst2` / `vst3` / `clap`、`path` は非空、VST2 では `id` を空にする。
    指定した `format` と `format.Detect(path)` の結果が異なる場合は
    `invalid_message` で失敗させる。
  - `sampleRate` / `framesPerPacket` は 0 なら起動設定の既定値を使い、非 0 なら
    そのインスタンスの値として使う（サンプルレート変換はしない）。`sampleRate` は
    正の uint32、`framesPerPacket` は正の uint16 に収まること。

### インスタンスメタデータと実ポート

- コントロール `InstanceInfo` は既存フィールドを維持し、次のフィールドを追加する。
  既存の PoC 応答との互換性のため、`network/proto` のデコードは追加フィールドが
  省略された旧応答も受理する。

| フィールド | 型 | 新規応答での必須 | 内容 |
| --- | --- | --- | --- |
| `instanceId` | string | はい | デーモン割り当て ID |
| `nodeId` / `environment` / `udpEndpoint` / `state` | 既存 | 任意 | 既存の契約と同じ |
| `ports` | object | はい | `{audioIn, audioOut, midiIn, midiOut}`。音声は実チャネル数、MIDI はポート数。v1 の MIDI は `Hosted.CanReceiveMIDI()` / `CanSendMIDI()` をそれぞれ `midiIn` / `midiOut` の 0/1 に写像する |
| `format` | string | はい | 確定した `vst2` / `vst3` / `clap` |
| `name` | string | はい | プラグイン表示名 |
| `vendor` | string | いいえ | ベンダー名（空文字可） |
| `pluginId` | string | いいえ | 確定・選択したプラグイン ID。VST2 と不明時は省略または空 |
| `latencySamples` | integer / null | いいえ | 既知なら 0 以上。省略または null は不明。負値は不正 |
| `tailSamples` | integer / null | いいえ | 既知なら 0 以上。`-1` は無限（`Hosted.Tail()` の `pluginhost.InfiniteTail`）。省略または null は不明。`-1` 未満は不正 |
| `sampleFormats` | string array | いいえ | `float32` を含み、`Hosted.SupportsDouble()` が真なら `float64` も含む。重複・未知値は不正。省略は不明（旧応答互換） |
| `sampleRate` | integer | はい | インスタンスの実サンプルレート（セッションと一致） |
| `framesPerPacket` | integer | はい | そのインスタンスの処理・既定フレームサイズ。正の uint16 |

- 新しいプラグインホスト・エージェント・デーモン間では、上記の必須メタデータを
  必ず返す。デーモン / エージェントは新経路の応答で `format` / `name` /
  `ports` / `sampleRate` / `framesPerPacket` の欠落・不正値を `invalid_message`
  として扱い、インスタンスを残さない。`latencySamples` / `tailSamples` /
  `pluginId` / `vendor` / `sampleFormats` は不明を省略で表せる。
- ローカル IPC `pluginhost.InstanceInfo` は既存の `name` / `inputs` / `outputs` /
  `sampleRate` / `framesPerPacket` / `state` / `udpEndpoint` を維持し、次の同名
  フィールドを追加する: `format`、`pluginId`、`vendor`、`midiIn`、`midiOut`、
  `latencySamples`、`tailSamples`、`sampleFormats`。`inputs` / `outputs` は実音声
  入力/出力チャネル数、`midiIn` / `midiOut` は 0/1（v1）とする。追加フィールドの
  検証はコントロール側と同じで、`format` が非空なら有効値、`inputs` / `outputs` /
  `midiIn` / `midiOut` は 0 以上、`latencySamples` は 0 以上、`tailSamples` は
  `-1` 以上、`sampleFormats` は既知値のみとする。
- 制御 `InstanceCreate.channels` の各フィールドは 0 を「制約なし」とし、非 0 の
  フィールドだけ実プラグインのポート数と照合する。不一致は `invalid_message` と
  し、読み込んだプラグインを閉じてインスタンスを残さない。この検証はエージェントの
  設定チャネル数ではなく、プラグインの実ポートに対して行う。
- 制御 `InstanceCreate.framesPerPacket`（正の uint16、省略または 0 はエージェント
  設定の既定値）を追加し、プラグインホストへ希望フレームサイズとして渡す。
  `InstanceInfo.framesPerPacket` は実際に activate した値、`InstanceInfo.sampleRate`
  は実際のサンプルレートを返す。

### パラメータ API と値

- パラメータ値は `Hosted` と同じく正規化値 `[0, 1]` を基本とする。wire では JSON
  number（float64）で表し、有限かつ `[0, 1]` でなければならない。NaN / Inf /
  範囲外は `invalid_parameter_value` とする。
- `parameterId` はインスタンス内で安定した文字列とし、次の規則でエンコードする:
  - VST2: `index:<n>`（`n` は 0 始まりの Hosted index の 10 進表記、先頭ゼロなし）
  - VST3 / CLAP: `id:<n>`（`Hosted.ParamInfo(index).ID` の uint32 を 10 進表記、
    先頭ゼロなし）
  - 対応表はインスタンス作成・activate 後、および rescan / restart 後の最新の
    パラメータテーブルから作る。`param.list` / `param.get` / `param.set` の要求時に
    プラグインホストのメインスレッドでテーブルを最新化し、現在のテーブルに無い古い
    `parameterId` は `parameter_not_found` とする。一覧は `index` 昇順で返す。
- `parameterId` は構文上 `index:<10進>` または `id:<10進>` のいずれかとする。
  構文不正は `invalid_message`、構文は正しいが現在のインスタンスのパラメータに
  一致しない（形式に合わない名前空間を含む）場合は `parameter_not_found` とする。
- 要求が `index` と `parameterId` の両方を持つ場合は、両方を現在のテーブルへ解決して
  同じパラメータを指さなければならない。どちらか一方だけ不明・範囲外なら
  `parameter_not_found`、両方が別のパラメータを指すなら `invalid_message` とする。
  `index` は 0 始まりの整数で、負値は `invalid_message` とする。
- `ReadOnly` が真のパラメータへの `param.set` は `parameter_read_only` とする。
  `Automatable` が偽でも手動の `param.set` は拒否しない（一覧の `automatable` で
  区別する）。
- `param.set` は同じ値への設定も成功とし、設定後の `value` と `display` を返す。
  設定不要を示す特別な応答は設けない。

#### パラメータ情報と応答型

`ParamInfo` はパラメータ一覧の要素で、次のフィールドを持つ:

| フィールド | 型 | 内容 |
| --- | --- | --- |
| `index` | integer | 0 始まりの Hosted index。0 以上 |
| `parameterId` | string | 上記規則の安定 ID。空でないこと |
| `name` | string | パラメータ名（空可） |
| `shortName` | string | 短縮名（空可） |
| `module` | string | モジュール / グループ名（空可） |
| `unit` | string | 表示単位（空可） |
| `value` | number | 現在の正規化値。有限かつ `[0, 1]` |
| `display` | string | 現在値の表示文字列（空可） |
| `defaultValue` | number | 既定の正規化値。有限かつ `[0, 1]` |
| `stepCount` | integer | 離散ステップ数。0 は連続。負値は不正 |
| `automatable` | boolean | 自動化可否（`Hosted.CanAutomate`） |
| `readOnly` | boolean | 読み取り専用か（`Hosted.ParamInfo(index).ReadOnly`） |

`ParamValue` は取得・設定結果の型で、次のフィールドを持つ:

| フィールド | 型 | 内容 |
| --- | --- | --- |
| `instanceId` | string | 対象インスタンスのデーモン割り当て ID（ローカル IPC では省略） |
| `index` | integer | 0 始まりの index |
| `parameterId` | string | 安定 `parameterId` |
| `value` | number | 正規化値。有限かつ `[0, 1]` |
| `display` | string | 変更後の値の表示文字列（空可） |

#### 制御プレーンのパラメータメッセージ

新規メッセージ種別は `param.list`、`param.get`、`param.set` の 3 つとし、
それぞれ要求と同じ種別の成功応答を返す。すべて `sessionId` を必須とし、
`instanceId` はセッション内のインスタンス ID とする。

| 種別 | payload | 成功 result |
| --- | --- | --- |
| `param.list` | `{"instanceId": "inst-1"}` | `{"instanceId": "inst-1", "parameters": [ParamInfo, ...]}`。パラメータが無い場合は空配列。`parameters` は `index` 昇順 |
| `param.get` | `{"instanceId": "inst-1", "index": 0, "parameterId": "id:1"}`（`index` / `parameterId` の少なくとも一方） | `ParamValue` |
| `param.set` | `{"instanceId": "inst-1", "index": 0, "parameterId": "id:1", "value": 0.35}`（`index` / `parameterId` の少なくとも一方、`value` 必須） | 設定後の `ParamValue` |

- `instanceId` が空・欠落なら `invalid_message`、存在しない・停止済み・別セッションの
  インスタンスは `unknown_instance`、他コントロールクライアントから操作は
  `permission_denied` とする。
- `ParamInfo` / `ParamValue` の数値・文字列・真偽値の型が不正、`index` が負、
  `parameterId` が空、`value` が欠落している場合は `invalid_message` とする。

#### ローカル IPC のパラメータメッセージ

ローカル IPC には次のメッセージ種別を追加する。ローカル IPC は単一インスタンスを
扱うため、`instanceId` は要求・結果に含めず、インスタンスが無い場合は
`unknown_instance` を返す。

| 種別 | payload / event | result |
| --- | --- | --- |
| `param.list` | `{}` | `{"parameters": [ParamInfo, ...]}`（`index` 昇順、空配列可） |
| `param.get` | `{"index": 0, "parameterId": "id:1"}`（少なくとも一方） | `{"index": 0, "parameterId": "id:1", "value": 0.35, "display": "-6.0 dB"}` |
| `param.set` | `{"index": 0, "parameterId": "id:1", "value": 0.35}`（少なくとも一方、`value` 必須） | 設定後の `ParamValue` から `instanceId` を除いた形 |
| `event.param_changed` | `{"parameterId": "id:1", "value": 0.35, "index": 0, "display": "-6.0 dB"}`（`index` / `display` 任意） | イベント（`ok` / `replyTo` なし） |

- プラグインホストからエージェントへの `event.param_changed` は要求・応答と同じ
  エンベロープを使うが、`id` を `evt-<連番>`（`pwnetpluginhost.Options.EventIDPrefix`
  で変更可能、既定 `evt-`）とし、エージェント側の要求 ID 接頭辞 `req-` および
  任意の `ProcessOptions.RequestIDPrefix` と衝突させない。イベントは
  `Process` の読み取りループで要求応答の pending マップとは別に配送する。
  `Process` にはイベント受信コールバックまたはチャネルを追加し、未設定時は
  破棄する。イベントの配送で要求応答をブロックしない。
- ローカル IPC の `event.param_changed` は `parameterId` と `value` を必須とし、
  `value` は有限かつ `[0, 1]`、`parameterId` は非空かつ構文上有効とする。
  `index` は指定時のみ 0 以上、`display` は省略可能な文字列とする。不正イベントは
  プロトコルエラーとして扱い、要求処理を継続する。

#### プラグイン起点の変更通知とイベントの流れ

- `event.param_changed` はプラグインの処理中に `Hosted.TakeOutputParameterChanges()` が
  返した変更だけを起点とする。ホストからの `param.set` は応答を返すだけで
  `event.param_changed` を発生させない。
- プラグインホストは `ParamChange` の安定 ID / index を現在のパラメータテーブルで
  正規化 `parameterId` に変換する。未知 ID・index・`Index == -1` の変更は破棄して
  統計を更新し、クラッシュしない。
- ループ・重複抑止のため、プラグインホストはパラメータごとに最後に既知の正規化値
  （float32 のビット一致）を保持する。`param.set` とプラグイン変更通知で更新し、
  `TakeOutputParameterChanges()` の値が最後に既知の値と等しい場合は通知を抑止する。
  値が異なる場合だけ通知し、最後に既知の値を更新する。これにより `param.set` 直後の
  同一値通知を抑止しつつ、実際の変化は通知できる。
- オーディオ / MIDI 処理スレッドからローカル IPC へ直接書き込まない。変更は
  事前確保した固定容量キュー（既定 64 件）へ非ブロッキングに積み、専用の非オーディオ
  goroutine がローカル IPC の `event.param_changed` として送る。同じ `parameterId` が
  キュー内にあれば値を最新に置き換えて 1 件にまとめる。異なる ID で満杯の場合は
  最も古いキュー要素を落とし、落とした件数を統計に数える。送信失敗・切断・
  インスタンス破棄時は残りを破棄し、ログと統計に残して音声処理を継続する。
- イベントの流れは `プラグインホスト -> エージェント -> デーモン -> セッション所有者`
  とする。エージェントはローカルイベントにエージェント側 `instanceId` を付け、
  デーモンは `nodeInstanceID` をデーモン割り当て `instanceId` に置換して、
  そのインスタンスが属するセッションの所有者だけへ `event.param_changed` を送る。
  一致しないインスタンス・停止済みセッション・所有者以外への配送は行わない。
- `event.param_changed` の型は既存の `instanceId` / `parameterId` / `value` を
  必須とし、追加フィールドとして任意の `index`（0 以上の整数）と `display`
  （文字列）を持つ。`value` は有限かつ `[0, 1]` とする。

### ストリーム共通の設定とライフサイクル

対象は音声と MIDI の 2 メディアで、1 インスタンスにつき音声 1 ストリーム・
MIDI 1 ストリームを同時に開ける。同じインスタンスで同じメディアのストリームを
重複して開く要求は `connection_conflict` とする。

- `ConnectionCreate` に次のフィールドを追加する:

| フィールド | 型 | 内容 |
| --- | --- | --- |
| `media` | string | `audio` / `midi`。省略または空は `audio`（旧クライアント互換） |
| `audioIn` | integer（省略可能） | ソースからプラグインへ渡す音声入力チャネル数。フィールド省略と明示的な `0` を区別するため、Go では `*uint16` などの省略可能な表現を使う |
| `audioOut` | integer（省略可能） | プラグインからソースへ返す音声出力チャネル数。省略と `0` を区別する |

- `StreamOpen` に次のフィールドを追加する（ローカル IPC も同じ。ただし
  `sendEndpoint` / `receiveEndpoint` は制御プレーンに既存のフィールドで、
  ローカル IPC には PWN-003 で任意フィールドとして追加し、エージェントが
  制御プレーンから転送する）:

| フィールド | 型 | 内容 |
| --- | --- | --- |
| `media` | string | `audio` / `midi`。省略または空は `audio` |
| `audioIn` / `audioOut` | integer（省略可能） | `ConnectionCreate` と同じ方向・意味。省略と `0` を区別する |
| `channels` | integer | 旧対称指定。`audioIn` / `audioOut` が両方省略された場合の音声入力・出力の共通値 |
| `sampleRate` | integer | サンプルレート。制御プレーンでは正の必須値、ローカル IPC の音声では省略・0 で有効なインスタンスのサンプルレート（`InstanceCreate` で上書きされていればその値、なければプラグインホスト設定の既定値）を使う。セッションおよびインスタンスの値と一致必須 |
| `framesPerPacket` | integer | フレーム数。制御プレーンでは正の必須値、ローカル IPC の音声では省略・0 で有効なインスタンスのフレームサイズ（`InstanceCreate` で上書きされていればその値、なければプラグインホスト設定の既定値）を使う。ストリームごとに指定し、プラグイン処理ブロックや JACK バッファサイズと独立させる |
| `sendEndpoint` / `receiveEndpoint` | endpoint（省略可能） | 送受信エンドポイント。制御プレーンでは既存フィールド、ローカル IPC では PWN-003 で追加する任意フィールド。指定時は送信元エンドポイントを検証し、未指定の旧クライアントでは送信元フィルタを行わない |

- `StreamOpen.media` の省略は制御・ローカルとも `audio` とする。音声ストリームの
  チャネル決定規則は次のとおり:
  1. `audioIn` / `audioOut` のいずれかが指定された場合は両方を指定しなければ
     ならず、片方だけなら `invalid_message` とする。
  2. 両方指定された場合は `channels` を省略するか、指定するなら両方の値と一致
     させなければならない（不一致は `invalid_message`）。
  3. 両方省略の場合は `channels` を必須とし、正の値でなければ `invalid_message`。
     制御プレーンの `connection.create` でチャネル指定を省略した場合は、対象
     インスタンスの実音声ポート（`Ports.AudioIn` / `Ports.AudioOut`）から解決し、
     インスタンスが特定できない場合だけデーモン設定の既定値を使う。ローカル IPC の
     音声 `stream.open` で `channels` も省略された場合はプラグインホスト設定の
     既定値を使い、インスタンスの実ポートと照合する。
  4. 音声で `audioIn == 0 && audioOut == 0` は `invalid_message` とする。片方向だけ
     0 チャネルは許可する（0 in / N out、N in / 0 out）。すなわち音声ストリームは
     少なくとも片方向に 1 チャネル以上必要で、両方向 0 チャネルは許可しない。
     ただしインスタンス自体に音声ポートが無い場合は、より具体的な `port_not_found`
     を返す。
- MIDI ストリームでは `audioIn` / `audioOut` / `channels` を省略するか 0 にし、
  非 0 が指定されたら `invalid_message` とする。`sampleRate` と `framesPerPacket` は
  制御プレーン・ローカル IPC とも明示的な正の値を必須とし、省略・0 は
  `invalid_message` とする。
- 音声ストリームでは、制御プレーンの `connection.create` で `sampleRate` /
  `framesPerPacket` が省略・0 ならセッション / デーモン設定の既定値を使い、
  ローカル IPC の `stream.open` で省略・0 なら有効なインスタンスの値
  （`InstanceCreate` で個別に上書きした `sampleRate` / `framesPerPacket`、
  上書きしていなければプラグインホスト設定の既定値）を使う。制御プレーンの
  `stream.open` では `sampleRate` / `framesPerPacket` の正の値を必須とする。
- `sampleRate` はセッションおよび対象プラグインインスタンスのサンプルレートと
  一致必須とする。不一致は `sample_rate_mismatch` で拒否し、サンプルレート変換は
  行わない。
- `framesPerPacket` は音声では各方向のチャネル数に対して
  `32 + framesPerPacket * channels * 4 <= MaxPacketSize` を満たさなければならない。
  満たさない設定は MTU 超過として設定時点で `invalid_message` に拒否する。
  ストリームの `framesPerPacket` はインスタンス既定値と独立して指定でき、
  プラグインホストはストリーム設定値のコーデックを用いる（PWN-301）。
  MIDI ではパケットごとのイベント列が `MaxPayloadSize` に収まることを検証し、
  `framesPerPacket` は正の uint16 とする。
- プラグインインスタンスを宛先とするストリームでは、チャネル数・ポートを実ポートと
  照合する。音声は `audioIn == Ports.AudioIn` かつ `audioOut == Ports.AudioOut`、
  MIDI は対象インスタンスに `MidiIn > 0` または `MidiOut > 0` が必要で、
  `EndpointRef.Port` に `midi_in` / `midi_out` を明示した場合はその方向のポートが
  なければ `port_not_found` とする（省略時はどちらか一方があればよい）。
  音声ポートがないインスタンスへ音声ストリーム、MIDI ポートがないインスタンスへ
  MIDI ストリームを開く要求も `port_not_found` とする。
- `StreamStartResult` に任意の `startSamplePos`（uint64）を追加する。新しい
  実装は開始時点のインスタンス共通サンプル位置を返し、省略時は 0 とみなす。
  送信側はこのストリームの最初のパケットの `samplePos` に `startSamplePos` を使う。
  これにより音声と MIDI を異なる順序で開始しても同じサンプル位置軸に揃う。
  PWN-310 でデーモンは受信側（プラグインホスト）の `stream.start` が返した
  `startSamplePos` を送信側への `stream.start` 要求（`proto.StreamStart` の任意
  `startSamplePos`）へ渡し、`ConnectionInfo.startSamplePos` としても返す。
  ctl の送信側は指定された開始位置でエンジンを開始する。既にポンプが動作して
  いるインスタンスへ途中から参加するストリーム（`startSamplePos > 0`）では、
  プラグインホストの処理ポンプが新しいストリームの `framesPerPacket` 間隔と
  reorder delay の分だけ次の処理ティックを遅らせ、送信側の最初の入力ブロックが
  ポンプに追い越される前に到着する猶予を作る（PWN-310）。
- ストリームの状態遷移:

| 状態 | 意味 | 遷移条件 | 次状態 |
| --- | --- | --- | --- |
| `created` | `stream.open` 成功。ソケット・バッファを確保済み | `stream.start` 成功 | `started` |
| `started` | 受信ループと処理ポンプが動作中 | `stream.close` 成功 | `stopped` |
| `created` / `started` | 準備中または通信中 | ストリーム開始処理の失敗、回復不能なプラグイン処理エラー、またはエージェントによる失敗処理 | `failed` |
| `failed` | 失敗状態。リソースを解放済みまたは解放中 | クリーンアップ完了 | `stopped` |
| `stopped` | 終了済み。ソケット・バッファ・goroutine を解放済み | 同メディアで新しい接続を作る場合は新しいストリーム ID | — |

- `stream.start` のポンプ・受信ループ起動が失敗した場合はストリームを `failed`
  にし、エージェント経由で所有者へ `event.stream_state`（`failed`）を通知する。
  不明な `streamId` や未オープンなど引数検証エラーは状態を変更しない。
- `stream.close` は受信ループと処理ポンプを停止して終了を待ち、UDP ソケットと
  バッファを解放する。停止後は遅延パケットを無視する。ストリーム停止・閉塞・
  インスタンス破棄時に goroutine を残さない。

### 音声ストリーム

- wire 形式は既存の float32 planar 固定を維持する。プラグインが double のみ対応
  する場合もプラグインホスト内で float32 に変換し、wire には float32 を載せる。
- 1 本の接続で、ソースからプラグインへの入力チャネル数（`audioIn`）とプラグイン
  からソースへの出力チャネル数（`audioOut`）を独立させる。片方向が 0 チャネルの
  プラグイン（ジェネレータ / 無出力エフェクトなど）を許可する。`network/audio`
  のコーデックは `SendChannels` / `ReceiveChannels` で送受信方向のチャネル数を
  独立に設定でき、`frames` / `samplePos` / `payloadLen` 検証と MTU 上限検証を
  方向ごとのチャネル数で行う（PWN-301）。既存の `Channels` 対称設定も互換の
  ため維持する。
- 音声パケットは既存の 32 バイトヘッダと `media = 1` を使う。ある方向のパケットは
  その方向のチャネル数（入力パケットなら `audioIn`、出力パケットなら `audioOut`）で
  `payloadLen == frames * channels * 4` を満たさなければならない。チャネル数が 0 の
  方向はパケットを送受信しない。
- 各ストリームは `stream.start` で決まる `startSamplePos` を起点に単調なサンプル
  位置軸を持つ。インスタンス全体では 1 つの共通フレームクロックを最初のストリーム
  開始時に 0 から進め、`stream.start` の結果で開始時点の位置を通知する。
  `samplePos` は `startSamplePos + k * framesPerPacket`（k は 0 以上の整数）で
  なければならず、範囲外・不正値は破棄する。`sequence` はストリーム開始時に 0 から
  始まり、送信パケットごとに uint32 でラップしながら 1 ずつ増える。
- プラグインホストはストリーム開始後、単調時計に基づいて `framesPerPacket` 単位に
  処理する連続ポンプを持つ。入力が不足したら無音（ゼロ）を補って処理し、`samplePos`
  は処理ブロックごとに連続して進める。出力チャネルがある場合は受信の有無にかかわらず
  毎ブロック連続して出力パケットを送り、`sequence` / `samplePos` を進める。
  出力チャネルが 0 の場合は処理だけを行いパケットを送らない。入力チャネルが 0 の
  場合は受信を待たず無音入力を処理する。
- 受信側の入力順序バッファは固定容量（Real-time 経路では事前確保）を持ち、
  次の規則で処理する:
  - 別の `streamId`・別メディア・別送信元エンドポイント（設定時）・不正な
    `frames` / `payloadLen` / `flags` / MTU 超過のパケットは破棄して統計を更新する。
  - 処理済み位置以前の古いパケットは破棄する。
  - 同じ `samplePos` / `sequence` の重複パケットは破棄する。
  - 処理位置より未来のパケットは並べ替えて保持する。上限を超えた場合は最も古い
    バッファ要素を落として統計を更新する。上限外の未来パケットは破棄して統計を
    更新する。
  - 処理時刻に該当ブロックが無い場合は無音で補完し、欠落数を統計に記録する。
    `flags` の discontinuity / silence は統計・ログへ反映する。
- 受信統計として、受信数、破棄数（不正・古い・重複・キュー溢れ）、欠落数、
  順序入れ替え数、出力パケット数、送信エラー数を保持し、ログまたは将来の
  統計 API から取得できるようにする。
- 送信側（ctl の実ストリーム API を含む）は入力リングが不足しても送信を止めず、
  無音データに `FlagSilence` を付けたパケットを、通常どおり `sequence` と
  `samplePos` を進めて連続送信し、受信側の時刻基準を維持する。復号・検証・
  順序処理は ctl 側でも同じ規則を適用する。
- プラグイン処理エラーはストリームを `failed` にしてポンプを停止し、エージェント
  経由で所有者へ `event.stream_state`（`failed`）を通知する。個々の UDP 送信エラーは
  送信エラー統計を増やしてログに残し、ポンプを即停止せず継続する。
  プラグインホストは停止前にローカル IPC の `event.stream_state`
  （`streamId` / `state` / 任意の `error`）を送出し、エージェントが制御プレーンの
  同じ型のイベントへ変換して転送する（PWN-303）。
- 音声処理経路ではバッファ・スライスを事前確保して再利用し、通常の処理で不要な
  割り当てを行わない。
- loopback 結合テストは `network/loopback` の実プロセスハーネスで
  VST2 / VST3 / CLAP の任意フィクスチャを選択して実行し、非対称・片方向 0
  チャネル・異なる `framesPerPacket`、連続処理、パラメータ設定による出力変化、
  汎用ストリーム経路の gain ゴールデン一致、不正・別送信元・重複・順序入れ替え・
  欠落パケット、ストリーム途中停止、プラグインホストクラッシュ、クライアント切断、
  制御タイムアウトと後始末を確認する（PWN-305）。
  PWN-310 では VST2 / VST3 / CLAP の MIDI パススルー（ノートオン/オフ・CC・
  SysEx、VST3 の `IMidiMapping` CC 変換を含む）、MIDI 専用プラグイン、MIDI
  ポートを持たない音声専用プラグイン、音声 + MIDI の同時ストリームと共通
  `samplePos` 軸、不正 MIDI ペイロード（切り詰め・`frameOffset` 範囲外・
  `length` 不一致・未知ストリーム・MTU 超過）、順序入れ替え・重複・欠落、
  途中停止・プラグインホストクラッシュ・クライアント切断後のクリーンアップを
  loopback で確認する。

### MIDI ストリーム

- メディア種別は制御プレーン・ローカル IPC とも `media = "midi"`、UDP ヘッダでは
  `media = 2` とする。MIDI ストリームも音声と同じ 32 バイトヘッダを共有し、
  `streamId` / `sequence` / `frames` / `payloadLen` / `samplePos` / `flags` を
  検証する。
- MIDI ペイロードは `u16 frameOffset`、`u16 length`、`u8 data[length]` の
  イベントを `payloadLen` バイトぶん繰り返す形式（すべてリトルエンディアン）とする。

```
repeat:
  u16 frameOffset   // samplePos からのオフセット
  u16 length        // data のバイト数（1 以上）
  u8  data[length]  // MIDI 1.0 の生メッセージ
```

- 検証:
  - `payloadLen > 0` かつ少なくとも 1 イベントを含み、`payloadLen` が実際の
    ペイロード長と完全一致すること（切り詰め・余分な末尾バイトは不可）。
  - 各イベントはヘッダ 4 バイトと `length` バイトのデータが `payloadLen` 内に
    収まり、`length > 0`、`frameOffset < frames` を満たすこと。途中で切れた
    イベントヘッダ・データは不正とする。
  - `32 + payloadLen <= MaxPacketSize` かつ `payloadLen <= MaxPayloadSize`
    （既定は 1200 / 1168 バイト）を満たすこと。イベント 1 件の最大データ長は
    `MaxPayloadSize - 4`（既定 1164 バイト）である。
  - `data` は MIDI 1.0 の生メッセージ列とし、先頭バイトはステータスバイト
    （`0x80`〜`0xFF`）、データバイトは `0x00`〜`0x7F` とする。SysEx は `0xF0` で
    始まり `0xF7` で終わる 2 バイト以上とする。それ以外の通常メッセージは
    ステータスバイトごとの標準長（`0x80`〜`0xBF` / `0xE0` / `0xF2` は 3 バイト、
    `0xC0` / `0xD0` / `0xF1` / `0xF3` は 2 バイト、`0xF6` / `0xF8`〜`0xFF` は
    1 バイト）に一致させ、未定義の `0xF4` / `0xF5` と単独の `0xF7` は拒否する。
    MIDI 2.0 や SysEx を含むメッセージの意味論は扱わない。
  - 1 パケットの上限を超える SysEx・イベントは分割（フラグメント化）せず、
    エンコード時はエラー、送信側では送信不可として統計に記録する。
  - 不正な `media` / `streamId` / 送信元 / `frames` / `payloadLen` / `frameOffset` /
    未知ストリーム / MTU 超過は破棄し、パニックや過大割り当てを起こさない。
- PWN-306 の `network/audio` 実装は `MIDIPacket` / `MIDIEvent` と
  `EncodeMIDI` / `AppendMIDI` / `DecodeMIDI` / `DecodeMIDIInto` を提供する。
  エンコードはイベントを入力順のままワイヤ形式へ書き出し、空パケット・
  イベントなし・上限超過イベントを `ErrInvalidPacket` で拒否する。
  `DecodeMIDIInto` は全ヘッダ・ペイロード・MIDI メッセージを検証してから
  呼び出し側のイベントスライスと Data バッファを再利用してコピーし、エラー時は
  出力先を変更しない。
- イベントは音声と同じ `samplePos` 軸を持ち、絶対サンプル位置は
  `samplePos + frameOffset` とする。MIDI パケットの `sequence` は送信した MIDI
  パケットごとに 1 ずつ進み、`samplePos` はそのパケットが覆うブロックの先頭を
  表す。イベントを含まないブロックでは空パケットを送らず、パケットを送らない
  （MIDI 出力イベントがないブロックでも無駄な空パケットを送らない）。
- プラグインホストは音声・MIDI で 1 つの処理ポンプとサンプル位置軸を共有する。
  音声ストリームが動作中ならそのブロック境界で処理し、MIDI のみの場合は MIDI
  ストリームの `framesPerPacket` で単調時計を進める。両方の `framesPerPacket` が
  異なる場合も、MIDI イベントを絶対サンプル位置で対応する処理ブロックへ割り付け、
  出力は各ストリームのパケット境界へまとめる。音声入力/出力が 0 チャネルの
  MIDI 専用プラグインでも、MIDI ストリーム開始時点からフレームクロックを進め、
  `ProcessFloat` を空の音声チャネルと MIDI イベントで呼び出す。音声ストリームだけが
  動作中で MIDI イベントがない場合は events を空にして処理する。
- 入力 MIDI イベントはストリームごとのバッファに `streamId` / `sequence` /
  `samplePos` / `frames` / `frameOffset` で検証して入れ、順序入れ替えを吸収して
  絶対サンプル位置順に処理ブロックへ渡す。重複・古いパケット・範囲外イベントは
  破棄して統計を更新する。欠落した MIDI パケットには合成イベントを入れず、
  欠落統計だけを更新する。
- 処理ブロックの MIDI 入力は `[]pluginhost.MIDIEvent` に変換し、`Frame` はブロック
  先頭からのオフセット（`0 <= Frame < frames`）にする。範囲外・順序外を安全に
  扱い、クラッシュしない。`ProcessFloat` / `ProcessDouble` の戻り値の出力 MIDI
  イベントは、対応する出力ブロックの `samplePos` と `frameOffset`（`Frame`）を
  持つ MIDI パケットへ変換し、出力イベントがある場合だけ送信する。
- 形式ごとの MIDI 変換は既存の `runtime/pluginhost` / `runtime/jack` の範囲を
  再利用する（VST2 は MIDI / SysEx、VST3 は MIDI 1.0 と `IMidiMapping` 済み CC、
  CLAP は raw MIDI / SysEx）。MIDI 2.0 と CLAP の note dialect 変換は行わない。
  変換できないイベントは破棄して統計・ログに記録し、致命的エラーにしない。
- 音声ストリームと MIDI ストリームは独立したストリームとして同時使用できる。
  音声なし・MIDI なしのプラグインでは該当するストリームを開かない。MIDI ポートを
  持たないプラグインへの MIDI 接続は `port_not_found` で拒否する。
- PWN-308 の `runtime/pwnet-plugin-host` 実装では、インスタンス単位の共有処理
  ポンプが音声ストリーム優先のブロック境界（MIDI のみなら MIDI ストリームの
  `framesPerPacket`）で `ProcessFloatWithMIDI` を呼び、MIDI 入力は固定容量の
  パケット再配置バッファに `streamId` / 送信元 / `sequence` / `samplePos` /
  `frames` を検証して入れ、絶対サンプル位置順のイベントへ変換する。重複・古い
  パケット/イベント・欠落シーケンス・キュー溢れは統計へ記録し、欠落には合成
  イベントを入れない。出力イベントは MIDI ストリームのパケット境界へまとめ、
  イベントがあるブロックだけを送信し、`sequence` は送信パケットごとに進める。
  出力は事前確保した固定容量キューと専用送信 goroutine を通し、溢れ時は最古の
  パケットを落とし、送信エラー時は統計を更新してポンプを継続する。停止・破棄時は
  未送信イベント/パケットを破棄して統計に記録する。形式別の変換制限
  （VST2 の MIDI / SysEx、VST3 の MIDI 1.0 と `IMidiMapping` 済み CC、CLAP の
  raw MIDI / SysEx）は開始ログの capability と終了統計で確認できる。

### スレッド規律・ctl・JACK ブリッジ

- プラグインのネイティブコードをロードするのはプラグインホストだけとする。
  `Hosted` の非オーディオ操作（読み込み・activate・パラメータ・rescan/restart・
  latency / tail・終了）は既存のメインスレッドディスパッチを通す。オーディオ / MIDI
  処理スレッドはメインスレッドを待たず、パラメータ変更通知・ログ・IPC 書き込みで
  ブロックしない。
- オーディオスレッドと制御・ネットワーク goroutine の間は、事前確保した固定容量の
  リング / キューで受け渡す。オーディオスレッド内で割り当て・ロック・ネットワーク
  待機・直接ログ出力を行わない。統計・警告は非オーディオ goroutine が集計して出力する。
- ctl の汎用ストリーム API は既存の疑似入出力（`PseudoOutput` / `-output` /
  ゴールデン）を壊さず、音声は入力不足時に無音パケットを送り、MIDI はイベントが
  ある場合だけパケットを送る。受信側は送信元・`streamId`・`sequence`・
  `samplePos`・`frameOffset`・`length` を検証し、順序外・重複・古いパケットを破棄して
  統計を持つ。停止・切断時は読み書き API が安全に失敗値を返す。
- PWN-309 の `network/ctl` は `StreamConfig.Media` で音声/MIDI を選び、音声と
  MIDI を同時に 1 ストリームずつ保持できる共有 UDP 受信ディスパッチャを備える。
  MIDI は `WriteMIDI([]MIDIEvent)` / `ReadMIDI([]MIDIEvent)` と
  `MIDIStreamStats()` を提供し、`MIDIEvent` は絶対 `SamplePos`・ブロック内
  `FrameOffset`・生 MIDI データを持つ。送信側は固定容量のサンプル位置順リングから
  `framesPerPacket` ブロックごとにイベントをまとめ、イベントがあるブロックだけを
  送信する。送信イベントは事前に MIDI データ・`FrameOffset`・ブロックのペイロード
  上限を検証し、範囲外や上限超過は `ErrMIDIEventOutOfRange` /
  `ErrMIDIPacketTooLarge`、不正データは `ErrInvalidMIDIEvents` としてエラーにする。
  受信側は固定容量のパケット再配置バッファとイベント出力リングを使い、順序入れ替え・
  重複・古いパケット・欠落・キュー溢れを統計へ記録する。`connection.remove` や
  `stream.close` で片方のメディアだけを停止でき、最後のストリームを閉じたときに
  共有 UDP ソケットと受信 goroutine を解放する。
- JACK ブリッジ（`cmd/pwnet-jack`）の process callback はリアルタイム安全にする。
  callback 内で割り当て・ロック・チャネル送信・ネットワーク待ち・ログ出力を行わず、
  事前確保した固定容量リングへコピーするだけにする。JACK バッファが
  `framesPerPacket` より大きい場合は複数パケットへ分割し、小さい場合はリングで
  結合する。出力リングが空のときは音声は無音を書き、MIDI はイベントを出さない。
  MIDI のみのプラグインでも process callback がクロックを進める。
- JACK のサンプルレートがセッションと異なる場合は起動を拒否し、サンプルレート変更
  callback では再サンプリングせずエラー終了または明示的停止とする。ポートは
  `audio_in_N` / `audio_out_N` / `midi_in` / `midi_out` を実ポートに応じて登録し、
  自動接続は行わない。latency / tail が取得できた場合は JACK の対応 API へ反映し、
  なければログまたは周期統計に含める。xrun・リングのアンダーラン/オーバーラン・
  ネットワーク損失はオーディオスレッド外で集計してログに出す。
- PWN-401 で `cmd/pwnet-jack` / `runtime/pwnet-jack` の CLI・設定・制御シーケンスを
  実装した。起動時は JACK クライアントを開いてサンプルレートを取得し、
  `session.create`（JACK のサンプルレート）→ `instance.create`（`-frames-per-packet`
  を含む）→ 実ポート/SampleRate/framesPerPacket/MTU 検証 → `-param` の
  `param.set` → 実ポートに応じた `audio_in_N` / `audio_out_N` / `midi_in` /
  `midi_out` 登録と activate → 音声と MIDI の `connection.create` の順に進む。
  `-format` 省略時はローカルで `format.Detect` できればその形式を使い、それ以外は
  デーモンのカタログ解決に委ねる。起動途中の失敗では作成済み接続の削除、
  `instance.destroy`、`session.close`、JACK ポート解除とクライアント close を
  ベストエフォートで行う。`SIGINT` / `SIGTERM`、JACK shutdown、制御接続断、
  `event.instance_lost` / `event.stream_state`（failed）を検知して安全に終了する。
  PWN-401 の JACK 実装は接続・ポート登録・activate までの薄いインターフェースと
  プレースホルダ callback であった。
- PWN-402 で `runtime/pwnet-jack` にリアルタイムな音声/MIDI ブリッジを追加した。
  JACK 依存はポート登録・コールバック・音声バッファ・MIDI バッファ読み書きを
  含む薄い `Jack` インターフェースに包み、実装は go-jack を使い、テストは偽 JACK
  で process callback を直接駆動する。process callback は割り当て・ロック・
  ネットワーク待ち・ログ出力を行わず、事前確保した固定容量リングへ音声フレームと
  MIDI イベントをコピーする。リングはスロット単位の原子的な状態で producer と
  consumer を分離し、容量溢れ時は古いデータを上書きして統計を更新する。JACK
  バッファが `framesPerPacket` より大きい場合は複数のスロットへ分割し、小さい
  場合は複数サイクル分をリングで結合する。出力音声リングが空のときは無音を書き、
  MIDI 出力がないサイクルはイベントを書かない。MIDI のみのプラグインでも process
  callback がフレームクロックを進める。
- ブリッジのネットワーク goroutine は固定容量リングと ctl の汎用音声/MIDI
  ストリーム API の間で `framesPerPacket` 単位の送受信を行い、ctl 側の送受信
  カーソル（`AudioSendSamplePos` / `MIDISendSamplePos`）に JACK のフレーム時計を
  合わせる。MIDI 入力は JACK サイクル内のフレーム位置をストリームの絶対
  `samplePos` へ変換し、受信した MIDI イベントは同じ軸から JACK サイクルの
  `frameOffset` へ逆変換して `midi_out` に書く。音声と MIDI の両ストリームがある
  場合は、起動時に音声入力リングへリード分の無音を入れて音声フレームと MIDI の
  `samplePos` の時間関係を揃える。SysEx を含むペイロード上限超過イベントは送信
  せず警告と統計に記録する。JACK のサンプルレート変更コールバックは再サンプリング
  せずエラーとしてクライアントを終了させ、buffer-size 変更は受け入れて
  リング・処理ブロックの分割結合を継続する。xrun・リングのオーバーラン/アンダー
  ラン・ネットワーク損失・latency / tail はオーディオスレッド外の周期ログと終了
  ログで確認できる。終了時はブリッジのネットワーク goroutine を停止してから
  JACK クライアントを deactivate し、ポート登録解除と close を行うため、
  process callback が解放済みポートへ触れない。
- PWN-403 で検証用パラメータ操作を追加した。`pwnet-jack` は
  `instance.create` と実ポート検証の後、ストリーム開始前に必ず `param.list` を取得し、
  `info` で件数、`debug` で各パラメータの index / parameterId / 名前 / 短縮名 /
  モジュール / 単位 / 正規化値 / 表示値 / 既定値 / ステップ数 / 自動化可否 /
  読み取り専用をログへ出す。続いて `-param` の `param.set` を指定順に適用し、
  失敗（未知 ID、読み取り専用、範囲外など）は起動エラーとしてクリーンアップする。
  パラメータ設定は音声・MIDI ストリームの開始前（処理ポンプ開始前）に反映される。
  実行中の `event.param_changed` は `parameter changed: index=... id=... value=...
  display=...` を `info` でログへ出し、`display` がイベントに無い場合は
  `param.get` または既知の一覧値で補う。最後に既知の正規化値と同じ値のイベントは
  抑止せず `duplicate=true` を付けて明示する。`pwnetctl` は固定 CLAP 選択を廃止し、
  `-format` / ローカル検出 / カタログ解決と `-plugin-id` を任意プラグインに使える。
  `-list-params` は `param.list` の結果を JSON 配列で標準出力へ出し、`-param` は
  `connection.create` より前に適用する。`event.param_changed` は既定では出力せず、
  `-log-param-changes` を指定した場合だけ `-duration` 中の監視で stderr に出力する。
  既存の疑似入出力・`-output` ゴールデンはフラグ未指定時の同じ制御シーケンスと空の
  stderr を維持する。
- PWN-404 で `pwnet-jack` の自動結合テストと手動 runbook を追加した。
  `network/loopback/pwn404_test.go` は実 JACK サーバを使わず、偽 JACK と実
  `pwnet-daemon` / `pwnet-agent` / `pwnet-plugin-host` を loopback ハーネスで起動し、
  VST2 / VST3 / CLAP の各フィクスチャに対して JACK process callback を定期実行する。
  `-param` 設定が音声出力へ反映されること、音声と MIDI が往復すること、終了後に
  JACK ポート・プラグインホスト・UDP ポートが解放されプロセスが残留しないことを
  確認する。`docs/network/runbook.md` には `pwnet-jack` のビルド、デーモン /
  エージェント / `pwnet-jack` の起動例、`jack_lsp` / `jack_connect` による非自動接続の
  音声・MIDI ポート確認、VST2 / VST3 / CLAP と非対称・無入力・MIDI 専用の例、
  MIDI 1.0 / SysEx の制限、サンプルレート不一致、終了後の残留確認、`pwnetctl`
  疑似入出力との使い分けを記載した。
- PWN-405 で `README.md` / `docs/network/features.md` / `docs/network/spec.md` /
  `docs/network/runbook.md` を実装に合わせて更新し、`default.nix` の
  `subPackages` に `cmd/pwnet-jack` を追加した。任意プラグイン実行、パラメータ、
  連続音声ストリーム、MIDI ストリーム、`pwnet-jack` を実装済み、Wine / Windows /
  macOS、MIDI 2.0、CLAP note dialect 変換、state、複数インスタンス、グラフ、
  フェデレーション、IPC 共有を未実装または非スコープとして明記した。既存の
  `plugwith` / `plugwith-jack-client` / VST2・VST3 ラッパー / `pwnetctl` のビルドと
  テストに回帰がないことを確認し、`cmd/pwnet-jack` ビルド、全テスト、`-short`
  テスト、`go vet` の結果を PWN-405 の作業ログに記録した。

### 既存 PoC と runbook の互換性

- 既存の PoC クライアント・テストとの後方互換を維持する。`PluginSelection` の
  `format` 明示（CLAP `gain` の `format: clap` + `path`）、`ConnectionCreate` /
  `StreamOpen` の `media` 省略（音声扱い）、対称 `channels`（2）、`sampleRate`
  48000、`framesPerPacket` 128 は引き続き有効とする。既存の `network/fixture` の
  `ramp-pair-v1` 入力と `testdata/gain_golden.json` は変更しない。
- PWN-102 でプラグインホストから gain フィクスチャ固有の初期設定（Gain ID `1` を
  `-6 dB` にする処理）を除去した。この runbook の既存 CLAP `gain` 手順で
  ゴールデン出力を再現するには、ストリーム開始前に `pwnetctl -param id:1=0.35`
  で Gain パラメータ（`parameterId = id:1`、正規化値 `0.35`、表示 `-6 dB` 相当）を
  明示的に設定する。loopback / ゴールデンテストも同じ明示設定で期待値を検証し、
  PWN-405 で runbook のコマンド例と出力期待値を実装に合わせて最終更新済みである。
- `pwnetctl` の既存フラグ・疑似入出力シーケンス・終了コードと、
  `pwnet-jack` の新しい任意プラグイン経路を混同しない。新機能は既存フラグを
  壊さず追加し、旧クライアントが送る PoC メッセージを拒否しない。

## 状態と遷移

### セッション（PoC で決定）

| 状態 | 意味 | 遷移条件 | 次状態 |
| --- | --- | --- | --- |
| `configuring` | セッションが作成され、インスタンスやストリームを準備している | 開始要求が成功したとき | `running` |
| `configuring` | 同上 | 開始要求が失敗したとき、または開始前に終了要求を受けたとき | `failed` / `stopped` |
| `running` | 音声ストリームが動作している | 正常に停止・終了したとき | `stopped` |
| `running` | 同上 | 回復不能なエラーが発生したとき | `failed` |
| `failed` | 異常終了した | クリーンアップが完了したとき | `stopped` |
| `stopped` | 終了済み（終端状態） | — | — |

### インスタンス・ストリーム（PoC で決定）

| 対象 | 状態 | 意味 | 遷移条件 | 次状態 |
| --- | --- | --- | --- | --- |
| インスタンス | `created` | プラグインホスト上に生成された | 開始要求を受けたとき | `started` |
| インスタンス | `started` | 音声処理可能な状態 | 停止・破棄されたとき | `stopped` |
| インスタンス | `started` | 同上 | クラッシュ・ロード失敗などが発生したとき | `failed` → `stopped` |
| ストリーム | `created` | ID と設定が割り当てられた | 送受信準備が完了し開始要求を受けたとき | `started` |
| ストリーム | `started` | UDP パケットを送受信している | 停止・終了要求を受けたとき | `stopped` |
| ストリーム | `created` / `started` | 準備または通信中 | エラーが発生したとき | `failed` → `stopped` |

PoC 後の実行環境（Wine prefix、複数デーモン、IPC 共有グループ）の状態遷移は
未確定とする（第 15 節「未確定事項」参照）。

## 受け入れ条件

### PoC（決定）

- デーモン、エージェント、プラグインホスト、コントロールクライアントの 4 プロセスが
  別プロセスとして起動し、開発者が CLI からセッションを作成してプラグインを
  読み込ませると、プラグインホスト上で CLAP `gain` フィクスチャのインスタンスが
  生成される。
- コントロールクライアントから接続作成とストリーム開始を要求すると、コントロールクライアントと
  プラグインホストの間で UDP 音声ストリームが開始される。
- コントロールクライアントの疑似入力に既知の波形を流すと、コントロールクライアントの疑似出力に
  CLAP `gain` フィクスチャの期待変換結果が、テスト対象区間のフレーム数・
  チャンネル数・順序を保って現れ、期待値と一致する。
- 上記の音声往復テストが、同一マシン内の loopback UDP を使った自動テストとして
  実行できる。実 LAN の 2 マシン間確認は任意の手動確認とし、自動テストの合否
  条件には含めない。
- セッション終了またはコントロールクライアント終了のあと、プラグインホストプロセス・UDP ソケット・
  セッション関連リソースが残らず、プロセスが正常終了する。
- プラグインのロード失敗またはプラグインホストのクラッシュが発生したとき、コントロールクライアントへ
  エラーまたは通知が返り、残ったプロセスとリソースが後始末される。
- 不正な制御メッセージまたは制御タイムアウトが発生したとき、エラーが返り、
  プロセスは落ちない。
- 連続 60 秒間のパケット欠落ゼロ、実時間レイテンシのしきい値、JACK からの
  音声入出力は PoC の合否条件に含めない。

### PoC 後（未確定）

- Wine prefix、複数デーモン、ネイティブ Windows / macOS、IPC 共有グループ、
  MIDI、パラメータ、state、JACK ブリッジ、複数ストリーム・ホスト間接続の
  受け入れ条件は未確定である。各フェーズの着手前に確定する必要がある。

## 例外と失敗時の扱い

### PoC（決定）

| 状況 | 期待される振る舞い | 通知先 |
| --- | --- | --- |
| プラグインのロード失敗 | プラグインホストはエラーを返して制御ループを継続し、起動済みのプラグインホストを終了するのはエージェント（NET-010）。インスタンス作成はエラーとしてコントロールクライアントへ返す | デーモン経由でコントロールクライアント、エージェントのログ |
| プラグインホストの起動失敗 | インスタンス作成をエラーとして返し、残ったプロセスを後始末する | デーモン経由でコントロールクライアント、エージェントのログ |
| プラグインホストのクラッシュ | エージェントが終了を検知し、依存するセッション・ストリームを失敗させる。プラグインホストを自動再起動しない | デーモン経由でコントロールクライアント、エージェントのログ |
| セッション終了・コントロールクライアント終了 | ストリームを閉じ、インスタンスを破棄し、プラグインホストを終了する。ソケットとプロセスを残さない | エージェント、デーモンのログ |
| 不正な制御メッセージ | エラー応答を返す。プロセスは落とさず、可能なら接続を維持する | 要求元、該当ノードのログ |
| 制御操作のタイムアウト | タイムアウトエラーを返す。プロセスは落とさない。結果不明のリソースはセッション終了時に破棄する | 要求元、該当ノードのログ |
| ハングしたプラグインホストのタイムアウト強制終了 | NET-010 で実装済み。起動待ち・ローカル IPC 要求・停止のタイムアウト超過時にプラグインホストを強制終了し、インスタンス・ストリームを破棄してエラー／通知を返す（NET-010 節参照） | 要求元、デーモン（エージェントのログ） |
| UDP パケットの損失・順序入れ替え | PWN-001 で確定: 不正・古い・重複パケットは破棄し、欠落は無音（音声）またはイベントなし（MIDI）で補完、順序入れ替えは固定容量バッファで吸収して統計を更新する（「任意プラグイン実行・パラメータ・音声/MIDI ストリーム仕様（PWN-001 で確定）」参照） | 要求元、エージェント、プラグインホストのログ・統計 |

### PoC 後（仮定・未確定）

- Wine / Windows / macOS のプラグインホスト障害、IPC 共有グループの障害、デーモン間
  ピアの切断、クロスプラットフォームの UDP 到達不能などの扱いは、
  `docs/network/draft.md` に試案があるが、正式な決定は未確定である。

## 未確定事項

制御プレーンの共通エンベロープ・メッセージ型・検証規則は NET-001 で確定済み
であり、下表の未確定事項には含まれない（「制御プレーン PoC メッセージ仕様」
参照）。制御プレーンの WebSocket ライブラリと接続・トランスポート仕様は
NET-002 で確定済みであり、同じく下表には含まれない（「制御プレーン
WebSocket トランスポート」参照）。UDP 音声パケットのデフォルトパラメータと
コーデック仕様は NET-003 で確定済みであり、`Config` で差し替え可能なため
下表には含まれない（「UDP 音声パケット仕様」参照）。4 プロセスの設定型・
CLI 引数解析・既定値・検証は NET-004 で確定済みであり、下表には含まれない
（「PoC 設定と CLI 引数」参照）。CLAP `gain` フィクスチャのビルド・入力波形・
初期パラメータ・期待出力と比較方法は NET-005 で確定済みであり、下表には
含まれない（「CLAP `gain` フィクスチャと期待出力」参照）。プラグインホストのローカル
制御 IPC のフレーミング・メッセージ型・ライフサイクルは NET-006 で確定済みで
あり、下表には含まれない（「プラグインホストプロセスとローカル制御 IPC」参照）。
プラグインホストのプラグイン読み込み境界（`runtime/pluginhost.Hosted`）と音声処理・
インスタンスライフサイクルは NET-007 で確定済みであり、下表には含まれない
（「プラグインホストでの CLAP プラグイン読み込みと音声処理」参照）。プラグインホストの
UDP ソケット・エンドポイント報告・音声ストリーム制御とパケット処理は
NET-008 で確定済みであり、下表には含まれない（「プラグインホストの UDP 音声ストリーム」
参照）。エージェントの WebSocket 登録・カタログ公開・ハートビートと切断時の
後始末は NET-009 で確定済みであり、下表には含まれない（「エージェントの
WebSocket 登録とカタログ公開」参照）。エージェントのプラグインホスト起動・監視・ローカル
IPC 中継とハング時のタイムアウト強制終了は NET-010 で確定済みであり、下表には
含まれない（「エージェントのプラグインホスト起動・監視とローカル IPC 中継」参照）。
デーモンの WebSocket サーバ・ノード登録・死活監視・ノード送信は NET-011 で
確定済みであり、下表には含まれない（「デーモンの WebSocket サーバとノード登録」参照）。
デーモンのセッション・インスタンス管理とエージェントへの中継は NET-012 で
確定済みであり、下表には含まれない（「デーモンのセッションとインスタンス管理」参照）。
デーモンの接続・ストリーム管理、ストリーム ID 割り当て、両端の
`stream.open` / `stream.start` / `stream.close` 制御とロールバックは NET-013 で
確定済みであり、下表には含まれない（「デーモンの接続とストリーム管理」参照）。
コントロールクライアント CLI の制御シーケンス、設定フラグ、エラー終了・クリーンアップ、
接続/ストリーム要求ハンドラは NET-014 で確定済みであり、下表には含まれない
（「コントロールクライアント CLI の制御シーケンス」参照）。コントロールクライアントの固定疑似入力、
UDP 音声送受信、受信検証、疑似出力取得、停止時のソケット・goroutine 解放は
NET-015 で確定済みであり、下表には含まれない（「コントロールクライアントの疑似入出力と
UDP 音声送受信」参照）。PoC loopback 結合テストのプロセスハーネス・検証項目と
コントロールクライアントの疑似出力ファイル出力は NET-016 で確定済みであり、下表には
含まれない（「PoC loopback 結合テスト」参照）。異常系・終了処理の結合テスト
（ロード失敗、プラグインホストクラッシュ、不正制御、制御タイムアウト、ハング時の
強制終了、残留確認）と PoC で UDP パケット損失・順序入れ替えを扱わない判断は
NET-017 で確定済みであり、下表には含まれない（「異常系・終了処理の結合テスト」
参照）。PoC 実行手順・既知の制限・任意の LAN 手動確認手順と結果記録方法は
NET-018 で確定済みであり、下表には含まれない（「PoC 実行手順と LAN 手動確認」
参照）。任意プラグイン選択・インスタンスメタデータ・パラメータ API・非対称
音声ストリーム・MIDI ストリーム・パラメータ変更通知・JACK ブリッジの前提は
PWN-001 で確定済みであり、下表には含まれない（「任意プラグイン実行・パラメータ・
音声/MIDI ストリーム仕様（PWN-001 で確定）」参照）。

| 論点 | 決定者 | 期限 | 決まらない場合の影響 |
| --- | --- | --- | --- |
| UDP ソケットの所有方式（プラグインホストごと / ノード共有 / ストリームごと） | plugwith 開発者 | 複数ストリーム・複数インスタンス実装前 | エンドポイントの交換方法とファイアウォール要件が決まらない |
| 制御プレーンの state 転送方式（JSON base64 / binary frame chunk） | plugwith 開発者 | state 機能実装前 | 大きな state の上限と転送手順が決まらない |
| Wine prefix の選択方法とアーキテクチャ対応 | plugwith 開発者 | Wine フェーズ実装前 | Windows 版プラグインホストをどの環境へ配置するか決まらない |
| Wine プラグインホストの粒度と IPC 共有（prefix 単位 / インスタンス単位、`shared-process` / `shared-ipc-domain`） | plugwith 開発者 | Wine / IPC 共有フェーズ実装前 | プラグイン間 IPC が必要な Windows プラグインを扱えない |
| IPC 共有グループの構成（セッション内同一ノード限定、ポリシー決定元、グループ内音声エッジ） | plugwith 開発者 | IPC 共有グループ実装前 | IPC 共有の対象と配置制約が実装者ごとにぶれる |
| Windows / macOS プラグインホストのビルド方式とプラットフォーム別ローダ・バンドル対応 | plugwith 開発者 | ネイティブ Windows / macOS フェーズ実装前 | クロスプラットフォームのプラグインホストをビルド・ロードできない |
| 複数デーモンの構成（静的メッシュ、入口デーモン、セッション・インスタンスの所有権） | plugwith 開発者 | 複数デーモンフェーズ実装前 | クロスデーモンのカタログ統合・セッション・ストリーム配布が決まらない |
| クロスプラットフォームの UDP 到達性（直接 UDP のみ / 中継 / サイト間 VPN 前提） | plugwith 開発者 | クロスプラットフォームセッション実装前 | UDP 到達不能時の扱いとデーモンの役割が決まらない |
| クロックドリフト・ジッタ対策（フレーム挿入・間引き / 適応リサンプラ / 割り切り） | plugwith 開発者 | 長期セッション・LAN 品質フェーズ前 | 長時間動作時の音質・安定性の基準が決まらない |
| デーモンの永続化と障害復旧（メモリのみ + fail-closed / 永続化 + 再接続復元） | plugwith 開発者 | 運用検討・PoC 後設計まで | デーモン再起動時のセッション消失と復旧手順が決まらない |
| コントロールクライアント CLI の PoC 後 v1 スコープ（単一プラグイン + JACK ブリッジ / セッションファイルでグラフ全体を記述） | plugwith 開発者 | PoC 後のコントロールクライアント v1 実装前 | コントロールクライアント CLI のコマンド体系とグラフ記述方法が決まらない |
| リモート GUI の扱い（制御メッセージ転送 / エージェントの画面転送 / 対象外） | plugwith 開発者 | 必要になった時点 | GUI 転送の設計が決まらない。音声経路と独立のため PoC には影響しない |
| PoC 以降の各フェーズの受け入れ条件 | plugwith 開発者 | 各フェーズ着手前 | 各フェーズの完了判定ができない |

未確定事項の決定者はすべて plugwith 開発者（または実装担当者）とする。
PoC の未確定事項のうち UDP パケットの損失・順序入れ替え時の扱いは PWN-001 で
確定済みであり、`docs/network/PoC.md` の PoC 記述は当時の状態として残す。
