# NET-009 実行ノードの WebSocket 登録とカタログ公開

- 日付: 2026-12-24
- ブランチ: `network-poc-009`
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-009
- スコープ: `network/exec`、`runtime/network-exec`、`cmd/plugwith-net-exec`、`docs/network/spec.md`、`docs/tasks/done/2026-12-24_001_network.md`

## 目的

NET-009 として、実行ノードのスーパーバイザが中央ノードへ WebSocket 接続し、
`hello` / `welcome` 登録、ハートビート、設定で許可されたプラグインのカタログ
公開、接続断・ハートビート途切れ時の後始末を実装する。テスト用中央ノードへ
登録して `gain` フィクスチャがカタログに含まれ、ハートビートを送信し、
接続断やハートビート失敗で登録状態が解除されてプロセスがハングしないことを
自動テストで確認する。

## 実装

### `network/exec`

- `catalog.go`（新規）
  - `Options`、既定値、エラー種別を定義した。
    - 既定値: `DefaultHeartbeatInterval` 1 秒、`DefaultHeartbeatTimeout`
      3 秒、`DefaultRequestTimeout` 5 秒、`DefaultConnectTimeout` 5 秒、
      `DefaultIDPrefix` `exec-`。
    - エラー: `ErrInvalidOptions`、`ErrRegistration`、
      `ErrHeartbeatTimeout`、`ErrHeartbeatFailed`。
    - 負のオプション値を `ErrInvalidOptions` で拒否する。
  - `BuildCatalog` を追加し、設定済み `ExecConfig.PluginPaths` の順序を保って
    `format.Detect` で形式を判定し、`proto.CatalogEntry`（`format`、拡張子を
    除いたベース名の `name`、設定パスの `path`）を作る。プラグインの
    ネイティブコードはロードせず、`id` は空のまま公開する。
  - カタログに含まれる形式を重複なく設定順に並べる capabilities 生成と、
    カタログ・設定のコピー返却ヘルパーを追加した。
- `supervisor.go`（新規）
  - `Start` で設定検証・オプション検証・カタログ構築の後に
    `network/transport.Dial` で中央ノードへ接続し、最初の要求として
    `hello`（`role: exec`、`name: NodeID`、`capabilities`、`catalog`）を送る。
    `udpEndpoint` は省略し、UDP 範囲は NET-010 用に設定として保持する。
  - `welcome` の `nodeId` / `centralId` を保持し、登録後のノード ID を
    ハートビートの `nodeId` に使う。登録失敗時は接続を閉じて
    `ErrRegistration` をラップしたエラーを返す。
  - ハートビートループを追加し、成功応答 `heartbeat.ack` を確認する。
    タイムアウトは `ErrHeartbeatTimeout`（`transport.ErrTimeout` と
    `context.DeadlineExceeded` を包含）、エラー応答などは
    `ErrHeartbeatFailed` として終了する。
  - 中央ノードからの要求は `Options.Handler` へ委譲し、イベントは
    `Options.Events` へ到着順に渡す。イベント購読者がいない場合も読み捨てて
    受信ループを止めない。
  - 接続断・ハートビート失敗・`Close`・親コンテキストキャンセルで接続を閉じ、
    ハートビート・イベント処理を停止して `Done` を閉じる。正常終了は `Err`
    が nil、接続断・ハートビート失敗は対応エラーを返す。`Close` は冪等で、
    `Wait` と `Run` を追加した。

### `runtime/network-exec` と `cmd/plugwith-net-exec`

- `runtime/network-exec/main.go`（新規）
  - `Main` で `signal.NotifyContext` により SIGINT / SIGTERM を扱い、
    `runCLI` で `config.ParseExec` のフラグを解析して `network/exec.Run` を
    実行する。`-h` / `--help` は終了コード 0、設定・引数エラーは stderr 出力で
    終了コード 2、登録・接続・ハートビートの実行時エラーは stderr 出力で
    終了コード 1 とする。
  - テストから短いハートビート設定を使えるよう `runCLIWithOptions` を追加し、
    `Run(ctx, args, opts, stderr)` を公開した。
- `cmd/plugwith-net-exec/main.go`（新規）
  - `networkexec.Main(os.Args[1:])` を呼び出して終了コードを返す薄い実行
    ファイルを追加した。

### テスト

- `network/exec/supervisor_test.go`（新規）
  - `TestBuildCatalog`: 設定順の `clap` / `vst3` カタログ、空・空白・NUL パス、
    非プラグインファイルのエラーを検証した。
  - `TestBuildCatalogGainFixture`: 実 CLAP `gain` フィクスチャをビルドして
    カタログが `clap` / `gain` / 実パスを含むことを検証した
    （`-short`・非 Linux・コンパイラ不在時は skip）。
  - `TestSupervisorRegistersPublishesCatalogAndHeartbeats`: テスト用中央ノード
    への `hello` 登録、カタログ・capabilities・設定コピー、`welcome` の
    ノード ID 使用、複数ハートビート、`Close` の冪等性とハートビート停止、
    接続クローズを検証した。
  - `TestRunStopsCleanlyOnContextCancel`: コンテキストキャンセルで `Run` が
    正常終了し接続を閉じることを検証した。
  - `TestSupervisorConnectionLossCleansUp`: 中央ノード側からの切断で
    `transport.ErrDisconnected` 終了し `Close` がハングしないことを検証した。
  - `TestSupervisorHeartbeatTimeoutAndFailure`: 応答なしのハートビート
    タイムアウト（`ErrHeartbeatTimeout` / `transport.ErrTimeout` /
    `context.DeadlineExceeded`）とエラー応答（`ErrHeartbeatFailed` と
    `node_unavailable`）を検証した。
  - `TestStartFailuresCleanUp`: 不正設定、7 種類の負のオプション、
    `hello` 拒否時の接続クローズ、接続先不在を検証した。
  - `TestSupervisorHandlesCentralRequestsAndEvents`: 中央ノード起点の要求を
    `Options.Handler` で処理し、イベントを順序どおり `Options.Events` へ
    届けることを検証した。
- `runtime/network-exec/main_test.go`（新規）
  - `TestRunCLIHelpAndConfigErrors`: `-h` の終了コード 0 と、引数なし・未知
    フラグ・不正 URL・空白のみのノード ID・余分な位置引数の終了コード 2 を
    検証した。
  - `TestRunCLIConnectsAndCleansUpOnCancel`: テスト用中央ノードへの CLI 登録、
    `hello` のノード ID・カタログ・capabilities・空 ID・`udpEndpoint` 省略、
    ハートビート後のキャンセルによる終了コード 0 と接続クローズを検証した。
  - `TestRunCLIRegistrationFailureExitCode`: `hello` エラー応答時の終了コード 1
    と stderr 内容を検証した。
  - `TestRunUsesOptionsAndStopsOnCancel`: `Run` のオプション反映とキャンセル
    終了を検証した。
  - `TestRunRejectsInvalidConfig`: 必須フラグ欠落を検証した。

### ドキュメント

- `docs/network/spec.md`
  - 「実行ノードの WebSocket 登録とカタログ公開（NET-009 で確定）」を追加し、
    `network/exec` / `runtime/network-exec` / `cmd/plugwith-net-exec` の分担、
    設定とカタログ生成（`format.Detect`、`id` 省略、ネットワークからのパス
    追加禁止）、`hello` / `welcome`、ハートビート既定値とエラー、要求ハンドラ・
    イベント処理、接続断・終了処理、CLI 終了コードとシグナル処理を記載した。
  - 未確定事項の前置きに NET-009 確定済みを追記した。
- `docs/tasks/done/2026-12-24_001_network.md`
  - ステータスを NET-001〜NET-009 完了に更新し、NET-009 に完了状態を追記した。

## テスト

テスト実行はすべて Caster に委譲し、手元ではテストを実行しなかった。

- Caster 1 回目: 不合格（FAIL）。
  - 必須指摘 1: `runtime/network-exec/main_test.go` の
    `TestRunCLIHelpAndConfigErrors` が `{"-plugin", "gain.clap"}` を設定エラー
    （終了コード 2）として期待していたが、`PluginPaths` の実在確認は設定検証で
    行わないため有効設定であり、既定中央ノードへの接続失敗で終了コード 1 に
    なっていた。
  - 必須指摘 2: `runtime/network-exec/main_test.go` の
    `TestRunCLIConnectsAndCleansUpOnCancel` が、テスト用中央ノードの `hello`
    ハンドラが `helloCh` へ通知した直後、`Welcome` 応答返却前にキャンセルして
    いたため、登録が `context canceled` で失敗し終了コード 1 になっていた。
  - 非ブロッカー提案として、実フィクスチャを使った `hello` カタログ確認、
    空カタログ ID / `udpEndpoint` 省略 / `context.DeadlineExceeded` 包含の
    明示アサーション、`Options` 全負値検証、`pluginName` 境界値の明確化が
    挙げられた。
  - 対応: 不正設定テストを実際に設定エラーになる不正 URL・空白ノード ID の
    ケースへ変更した。CLI 接続テストはハートビート受信を待ってからキャンセル
    するよう修正し、テスト用に `runCLIWithOptions` を追加して短い間隔を使った。
    あわせてカタログ ID 空・`udpEndpoint` 省略・`DeadlineExceeded` 包含の
    アサーションと、`Options` の全負値フィールドの検証を追加した。
- Caster 2 回目: 合格（PASS）。修正必須の指摘なし。
  - `gofmt -l network/exec runtime/network-exec cmd/plugwith-net-exec` 出力なし、
    `git diff --check` と未追跡ファイルの空白チェック成功、
    `CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./network/exec ./runtime/network-exec -count=1 -race -v`
    が全テスト成功（SKIP なし）。
  - `network/exec`・`runtime/network-exec` の `-count=20` と
    `-race -count=10` がすべて成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`、全件 `-count=1`、
    `-race -count=1` が全パッケージ成功。
  - `plugwith-net-exec` のビルド、`-h` / `--help` 終了コード 0、設定・引数
    エラー終了コード 2、接続失敗終了コード 1 と stderr を確認した。
  - `docs/network/spec.md` NET-009 節と `docs/tasks/done/2026-12-24_001_network.md` の完了状態が
    実装・テストと整合していることを確認した。
  - 実プロセスへの SIGINT / SIGTERM 送出によるプロセスレベル確認は、テスト用
    中央ノード CLI が未実装のため未実施。コンテキストキャンセルテストと
    `Main` の `signal.NotifyContext`、CLI ビルド・終了コード実測で代替した。
  - 非ブロッカーの改善余地として、Close 後のハートビート記録タイミングの
    さらなる同期、capabilities の複数形式・重複排除テスト、`Events == nil` /
    `Handler == nil` の明示テスト、仕様の `Options` 負値列挙の補足が挙げられた。

## 動作

- `plugwith-net-exec` は `ExecConfig` の `CentralURL`・`NodeID`・`PluginPaths`・
  `WorkerPath`・UDP 範囲・音声設定を検証し、中央ノードへ WebSocket 接続して
  `hello`（`role: exec`、設定ノード ID、CLAP `gain` を含む設定順カタログ、
  形式 capabilities）を送る。
- 応答 `welcome` の `nodeId` を登録後のノード ID としてハートビートを定期送信し、
  `heartbeat.ack` を待つ。接続断・ハートビートタイムアウト・エラー応答・
  コンテキストキャンセル・`Close` のいずれでも接続と goroutine を解放して
  終了し、ハングしない。
- カタログは設定許可パスのみから作られ、ネットワーク経由で任意のパスを追加
  できない。NET-009 ではプラグインのネイティブコードをロードせず、UDP
  ソケットも開かない。
- 既存のプラグイン読み込み・JACK・ラッパー・ワーカー・制御プレーン挙動には
  影響しない（新規パッケージ・実行ファイルとドキュメント更新のみ）。

## 残スコープ

- 実行ノードのワーカー起動・監視とローカル IPC 中継は NET-010。
- 中央ノードの WebSocket サーバとノード登録・死活監視は NET-011。
- セッション・インスタンス・接続・ストリーム管理は NET-012 以降。
- 非ブロッカーの改善余地: Close 後のハートビート記録同期、複数形式
  capabilities と `Events == nil` / `Handler == nil` の追加テスト、仕様の
  `Options` 負値列挙の補足、実プロセスでの SIGINT / SIGTERM テスト。

## 変更ファイル

- `network/exec/catalog.go`
- `network/exec/supervisor.go`
- `network/exec/supervisor_test.go`
- `runtime/network-exec/main.go`
- `runtime/network-exec/main_test.go`
- `cmd/plugwith-net-exec/main.go`
- `docs/network/spec.md`
- `docs/tasks/done/2026-12-24_001_network.md`
- `docs/logs/2026-12-24_001_net-009-exec-websocket-catalog.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(network): add exec node WebSocket registration and catalog

- add network/exec supervisor with hello/welcome registration, allowlisted plugin catalog, heartbeat, handlers/events, and clean disconnect handling
- add runtime/network-exec CLI application and cmd/plugwith-net-exec with config validation, signal handling, and exit codes
- add catalog, registration, heartbeat failure, connection loss, CLI, and event tests
- document the NET-009 exec supervisor contract and mark NET-009 complete
- add NET-009 work log
```
