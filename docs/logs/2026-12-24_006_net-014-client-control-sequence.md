# NET-014 クライアント CLI の制御シーケンス

- 日付: 2026-12-24
- ブランチ: `network-poc-014`
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-014
- スコープ: `network/client`、`runtime/network-client`、`cmd/plugwith-net-client`、`network/config`、`docs/network/spec.md`、`docs/tasks/done/2026-12-24_001_network.md`

## 目的

NET-014 として、クライアントが CLI から中央ノードへ接続し、`hello`、
`session.create`、`instance.create`（CLAP `gain` フィクスチャ選択）、
`connection.create`、ストリーム開始・停止、`session.close` を順に実行できる
制御シーケンスを実装する。応答待ち、エラー表示、終了コード、制御タイムアウト、
正常終了・異常終了・キャンセルの各経路でのリソース破棄を扱う。疑似入出力と
UDP 音声送受信は NET-015 のスコープとして分離した。

## 実装

### `network/client`（新規）

- `Client` と `Start(ctx, cfg, opts)` を追加した。
  - `cfg.UDP` の範囲から空き UDP ソケットを 1 つバインドしてローカル
    エンドポイントとし、WebSocket 接続後に `hello`（`role: client`、
    `name: NodeID`、`capabilities: ["audio"]`、`udpEndpoint`）を送る。
  - `welcome.nodeId` / `centralId` を保持し、登録失敗時は接続と UDP ソケットを
    解放して `ErrRegistration` をラップして返す。
  - ハートビート（既定 1 秒間隔・3 秒タイムアウト）、イベント配送、
    `Done` / `Err` / `Wait` / `Close` のライフサイクルを実行ノードと同様に実装。
  - 接続断・ハートビート失敗・終了時に UDP ソケットと goroutine を解放する。
- `Options` に `HeartbeatInterval` / `HeartbeatTimeout` / `RequestTimeout`
  （既定 10 秒）/ `ConnectTimeout`（既定 5 秒）/ `CleanupTimeout`（既定 5 秒）/
  `IDPrefix` / `Handler` / `Events` / `EventBuffer` / `MaxMessageBytes` /
  `WriteTimeout` を追加し、負の値は `ErrInvalidOptions` で拒否する。
- 制御操作メソッドを追加した。
  - `CreateSession`: 設定サンプルレートで `session.create` を送り、ID と状態
    （空または `configuring`）を検証して保持する。
  - `CreateInstance`: セッション・音声パラメータ・プラグイン選択・任意 target
    で `instance.create` を送り、ID と状態（空または `created`）を検証する。
  - `CreateConnection`: 送信元を割り当てクライアントノード ID、宛先を
    インスタンス ID、音声パラメータを設定値として `connection.create` を送り、
    接続 ID・ストリーム ID・状態（空または `started`）を検証する。
  - `RemoveConnection`: `connection.remove` でストリームを停止し、接続と一致
    ストリームをクリアする。
  - `DestroyInstance`: `instance.destroy` の結果を検証し、インスタンス・接続・
    ストリームをクリアする。
  - `CloseSession`: `session.close` の ID・状態（空または `stopped`）を検証し、
    セッション関連状態をクリアする。
  - `Cleanup`: 残っている接続停止とセッション終了を `CleanupTimeout` 内で順に
    ベストエフォート実行し、すでに閉じた `unknown_*` は完了扱いにする。
    `session.close` 成功時は中央ノード側で接続も破棄されるため接続停止の失敗を
    吸収する。`Cleanup` は排他し、モニタ終了時と明示呼び出しの重複を防ぐ。
- サーバー起点の `stream.open` / `stream.start` / `stream.close` を組み込みで
  処理し、それ以外は `Options.Handler` へ委譲する。
  - `stream.open` は `media: audio`、非 0 `streamId`、設定とのサンプルレート・
    チャンネル・フレーム数一致を検証し、二重オープンを拒否する。
  - クライアントは標準経路で送信側のため、`stream.open` なしの
    `stream.start` をソース側ストリームとして受理する。ID 不一致・二重開始・
    0 ID を拒否する。
  - `stream.close` は一致ストリームを閉じて `stopped` を返し、存在しない場合は
    `unknown_instance` を返して中央ノードの既閉扱いと整合させる。
- イベント処理でアクティブなセッション／インスタンス／ストリームに該当する
  `event.instance_lost` と `event.stream_state(failed)` を検証し、`Failures()`
  チャネルへ通知する。クリーンなキャンセルや `Close` 時は接続を閉じる前に
  ベストエフォートのクリーンアップを実行し、接続断時は中央ノードの切断
  クリーンアップに任せる。キャンセルと障害が競合した場合は障害を優先して
  終了エラーへ反映する。

### `runtime/network-client` / `cmd/plugwith-net-client`（新規）

- `Main`、`runCLI` / `runCLIWithOptions`、`Run(ctx, args, opts, stderr)` を
  既存プロセスと同様に提供した。
- CLI は `config.ParseClient` で設定を解析し、次の順で制御シーケンスを実行する。
  1. `hello` 登録
  2. `session.create`
  3. `instance.create`（CLAP 固定、`-plugin` / `-plugin-id`、任意で
     `-target-node-id`）
  4. `connection.create`
  5. `-duration` が正ならストリーム維持中にイベント失敗・接続断・キャンセルを
     監視
  6. `connection.remove`
  7. `session.close`
- 通常終了・異常終了のどちらでも `Cleanup` で残存接続・セッションを後始末し、
  制御接続と UDP ソケットを閉じる。`client.Start` 中を含む親コンテキストの
  キャンセルはクリーンアップ後に正常終了とする。
- `-h` / `--help` は終了コード 0、フラグ・設定・プラグイン未指定エラーは
  stderr 出力で終了コード 2、実行時・制御・タイムアウト・イベント失敗は
  操作名と構造化エラーを含む stderr 出力で終了コード 1 とする。

### `network/config`

- `ClientConfig` に任意の制御用フィールド `PluginPath` / `PluginID` /
  `TargetNodeID` / `Duration` を追加した。既定値は空・`0` で、既存の
  `ParseClient(nil)` の既定設定互換を維持する。
- `ParseClient` に `-plugin` / `-plugin-id` / `-target-node-id` / `-duration` を
  追加し、指定値の空白・NUL・改行と負の `Duration` を検証する。

### テスト

- `network/client/client_test.go`（新規）
  - 中央ノード＋テスト用実行ノードで `hello` → セッション → インスタンス →
    接続作成 → ストリーム開始 → 接続削除 → セッション終了 → 接続/UDP 解放まで
    の制御シーケンスと中央ノードスナップショットを検証。
  - 登録失敗時の UDP 解放、`session.create` タイムアウト、インスタンス作成失敗
    時の後始末、接続作成失敗時のロールバックと後始末、負のオプション拒否、
    ハートビート送信・タイムアウト、ストリーム失敗／インスタンスロストイベント、
    `instance.destroy` を検証。
- `network/client/stream_test.go`（新規）
  - `stream.open` の音声パラメータ・media 検証、二重オープン、`stream.start` の
    ソース受理・二重開始・ID 不一致、`stream.close` の成功・未オープン、
    ハンドラ委譲と既定エラー、オプション既定値・検証を確認。
- `runtime/network-client/main_test.go`（新規）
  - `-h` / `--help`、必須プラグイン選択・設定エラーの終了コード 2、正常な
    制御シーケンスと待ち時間、実行ノード呼び出し順、UDP ポート解放、
    インスタンス作成失敗時の終了コード 1 と後始末、ストリーム中のキャンセル、
    `client.Start` 中のキャンセル、イベント失敗、制御タイムアウト、
    `Run` の設定・オプション検証を確認。
- `network/config/config_test.go`
  - クライアント制御フラグの解析と `ClientConfig.Validate` の追加検証を追加。

### ドキュメント

- `docs/network/spec.md`
  - NET-004 の `ClientConfig` / クライアント CLI フラグに NET-014 の追加項目を
    反映し、クライアント実行時のプラグイン選択必須と CLAP 固定を明記。
  - 「クライアント CLI の制御シーケンス（NET-014 で確定）」を追加し、
    `network/client` / `runtime/network-client` / `cmd/plugwith-net-client` の
    接続・ハンドラ・操作メソッド・クリーンアップ・CLI 順序・終了コードを記載。
  - 未確定事項の前置きに NET-014 確定済みを追記。
- `docs/tasks/done/2026-12-24_001_network.md`
  - ステータスを NET-001〜NET-014 完了に更新し、NET-014 に完了状態を追記。

## テスト

最終的なテスト実行とレビューは subagent Caster に委譲した。

- Caster 1 回目: 不合格（FAIL）。
  - 必須指摘 1: `runtime/network-client/main_test.go` のクライアントノード削除
    確認 3 箇所が即時評価のため、`-race -count=5 -shuffle=on` で
    `TestRunCLICompleteControlSequenceAndCleanup` が間欠的に失敗する。中央ノードの
    ノード削除は接続終了監視 goroutine 側のため、終了直後は一時的に残る。
  - 必須指摘 2: `client.Start` 中の親コンテキストキャンセルが `run` 側で
    `ctx.Err()` 判定されず終了コード 1 になり、仕様の「キャンセル時は正常終了」に
    反する。
  - 非ブロッカー: `Cleanup` の `removeErr` 扱い、`waitCause` の競合時障害優先、
    `stream.open` の media 検証、`Failures` バッファ、`stream.start` の 0 ID
    検証、追加テスト観点。
  - 対応: 3 箇所を `waitUntil` ポーリングへ変更し、`client.Start` エラー時に
    `ctx.Err() != nil` なら nil を返すよう修正して `Start` 中キャンセルのテストを
    追加した。併せて非ブロッカー所見のうち実装側の項目を修正し、
    ハートビートタイムアウト・`instance_lost`・`DestroyInstance`・`stream.open` の
    media/ID 検証テストを追加した。
- Caster 2 回目: 合格（PASS）。必須指摘なし。
  - `gofmt -l network/client runtime/network-client cmd/plugwith-net-client network/config`
    出力なし、`git diff --check` 成功、`CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./network/client ./runtime/network-client ./network/config -race -count=1 -v`
    は全件成功、`-race -count=5 -shuffle=on` も全パッケージ成功で flaky なし。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` が全パッケージ成功。
  - 前回必須指摘 2 件の解消と、NET-014 仕様との整合性、異常系・境界値テストを
    確認。追加の変更要求なし。

## 動作

- クライアントは設定された UDP 範囲からローカルエンドポイントを確保して
  `hello` を送り、中央ノードの割り当て ID を保持する。CLI はセッション作成、
  CLAP プラグイン選択によるインスタンス作成、クライアント送信元・ワーカー
  インスタンス宛先の接続作成、任意の維持時間、接続削除、セッション終了を
  順に実行する。
- 中央ノードから送られる `stream.open` / `stream.start` / `stream.close` に
  応答し、接続作成・削除の順序どおりにアクティブストリームを開始・停止する。
- 正常終了・異常終了・制御タイムアウト・キャンセルの各経路で接続とセッションを
  後始末し、制御 WebSocket と UDP ソケットを残さない。既存の中央ノード・
  実行ノード・ワーカー・設定の挙動には影響しない。

## 残スコープ

- クライアントの疑似入出力と UDP 音声送受信は NET-015。
- PoC loopback 結合テストと異常系結合テストは NET-016 / NET-017。

## 変更ファイル

- `network/client/client.go`（新規）
- `network/client/stream.go`（新規）
- `network/client/client_test.go`（新規）
- `network/client/stream_test.go`（新規）
- `runtime/network-client/main.go`（新規）
- `runtime/network-client/main_test.go`（新規）
- `cmd/plugwith-net-client/main.go`（新規）
- `network/config/config.go`
- `network/config/parse.go`
- `network/config/config_test.go`
- `docs/network/spec.md`
- `docs/tasks/done/2026-12-24_001_network.md`
- `docs/logs/2026-12-24_006_net-014-client-control-sequence.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(network): add client control sequence CLI

- add network/client control connection with hello registration, UDP endpoint allocation, heartbeat, event handling, stream request handlers, and session/instance/connection lifecycle methods
- add plugwith-net-client CLI sequence from session.create through connection.remove/session.close with duration wait, timeout handling, error exit codes, and cleanup on normal, error, and cancellation paths
- add client control flags and validation for plugin selection, target node, and stream duration
- add control sequence, error, timeout, event, cancellation, stream handler, and config tests
- document the NET-014 client control sequence contract and mark NET-014 complete
- add NET-014 work log
```
