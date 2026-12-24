# plugwith ネットワーク機能ドメイン仕様

- ステータス: ドラフト（PoC の範囲は決定済み。PoC 以降は要望・仮定・未確定を含む）
- 参照リビジョン: `5fe1954`
- 関連文書: `docs/network/draft.md`（試案）、`docs/network/0000-poc.md`（PoC ドメイン仕様）

本仕様は、plugwith のネットワーク対応について現時点で合意または仮置きした
ドメイン仕様をまとめる。プロトコルの詳細、設計の比較、将来案の詳細は
`docs/network/draft.md` を参照する。

## 目的と主体

### 決定済み（PoC）

- **主体**: plugwith の開発者。
- **検証したいこと**: Linux ネイティブ環境で、中央ノードを経由したプラグインの
  読み込み・制御と、UDP による音声の往復が成立するかを検証する。
- **利用方法**: 開発者が CLI と自動テストで確認する。利用者向けの UX や GUI は
  作らない。
- **この仕様がないと困ること**: ネットワーク対応の制御手順・UDP 音声経路・
  プロセス分離の実現可能性を、Wine 対応や複数中央ノード対応へ進む前に
  確認できない。

### 要望（PoC 後）

- PoC の後は、Linux 上で Wine prefix を選んで Windows 版プラグインを
  読み込む経路を優先的に実現する。
- 最終的に Linux / Windows / macOS のプラグインを扱えるようにする。
- 複数の中央ノードを連携させ、クライアントからは 1 つのネットワークとして
  統一的に扱えるようにする。例えば Linux のクライアントが、Wine 上の
  Windows プラグインと macOS 上のプラグインを同時に読み込み、接続できる。
- 特定のプラグインがプラグイン同士の IPC 空間を共有する必要がある場合に
  対応できるようにする。

## 用語集

| 用語 | 定義 | 分類 |
| --- | --- | --- |
| 中央ノード | WebSocket を待ち受け、ノード登録、セッション・インスタンス・接続・ストリームの管理とコマンドの中継を行う制御プロセス。音声データは中継しない | 決定 |
| 実行ノード | 実行ノードのスーパーバイザプロセス。プラグインカタログを管理し、ワーカーの起動・監視・終了を行う | 決定 |
| ワーカー | 実行ノードが起動する別プロセス。1 つのプラグインインスタンスを読み込み、音声処理と UDP 送受信を行う。IPC 共有グループでは複数インスタンスをホストすることがある | 決定 |
| クライアント | CLI プロセス。中央ノードへプラグイン読み込みと接続を要求し、疑似入出力で音声を送受信する | 決定 |
| インスタンス | ワーカー上で生成された 1 つのプラグインインスタンス | 決定 |
| ストリーム | 1 つの接続に対応する片方向の UDP 通信 | 決定 |
| セッション | インスタンスとストリームの集合およびそのライフサイクルを管理する単位 | 決定 |
| 疑似入出力 | JACK や実音声デバイスを使わず、既知のテスト信号・ファイル・メモリ上のデータでクライアントの音声入力と出力を模擬する仕組み | 決定 |
| CLAP gain フィクスチャ | `lib/clap/testdata/gain.c` の既存テスト用 CLAP プラグイン | 決定 |
| 実行環境 | ワーカーを動かす環境。Linux ネイティブ、Wine prefix、Windows ネイティブ、macOS ネイティブなど | 仮定 |
| 中央ノード連携（フェデレーション） | 複数の中央ノードが相互に接続し、ノード・カタログ・セッション操作を統一ビューで扱う仕組み | 仮定 |
| IPC 共有グループ | プラグイン同士が同一プロセス内のグローバル、共有メモリ、名前付きオブジェクトなどの IPC 空間を共有する必要があるインスタンス群 | 仮定 |

## スコープ

### 対象

#### PoC（決定）

- Linux ネイティブ環境のみを対象とする。
- 4 プロセス構成とする。
  - 中央ノード
  - 実行ノードのスーパーバイザ
  - ワーカー（プラグインを読み込む別プロセス）
  - クライアント
- PoC の最小構成として、1 つのプラグインインスタンスと 1 本の音声ストリームを
  扱う。
- 最初に通すプラグインは CLAP の既存 `gain` フィクスチャ 1 つのみとする。
- クライアントは JACK を使わず、疑似入出力で音声を送受信する。
- 制御は WebSocket、音声は UDP で送る。
- 自動テストは同一マシン内の loopback UDP で行う。実 LAN の 2 マシン間確認は
  任意の手動確認とする。

#### PoC 後（要望・仮定）

- Wine prefix 上の Windows プラグインの実行（PoC 後の優先課題）。
- 複数中央ノードの連携と、Linux クライアントからのクロスプラットフォーム
  プラグイン利用。
- ネイティブ Windows / macOS ワーカー。
- プラグイン間 IPC 共有グループ。
- MIDI ストリーム、パラメータ、state、JACK ブリッジ、複数ストリーム・
  複数インスタンス・ホスト間接続。
- 上記の詳細な設計は `docs/network/draft.md` の試案に従う（未確定を含む）。

### 非目標

#### PoC（決定）

- **Wine、Windows / macOS ワーカー**: PoC 後の優先課題であり、今回は Linux
  ネイティブの最小経路を検証するため。
- **複数中央ノードのフェデレーション**: 単一中央ノードで制御と UDP 経路の
  成立を確認してから扱うため。
- **IPC 共有グループ**: 最初は 1 インスタンス 1 ワーカーの分離を前提とするため。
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
- 中央ノードによる音声中継・フェイルオーバー、状態レプリケーション・
  合意形成・自動フェイルオーバー。
- プラグインの自動配布、自動更新、オフラインレンダリング。
- Windows / macOS 上でのローカル音声バックエンド（CoreAudio / WASAPI /
  ASIO など）の実装。

## 入出力

| 種別 | 内容 | 由来 / 行き先 | 境界の外側か |
| --- | --- | --- | --- |
| 制御要求・応答（PoC） | WebSocket 上の JSON メッセージ（接続登録、セッション作成、プラグイン読み込み、接続作成、ストリーム制御、終了） | クライアント / 実行ノード ↔ 中央ノード | いいえ |
| ローカル制御 IPC（PoC） | ワーカーの起動、プラグイン読み込み、インスタンス破棄、ストリーム設定の指示 | 実行ノード → ワーカー | いいえ |
| 音声データ（PoC） | 1 本のストリームの音声フレームを載せた UDP パケット | クライアント ↔ ワーカー | いいえ |
| テスト用疑似入力（PoC） | 既知の波形・テスト信号 | テストハーネス → クライアント | いいえ |
| テスト用疑似出力（PoC） | 受信した音声フレーム | クライアント → テストハーネス | いいえ |
| プラグイン音声（PoC） | ストリームから受け取った音声をプラグインへ渡し、処理結果をストリームへ返す | ワーカー内の CLAP gain フィクスチャ | いいえ |
| 実行ノード設定（PoC） | 使用するプラグインフィクスチャのパス、待ち受けポートなど | 運用者 → 実行ノード | はい |
| ログ・エラー出力（PoC） | 制御エラー、プロセス終了、試験結果 | 各プロセス → 開発者・テストハーネス | はい |
| 中央ノード間制御（PoC 後） | ピア接続、カタログ同期、クロス中央ノードの要求転送 | 中央ノード ↔ 中央ノード | いいえ |
| 将来の制御・データ（PoC 後） | パラメータ、state、MIDI、複数ストリームの設定とデータ | クライアント / 実行ノード / ワーカー間 | いいえ |

## 制御プレーン PoC メッセージ仕様（NET-001 で確定）

制御プレーンの JSON メッセージ型と検証規則は `network/proto` に実装し、
中央ノード・実行ノード・クライアントで共有する。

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

`hello` の要求は `role`（`client` / `exec`）、任意の能力・UDP エンドポイント・
カタログを持つ。`welcome` の結果は `nodeId` を必須とする。`session.create` は
正の `sampleRate` を必須とする。`instance.create` は `plugin`（`format` と
`id` または `path`）を必須とする。`connection.create` は `source` /
`destination` のエンドポイント参照を必須とする。`stream.open` は正の
`streamId`、`media`（`audio` / `midi`）、`sampleRate`、`framesPerPacket` と、
音声ストリームでは正の `channels` を必須とする。`stream.start` と
`stream.close` は正の `streamId` を必須とする。イベントは対象の
`instanceId` / `streamId` と、必要に応じて状態・エラーを持つ。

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
  `state_too_large`、`permission_denied`）を使う。

## 制御プレーン WebSocket トランスポート（NET-002 で確定）

制御プレーンの WebSocket 接続、JSON text frame の送受信、要求応答の
対応付け、タイムアウト、イベント受信は `network/transport` に実装し、
中央ノード・実行ノード・クライアントで共有する。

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
  クロスオリジンを許可する設定は明示時のみ有効にする。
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
- サーバもクライアントも、相手から送られた要求をハンドラで処理できる。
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

PoC のデータプレーンでクライアントとワーカーが共有する UDP 音声パケットは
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
| 5 | 1 | `media` | `1` = audio、`2` = midi（PoC では予約。音声コーデックは `1` のみ受理） |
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
- `media = 2`（MIDI）のヘッダは形式として予約するが、PoC の音声デコードは
  受理しない。

## PoC 設定と CLI 引数（NET-004 で確定）

中央ノード、実行ノードのスーパーバイザ、ワーカー、クライアントの 4 プロセス
設定型、既定値、検証、CLI 引数解析は `network/config` に実装し、各
実行ファイルで共有する。PoC の設定方法は JSON 設定ファイルではなく CLI
フラグのみとする（Go 標準の `flag.FlagSet` を使い、`-flag value` と
`-flag=value` を受け付ける）。`ParseCentral` / `ParseExec` / `ParseWorker` /
`ParseClient` が既定値へフラグを適用し、検証を通った設定だけを返す。

- `-h` / `--help` は `flag.ErrHelp` を返す（終了コードは呼び出し側で扱う）。
- 未知のフラグや数値として不正なフラグ値は `flag.FlagSet` のエラーになる。
- 位置引数が残る場合は `ErrUnexpectedArgs` を返す。
- 解析・検証に失敗した場合はゼロ値の設定とエラーを返し、プロセス起動前に
  失敗させる。

### 設定型と既定値

| 型 | フィールド | 既定値 | 必須・備考 |
| --- | --- | --- | --- |
| `AudioConfig` | `SampleRate` / `Channels` / `FramesPerPacket`、任意で `MaxPacketSize` / `Version` / `Magic` | `48000` Hz / `2` ch / `128` frames、任意項目のゼロ値は `network/audio` の既定値（`1200` bytes / `1` / `PWDP`） | 全プロセス共通。`Config` の差し替え値を CLI から渡せる |
| `UDPConfig` | `BindHost` / `PortMin` / `PortMax` | `127.0.0.1` / ワーカー `20000`–`20099`（クライアントは `20100`–`20199`） | 待ち受けホストと包含ポート範囲 |
| `CentralConfig` | `ListenAddr`, `Audio` | `127.0.0.1:7070`, 上記音声既定値 | `ListenAddr` は WebSocket 待ち受けアドレス |
| `ExecConfig` | `CentralURL`, `NodeID`, `WorkerPath`, `PluginPaths`, `UDP`, `Audio` | `ws://127.0.0.1:7070/v1/control`, `exec-1`, `plugwith-net-worker`, なし, ワーカー UDP 範囲, 音声既定値 | `PluginPaths` は 1 つ以上必須 |
| `WorkerConfig` | `PluginPath`, `UDP`, `Audio`, `MaxFrameBytes` | なし, ワーカー UDP 範囲, 音声既定値, `0`（ワーカー既定の 64 KiB） | `PluginPath` は必須。`MaxFrameBytes` は正の値をローカル IPC 上限として使う |
| `ClientConfig` | `CentralURL`, `NodeID`, `UDP`, `Audio`、任意で `PluginPath` / `PluginID` / `TargetNodeID` / `Duration`（NET-014 で追加） | 上記 URL, `client-1`, クライアント UDP 範囲, 音声既定値, 空 / 空 / 空 / `0` | `PluginPath` / `PluginID` の少なくとも一方はクライアント実行時の制御シーケンスで必須 |

中央ノードの設定が受け付ける制御 WebSocket パスは既定の `/v1/control` に
固定する（トランスポート自体は `ServerOptions.Path` で差し替え可能）。
ワーカーとクライアントの UDP 既定範囲は loopback の自動テストで衝突しない
よう分ける。
`DefaultAudioConfig` / `DefaultWorkerUDPConfig` / `DefaultClientUDPConfig` と
各プロセスの `Default*Config` が既定値を提供する。`DefaultExecConfig` は
プラグイン許可パスが空、`DefaultWorkerConfig` はプラグイン指定が空なので、
そのままでは `ErrMissingField` で無効になる。

### CLI フラグ

| プロセス | フラグ |
| --- | --- |
| 中央ノード | `-listen`, 音声フラグ |
| 実行ノード | `-central-url`, `-node-id`, `-worker`, `-plugin`（複数回指定可）, `-udp-host`, `-udp-port-min`, `-udp-port-max`, 音声フラグ |
| ワーカー | `-plugin`, `-max-frame-bytes`, `-udp-host`, `-udp-port-min`, `-udp-port-max`, 音声フラグ |
| クライアント | `-central-url`, `-node-id`, `-plugin`, `-plugin-id`, `-target-node-id`, `-duration`, `-udp-host`, `-udp-port-min`, `-udp-port-max`, 音声フラグ |

音声フラグは `-sample-rate` / `-channels` / `-frames-per-packet` と、
任意の `-max-packet-size` / `-packet-version` / `-magic`。任意の 3 フラグは
`0` または空文字で `network/audio` の既定値を使う。`-max-frame-bytes` は
ワーカーのローカル IPC フレーム上限（`0` で `DefaultMaxFrameBytes`）を指定する。
各フラグの既定値は上表のとおり。`-plugin` は実行ノードでは許可プラグイン
パスの列挙（指定順を保持）、ワーカーでは読み込む 1 プラグインのパスを表す。
PoC のクライアントは NET-004 時点では接続先・ノード ID・UDP・音声設定のみを
設定型で扱い、プラグイン選択は NET-014 の制御操作で扱う。NET-014 でクライアント
制御用の任意フラグ `-plugin` / `-plugin-id` / `-target-node-id` / `-duration` を
追加した（`-duration` はストリーム開始から停止までの待ち時間、既定 `0`）。
`-plugin` / `-plugin-id` はクライアント実行時に少なくとも一方が必要で、PoC の
プラグイン形式は CLAP 固定とする。

### 検証とエラー

- 待ち受けアドレスは `host:port` 形式で、ホストが空でなく、数値ポートが
  `1`–`65535`、ホストが解決可能（`net.ResolveTCPAddr`）であること。IPv6 は
  `[::1]:7070` のようにブラケット表記する。
- `CentralURL` は `ws` / `wss`、ホストと明示的な数値ポート `1`–`65535`、
  パスが `/v1/control` と完全一致し、解決可能で、ユーザー情報・クエリ・
  フラグメントを持たないこと。
- `UDPConfig` はバインドホストが空でなく解決可能（IPv6 はブラケットなしの
  ホスト値）、`PortMin` / `PortMax` が `1`–`65535` で `PortMin <= PortMax`
  であること。範囲は単一ポート（min == max）も許可する。
- `AudioConfig` は `network/audio` のデフォルトコーデック制約（正の
  サンプルレート・チャンネル数・フレーム数、ペイロードが `MaxPayloadSize`
  以下）を満たすこと。任意の `MaxPacketSize` / `Version` / `Magic` を
  指定した場合は、その値で検証した `network/audio.Config` の制約に従う。
- 必須文字列（`NodeID`, `WorkerPath`, `PluginPaths` の各要素、`PluginPath`）は
  空白のみを不可とし、パスは NUL、ID は NUL・改行を含まないこと。
  プラグイン・ワーカーのパスがファイルシステム上に実在するかは設定検証では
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

## ワーカープロセスとローカル制御 IPC（NET-006 で確定）

ワーカーの実行ファイル `cmd/plugwith-net-worker`（実行名の既定は
`plugwith-net-worker`）のプロセスアプリケーション（`Main` / `Run`、
起動・終了ライフサイクル）は `runtime/network-worker`（Go パッケージ名
`networkworker`）に、ローカル制御 IPC のフレーミング・メッセージ型・
スーパーバイザ側のプロセス管理は `network/worker` に実装する。
`cmd/plugwith-net-worker` は `cmd/plugwith` と同様に `Main(os.Args[1:])`
を呼び出して終了コードを返す。NET-006 では設定検証・起動完了通知・制御
コマンド処理・終了処理の土台を実装し、NET-007 でローカル IPC の
`instance.create` / `instance.destroy` とプラグインの読み込み・音声処理を、
NET-008 でワーカーの UDP 音声ストリームと `stream.open` / `stream.start` /
`stream.close` を追加した。

### フレーミングとエンベロープ

- 実行ノードのスーパーバイザとワーカーは、ワーカーの stdin / stdout パイプ上で
  UTF-8 JSON の 1 行 1 フレームをやり取りする（LF 終端、LF 直前の CR は受理して
  取り除く）。stderr はログ・起動エラー用で IPC には使わない。
- 1 フレームの上限は既定 64 KiB（`worker.DefaultMaxFrameBytes`、末尾 LF を
  除いたバイト数。CRLF の CR は含む）。上限は `WorkerConfig.MaxFrameBytes` /
  `runtime/network-worker.Options.MaxFrameBytes` / ワーカー CLI の
  `-max-frame-bytes` / スーパーバイザの `ProcessOptions.MaxFrameBytes` で
  差し替えられ、スーパーバイザは解決した同じ値をワーカーへ渡す。上限超過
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
| `ready` | ワーカー → スーパーバイザの起動完了通知 | `{"pid": <正の PID>, "udpEndpoint": {"host": "...", "port": <1-65535>}}` |
| `ping` | スーパーバイザ → ワーカーの疎通確認要求 | payload `{}`、成功結果 `{"pid": <正の PID>}` |
| `shutdown` | スーパーバイザ → ワーカーの終了要求 | payload `{"reason": "..."}`（省略可）、成功結果 `{"state": "stopped"}` |
| `instance.create` | スーパーバイザ → ワーカーのプラグイン読み込み要求 | payload `{}`、成功結果 `{"name": "...", "inputs": <n>, "outputs": <n>, "sampleRate": <Hz>, "framesPerPacket": <n>, "state": "created", "udpEndpoint": {...}}`（`udpEndpoint` は省略可） |
| `instance.destroy` | スーパーバイザ → ワーカーのプラグイン破棄要求 | payload `{}`、成功結果 `{"state": "stopped"}` |
| `stream.open` | スーパーバイザ → ワーカーのストリーム準備要求 | payload `{"streamId": <正>, "media": "audio", "channels": <n>, "sampleRate": <Hz>, "framesPerPacket": <n>}`（`media` / 音声項目は省略可）、成功結果 `{"streamId": <正>, "state": "created", "udpEndpoint": {...}}` |
| `stream.start` | スーパーバイザ → ワーカーのストリーム開始要求 | payload `{"streamId": <正>}`、成功結果 `{"streamId": <正>, "state": "started"}` |
| `stream.close` | スーパーバイザ → ワーカーのストリーム停止要求 | payload `{"streamId": <正>, "reason": "..."}`（`reason` は省略可）、成功結果 `{"streamId": <正>, "state": "stopped"}` |
| `error` | ワーカー → スーパーバイザのエラー応答・通知 | `error: {"code", "message"}` |

`ready` はスーパーバイザからの要求としては受理せず、`ping` / `shutdown` /
`instance.create` / `instance.destroy` / `stream.open` / `stream.start` /
`stream.close` はワーカーからのイベント・要求としては受理しない。`error` 応答の `replyTo` は
要求 ID、不正フレームなど要求 ID を復元できない場合は省略する。ワーカーが
生成するメッセージ ID は既定で `worker-<連番>`（`networkworker.Options.IDPrefix`
で接頭辞を変更可能）、スーパーバイザ側の要求 ID は既定で `req-<連番>`
（`worker.ProcessOptions.RequestIDPrefix` で接頭辞を変更可能）とする。
ワーカーが `ready` / `ping` で報告する PID は既定で `os.Getpid()` とし、
`networkworker.Options.PID` で差し替えられる。

### ワーカー起動・終了

- ワーカーは `network/config` の `ParseWorker` で CLI フラグ（`-plugin`、
  `-max-frame-bytes`、`-udp-host`、`-udp-port-min`、`-udp-port-max`、音声フラグ）を
  解析・検証し、起動直後に `ready` 通知を stdout へ書き出してから制御ループに入る。
  `-h` / `--help` は終了コード `0`、設定・引数エラーは stderr にエラーを出して
  終了コード `2`、実行時エラーは終了コード `1` で終了する。
- `ping` は成功応答を返す。`shutdown` は成功応答を書いてフラッシュした後に
  終了コード `0` で終了する。stdin の EOF も正常終了として扱う。
- 復帰可能な不正フレーム・不正メッセージにはエラーを返して制御ループを継続する。
  部分フレームのまま EOF になった場合はエラー通知を書いて `ErrTruncatedFrame`
  を返して終了する。stdin/stdout の致命的な I/O エラーはプロセスを異常終了
  させる。
- スーパーバイザ側の `network/worker.Process`（`StartProcess`）は
  `config.WorkerConfig` からワーカー CLI 引数を組み立て、別プロセスとして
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

## ワーカーでの CLAP プラグイン読み込みと音声処理（NET-007 で確定）

ワーカーは設定されたプラグインを `runtime/network-worker`（パッケージ名
`networkworker`）の `PluginInstance` で扱う。読み込み・activate・終了は
ローカル IPC の `instance.create` / `instance.destroy`、ワーカー終了
（`shutdown` または stdin EOF）に連動する。`ready` 通知の時点ではプラグインを
まだロードせず、設定検証と制御ループの起動だけを行う。

### 読み込み境界

- ワーカーは `runtime/pluginhost.Hosted` と `pluginhost.Open` を使い、
  `format/clap` や `lib/clap` を直接呼ばない。形式別の読み込み実装を
  ワーカー側へ増やさず、既存の `Hosted` 抽象（VST2 / VST3 / CLAP 共通）に
  読み込み・パラメータ・activate・処理・Close を委譲する。PoC の最初の
  対象は `runtime/pluginhost.Open` が `.clap` として開く CLAP `gain`
  フィクスチャである。
- Open / Describe / Resume（activate）/ Close は `runtime/pluginhost` の
  プロセス共有固定メインスレッド（`runtime.LockOSThread` した専用 goroutine）
  で実行される。SetParamValue はメインスレッドで待たず、CLAP では
  オーディオ安全キューへ積まれて次の `ProcessFloat` 呼び出し時に
  `CLAP_EVENT_PARAM_VALUE` として適用される。オーディオ処理 `ProcessFloat`
  は呼び出し元のオーディオスレッドで実行し、メインスレッドへディスパッチして
  待たない。プラグインのタイマー・`on_main_thread` などの定期処理は
  `pluginhost` のメインスレッドサービスが行う。
- `pluginhost.Open` には `WorkerConfig.Audio` のサンプルレートと
  `framesPerPacket` をブロックサイズ / 最大ブロックサイズとして渡す。
  `Hosted.Resume` が固定メインスレッド上で activate し、成功後は
  `framesPerPacket` 以下の float32 ブロックを処理できる。モジュールは
  `KeepLoaded` せず、`Close` で deactivate・destroy・CLAP entry の deinit と
  dlclose まで行う。

### インスタンス生成と音声処理

- `instance.create` は設定済みの `WorkerConfig.PluginPath` を読み込み、
  プラグインの入力・出力チャンネル数が `WorkerConfig.Audio.Channels` と
  一致することを確認する。不一致はインスタンス作成エラーとする。
- PoC の初期パラメータとして、パラメータ ID `1`（`gain` フィクスチャの
  Gain）を探し、`-20`〜`+20` dB の範囲を正規化した値
  `(-6 - (-20)) / (20 - (-20)) = 0.35` に設定してから activate する。
  パラメータが存在しない場合もインスタンス作成エラーとする。
- インスタンス生成に成功すると、ローカル IPC の成功結果としてプラグイン名、
  入力・出力チャンネル数、サンプルレート、`framesPerPacket`、状態
  `created` を返す。`Resume`（activate）直後に `EditorIdle` を呼び、gain
  フィクスチャが activate 中に要求する restart 要求をインスタンス返却前に
  適用・drain する。これにより周期メインスレッドサービスが音声処理中に
  suspend handshake を開始して出力バッファが未更新のまま返るのを防ぐ。
  存在しないパス・不正なプラグイン・init / activate 失敗・
  チャンネル不一致・Gain パラメータ欠落は `plugin_load_failed` エラー応答に
  変換し、途中まで開いたプラグインを Close してモジュールを解放する。
  ワーカーは終了せず制御ループを継続し、後続の `ping` や `shutdown` を
  処理できる。同じワーカーで既にインスタンスがある状態の
  `instance.create` は `invalid_message` とする。
- `PluginInstance.ProcessFloat(frames, inputs, outputs)` は float32 planar
  （チャンネル優先）の入出力スライスを受け取り、`frames > 0`、入出力とも
  設定チャンネル数ちょうど、各チャンネルが必要フレーム数以上であることを
  検証して `Hosted.ProcessFloat` に渡す。MIDI イベントは PoC では渡さない。
  処理はオーディオスレッド上で行われ、失敗時はエラーを返す。呼び出し側が
  事前に確保したバッファを再利用でき、処理経路で追加のバッファ割り当てを
  行わない。
- `instance.destroy`、`shutdown`、stdin EOF のいずれでもアクティブな
  インスタンスを `Hosted.Close` で閉じ、モジュールと関連リソースを解放する。
  `instance.destroy` は破棄後の状態 `stopped` を返し、インスタンスが無い
  状態での `instance.destroy` は `unknown_instance` を返す。`shutdown` は
  先にインスタンスを閉じてから成功応答を書いて終了する。Close に失敗した
  場合は `plugin_load_failed` のエラー応答を返し、`shutdown` では終了コード
  1 で終了する。

## ワーカーの UDP 音声ストリーム（NET-008 で確定）

ワーカーは `runtime/network-worker` で UDP ソケットを所有し、
`WorkerConfig.UDP` の範囲と音声設定を使ってクライアントの音声パケットを
受信・プラグイン処理・返送する。ローカル IPC の `stream.open` /
`stream.start` / `stream.close` と、スーパーバイザ側の
`Process.StreamOpen` / `Process.StreamStart` / `Process.StreamClose` で
制御する。

### UDP ソケットとエンドポイント報告

- ワーカーは `ready` 通知を書く前に `WorkerConfig.UDP.BindHost` で
  `PortMin`〜`PortMax` の範囲を昇順に試し、最初に空いているポートへ
  バインドする。範囲内に空きポートが無い場合は起動エラーとする。
- 待ち受けエンドポイントは `ready` の `udpEndpoint` として必須で報告する。
  `instance.create` 成功結果にも現在ソケットが開いていれば
  `udpEndpoint` を含める。`stream.open` 成功結果は常に現在の
  `udpEndpoint` を含める。
- `stream.close` はソケットを閉じる。その後もう一度 `stream.open` すると
  同じ範囲から空きポートを再割り当てし、その結果で新しいエンドポイントを
  報告する。`instance.destroy` は開いているストリームがあれば先に閉じる
  （ストリームが無ければソケットは維持する）。`shutdown` と stdin EOF は
  開いているストリーム・UDP ソケット・インスタンスをすべて解放する。

### ストリーム制御とパケット処理

- `stream.open` はアクティブなプラグインインスタンスを必要とし、無い場合は
  `unknown_instance` を返す。PoC では同時に 1 ストリームのみ開けるため、
  既に開いている状態の `stream.open` は `connection_conflict` を返す。
  `media` は空または `"audio"` のみ受け付ける。`channels` / `sampleRate` /
  `framesPerPacket` が 0 の場合はワーカー設定値を用い、非 0 の場合は設定値と
  一致しなければならない。サンプルレート不一致は `sample_rate_mismatch`、
  その他の構造・設定不一致は `invalid_message` を返す。
- `stream.open` は状態 `created` で受信バッファ・入出力サンプルバッファ・
  送信パケットバッファを事前確保し、`stream.start` で状態 `started` にして
  受信 goroutine を開始する。開いていない・開始済みのストリームに対する
  操作は `invalid_message` を返す。`stream.close` は状態 `stopped` を返す前に
  受信 goroutine の終了を待ち、UDP ソケットとバッファを解放する。
- `WorkerConfig.Audio` から `network/audio` の `Config` / `Codec` を構築する。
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

## 実行ノードの WebSocket 登録とカタログ公開（NET-009 で確定）

実行ノードのスーパーバイザは `network/exec`（パッケージ名 `exec`）に実装し、
`runtime/network-exec`（パッケージ名 `networkexec`）のアプリケーションと
`cmd/plugwith-net-exec` から起動する。NET-009 では中央ノードへの登録・
カタログ公開・ハートビート・切断時の後始末までを扱い、ワーカー起動と
ローカル IPC 中継は NET-010 で追加する。

### 設定とカタログ

- `ExecConfig` の `CentralURL`、`NodeID`、`PluginPaths`、`WorkerPath`、
  `UDP`、`Audio` を検証して使う。制御接続先は `CentralURL`、`hello` の
  `name` は `NodeID`、公開カタログは `PluginPaths` の許可リストだけから
  作る。`UDP` の範囲はワーカー起動時に使う設定として保持し、NET-009 の
  スーパーバイザ自身は UDP ソケットを開かないため `hello.udpEndpoint` は
  省略する。
- カタログは `exec.BuildCatalog` が設定順に作成し、各パスを
  `format.Detect` で判定して `clap` / `vst2` / `vst3` を設定する。
  `name` はパスのベース名から拡張子を除いた値、`path` は設定されたパスを
  そのまま使う。スーパーバイザはプラグインのネイティブコードをロードせず、
  `id` は空のまま公開する。ネットワークから届いたパスや ID でカタログを
  追加・変更することはない。
- `hello` の `capabilities` はカタログに含まれる形式を重複なく設定順で
  並べた値（PoC では `clap`）とする。

### 登録・ハートビート・終了

- `exec.Start` は `network/transport` で `CentralURL` へ接続し、最初の要求
  として `hello`（`role: exec`、`name: NodeID`、`capabilities`、`catalog`）を
  送る。成功応答の `welcome.nodeId` を登録後のノード ID、`centralId` を
  中央ノード ID として保持する。登録が失敗した場合は接続を閉じて後始末し、
  `ErrRegistration` をラップしたエラーを返してハングしない。
- 登録後は `DefaultHeartbeatInterval`（1 秒）ごとに `heartbeat` を送り、
  登録後のノード ID を `nodeId` に設定する。1 回の応答待ちは
  `DefaultHeartbeatTimeout`（3 秒）で、`heartbeat.ack` が返らない場合は
  `ErrHeartbeatTimeout`（`transport.ErrTimeout` と
  `context.DeadlineExceeded` を包含）で終了する。エラー応答などタイムアウト
  以外の失敗は `ErrHeartbeatFailed` で終了する。`Options` で間隔・タイムアウト・
  `hello` の要求タイムアウト・接続タイムアウト・ID 接頭辞（既定 `exec-`）を
  差し替えられる。負の値は `ErrInvalidOptions` とする。
- スーパーバイザは中央ノードからの要求を `Options.Handler` で処理し、
  イベントは `Options.Events` へ到着順に渡す（未指定でも読み捨てて受信
  ループを止めない）。未登録の要求や不正な結果は `network/transport` の
  共通規則で構造化エラー応答になる。
- 中央ノードとの接続断、ハートビート失敗、`Close`、または `Start` / `Run` に
  渡したコンテキストのキャンセルで、スーパーバイザは接続を閉じ、ハート
  ビート・イベント処理を停止し、`Done` を閉じる。正常な `Close` と
  コンテキストキャンセルでは `Err` は nil、接続断・ハートビート失敗では
  それぞれのエラーになる。`Close` は冪等で、終了済みでもハングしない。
- `cmd/plugwith-net-exec` は `config.ParseExec` で CLI フラグを解析し、
  `-h` / `--help` は終了コード 0、設定・引数エラーは stderr 出力で終了コード
  2、登録・接続・ハートビートの実行時エラーは stderr 出力で終了コード 1 と
  する。SIGINT / SIGTERM では接続を閉じて正常終了する。

## 実行ノードのワーカー起動・監視とローカル IPC 中継（NET-010 で確定）

実行ノードのスーパーバイザは `network/exec` の `Supervisor` が中央ノードからの
`instance.create` / `instance.destroy` / `stream.open` / `stream.start` /
`stream.close`（およびセッション終了時の `session.close`）を処理し、設定済みの
ワーカー実行ファイルを子プロセスとして起動・監視する。PoC では 1 スーパーバイザに
つき 1 インスタンス・1 ストリームのみを扱う。

### インスタンス生成とプラグイン選択

- `instance.create` の `plugin` は、設定 `PluginPaths` から作ったカタログと照合する。
  `format` が一致し、指定された `path` / `id`（`id` は省略可）がカタログ項目と一致する
  ものだけを許可する。現在のカタログ `id` は空なので、PoC では許可済みパスの指定に
  よって選択する。一致しない選択や、ネットワークから届いた任意のパスは
  `plugin_not_found` として拒否し、ワーカーを起動しない。
- `sampleRate` が非 0 で設定値と異なる場合は `sample_rate_mismatch`、
  `channels.audioIn` / `channels.audioOut` が非 0 で設定チャンネル数と異なる場合や
  MIDI チャンネル指定は `invalid_message` とする。`target.nodeId` は設定 `NodeID`
  または `welcome` で割り当てられたノード ID のみ許可し、それ以外は
  `node_unavailable`、`target.environment` は PoC で非対応のため
  `environment_unavailable` とする。既にアクティブなインスタンスがある状態での
  `instance.create` は `connection_conflict` とする。
- 実行ノードは `worker.StartProcess` で `ExecConfig.WorkerPath` を子プロセスとして
  起動し、`WorkerConfig` に選択した許可パスを `PluginPath`、`ExecConfig.UDP` を
  `UDP`、`ExecConfig.Audio` を `Audio` として渡す。ワーカーの `ready` 後に
  `Process.CreateInstance` でローカル IPC の `instance.create` を中継する。
- 成功時は `InstanceInfo` として、生成した `instanceId`（既定 `inst-<連番>`、
  `Options.InstanceIDPrefix` で変更可）、登録後の `nodeId`、ワーカーが `ready` /
  `instance.create` で報告した `udpEndpoint`、プラグインの入出力チャンネル数
  `ports`、状態 `created` を返す。
- ワーカー起動失敗、`ready` 前の終了、`instance.create` の失敗は
  `plugin_load_failed`（タイムアウトは `timeout`）としてエラー応答し、起動途中・
  読み込み失敗のワーカープロセスを停止して回収する。インスタンスが無い状態へ戻り、
  後続の要求を受け付けられる。

### ストリーム・破棄の中継

- `stream.open` / `stream.start` / `stream.close` はアクティブなインスタンスの
  `sessionId` と一致することを確認し、該当ワーカーへローカル IPC で中継する。
  ワーカーからの構造化エラー（`invalid_message`、`sample_rate_mismatch`、
  `connection_conflict`、`udp_unreachable` など）はそのまま `proto.Error` として返す。
- アクティブなインスタンスが無い場合は `unknown_instance`、セッション ID 不一致は
  `unknown_session` とする。`stream.open` は同時に 1 本のみ開け、既に開いている場合や
  同じストリーム ID の重複は `connection_conflict`、開いていない・開始済みの
  ストリームへの `stream.start` / `stream.close` は `invalid_message` とする。
- 成功応答はワーカーの結果を `StreamOpenResult`（`state: created`）、
  `StreamStartResult`（`state: started`）、`StreamCloseResult`（`state: stopped`）に
  変換して返す。`stream.close` 後はワーカーが UDP ソケットを閉じ、実行ノードの
  ストリーム管理からも削除する。
- `instance.destroy` は `instanceId` と `sessionId` を照合し、該当ワーカーへ
  `instance.destroy` を中継した後、`shutdown` でワーカーを正常終了させ、プロセス終了を
  待って `InstanceDestroyed{state: stopped}` を返す。存在しない・破棄済みの
  インスタンスは `unknown_instance`、セッション不一致は `unknown_session` とする。
- 実行ノードが `session.close` を受けた場合、そのセッションのアクティブな
  インスタンスを同様に破棄・ワーカー終了し、`SessionClosed{state: stopped}` を返す
  （対象インスタンスが無いセッションでも成功として `stopped` を返す）。
- スーパーバイザの `Close`、コンテキストキャンセル、中央ノード接続断では、アクティブな
  ワーカーを `shutdown` で正常終了させ、タイムアウト時は強制終了して子プロセスと
  UDP ソケットを残さない。

### 監視・クラッシュ通知・タイムアウト

- 実行ノードはインスタンスごとのワーカープロセスの終了を監視する。正常終了を
  期待していない終了（クラッシュ、シグナル強制終了、想定外の終了）を検知すると、
  そのインスタンスと関連ストリームを破棄し、自動再起動は行わない。中央ノードへ
  `event.instance_lost`（インスタンスの `sessionId`、`instanceId`、
  `code: node_unavailable`、終了エラーを含む `message`）を送り、開いていた各
  ストリームには `event.stream_state`（`state: failed`、同じエラー）を送る。
  破棄後は同じ `instanceId` の `instance.destroy` が `unknown_instance` になり、
  明示的な `instance.create` は再び受け付けられる。
- `Options` の `WorkerStartTimeout`（既定 5 秒）、`WorkerRequestTimeout`
  （既定 5 秒）、`InstanceCreateTimeout`（既定 10 秒）、`WorkerShutdownTimeout`
  （既定 5 秒）で各待ち時間を変更できる。負の値は `ErrInvalidOptions` とする。
  ハング時のタイムアウト強制終了は PoC に含める。起動待ち・`instance.create`・
  ストリーム操作のタイムアウト超過や要求中のワーカー異常終了では、ワーカーを
  強制終了してインスタンス・ストリームを破棄し、要求元へ `timeout` または
  `node_unavailable` を返す。要求処理中にインスタンスを破棄した場合は
  `event.instance_lost` も通知する。常時監視のハング検出や自動再起動は行わない。
- 実行ノード組み込みの要求処理は上記のインスタンス・ストリーム・セッション終了要求を
  扱い、それ以外の中央ノード起点要求は `Options.Handler` へ委譲する
  （未指定なら `unsupported_message`）。

## 中央ノードの WebSocket サーバとノード登録（NET-011 で確定）

中央ノードの待ち受け・ノード登録・死活監視・ノードへのメッセージ送信は
`network/central`（Go パッケージ名 `central`）に実装し、アプリケーションは
`runtime/network-central`（Go パッケージ名 `networkcentral`）、実行ファイルは
`cmd/plugwith-net-central` とする。NET-011 では中央ノードが実行ノードと
クライアントの WebSocket 接続を受け付け、登録・ハートビート・切断を管理し、
登録済みノードへ要求やイベントを送れるようにするところまでを扱う。
セッション・インスタンスの中継は NET-012 で追加し、接続・ストリームの中継は
NET-013 以降で追加する。

### サーバとライフサイクル

- `config.ParseCentral` で `CentralConfig`（待ち受けアドレスと音声設定）を
  解析・検証し、`central.Start(ctx, cfg, opts)` が `cfg.ListenAddr` を
  `net.Listen("tcp", ...)` して `network/transport` の WebSocket サーバを
  バックグラウンドで起動する。`central.Run(ctx, cfg, opts)` は起動後に
  サーバ終了までブロックする。
- `central.NewServer(opts)` はオプションを検証して未起動の `*central.Server`
  を作り、`Server.Serve(ctx, ln)` は任意の `net.Listener` 上でブロックして
  待ち受ける。`Start` は `Serve` をバックグラウンド起動する。`Addr()` は
  待ち受けアドレス、`URL()` は `ws://<addr>/v1/control` を返す。
- `Server.Close()` は待ち受け・全接続・監視 goroutine を閉じて完了を待つ。
  冪等で、終了済みでもハングしない。`Done()` は終了後に閉じられ、`Err()` は
  正常な `Close` または親コンテキストのキャンセルでは nil、待ち受け失敗など
  の異常終了ではそのエラーを返す。`Wait(ctx)` は終了または `ctx` まで待つ。
- `Options` は `CentralID`（既定 `central-1`）、`NodeIDPrefix`（既定 `node-`）、
  `HeartbeatTimeout`（既定 5 秒）、`IDPrefix`（既定 `central-`）、`Handler`、
  `Events`、`EventBuffer`、`MaxMessageBytes`、`WriteTimeout` を持つ。負の
  タイムアウト・バッファ・メッセージ上限は `ErrInvalidOptions` で拒否する。
- 不正な `ListenAddr`・空の待ち受けアドレスなどは `config` の検証エラー
  として起動前に失敗する。待ち受けポートが使用中の場合など `net.Listen` 失敗
  はエラーとして返し、サーバや goroutine を残さない。

### 登録とノード ID

- WebSocket 接続ごとに、最初の要求として `hello` を受ける。接続はそれまで
  未登録であり、`hello` 前の要求は `hello is required` の `invalid_message`
  として拒否する。`hello` の `role`・能力・UDP エンドポイント・カタログは
  `network/proto` の検証に従い、クライアント（`client`）と実行ノード
  （`exec`）の両方を登録できる。
- 中央ノードは接続ごとに一意なノード ID を割り当て、`hello.Name` は表示・
  照合用の名前として保持するだけでノード ID には使わない。既定のノード ID は
  登録順の `node-1`, `node-2`, ... で、`Options.NodeIDPrefix` で接頭辞を
  変更できる。同じ名前での再接続は新しいノード ID を受け取る。
- `hello` への成功応答 `welcome` は割り当てた `nodeId` と `centralId`
  （`Options.CentralID`）を返す。登録済みの接続で再度 `hello` を送ると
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
- 中央ノードは登録ノードの `LastSeen` を監視し、`HeartbeatTimeout`（既定
  5 秒）を超えてハートビートがないノードを登録から削除して接続を閉じる。
  監視は `HeartbeatTimeout / 4`（最小 1 ms、最大 250 ms）周期で行う。
- WebSocket 接続の切断・読み取り失敗・クライアント側の `Close` でも、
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
  場合は `transport.ErrDisconnected` も包含）を返す。エラー後も中央ノードと
  他の接続は動作を継続し、パニックやプロセス終了を起こさない。
- `hello` / `heartbeat` 以外の登録済みノードからの要求は、中央ノード組み込みの
  セッション・インスタンス処理（NET-012）を除き、`Options.Handler`
  （`central.NodeRequestHandler`）へ、要求時点の `Node` スナップショットと
  要求コンテキストを渡して委譲する。未指定なら `unsupported_message` を
  返す。ハンドラの panic は `network/transport` が `invalid_message` 応答へ
  変換し、接続とサーバは維持する。
- ノードから送られたイベントは到着順に読み出され、`Options.Events(nodeID, msg)`
  へ渡す。`nodeID` は送信元の登録ノード ID（未登録時は空）で、購読者が
  いない場合も読み捨てて受信ループを止めない。`Options.Events` は接続ごとの
  読み出し goroutine から呼ばれ、コールバックが待機するとその接続のイベント
  処理が止まる。`Server.Close()` はコールバックの完了を待たない。

### CLI

- `cmd/plugwith-net-central` は `config.ParseCentral` で `-listen` と音声フラグを
  解析し、SIGINT / SIGTERM ではサーバを閉じて終了コード 0 で終了する。
- `-h` / `--help` は終了コード 0、設定・引数エラーは stderr 出力で終了コード
  2、待ち受け・実行時エラーは stderr 出力で終了コード 1 とする。
- `runtime/network-central` は `Main`、`runCLI` / `runCLIWithOptions`、
  `Run(ctx, args, opts, stderr)` を提供し、テストから短い設定・任意の
  `central.Options` で起動できる。

## 中央ノードのセッションとインスタンス管理（NET-012 で確定）

中央ノードは `session.create` / `session.close` と `instance.create` /
`instance.destroy` を組み込みで処理し、セッション・インスタンスの状態と
実行ノードへの中継を管理する。処理はサーバと対象ノードの間で
`network/transport` の要求 ID 対応付けを使い、クライアントへの応答は元の
要求の `replyTo` に対応付けて返す。

### セッション

- `session.create` は登録済みのクライアントノードだけが送れる
  （実行ノードからは `permission_denied`）。`sampleRate` は中央ノードの音声
  設定（`Options.Audio`、`Start` は未指定時に `CentralConfig.Audio` を使う）と
  一致しなければ `sample_rate_mismatch` を返す。成功時はセッション ID（既定
  接頭辞 `s-`、`Options.SessionIDPrefix` で変更可）を割り当て、名前・所有者
  ノード ID・サンプルレートを保持して状態 `configuring` の
  `SessionCreated` を返す。
- セッション操作は所有者クライアントだけが行える。存在しない、または停止済みの
  セッションへのインスタンス操作は `unknown_session`、他クライアントからの
  操作は `permission_denied` とする。
- `session.close` は対象セッションのインスタンスを保持している、または結果
  不明の `instance.create` の後始末が未完了の実行ノードへ `session.close` を
  転送し、各インスタンスを `stopped`、セッションを `stopped` にして
  `SessionClosed{state: stopped}` を返す。インスタンスを一度も作成しておらず
  未完了の後始末も無いセッションでは実行ノードへ送らない。停止済みセッションへの
  `session.close` は成功として `stopped` を返す。実行ノードがすでに切断・
  削除済みの場合はそのノードを無視し、クリーンアップ要求がタイムアウトや
  構造化エラーになった場合はセッションとインスタンスを `failed` にして
  エラーを返す（再試行可能）。
- セッションは `configuring` から、ノードの `event.stream_state`（`started`）
  または NET-013 の `stream.start` 成功で `running` へ遷移する。
  `event.instance_lost` または実行ノードの切断で `failed` へ遷移し、
  `session.close` のクリーンアップ完了で `stopped` になる。
- `Server.Sessions()` と `Server.Session(id)` は作成順・インスタンス作成順の
  コピーした `Session` / `Instance` スナップショットを返す。停止済みセッションも
  サーバ終了までスナップショットとして保持する（PoC では終了時に削除しない）。
- クライアント接続が切断すると、そのクライアントが所有する未停止セッションを
  自動的に閉じる（理由 `client disconnected`）。実行ノード接続が切断すると、
  その実行ノード上の未停止インスタンスを `failed`、所属セッションを `failed`
  にし、所有者クライアントへ `event.instance_lost`（`code: node_unavailable`、
  インスタンス ID は中央ノード割り当て ID）を通知する。

### インスタンス

- `instance.create` は所有者クライアントのアクティブなセッション（`configuring`
  または `running`）に対して処理する。`sampleRate` が 0 ならセッションの値で
  補い、非 0 でセッションと異なる場合は `sample_rate_mismatch` を返す。
  音声チャンネル数が設定と異なる場合や MIDI チャンネル指定は
  `invalid_message` とする。
- 対象実行ノードは `target.nodeId`（登録ノード ID または `hello.name`）で
  指定でき、省略時は登録順で最初にプラグインを持つ実行ノードを選ぶ。
  `target.nodeId` が存在しない・実行ノードでない場合は `node_unavailable`、
  `target.environment` は PoC 非対応のため `environment_unavailable` とする。
  プラグイン選択は対象実行ノードのカタログと `format` と指定された `path` /
  `id` で照合し、一致しなければ `plugin_not_found`、実行ノードが 1 台も
  なければ `node_unavailable` を返す。
- 実行ノードへはセッション ID と検証・補完済みの `InstanceCreate` を転送する。
  成功時は実行ノードが返したローカルなインスタンス ID を保存し、中央ノードで
  一意なインスタンス ID（既定接頭辞 `inst-`、`Options.InstanceIDPrefix`）を
  割り当てて `InstanceInfo`（対象ノード ID、UDP エンドポイント、ポート、状態
  `created`）を返す。返却する `nodeId` が対象ノードと異なる・状態が
  `created` 以外などの不正な結果は `invalid_message` として後始末する。
- 実行ノードが返した構造化エラーはそのままクライアントへ返し、インスタンスを
  登録しない。転送のタイムアウトや接続断など結果不明の失敗では、対象実行
  ノードへ `session.close` を `Options.CleanupTimeout` 内でベストエフォート
  送信して結果不明のインスタンスを破棄し、`timeout` または
  `node_unavailable` を返す。いずれの場合も中央ノードにインスタンスを残さない。
- `instance.destroy` はセッション内の中央ノード割り当て ID を照合し、対象
  実行ノードへは保存した実行ノード側のインスタンス ID を指定して
  `instance.destroy` を転送する。成功時は状態 `stopped` と
  `InstanceDestroyed{state: stopped}` を返す。返却された ID・状態が一致
  しない場合は `invalid_message` とする。存在しない・停止済みのインスタンスは
  `unknown_instance` とする。転送エラーは構造化エラーを透過し、実行ノード側の
  `unknown_instance` ではローカル状態を `stopped`、タイムアウト・ノード不在では
  `failed` に整合させてセッション終了時のクリーンアップ対象に残す。
- インスタンス状態は生成時に `created`、ストリーム開始イベントまたは
  NET-013 の開始成功で `started`、`instance.destroy`・`session.close` の
  クリーンアップ完了で `stopped`、`event.instance_lost`・実行ノード切断・
  転送タイムアウトで `failed` とする。

### イベント転送とオプション

- 実行ノードから届いた `event.instance_lost` は、送信元実行ノードと
  実行ノード側 ID が一致する未停止インスタンスがある場合だけ、ID を中央
  ノード割り当て ID に書き換え、インスタンスとアクティブなセッションを
  `failed` にしてからセッション所有者クライアントへ転送する。一致する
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

## 中央ノードの接続とストリーム管理（NET-013 で確定）

中央ノードは `connection.create` / `connection.remove` を組み込みで処理し、
UDP 音声ストリームの ID 割り当て、両端のエンドポイント解決、`stream.open` /
`stream.start` / `stream.close` の順序制御、接続状態とクリーンアップを
`network/central` で管理する。処理はサーバと対象ノードの間で
`network/transport` の要求 ID 対応付けを使い、クライアントへの応答は元の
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
  ストリーム ID は中央ノード内で一意な正の 64 ビット値（1 始まり）を割り当てる。
  ストリーム ID は作成処理中に予約し、`connection.create` が成立しなかった場合や
  ロールバックした場合は接続状態を残さず予約を解放する。正常に登録された
  接続は `connection.remove`、セッション終了、または失敗後のクリーンアップで
  削除する。`event.stream_state` の `stopped` や失敗イベントで状態が変わった
  記録は、明示的な削除またはセッション終了までスナップショットに残る。

### `connection.create`

- 所有者クライアントだけがアクティブなセッション（`configuring` / `running`）
  に対して送れる。実行ノードや他クライアントは `permission_denied`、存在しない・
  停止済み・失敗済みセッションは `unknown_session` とする。PoC は 1 セッション
  1 接続のため、アクティブな接続（`created` / `started`）がある状態の作成は
  `connection_conflict` とする。
- `sampleRate` は 0 のときセッションの値を使い、非 0 でセッション／中央ノードの
  音声設定と異なる場合は `sample_rate_mismatch` を返す。`channels` と
  `framesPerPacket` は 0 のとき中央ノードの音声設定を使い、非 0 で一致しない
  場合は `invalid_message` を返す。
- `source` / `destination` の `EndpointRef` は次のように解決する。PoC の標準経路は
  クライアントを `source`、ワーカー上のインスタンスを `destination` とする
  client→worker である（逆方向はクライアントが `stream.open` / `stream.start` を
  受け、実行ノード側も `stream.start` を受けられる場合のみ成立し、PoC の
  結合テスト対象外とする）。
  - `instanceId` は同じセッションの未停止インスタンス（`created` / `started`）
    を参照し、エンドポイントはインスタンス作成結果の `udpEndpoint` を使う。
    存在しない・停止済み・失敗済みインスタンスは `unknown_instance`、
    インスタンスに UDP エンドポイントが無い場合は `udp_unreachable` とする。
    `nodeId` も指定された場合はインスタンスの所有ノードと一致しなければ
    `invalid_message` とする。
  - `nodeId` は登録済みの生存ノードをノード ID、次に `hello.name` で照合する。
    クライアントノードはセッション所有者本人のみ許可し、他クライアントは
    `permission_denied` とする。実行ノードを指定した場合は同じセッションの
    未停止インスタンスがあり、そのインスタンスにエンドポイントがあれば使う。
    インスタンスが無い、またはインスタンスのエンドポイントが無い場合は
    `hello.udpEndpoint` を使う。
  - ノードが見つからない・切断済みの場合は `node_unavailable`、ノードまたは
    インスタンスに UDP エンドポイントが無い場合は `udp_unreachable` を返す。
    接続失敗時の `port` 文字列は PoC では照合に使わない。
  - `source` と `destination` が同じノード・インスタンス・エンドポイントを
    指す場合は `invalid_message` とする。
- ストリーム ID を予約した後、受信側（`destination`）のノードへ
  `stream.open` を送る。ペイロードは割り当てた `streamId`、`media: audio`、
  `channels`、`sampleRate`、`framesPerPacket`、送信側エンドポイント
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
  `running` へ、接続に関与する中央ノード割り当てインスタンスが `created` なら
  `started` へ遷移させ、`ConnectionInfo{connectionId, streamId, state: started}`
  を返す。
- ロールバックやベストエフォートの `stream.close` は `Options.CleanupTimeout`
  で区切り、応答の `streamId` と `state` を検証する。通常の
  `stream.open` / `stream.start` / `stream.close` 要求は
  `Options.RequestTimeout` で区切る。

### `connection.remove` とクリーンアップ

- `connection.remove` は所有者クライアントがアクティブなセッション内の接続 ID
  を指定して送る。停止済みセッションは `unknown_session`、存在しない・別
  セッションの接続 ID は `unknown_instance` とする。
- 停止時は送信側（`source`）へ `stream.close` を送り、続いて受信側
  （`destination`）へ `stream.close` を送る。各応答の `streamId` と
  `state`（空または `stopped`）を検証し、ノード不在・切断・実行ノード側の
  `unknown_instance` / `unknown_session` はすでに閉じているものとして扱う。
  片側が成功した場合はその側を閉じ済みとして記録し、再試行では残りの側だけを
  閉じる。両側が閉じれば接続を削除して `ConnectionRemoved{connectionId}` を返す。
  失敗時は接続を `failed` にしてエラーを返し、再試行できる。
- `stream_state` イベントで既に `stopped` になっている接続は、追加の
  `stream.close` を送らずに削除する。
- `session.close` とクライアント切断による自動クローズは、実行ノードへ
  `session.close` を転送する前にそのセッションの接続を閉じる。接続の
  クローズに失敗した場合は実行ノードへ `session.close` を送らず、セッションと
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
- 実行ノード切断・ハートビートタイムアウトでは、その実行ノードが関与する
  未失敗・未停止の接続を `failed` にし、セッションを `failed` にする。
  所有者クライアントへ `event.stream_state`（`failed`、`node_unavailable`）を
  通知して残っている側へベストエフォートの `stream.close` を送り、続けて
  既存の `event.instance_lost` 通知とセッション失敗処理を行う。

### オプションとハンドラ

- `Options` に `ConnectionIDPrefix`（既定 `conn-`）を追加する。
- 組み込み処理は `connection.create` と `connection.remove` を扱い、それ以外の
  要求（`stream.open` / `stream.start` / `stream.close` を含む）は
  `Options.Handler` へ委譲する。中央ノードからノードへ送る
  `stream.open` / `stream.start` / `stream.close` は上記のとおり組み込みで行う。

## クライアント CLI の制御シーケンス（NET-014 で確定）

クライアントの制御プレーンは `network/client`、CLI アプリケーションは
`runtime/network-client`、実行ファイルは `cmd/plugwith-net-client` とする。
NET-014 ではセッション作成から接続・ストリーム開始・停止・終了までの制御
シーケンスを扱い、疑似入出力と UDP 音声送受信は NET-015 に分ける。

### 接続・ライフサイクル・ハンドラ

- `config.ParseClient` は既存の接続先・ノード ID・UDP・音声フラグに加え、
  任意の `-plugin`（選択パス）、`-plugin-id`（選択 ID）、`-target-node-id`
  （実行ノード ID または `hello.name`）、`-duration`（ストリーム維持時間、
  既定 `0`、負値は検証エラー）を受け付ける。`ClientConfig` の該当フィールドは
  空または `0` を既定とし、`Validate` は指定された値の形式と負の `Duration` を
  検証する。クライアント実行時は `-plugin` / `-plugin-id` の少なくとも一方を
  必須とし、形式は CLAP 固定とする。
- `client.Start(ctx, cfg, opts)` は設定検証後、`cfg.UDP` の範囲から空き UDP
  ソケットを 1 つバインドしてローカルエンドポイントとし、中央ノードへ
  `network/transport` で接続して最初の要求 `hello`（`role: client`、
  `name: NodeID`、`capabilities: ["audio"]`、`udpEndpoint`）を送る。
  `welcome.nodeId` を割り当てノード ID、`centralId` を中央ノード ID として
  保持する。登録失敗時は接続と UDP ソケットを閉じ、`ErrRegistration` を
  ラップして返す。
- 登録後は `DefaultHeartbeatInterval`（1 秒）ごとに `heartbeat` を送り、
  応答待ちは `DefaultHeartbeatTimeout`（3 秒）でタイムアウトする。イベントは
  到着順に読み出し、`Options.Events` へ渡す。接続断・ハートビート失敗・
  `Close`・親コンテキストのキャンセルで接続・UDP ソケット・goroutine を解放し、
  `Done` を閉じる。正常終了は `Err` nil、異常終了はそのエラーを返す。
- `Options` は `HeartbeatInterval` / `HeartbeatTimeout` / `RequestTimeout`
  （既定 10 秒）/ `ConnectTimeout`（既定 5 秒）/ `CleanupTimeout`（既定 5 秒）/
  `IDPrefix`（既定 `client-`）/ `Handler` / `Events` / `EventBuffer` /
  `MaxMessageBytes` / `WriteTimeout` を持つ。負のタイムアウト・バッファ・
  メッセージ上限は `ErrInvalidOptions` で拒否する。
- 中央ノードからクライアントへ送られる要求のうち `stream.open` /
  `stream.start` / `stream.close` は組み込みで処理し、それ以外は
  `Options.Handler` へ委譲する（未指定は `unsupported_message`）。
  - `stream.open` は音声パラメータを設定と照合し（サンプルレート不一致は
    `sample_rate_mismatch`、チャンネル数・フレーム数不一致は
    `invalid_message`）、既にストリームがあれば `connection_conflict`、
    成功時は状態 `created` を返す。
  - PoC 標準経路ではクライアントが送信側なので、中央ノードは `stream.open`
    なしで `stream.start` を送る。開いていないストリームへの `stream.start` は
    ソース側ストリームとして状態 `started` で受理する。既存ストリームと ID が
    異なれば `connection_conflict`、既に開始済みなら `invalid_message`。
  - `stream.close` は一致するストリームを閉じて状態 `stopped` を返す。
    ストリームが無い・ID が一致しない場合は `unknown_instance` を返し、
    中央ノードの停止処理では既に閉じたものとして扱われる。
- イベント処理はアクティブなセッション／インスタンス／ストリームに該当する
  `event.instance_lost` と `event.stream_state`（`failed`）を `Failures()`
  チャネルへ通知する。`Client` は `NodeID` / `CentralID` / `LocalEndpoint` /
  `SessionID` / `Instance` / `Connection` / `ActiveStreamID` のスナップショット
  取得メソッドと、`CreateSession` / `CreateInstance` / `CreateConnection` /
  `RemoveConnection` / `DestroyInstance` / `CloseSession` / `Cleanup` を提供する。
- `CreateSession` は設定のサンプルレートで `session.create` を送り、返却状態が
  空または `configuring` であることを確認する。`CreateInstance` はセッションと
  設定の音声パラメータを指定して `instance.create` を送り、プラグイン選択と任意の
  `target` を渡す。`CreateConnection` は送信元を割り当てクライアントノード ID、
  宛先を中央ノード割り当てインスタンス ID、音声パラメータを設定値として
  `connection.create` を送り、状態が空または `started` であることを確認する。
  いずれも返却 ID・状態を検証し、失敗時にローカル状態へ登録しない。
- `RemoveConnection` は `connection.remove` でストリームを停止し、成功時に
  接続と一致するストリームをクリアする。`CloseSession` は `session.close` を
  送り、成功時にセッション・インスタンス・接続・ストリームをクリアする。
  `Cleanup` は残っている接続停止とセッション終了を `CleanupTimeout` 内で順に
  ベストエフォート実行し、正常終了・異常終了・キャンセルのいずれでも実行中の
  セッションと接続を残さない。クリーンなキャンセルや `Close` 時は接続を閉じる
  前に同じクリーンアップを実行し、接続断時は中央ノードのクライアント切断
  クリーンアップに任せる。

### CLI 操作と終了コード

- `cmd/plugwith-net-client` は `config.ParseClient` でフラグを解析し、次の順に
  制御シーケンスを実行する。
  1. `hello` 登録（UDP エンドポイント報告を含む）
  2. `session.create`
  3. `instance.create`（CLAP、`-plugin` / `-plugin-id`、任意で
     `-target-node-id`）
  4. `connection.create`（中央ノードが受信側へ `stream.open`、クライアントへ
     `stream.start` を送る）
  5. `-duration` が正ならストリーム状態を維持し、イベント失敗・接続断・
     キャンセルを監視する
  6. `connection.remove`（ストリーム停止）
  7. `session.close`（インスタンス・ワーカーの破棄を含む）
- 通常終了・異常終了のどちらでも、残っている接続とセッションをクリーンアップ
  してから制御接続と UDP ソケットを閉じる。親コンテキストのキャンセル
  （SIGINT / SIGTERM を含む）時はクリーンアップ後に正常終了する。
- `-h` / `--help` は終了コード 0、フラグ・設定・必須プラグイン選択のエラーは
  stderr 出力で終了コード 2、実行時・制御・タイムアウト・イベント失敗は
  stderr 出力で終了コード 1 とする。エラーメッセージには失敗した操作
  （`session.create` / `instance.create` / `connection.create` など）と
  構造化エラー内容を含める。
- `runtime/network-client` は `Main`、`runCLI` / `runCLIWithOptions`、
  `Run(ctx, args, opts, stderr)` を提供し、テストから任意の `client.Options`
  （タイムアウト等）で実行できる。

## クライアントの疑似入出力と UDP 音声送受信（NET-015 で確定）

クライアントの UDP 音声ソケット送受信、固定疑似入力、疑似出力の蓄積・取得は
`network/client` に実装する。NET-014 の制御接続で割り当てたクライアント UDP
ソケットと、`instance.create` が返したインスタンスの UDP エンドポイントを使い、
PoC 標準経路（クライアント → ワーカーインスタンス）の音声パケットを扱う。

### ソケットと疑似入出力の開始・終了

- クライアントは `client.Start` で `ClientConfig.UDP` の範囲から空き UDP
  ソケットを 1 つバインドし、そのエンドポイントを `hello.udpEndpoint` として
  報告する。音声コーデックと `audio.Config` は `ClientConfig.Audio`（任意の
  `MaxPacketSize` / `Version` / `Magic` 上書きを含む）から構築する。
- クライアントが送信側となる `stream.start` を受理したとき（`stream.open` を
  経ないソース側ストリームを含む）、アクティブなクライアント UDP ソケットと
  アクティブなインスタンスの `udpEndpoint` があれば疑似入出力を開始する。
  手動テスト用などでソケット・インスタンスエンドポイントが無い場合は制御だけを
  継続する。標準経路の送信先はインスタンスの `udpEndpoint` とし、UDP ソケットの
  送信元検証にも同じエンドポイントを使う。
- 疑似入出力はストリームごとに 1 つだけ存在する。`stream.close`、
  `connection.remove` 成功、`instance.destroy` 成功、`session.close` 成功、
  `Cleanup`、`Close`、接続断・ハートビート失敗・キャンセルでは、送信処理と
  受信 goroutine を停止し、クライアント UDP ソケットを閉じ、goroutine の終了を
  待ってから最終スナップショットを保存する。停止は冪等で、停止済みでも
  ハングしない。PoC では 1 クライアント 1 ストリームのため、停止後に同じ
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
  蓄積されるか、`ctx` の終了、クライアント終了まで待つ。負の `frames` は
  `ErrInvalidPseudoFrames`、蓄積が目標未満のままクライアントが終了した場合は
  `ErrPseudoOutputIncomplete`（クライアントの終了エラーがある場合は併記）を返す。
- `cmd/plugwith-net-client` / `runtime/network-client` は既存の CLI フラグと
  制御シーケンスを維持し、ストリーム開始後の `-duration` 維持中に上記の
  疑似入出力を実行する。NET-015 では新しい CLI フラグを追加しない（疑似出力
  ファイル用の `-output` は NET-016 で追加、後述）。

## PoC loopback 結合テスト（NET-016 で確定）

Linux ネイティブ環境で 4 プロセスを loopback 上に起動し、PoC 正常系の
制御・音声往復・終了処理を自動検証するハーネスとテストは `network/loopback`
に実装する。

### プロセスハーネスとテスト

- `loopback.BuildBinaries` は `cmd/plugwith-net-central` /
  `cmd/plugwith-net-exec` / `cmd/plugwith-net-worker` /
  `cmd/plugwith-net-client` を一時ディレクトリへビルドする。テストは Linux
  のみで実行し、`-short` と C コンパイラ利用不可の環境では skip する。
  `network/fixture` のネイティブ CLAP `gain` フィクスチャとゴールデン出力を
  使う。
- 中央ノード、実行ノードのスーパーバイザ、実行ノードが起動する実ワーカー、
  クライアントを、それぞれ別の OS プロセスとして起動する。ハーネスは
  `/proc` で PID・親子関係・ソケット FD を観測し、4 プロセス（とハーネス
  自身）の PID がすべて異なること、ワーカーが実行ノードの直接の子プロセスで
  あることを検証する。
- 中央ノードの待ち受けは `127.0.0.1` の空き TCP アドレス、ワーカーと
  クライアントの UDP は `127.0.0.1` の空き UDP ポート（それぞれ専用の
  単一ポート範囲）をハーネスが割り当てる。ループバック以外のネットワークや
  実 JACK / X11 サーバを必要としない。
- 実行ノードの登録完了を観測してからクライアントを起動する。登録と
  クライアント起動が競合し `node_unavailable` になった場合は、期限内に
  クライアントを再試行して登録完了を待つ。
- クライアント CLI で `session.create`、`instance.create`（CLAP `gain` を
  `-plugin` と `-target-node-id` で選択）、`connection.create`、`stream.start`、
  `-duration` 維持、`connection.remove`、`session.close` を順に実行し、正常
  終了コード 0 を確認する。
- クライアントの `-output` が保存した疑似出力 JSON を読み込み、
  `SampleRate` / `Channels` / `FramesPerPacket` / `Packets` / `Frames` /
  `Sent` / `SendErrors` / `Dropped` と、`fixture.CompareSamples` による
  ゴールデン全サンプル（フレーム数・チャンネル数・順序・許容誤差を含む）を
  検証する。
- クライアント終了後にワーカー PID が消え、ワーカー／クライアントの UDP
  ポートが解放され、実行ノードの子プロセスが空であることを確認する。続けて
  実行ノードと中央ノードへ SIGTERM を送り、終了コード 0 で終了して全
  プロセス・TCP 待ち受け・UDP ポートが残らないことを確認する。

### クライアント CLI の疑似出力ファイル

- `config.ClientConfig.OutputPath` とクライアント CLI の `-output`
  フラグ（省略可）を追加する。空ならファイルを書かず、空でない場合は前後
  空白のみや NUL を含むパスを設定エラーで拒否する。
- `runtime/network-client` は制御シーケンス終了後（成功・失敗・キャンセルの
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
ケースは `network/exec/supervisor_worker_test.go` に実装する。外部の JACK /
X11 サーバや実 LAN を必要とせず、`-short` と C コンパイラ利用不可の環境では
loopback テストを skip する。

### プラグインのロード失敗

- 実行ノードの許可カタログに存在しないパス（存在しない `.clap` パス）と、
  内容が不正な `.clap` ファイルをそれぞれ設定し、クライアント CLI から
  `instance.create` を要求する。
- クライアントは終了コード 1 で終了し、stderr に `instance.create` と
  `plugin_load_failed` を含める。失敗した要求でもワーカーはいったん起動される
  ため、PID ファイルで起動を観測し、要求後にワーカーが消滅して実行ノードの
  子プロセスが空になること、ワーカー／クライアントの UDP ポートが解放される
  ことを確認する。実行ノードと中央ノードは落ちず、後続要求を受け付けられる。

### ワーカーのクラッシュ

- 実ワーカーで音声ストリームを開始した後、テストからワーカーへ `SIGKILL` を
  送る。テスト側の `network/client` は中央ノードへ接続し、
  `CreateSession` / `CreateInstance` / `CreateConnection` の成功でストリーム
  開始を確定してからクラッシュさせる。
- 実行ノードは終了を検知し、`event.stream_state`（`state: failed`、
  `code: node_unavailable`）と `event.instance_lost`（`code: node_unavailable`）
  を送る。中央ノードはインスタンスを照合してセッションを `failed` にし、
  両イベントをクライアントへ転送する。クライアントは `Failures()` でエラーを
  受け取り、`stream.close` またはクリーンアップでローカルストリームをクリア
  する。
- クライアントの `Cleanup` 後は接続・セッション・インスタンス・ストリームが
  クリアされ、ワーカー消滅、実行ノードの子プロセス空、ワーカー／クライアント
  UDP ポート解放を確認する。ワーカーの自動再起動は行わない。

### 不正な制御メッセージ

- 実中央ノード・実行ノードを起動した状態で、クライアント未登録の接続から
  `heartbeat` を送ると `invalid_message` の構造化エラーが返り、同じ接続での
  `hello` は成功する。`session.create` のサンプルレート不一致は
  `sample_rate_mismatch` を返し、同じ接続で正しい値の `session.create` は
  成功する。
- raw WebSocket から不正な JSON、未知のメッセージ種別、未対応バージョン、
  binary frame を送ると、該当接続は `StatusPolicyViolation` で閉じられるが、
  中央ノード・実行ノードのプロセスは生存し、新しい接続の `hello` と制御が
  継続できる。不正メッセージは接続単位で拒否し、他接続やプロセスを落とさない。

### 制御タイムアウトとハング時の強制終了

- 実中央ノード・実行ノードを起動し、`network/client` の `RequestTimeout` を
  200ms としてセッション作成後に実行ノードへ `SIGSTOP` を送り、
  `instance.create` を要求するとクライアントへ `ErrTimeout`（タイムアウト）が
  返る。中央ノードと実行ノードは生存し、`SIGCONT` 後にセッションを
  クリーンアップすると、遅れて作成されたインスタンスとワーカーが破棄され、
  UDP ポートとプロセスが残らない。
- `network/exec` の結合テストでは、実ワーカーを `SIGSTOP` してハングさせ、
  短いタイムアウト設定で次を確認する。
  - 起動待ちタイムアウト（`ready` 前）と `instance.create` タイムアウトで、
    `timeout` エラーを返し、ワーカーを強制終了して子プロセスを残さない。
  - `stream.open` / `stream.close` の要求タイムアウトで `timeout` エラーと
    `event.stream_state` / `event.instance_lost` を返し、ワーカーを強制終了して
    UDP ポートを解放する。
  - `instance.destroy` とスーパーバイザ終了（`Close`）の停止タイムアウトで、
    ワーカーを強制終了し、プロセスと UDP ポートを残さない。
- タイムアウト後の遅延応答は破棄され、結果不明のインスタンスはセッション
  終了クリーンアップで破棄する。プロセスは落とさない。

### 後始末・残留確認の共通方針

- 各ケースでクライアント終了後に実行ノードの子プロセスが空、ワーカーと
  クライアントの UDP ポートが解放済みであることを確認する。続けて実行ノードと
  中央ノードを `SIGTERM` で終了し、全プロセス・TCP 待ち受け・UDP ポートが
  残らないことを確認する。
- テストが用意した作業ディレクトリに、テスト入力（ワーカー PID ファイルなど）
  以外の一時ファイルやソケットが残らないことを確認する。ハーネスの一時ビルド
  ディレクトリはテストプロセス終了時に削除する。
- PoC の自動テストでは UDP パケットの損失・順序入れ替えを意図的に発生させない。
  その扱いは未確定のまま PoC 後のデータプレーン実装で決定する。

## PoC 実行手順と LAN 手動確認（NET-018 で確定）

PoC のビルド方法、4 プロセスの起動方法、クライアント CLI の操作例、loopback
自動テストの実行方法、任意の LAN 2 マシン手動確認手順、既知の制限、実施結果を
`docs/network/runbook.md` に記載する。第三者はこの文書の手順だけで PoC を
再現・確認できる。

### ビルドと実行手順

- 4 実行ファイル（`cmd/plugwith-net-central` / `-exec` / `-worker` /
  `-client`）と CLAP `gain` フィクスチャをビルドし、中央ノード・実行ノードを
  手動で起動する。ワーカーは実行ノードが `-worker` に指定された実行ファイルを
  `instance.create` 時に子プロセスとして起動する。クライアント CLI は
  `hello` から `session.close` までを実行し、`-output` に疑似出力 JSON を
  保存する。
- loopback の自動テストは `CGO_LDFLAGS=-L/lib go test ./network/loopback -count=1 -v`
  で実行し、通常の全パッケージテストは `CGO_LDFLAGS=-L/lib go test ./... -count=1`、
  `-short` 時はネイティブフィクスチャと loopback テストを skip する。実 JACK /
  X11 サーバや実 LAN は不要である。

### 任意の LAN 2 マシン手動確認と結果

- マシン A で中央ノード・実行ノード・ワーカー、マシン B でクライアントを動かし、
  マシン A への TCP 7070 と UDP 20000–20099、マシン B への UDP 20100–20199 を
  許可する。`-udp-host` に指定した値がそのまま広告されるため、両マシンとも
  相手から到達可能な個別の LAN IP を指定する。
- クライアントの `-plugin` は実行ノードのカタログ登録パスと完全一致させる。
  マシン B にプラグインファイル自体は不要である。
- この手動確認は任意であり、PoC の合否条件には含めない。実施結果（未実施の
  場合はその旨と理由）は `docs/network/runbook.md` の「実施結果」に記録する。
  2026-12-24 時点では loopback 自動テストは成功、実 LAN 2 マシン間確認は未実施と
  記録している。

### 既知の制限

- Linux ネイティブのみで、Wine / Windows / macOS ワーカーは対象外。
- 複数中央ノードのフェデレーション、IPC 共有グループは対象外。
- 1 プラグインインスタンス（CLAP `gain` フィクスチャ）、1 ストリームのみで、
  複数インスタンス・複数ストリーム・fan-out・循環グラフは対象外。
- 認証・暗号化・NAT 越え・永続化・自動再起動・MIDI・パラメータ・state・GUI・
  JACK ブリッジ・ジッタ調整・クロックドリフト補正・再送・パケット損失や順序
  入れ替えの補正は対象外。信頼できる LAN 上での利用に限定する。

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
| インスタンス | `created` | ワーカー上に生成された | 開始要求を受けたとき | `started` |
| インスタンス | `started` | 音声処理可能な状態 | 停止・破棄されたとき | `stopped` |
| インスタンス | `started` | 同上 | クラッシュ・ロード失敗などが発生したとき | `failed` → `stopped` |
| ストリーム | `created` | ID と設定が割り当てられた | 送受信準備が完了し開始要求を受けたとき | `started` |
| ストリーム | `started` | UDP パケットを送受信している | 停止・終了要求を受けたとき | `stopped` |
| ストリーム | `created` / `started` | 準備または通信中 | エラーが発生したとき | `failed` → `stopped` |

PoC 後の実行環境（Wine prefix、複数中央ノード、IPC 共有グループ）の状態遷移は
未確定とする（第 15 節「未確定事項」参照）。

## 受け入れ条件

### PoC（決定）

- 中央ノード、実行ノードのスーパーバイザ、ワーカー、クライアントの 4 プロセスが
  別プロセスとして起動し、開発者が CLI からセッションを作成してプラグインを
  読み込ませると、ワーカー上で CLAP `gain` フィクスチャのインスタンスが
  生成される。
- クライアントから接続作成とストリーム開始を要求すると、クライアントと
  ワーカーの間で UDP 音声ストリームが開始される。
- クライアントの疑似入力に既知の波形を流すと、クライアントの疑似出力に
  CLAP `gain` フィクスチャの期待変換結果が、テスト対象区間のフレーム数・
  チャンネル数・順序を保って現れ、期待値と一致する。
- 上記の音声往復テストが、同一マシン内の loopback UDP を使った自動テストとして
  実行できる。実 LAN の 2 マシン間確認は任意の手動確認とし、自動テストの合否
  条件には含めない。
- セッション終了またはクライアント終了のあと、ワーカープロセス・UDP ソケット・
  セッション関連リソースが残らず、プロセスが正常終了する。
- プラグインのロード失敗またはワーカーのクラッシュが発生したとき、クライアントへ
  エラーまたは通知が返り、残ったプロセスとリソースが後始末される。
- 不正な制御メッセージまたは制御タイムアウトが発生したとき、エラーが返り、
  プロセスは落ちない。
- 連続 60 秒間のパケット欠落ゼロ、実時間レイテンシのしきい値、JACK からの
  音声入出力は PoC の合否条件に含めない。

### PoC 後（未確定）

- Wine prefix、複数中央ノード、ネイティブ Windows / macOS、IPC 共有グループ、
  MIDI、パラメータ、state、JACK ブリッジ、複数ストリーム・ホスト間接続の
  受け入れ条件は未確定である。各フェーズの着手前に確定する必要がある。

## 例外と失敗時の扱い

### PoC（決定）

| 状況 | 期待される振る舞い | 通知先 |
| --- | --- | --- |
| プラグインのロード失敗 | ワーカーはエラーを返して制御ループを継続し、起動済みのワーカーを終了するのは実行ノード（NET-010）。インスタンス作成はエラーとしてクライアントへ返す | 中央ノード経由でクライアント、実行ノードのログ |
| ワーカーの起動失敗 | インスタンス作成をエラーとして返し、残ったプロセスを後始末する | 中央ノード経由でクライアント、実行ノードのログ |
| ワーカーのクラッシュ | 実行ノードが終了を検知し、依存するセッション・ストリームを失敗させる。ワーカーを自動再起動しない | 中央ノード経由でクライアント、実行ノードのログ |
| セッション終了・クライアント終了 | ストリームを閉じ、インスタンスを破棄し、ワーカーを終了する。ソケットとプロセスを残さない | 実行ノード、中央ノードのログ |
| 不正な制御メッセージ | エラー応答を返す。プロセスは落とさず、可能なら接続を維持する | 要求元、該当ノードのログ |
| 制御操作のタイムアウト | タイムアウトエラーを返す。プロセスは落とさない。結果不明のリソースはセッション終了時に破棄する | 要求元、該当ノードのログ |
| ハングしたワーカーのタイムアウト強制終了 | NET-010 で実装済み。起動待ち・ローカル IPC 要求・停止のタイムアウト超過時にワーカーを強制終了し、インスタンス・ストリームを破棄してエラー／通知を返す（NET-010 節参照） | 要求元、中央ノード（実行ノードのログ） |
| UDP パケットの損失・順序入れ替え | 未確定（loopback の自動テストでは通常発生しない。厳密な振る舞いは実装時に決定） | — |

### PoC 後（仮定・未確定）

- Wine / Windows / macOS のワーカー障害、IPC 共有グループの障害、中央ノード間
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
含まれない（「CLAP `gain` フィクスチャと期待出力」参照）。ワーカーのローカル
制御 IPC のフレーミング・メッセージ型・ライフサイクルは NET-006 で確定済みで
あり、下表には含まれない（「ワーカープロセスとローカル制御 IPC」参照）。
ワーカーのプラグイン読み込み境界（`runtime/pluginhost.Hosted`）と音声処理・
インスタンスライフサイクルは NET-007 で確定済みであり、下表には含まれない
（「ワーカーでの CLAP プラグイン読み込みと音声処理」参照）。ワーカーの
UDP ソケット・エンドポイント報告・音声ストリーム制御とパケット処理は
NET-008 で確定済みであり、下表には含まれない（「ワーカーの UDP 音声ストリーム」
参照）。実行ノードの WebSocket 登録・カタログ公開・ハートビートと切断時の
後始末は NET-009 で確定済みであり、下表には含まれない（「実行ノードの
WebSocket 登録とカタログ公開」参照）。実行ノードのワーカー起動・監視・ローカル
IPC 中継とハング時のタイムアウト強制終了は NET-010 で確定済みであり、下表には
含まれない（「実行ノードのワーカー起動・監視とローカル IPC 中継」参照）。
中央ノードの WebSocket サーバ・ノード登録・死活監視・ノード送信は NET-011 で
確定済みであり、下表には含まれない（「中央ノードの WebSocket サーバとノード登録」参照）。
中央ノードのセッション・インスタンス管理と実行ノードへの中継は NET-012 で
確定済みであり、下表には含まれない（「中央ノードのセッションとインスタンス管理」参照）。
中央ノードの接続・ストリーム管理、ストリーム ID 割り当て、両端の
`stream.open` / `stream.start` / `stream.close` 制御とロールバックは NET-013 で
確定済みであり、下表には含まれない（「中央ノードの接続とストリーム管理」参照）。
クライアント CLI の制御シーケンス、設定フラグ、エラー終了・クリーンアップ、
接続/ストリーム要求ハンドラは NET-014 で確定済みであり、下表には含まれない
（「クライアント CLI の制御シーケンス」参照）。クライアントの固定疑似入力、
UDP 音声送受信、受信検証、疑似出力取得、停止時のソケット・goroutine 解放は
NET-015 で確定済みであり、下表には含まれない（「クライアントの疑似入出力と
UDP 音声送受信」参照）。PoC loopback 結合テストのプロセスハーネス・検証項目と
クライアントの疑似出力ファイル出力は NET-016 で確定済みであり、下表には
含まれない（「PoC loopback 結合テスト」参照）。異常系・終了処理の結合テスト
（ロード失敗、ワーカークラッシュ、不正制御、制御タイムアウト、ハング時の
強制終了、残留確認）と PoC で UDP パケット損失・順序入れ替えを扱わない判断は
NET-017 で確定済みであり、下表には含まれない（「異常系・終了処理の結合テスト」
参照）。PoC 実行手順・既知の制限・任意の LAN 手動確認手順と結果記録方法は
NET-018 で確定済みであり、下表には含まれない（「PoC 実行手順と LAN 手動確認」
参照）。

| 論点 | 決定者 | 期限 | 決まらない場合の影響 |
| --- | --- | --- | --- |
| UDP パケットの損失・順序入れ替え時の扱い（破棄・無音補完・エラーなど） | plugwith 開発者 | データプレーン実装前 | loopback 以外での挙動が未定義になる |
| UDP ソケットの所有方式（ワーカーごと / ノード共有 / ストリームごと） | plugwith 開発者 | 複数ストリーム・複数インスタンス実装前 | エンドポイントの交換方法とファイアウォール要件が決まらない |
| 制御プレーンの state 転送方式（JSON base64 / binary frame chunk） | plugwith 開発者 | state 機能実装前 | 大きな state の上限と転送手順が決まらない |
| Wine prefix の選択方法とアーキテクチャ対応 | plugwith 開発者 | Wine フェーズ実装前 | Windows 版ワーカーをどの環境へ配置するか決まらない |
| Wine ワーカーの粒度と IPC 共有（prefix 単位 / インスタンス単位、`shared-process` / `shared-ipc-domain`） | plugwith 開発者 | Wine / IPC 共有フェーズ実装前 | プラグイン間 IPC が必要な Windows プラグインを扱えない |
| IPC 共有グループの構成（セッション内同一ノード限定、ポリシー決定元、グループ内音声エッジ） | plugwith 開発者 | IPC 共有グループ実装前 | IPC 共有の対象と配置制約が実装者ごとにぶれる |
| Windows / macOS ワーカーのビルド方式とプラットフォーム別ローダ・バンドル対応 | plugwith 開発者 | ネイティブ Windows / macOS フェーズ実装前 | クロスプラットフォームのワーカーをビルド・ロードできない |
| 複数中央ノードの構成（静的メッシュ、入口中央ノード、セッション・インスタンスの所有権） | plugwith 開発者 | 複数中央ノードフェーズ実装前 | クロス中央ノードのカタログ統合・セッション・ストリーム配布が決まらない |
| クロスプラットフォームの UDP 到達性（直接 UDP のみ / 中継 / サイト間 VPN 前提） | plugwith 開発者 | クロスプラットフォームセッション実装前 | UDP 到達不能時の扱いと中央ノードの役割が決まらない |
| クロックドリフト・ジッタ対策（フレーム挿入・間引き / 適応リサンプラ / 割り切り） | plugwith 開発者 | 長期セッション・LAN 品質フェーズ前 | 長時間動作時の音質・安定性の基準が決まらない |
| 中央ノードの永続化と障害復旧（メモリのみ + fail-closed / 永続化 + 再接続復元） | plugwith 開発者 | 運用検討・PoC 後設計まで | 中央ノード再起動時のセッション消失と復旧手順が決まらない |
| クライアント CLI の PoC 後 v1 スコープ（単一プラグイン + JACK ブリッジ / セッションファイルでグラフ全体を記述） | plugwith 開発者 | PoC 後のクライアント v1 実装前 | クライアント CLI のコマンド体系とグラフ記述方法が決まらない |
| リモート GUI の扱い（制御メッセージ転送 / 実行ノードの画面転送 / 対象外） | plugwith 開発者 | 必要になった時点 | GUI 転送の設計が決まらない。音声経路と独立のため PoC には影響しない |
| PoC 以降の各フェーズの受け入れ条件 | plugwith 開発者 | 各フェーズ着手前 | 各フェーズの完了判定ができない |

未確定事項の決定者はすべて plugwith 開発者（または実装担当者）とする。
PoC の未確定事項のうち 1 件（UDP パケットの損失・順序入れ替え時の扱い）は
`docs/network/0000-poc.md` と同一の内容である。
