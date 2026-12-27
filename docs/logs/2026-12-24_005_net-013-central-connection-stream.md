# NET-013 中央ノードの接続とストリーム管理

- 日付: 2026-12-24
- ブランチ: `network-poc-013`
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-013
- スコープ: `network/central`、`docs/network/spec.md`、`docs/tasks/done/2026-12-24_001_network.md`

## 目的

NET-013 として、中央ノードに `connection.create` / `connection.remove` の
組み込み処理を追加し、ストリーム ID の割り当て、クライアントとワーカーの
UDP エンドポイント収集、受信側の `stream.open` → 送信側の `stream.start` →
停止時の `stream.close` の順序制御、接続・ストリーム状態の管理、失敗・
タイムアウト時のロールバックとクリーンアップを実装した。

## 実装

### `network/central/connection.go`（新規）

- `Connection` スナップショット型と `Server.Connections()` /
  `Server.Connection(id)` を追加した。接続は ID、セッション ID、ストリーム ID、
  送受信の参照・解決済みノード/インスタンス/エンドポイント、音声パラメータ、
  状態 `created` / `started` / `stopped` / `failed`、エラー、時刻を保持する。
- `connection.create` を実装した。
  - 所有者クライアントのアクティブセッションを検証し、PoC の 1 セッション
    1 接続制約を `connection_conflict` で拒否する。
  - サンプルレート、チャンネル数、`framesPerPacket` をセッション／中央ノードの
    音声設定と照合し、省略時は既定値で補完する。
  - `EndpointRef` から `instanceId` / `nodeId` を解決する。インスタンス参照は
    同一セッションの未停止インスタンスの `udpEndpoint` を必須とし、ノード参照は
    クライアント所有者または実行ノードのインスタンス／`hello.udpEndpoint` を
    使う。ノード不在・切断は `node_unavailable`、エンドポイント欠落は
    `udp_unreachable`、他クライアントは `permission_denied` とする。
  - ストリーム ID を予約して受信側へ `stream.open` を送り、成功後に接続を
    `created` で登録して送信側へ `stream.start` を送る。成功時は接続を
    `started`、セッションを `running`、関与インスタンスを `started` にして
    `ConnectionInfo{state: started}` を返す。
  - `stream.open` / `stream.start` の結果 ID と状態（空は省略として許容）を
    検証する。構造化エラーは透過し、タイムアウト・接続断・不正結果では
    受信側または両端へベストエフォートの `stream.close` を送って予約と登録を
    破棄する。失敗時は接続状態を残さず、open 失敗時はストリーム ID も再利用する。
- `connection.remove` を実装した。
  - 送信側 → 受信側の順に `stream.close` を送り、応答 ID と状態を検証する。
  - ノード不在・切断・実行ノード側の `unknown_instance` / `unknown_session` は
    すでに閉じているものとして扱い、片側成功を記録して再試行では残側だけを
    閉じる。両側成功で接続を削除し、失敗時は `failed` にして再試行可能にする。
  - `event.stream_state` で `stopped` 済みの接続は追加の `stream.close` を送らず
    削除する。

### `network/central/central.go` / `session.go`

- `Options.ConnectionIDPrefix`（既定 `conn-`）と接続・ストリーム管理用の
  予約・ID 採番・マップを追加し、`connection.create` / `connection.remove` を
  組み込み処理へ追加した。
- `Session` スナップショットに `Connections` を追加した。
- 接続クローズの失敗時は `markSessionFailed` でセッションと未停止インスタンスを
  `failed` にし、`session.close` は実行ノードへ転送せず再試行可能にした。
- `session.close` / クライアント切断 / `instance.destroy` 時に接続を先に閉じる
  ようにした。接続クローズ失敗時は `session.close` 転送またはインスタンス破棄を
  行わずエラーを返す。
- 実行ノード切断・ハートビートタイムアウト時に、関与する接続を `failed` にし、
  所有者へ `event.stream_state(failed)` を通知して残側へベストエフォートの
  `stream.close` を送り、続けて `event.instance_lost` とセッション失敗処理を行う。
- `event.instance_lost` で対象インスタンスを使う接続を `failed` にして両端へ
  ベストエフォートの `stream.close` を送る。`event.stream_state` は同一セッション・
  ストリーム ID・関与ノードが一致する接続だけに状態を反映し、未登録ノード
  （空ノード ID）のイベントでは更新しない。`failed` はアクティブセッションも
  `failed` にする。

### テスト

- `network/central/connection_test.go`（新規）
  - `connection.create` → `stream.open`（受信側）→ `stream.start`（送信側）、
    `connection.remove` → `stream.close`（送信側 → 受信側）の順序とペイロード、
    既定値補完、`NodeID` による実行ノード指定、スナップショットとコピー性。
  - 権限、セッション状態、サンプルレート・チャネル・フレーム数不一致、
    ノード／インスタンス不在、エンドポイント欠落、同一エンドポイント、
    接続競合、停止セッション・未知接続などの検証。
  - open 構造化エラー、open タイムアウト、open 不正結果／不正状態、start
    構造化エラー、start タイムアウト、start 不正結果／不正状態のロールバック、
    ストリーム ID 再利用と関連状態の非残留。
  - 片側 close 失敗・再試行、close 不正結果・再試行、`unknown_instance` 扱い、
    `stopped` イベント後の削除、`session.close` / クライアント切断 /
    `instance.destroy` のクリーンアップと失敗時再試行。
  - 実行ノード切断・ハートビートタイムアウト、`event.instance_lost`、
    `event.stream_state` の started/failed/stopped、未登録ノードイベント無視。
- `network/central/central_test.go`
  - `connection.*` の組み込み化に合わせ、`Options.Handler` 委譲テストを
    `stream.open` / `stream.start` / `stream.close` へ更新した。

### ドキュメント

- `docs/network/spec.md`
  - 「中央ノードの接続とストリーム管理（NET-013 で確定）」を追加し、接続・
    ストリーム状態、ID 割り当て、エンドポイント解決、`connection.create` /
    `connection.remove` の順序・検証・ロールバック・再試行、イベント連動、
    切断・セッション終了・インスタンス破棄時のクリーンアップ、
    `ConnectionIDPrefix`、ハンドラ委譲を記載した。
  - NET-012 節の組み込み処理対象に `connection.*` を追記し、未確定事項の
    前置きに NET-013 確定済みを反映した。
- `docs/tasks/done/2026-12-24_001_network.md`
  - ステータスを NET-001〜NET-013 完了に更新し、NET-013 に完了状態を追記した。

## テスト

最終的なテストとレビューは subagent Caster に委譲した。

- Caster 1 回目: 合格（PASS）。必須指摘なし。
  - `gofmt -l network/central` 出力なし、`git diff --check` 成功、
    `CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./network/central -race -count=1 -v`、
    `CGO_LDFLAGS=-L/lib go test ./network/central -race -count=5 -shuffle=on`、
    `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`、
    `CGO_LDFLAGS=-L/lib go test ./... -count=1` がすべて成功。
  - 非ブロッカー所見として、接続クローズ失敗後も `session.close` を転送して
    しまう点、インスタンスの UDP エンドポイント欠落時のフォールバック、
    未登録ノードイベントの扱い、逆方向接続と実 `network/exec` の整合、
    境界テスト追加が挙げられた。
- 対応:
  - `session.close` の接続クローズ失敗時は実行ノードへ転送せず `failed` で
    返すようにし、再試行テストを追加した。
  - `instanceId` 参照でインスタンスの UDP エンドポイントが無い場合は
    `udp_unreachable` とし、フォールバックしないようにした。
  - 未登録（空ノード ID）の `event.stream_state` では接続状態を更新しない
    ようにした。
  - 逆方向接続テストをクライアント→実行ノード（`NodeID` 指定）の既定値テストへ
    置き換え、逆方向は PoC の結合テスト対象外と仕様へ明記した。
  - `state` 空省略の許容を仕様へ明記し、片側 close 失敗・再試行、close 不正結果、
    `unknown_instance` 扱い、`session.close` / `instance.destroy` の失敗時再試行、
    `event.instance_lost`、未登録ノードイベント、実行ノードのハートビート
    タイムアウト、不正状態結果のテストを追加した。
- Caster 2 回目: 合格（PASS）。必須指摘なし。
  - `gofmt -l network/central` 出力なし、`git diff --check` 成功、
    `CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./network/central -race -count=1 -v` は 79 件
    すべて成功、`-count=5 -shuffle=on` も成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` と `./... -count=1` が
    全パッケージ成功。
  - 補助確認として、`state` 空省略、`nodeId` 参照時のエンドポイント
    フォールバック、失敗記録が残る状態での再接続、一致しない `failed` イベント、
    空 `state` の close が期待どおり動作することを確認。
  - 非ブロッカー所見として仕様文言の明確化（一致する接続の `failed` イベント、
    イベント送信元ノードの表現、NET-012 節の `connection.*` 追記、`nodeId`
    参照時のフォールバック条件）が挙げられ、実装に合わせて仕様を修正した。
    追加の境界テストやベストエフォート close の二重送信許容は今後の改善余地として残した。

## 動作

- クライアントは中央ノードでセッションとインスタンスを作成した後、
  `connection.create` でクライアントを送信側、ワーカーインスタンスを受信側として
  接続を作成できる。中央ノードはストリーム ID を割り当て、受信側の実行ノードへ
  `stream.open`、送信側のクライアントへ `stream.start` を順に送り、接続と
  セッションを `started` / `running` にする。
- `connection.remove`、`session.close`、クライアント切断、`instance.destroy`、
  実行ノード切断・ハートビートタイムアウト、クラッシュ通知の各経路で、
  `stream.close`、状態更新、エラー通知、リソース解放が行われる。接続作成の
  失敗・タイムアウト時はストリーム ID と関連状態を残さない。
- 既存の中央ノードのノード登録・死活監視・セッション／インスタンス管理と他パッケージの
  挙動には影響しない。

## 残スコープ

- クライアント CLI の制御シーケンスは NET-014。
- クライアントの疑似入出力と UDP 音声送受信は NET-015。
- ベストエフォート close の成否記録による二重送信抑制、並行接続操作の
  専用競合テストは今後の改善余地。

## 変更ファイル

- `network/central/connection.go`（新規）
- `network/central/central.go`
- `network/central/session.go`
- `network/central/central_test.go`
- `network/central/connection_test.go`（新規）
- `docs/network/spec.md`
- `docs/tasks/done/2026-12-24_001_network.md`
- `docs/logs/2026-12-24_005_net-013-central-connection-stream.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(network): add central connection and stream management

- add built-in connection.create and connection.remove handling with stream ID reservation, endpoint resolution, ordered stream.open/stream.start/stream.close, and connection snapshots
- add connection and stream lifecycle states, session/instance transitions, rollback for open/start failures and timeouts, and retryable close cleanup
- add cleanup on session close, client/exec disconnect, heartbeat timeout, instance destroy/loss, and stream state events
- add central connection validation, ordering, rollback, cleanup, retry, event, timeout, and snapshot tests
- document the NET-013 connection and stream contract and mark NET-013 complete
- add NET-013 work log
```
