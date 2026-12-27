# NET-012 中央ノードのセッションとインスタンス管理

- 日付: 2026-12-24
- ブランチ: `network-poc-012`
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-012
- スコープ: `network/central`、`docs/network/spec.md`、`docs/tasks/done/2026-12-24_001_network.md`

## 目的

NET-012 として、中央ノードがクライアントの `session.create` / `session.close`
と `instance.create` / `instance.destroy` を検証・管理し、対象実行ノードへ
中継する処理を実装する。セッションの `configuring` → `running` →
`stopped` / `failed`、インスタンスの `created` / `started` / `stopped` /
`failed` 状態を管理し、プラグイン選択のカタログ照合、エラー応答、要求応答の
対応付け、セッション終了・クライアント／実行ノード切断時のクリーンアップ、
および作成失敗・タイムアウト時のリソース非残留を自動テストで確認する。

## 実装

### `network/central/central.go` / `node.go`

- `Options` に `RequestTimeout`（既定 20 秒）、`CleanupTimeout`（既定 15 秒）、
  `SessionIDPrefix`（既定 `s-`）、`InstanceIDPrefix`（既定 `inst-`）、
  `Audio`（既定は `config.DefaultAudioConfig()`、`Start` は未指定時に
  `CentralConfig.Audio` を使用）を追加した。負のタイムアウトと不正な
  `Audio` は `ErrInvalidOptions` で拒否する。
- `Server` にセッション管理用のマップと ID 採番、`Sessions()` / `Session(id)`
  のスナップショット API を追加した。
- `handleConnRequest` で `session.create` / `session.close` /
  `instance.create` / `instance.destroy` を組み込み処理し、それ以外の要求を
  従来どおり `Options.Handler` へ委譲するようにした。
- 接続終了時の `removeConn` が削除したノード状態を返し、`handleNodeRemoved`
  でクライアント／実行ノード切断時のセッション・インスタンスの後始末を行う。
- ハートビートタイムアウトの `sweepLoop` は即座にノードをマップから削除せず
  `expiring` を立てて接続を閉じ、既存の `handleConn` → `removeConn` →
  `handleNodeRemoved` 経路で削除・クリーンアップが一度だけ実行されるよう
  修正した。

### `network/central/session.go`（新規）

- セッション管理
  - `session.create` はクライアントロール限定、サンプルレートを中央ノードの
    音声設定と照合し、状態 `configuring` で ID を割り当てる。
  - `session.close` は所有者を照合し、インスタンスを保持する、または結果
    不明の作成後始末が未完了の実行ノードへ `session.close` を転送して
    インスタンス・セッションを `stopped` にする。停止済みセッションへの
    再実行は冪等に成功し、クリーンアップ失敗時は `failed` にして再試行可能。
  - `event.stream_state` の `started` でセッションを `running`、対象ノードの
    `created` インスタンスを `started` に遷移（失敗・停止済みセッションには
    適用しない）。`event.instance_lost` と実行ノード切断で `failed` にする。
  - クライアント切断で所有セッションを自動クローズし、実行ノード切断で
    未停止インスタンス・セッションを `failed` にして所有者へ
    `event.instance_lost` を通知する。
- インスタンス管理
  - `instance.create` は所有者セッション、サンプルレート、チャンネル・MIDI、
    対象環境、対象ノード（登録ノード ID または `hello.name`、省略時は登録順で
    最初の一致実行ノード）、カタログの形式・パス・ID を検証する。
  - 成功時は中央ノードで一意なインスタンス ID を割り当て、実行ノード側の
    ローカル ID と対応付けて保存し、`InstanceInfo`（`created`）を返す。
    返却された `nodeId`・状態が不正な場合は `invalid_message` として後始末する。
  - 実行ノードの構造化エラーはそのまま返し、タイムアウトや接続断など結果
    不明の失敗では対象実行ノードへ `session.close` をベストエフォート送信
    （未完了なら後続のセッション終了でも再試行）し、中央ノードにインスタンスを
    残さない。
  - `instance.destroy` は中央ノード割り当て ID を照合し、実行ノード側 ID で
    転送する。応答 ID・状態を検証し、成功で `stopped`、実行ノード側
    `unknown_instance` で `stopped`、タイムアウト・ノード不在で `failed` に
    整合させる。
- イベント処理と転送
  - 実行ノードからの `event.instance_lost` は送信元ノードと実行ノード側 ID が
    一致する未停止インスタンスがある場合だけ中央 ID に書き換えて状態更新し、
    所有者クライアントへ転送する。未知イベントは状態を変えず転送しない。
  - `event.stream_state` やその他イベントはセッション所有者へ転送し、従来の
    `Options.Events` コールバックも組み込み処理の後に呼ばれる。
- 応答 ID の対応付けは `network/transport` の要求 ID 管理を利用し、中央ノード
  発行 ID と元要求の `replyTo` を transport が対応付ける。

### テスト

- `network/central/session_test.go`（新規）
  - セッション作成・検証・所有者権限・状態遷移・冪等クローズ・複数セッション
    スナップショット。
  - インスタンス作成・中央 ID 割り当て・一覧スナップショットのコピー・
    ストリーム開始イベントによる `started` / `running` 遷移・破棄・再作成。
  - 対象ノード解決（ID・名前・省略時の登録順）、カタログ照合、環境・
    サンプルレート・チャンネル・MIDI エラー、実行ノード構造化エラー透過。
  - 作成タイムアウト時の `session.close` 後始末と遅延成功の破棄、不正な
    応答結果の無効化、構造化エラー後に実行ノードへ不要なクローズを送らない
    こと。
  - `event.instance_lost` の中央 ID 書き換え・転送・セッション／インスタンス
    `failed` 更新とクローズ後の `stopped`、未知 `instance_lost` の無視、
    失敗後の `event.stream_state(started)` ガード。
  - `instance.destroy` のタイムアウト・実行ノード側 `unknown_instance` の状態
    整合とセッション終了時のクリーンアップ、`session.close` 失敗後の
    `failed` → 再試行で `stopped`。
  - クライアント／実行ノード切断とハートビートタイムアウト双方でのセッション
    クリーンアップ・`event.instance_lost` 通知。
  - 新規オプション検証と `CentralConfig.Audio` のサンプルレート反映。
- `network/central/central_test.go`
  - `session.*` / `instance.*` が組み込み処理になったことに合わせ、既存の
    `Options.Handler` 委譲テストを未実装の接続・ストリーム要求へ更新した。

### ドキュメント

- `docs/network/spec.md`
  - 「中央ノードのセッションとインスタンス管理（NET-012 で確定）」を追加し、
    セッション・インスタンスの検証、状態遷移、実行ノードへの中継とタイムアウト
    後始末、イベント転送、切断時クリーンアップ、`Options` 追加項目を記載した。
  - NET-011 節と未確定事項の前置きに NET-012 確定済みを反映した。
- `docs/tasks/done/2026-12-24_001_network.md`
  - ステータスを NET-001〜NET-012 完了に更新し、NET-012 に完了状態を追記した。

## テスト

最終的なテスト実行とレビューは subagent Caster に委譲した。

- Caster 1 回目: 不合格（FAIL）。
  - 必須指摘: `sweepLoop` がハートビートタイムアウト時に先にノードをマップから
    削除するため、`handleConn` 側の `removeConn` が nil を返して
    `handleNodeRemoved` が呼ばれず、クライアント／実行ノードのハートビート
    タイムアウト時にセッション・インスタンスのクリーンアップやクラッシュ通知が
    行われない。
  - 非ブロッカー: 構造化エラー後に `sess.nodes` が残り不要な `session.close`
    が送られる、`instance.destroy` / `session.close` 応答内容の未検証、
    `failed` 後の `stream_state(started)` 遷移、未知 `instance_lost` の扱い、
    追加テスト観点。
  - 対応: `sweepLoop` はマップから削除せず `expiring` を立てて接続だけを閉じる
    ようにし、`removeConn` → `handleNodeRemoved` の一度だけの削除経路へ統一。
    クライアント／実行ノード双方のハートビートタイムアウト回帰テストを追加。
    あわせて `sess.nodes` の登録を成功時と未完了クリーンアップ時に限定、
    破棄・セッション終了応答の ID・状態検証、イベント状態遷移ガード、未知
    `instance_lost` の無視、destroy タイムアウト・`unknown_instance`・
    `session.close` 再試行テストを追加し、仕様を更新した。
- Caster 2 回目: 合格（PASS）。必須指摘なし。
  - `gofmt -l network/central` 出力なし、`git diff --check` 成功、
    `CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./network/central -count=1 -race -v` 全件成功、
    `-count=10 -race`、`-count=3 -race -shuffle=on`、
    `TestHeartbeatTimeout` 系 `-count=30 -race`、セッション・インスタンス系
    `-count=5 -race -shuffle=on` も成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` と `./... -count=1` が
    全パッケージ成功。
  - 非ブロッカー所見として、切断直後のイベント二重転送の境界、切断と
    セッション作成・インスタンス登録の直列化、イベント送信元ロール確認、
    省略値の応答検証解釈、停止済みインスタンスのみの `session.close` 送信と
    `failed` セッションの `unknown_session` 記述の明確化が挙げられた。

## 動作

- クライアントは中央ノードでセッションを作成し、実行ノードのカタログと照合
  されたプラグインインスタンスを作成・破棄できる。中央ノードは実行ノードの
  ローカル ID を自ノード割り当て ID へ対応付け、状態とスナップショットを管理する。
- `session.close`、クライアント切断、ハートビートタイムアウト、実行ノード切断
  の各経路で、未停止インスタンスの破棄依頼、状態更新、通知が行われる。
- インスタンス作成のタイムアウトなど結果不明の失敗では実行ノードへ
  クリーンアップ要求を送り、中央ノードにインスタンスを残さない。既存の
  中央ノード登録・ハートビート・ノード送信機能と他パッケージには影響しない。

## 残スコープ

- 接続とストリーム管理（`connection.create` / `connection.remove` /
  `stream.open` / `stream.start` / `stream.close`）は NET-013。
- 非ブロッカーの改善余地: 切断とイベント処理の順序、切断とセッション作成・
  インスタンス登録の境界直列化、イベント送信元のロール確認、省略値応答の
  厳密化と仕様記述の明確化、停止インスタンスのみのセッションでの
  `session.close` 送信有無。

## 変更ファイル

- `network/central/central.go`
- `network/central/node.go`
- `network/central/session.go`
- `network/central/central_test.go`
- `network/central/session_test.go`
- `docs/network/spec.md`
- `docs/tasks/done/2026-12-24_001_network.md`
- `docs/logs/2026-12-24_004_net-012-central-session-instance.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(network): add central session and instance management

- add central built-in session.create/close and instance.create/destroy handling with ownership, audio, catalog, target node, and plugin selection validation
- add session and instance state machines, snapshots, central-assigned IDs, event-driven transitions, and request forwarding with timeout/error mapping and cleanup
- add client/exec disconnect and heartbeat-timeout cleanup, instance failure notifications, response validation, and retryable session close
- add central session and instance lifecycle, validation, timeout, event, disconnect, heartbeat-timeout, and option tests
- document the NET-012 central session and instance contract and mark NET-012 complete
- add NET-012 work log
```
