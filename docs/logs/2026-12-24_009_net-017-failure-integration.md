# NET-017 異常系・終了処理の結合テスト

- 日付: 2026-12-24
- ブランチ: `network-poc-017`
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-017
- スコープ: `network/loopback/failure_test.go`、`network/exec/supervisor_worker_test.go`、`docs/network/spec.md`、`docs/tasks/done/2026-12-24_001_network.md`

## 目的

NET-017 として、PoC の最小限の異常系と終了処理を loopback 上で自動検証する
結合テストを追加した。プラグインのロード失敗、ワーカークラッシュ、不正な
制御メッセージ、制御タイムアウト、ハング時のタイムアウト強制終了、および
各ケース後のプロセス・ソケット・一時ファイルの残留確認を対象とする。

## 実装

### `network/loopback/failure_test.go`（新規）

- 実中央ノード・実行ノードとワーカーを使う loopback テスト用の補助関数を
  追加した。
  - `requireLoopbackEnvironment`: `-short`、非 Linux、C コンパイラ利用不可の
    環境では skip し、NET-016 で確定した loopback テストの条件と揃えた。
  - `waitExecCatalogReady`: 未登録プラグインを指定した `instance.create` の
    応答が `node_unavailable` から `plugin_not_found` に変わることで、実行
    ノードのカタログ登録完了を確認する。
  - `runLoopbackClient`: クライアントプロセスの終了コード・stderr・ワーカー
    PID を回収し、登録直後の `node_unavailable` 競合時は期限内に再試行する。
  - 作業ディレクトリ、UDP ポート、プロセス終了、TCP 待ち受け解放を検証する
    補助処理を追加した。
- `TestPoCLoopbackPluginLoadFailureAndCleanup`
  - 存在しない `.clap` パスと内容が不正な `.clap` ファイルの 2 ケースを
    検証する。
  - クライアントは終了コード 1、stderr に `instance.create` と
    `plugin_load_failed` を含む。ワーカーが起動後に消滅し、実行ノードの
    子プロセスが空、ワーカー／クライアントの UDP ポートが解放されることを
    確認する。
  - 失敗後にもう一度クライアント要求を送り、同じエラーで後始末されて
    実行ノードが後続要求を受け付けられることを確認する。
  - 中央ノード・実行ノードは生存し、`SIGTERM` 後にプロセス・TCP 待ち受け・
    UDP ポートが残らず、作業ディレクトリに PID ファイル以外の残留物がない
    ことを確認する。
- `TestPoCLoopbackInvalidControlMessagesAndSurvival`
  - 未登録接続からの `heartbeat` は `invalid_message` を返し、同じ接続での
    `hello` は成功することを確認する。
  - サンプルレート不一致の `session.create` は `sample_rate_mismatch` を返し、
    同じ接続で正しい `session.create` が成功することを確認する。
  - raw WebSocket から不正 JSON、未知のメッセージ種別、未対応バージョン、
    binary frame を送ると `StatusPolicyViolation` で接続だけが閉じられ、
    中央ノード・実行ノードは生存して新しい接続の `hello` が成功することを
    確認する。
- `TestPoCLoopbackWorkerCrashNotifiesClientAndCleansUp`
  - 実中央ノード・実行ノード・ワーカーを起動し、テスト側の `network/client`
    でストリーム開始まで成功させてからワーカーへ `SIGKILL` を送る。
  - 実行ノードが `event.stream_state`（`failed`、`node_unavailable`）と
    `event.instance_lost`（`node_unavailable`）を送り、中央ノードが照合して
    クライアントへ転送すること、`Failures()` でエラーを受け取ることを確認する。
  - ストリームがクリアされ、ワーカー消滅、実行ノードの子プロセス空、
    ワーカー／クライアントの UDP ポート解放、クライアント状態のクリア、
    作業ディレクトリの残留なし、中央ノード・実行ノード終了後の TCP 解放を
    確認する。
- `TestPoCLoopbackControlTimeoutAndCleanup`
  - 実中央ノード・実行ノードを起動し、セッション作成後に実行ノードへ
    `SIGSTOP` を送り、200ms の `RequestTimeout` で `instance.create` を
    要求するとタイムアウトエラーが返り、クライアントへインスタンスが登録
    されないことを確認する。
  - 中央ノード・実行ノードは生存し、`SIGCONT` 後に遅れて作成された
    インスタンスをセッションのクリーンアップで破棄し、ワーカー消滅・子
    プロセス空・UDP ポート解放・作業ディレクトリの残留なしを確認する。

### `network/exec/supervisor_worker_test.go`

- `TestSupervisorHungWorkerTimeoutsForceKillAndNotify` に、実ワーカーを
  `SIGSTOP` してハングさせた場合の停止系タイムアウトを追加した。
  - `stream close timeout`: `stream.close` が `timeout` を返し、
    `event.stream_state`（failed / timeout）と `event.instance_lost`
    （timeout）が通知され、ワーカーが強制終了して UDP ポートが解放される。
  - `instance destroy timeout`: `instance.destroy` が `timeout` を返し、
    ワーカーが強制終了して UDP ポートが解放され、以降の破棄・ストリーム
    要求は `unknown_instance` になる。
  - `supervisor shutdown timeout`: ワーカーがハングした状態でも `Close` が
    停止タイムアウト後にワーカーを強制終了し、UDP ポートを残さない。
- 既存の起動待ち（worker ready）、`instance.create`、`stream.open` の
  タイムアウトテストと合わせ、起動待ち・要求・停止の各タイムアウトを
  確認対象に含めた。

### ドキュメント

- `docs/network/spec.md`
  - 「異常系・終了処理の結合テスト（NET-017 で確定）」を追加し、ロード失敗、
    ワーカークラッシュ、不正制御、制御タイムアウト、ハング時の強制終了、
    残留確認の方針と、PoC の自動テストでは UDP パケット損失・順序入れ替えを
    意図的に発生させない判断を記載した。
  - 未確定事項の前置きに NET-017 確定済みの範囲を追記した。
- `docs/tasks/done/2026-12-24_001_network.md`
  - ステータスを NET-001〜NET-017 完了（NET-018 未着手）に更新し、NET-017 に
    完了状態を追記した。

## テスト

最終検証は subagent Caster に委譲した。

- Caster 1 回目: 合格（PASS）。ブロッカーなし。非ブロッカーとして、新規
  loopback テストと仕様の `-short`／C コンパイラ無し skip 条件の不一致、
  ロード失敗後の後続要求成功が明示検証されていない点の指摘を受けた。
- 指摘対応:
  - 新規 4 テストすべてに `requireLoopbackEnvironment` を追加した。
  - ロード失敗テストで 2 回目のクライアント要求が `plugin_load_failed` で
    後始末されることを確認した。
- Caster 2 回目: 合格（PASS）。変更要求なし。
  - `gofmt -l .` 出力なし、`git diff --check` 異常なし。
  - `CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -count=1` 全パッケージ成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` 全パッケージ成功
    （loopback 5 テストは skip）。
  - `CGO_LDFLAGS=-L/lib go test ./network/loopback/... -count=1 -v` で新規
    4 テストと既存音声往復テストが成功。
  - `CGO_LDFLAGS=-L/lib go test ./network/exec/... -count=1 -run
    TestSupervisorHungWorkerTimeoutsForceKillAndNotify -v` で 6 サブテストが
    成功。
  - 対象 4 loopback テストの `-count=5` 反復、対象 exec テストの `-count=3`
    反復、および対象パッケージの `-race` が成功。
  - `go test -c` で生成したテストバイナリを `CC=nonexistent-cc` で実行し、
    loopback 5 テストの skip を確認。
  - テスト後の残留プロセス・一時ディレクトリ・追跡ファイルの変化なしを確認。

## 動作

- ロード失敗ではワーカーが起動しても `instance.create` が
  `plugin_load_failed` を返し、実行ノードがワーカーを終了して後続要求を
  受け付け続ける。
- ワーカークラッシュでは実行ノードが `event.stream_state` と
  `event.instance_lost` を送り、中央ノードがセッションを失敗させて
  クライアントへ転送し、クライアントのクリーンアップで全リソースが解放される。
- 不正な制御メッセージは接続単位で拒否され、中央ノード・実行ノードの
  プロセスは生存して別接続の制御を継続できる。
- 制御タイムアウトやハング時もプロセスは落ちず、ワーカー強制終了と
  セッション終了時の後始末でプロセス・ソケット・一時ファイルが残らない。

## 残スコープ

- PoC 実行手順と任意の LAN 手動確認は NET-018。
- UDP パケットの損失・順序入れ替え時の扱いは PoC 後のデータプレーン実装で
  決定する。
- 実 LAN の 2 マシン間確認、60 秒連続再生、ジッタ対策は PoC の自動テスト
  対象外。

## 変更ファイル

- `network/loopback/failure_test.go`（新規）
- `network/exec/supervisor_worker_test.go`
- `docs/network/spec.md`
- `docs/tasks/done/2026-12-24_001_network.md`
- `docs/logs/2026-12-24_009_net-017-failure-integration.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
test(network): add NET-017 failure and cleanup integration tests

- add loopback tests for plugin load failure, worker crash, invalid control messages, and control timeouts with cleanup checks
- cover stream close, instance destroy, and supervisor shutdown timeout force-kill paths in exec tests
- document NET-017 failure integration behavior and mark NET-017 complete
- add NET-017 work log
```
