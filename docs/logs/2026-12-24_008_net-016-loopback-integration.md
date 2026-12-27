# NET-016 PoC loopback 結合テスト

- 日付: 2026-12-24
- ブランチ: `network-poc-016`
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-016
- スコープ: `network/loopback`、`network/central`、`network/client`、`network/config`、`runtime/network-client`、`docs/network/spec.md`、`docs/tasks/done/2026-12-24_001_network.md`

## 目的

NET-016 として、中央ノード・実行ノードのスーパーバイザ・実行ノードが起動する
ワーカー・クライアントの 4 プロセスを loopback 上で実際に起動し、CLI からの
セッション作成、CLAP `gain` インスタンス作成、接続作成、ストリーム開始、
固定波形の UDP 音声往復、セッション終了・プロセス終了後の後始末を自動検証する
結合テストとプロセスハーネスを追加した。実 LAN の 2 マシン間手動確認は NET-018
の任意確認として残す。

## 実装

### `network/loopback/harness.go` / `loopback_test.go`（新規）

- 4 実行ファイル（`cmd/plugwith-net-central` / `-exec` / `-worker` /
  `-client`）をモジュールルートから一時ディレクトリへビルドする
  `loopback.BuildBinaries` を追加した。
- 別 OS プロセスを専用プロセスグループで起動・待機・SIGTERM 終了・強制終了
  する `Process` と、出力の排他キャプチャを追加した。
- loopback の空き TCP アドレスと同時予約した空き UDP ポート、TCP 待機・
  UDP ポート解放待ち、`/proc` による PID 生存・親子関係・ソケット FD 観測
  （Go の実行スレッドごとの `/proc/<pid>/task/*/children` 集約を含む）を追加
  した。
- `TestPoCLoopbackAudioRoundTripAndCleanup` を追加した。
  - `-short`、非 Linux、C コンパイラなしの環境では skip し、ネイティブ CLAP
    `gain` フィクスチャと `network/fixture` のゴールデン出力を使用する。
  - 中央ノードの TCP 待機と実行ノードの登録ソケットを確認し、登録競合で
    クライアントが `node_unavailable` になった場合は期限内に再試行する。
  - ワーカー起動を PID ファイル付きラッパーで観測し、ハーネスを含む 5 プロセス
    の PID が互いに異なること、ワーカーが実行ノードの直接の子プロセスである
    こと、ワーカーとクライアントの UDP ポートが使用中であることを確認する。
  - クライアント CLI を `-duration 500ms -output ...` で実行し、終了コード 0、
    stderr なし、疑似出力 JSON のメタデータとゴールデン全サンプル一致
    （`fixture.CompareSamples`）を確認する。
  - クライアント終了後にワーカー消滅、実行ノードの子プロセス空、ワーカー／
    クライアント UDP ポート解放を確認する。続いて実行ノードと中央ノードを
    SIGTERM で正常終了させ、全 PID・UDP ポート・中央ノード TCP 待ち受けの
    解放を確認する。

### `network/central/connection.go` / `connection_test.go`

- loopback 結合テストで、中央ノードが受信側（ワーカー）へ `stream.open` のみを
  送り送信側（クライアント）へ `stream.start` を送っていたため、ワーカーの
  受信 goroutine が開始されず音声が返らないことを検出した。
- `connection.create` で受信側と送信側が別ノードの場合、`stream.open` 成功・
  接続登録後に受信側へ先に `stream.start` を送り、成功後に送信側へ
  `stream.start` を送るよう修正した（同一ノードなら 1 回だけ送る）。
- 受信側 `stream.start` の失敗・不正結果時は受信側だけへベストエフォートの
  `stream.close` を送って接続を削除し、送信側は開始しない。送信側失敗時の
  既存ロールバック（構造化エラーは受信側のみ、タイムアウト・接続断・不正結果は
  両端）を維持した。
- 既存の接続順序テストを更新し、受信側先行 `stream.start`、受信側構造化エラー／
  不正結果時のロールバック、セッションが `configuring` のまま維持されることを
  追加テストで確認した。

### クライアント疑似出力ファイル（`-output`）

- `network/config/config.go` / `parse.go`:
  - `ClientConfig.OutputPath` とクライアント CLI の `-output` フラグ（省略可）を
    追加した。空でない場合の空白のみ・NUL を設定エラーで拒否する。
- `network/client/audio.go`:
  - `PseudoOutput` に仕様どおりの camelCase JSON タグを追加した。
- `runtime/network-client/main.go`:
  - 制御シーケンス終了後（成功・失敗・キャンセルのいずれもクリーンアップ後に
    制御接続を閉じる前）に `Client.PseudoOutput()` を JSON ファイルへ保存する。
    書き込み失敗はクリーンアップ後に実行時エラー（終了コード 1）として報告する。
- `runtime/network-client/main_test.go` / `network/config/config_test.go`:
  - 固定波形往復テストで `-output` の JSON がゴールデンと一致すること、書き込み
    失敗時の終了コード 1 と後始末、フラグ解析・検証を追加した。

### ドキュメント

- `docs/network/spec.md`
  - NET-013 の `connection.create` に、受信側を先に `stream.start` してから
    送信側を開始する順序とロールバックを反映した。
  - 「PoC loopback 結合テスト（NET-016 で確定）」を追加し、プロセスハーネス、
    検証項目、`-output` の CLI 仕様と JSON フィールドを記載した。
  - 未確定事項の前置きに NET-016 確定済みを追記した。
- `docs/tasks/done/2026-12-24_001_network.md`
  - ステータスを NET-001〜NET-016 完了に更新し、NET-016 に完了状態を追記した。

## テスト

最終検証は subagent Caster に委譲した。

- Caster 1 回目: 合格（PASS）。ブロッカーの変更要求なし。
  - `gofmt -l .` 出力なし、`git diff --check` 異常なし。
  - `CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -count=1` 全パッケージ成功
    （ネイティブフィクスチャ、loopback 結合テスト、c-shared テストを含む）。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` 全パッケージ成功。
  - `CGO_LDFLAGS=-L/lib go test ./network/loopback -count=3 -v` 3 回とも成功、
    `-short -v` は skip を確認。
  - `CGO_LDFLAGS=-L/lib go test -race ./network/central ./network/client ./network/config ./runtime/network-client ./network/loopback -count=1` 成功。
  - 中央ノードの接続・ロールバック関連テストの全サブテスト成功。
- 非ブロッカーの残リスクとして、ポート予約の TOCTOU、`/proc` の children
  依存、同一ノード接続の専用テストなし、受信側 `stream.start` タイムアウト／
  接続断の専用テストなし、強制 kill 時の一時ビルドディレクトリ残留が報告
  された。

## 動作

- ハーネスが一時ディレクトリへ 4 バイナリをビルドし、空き loopback ポートを
  割り当てて中央ノード・実行ノード・クライアントを起動する。実行ノードは
  ラッパー経由で実ワーカーを別プロセスとして起動する。
- クライアント CLI は `session.create`、`instance.create`、`connection.create`
  （中央ノードが受信側ワーカーを先に `stream.start` し、次にクライアントへ
  `stream.start`）、固定波形 4 パケット送信、`-duration` 維持、
  `connection.remove`、`session.close` を実行する。
- ワーカーは固定波形を `gain` フィクスチャで処理して返送し、クライアントは
  期待値と一致する疑似出力を `-output` の JSON に保存する。
- クライアント終了・SIGTERM 後にワーカー、UDP ポート、TCP 待ち受け、全プロセスが
  解放される。

## 残スコープ

- 異常系・終了処理の結合テスト（ロード失敗、ワーカークラッシュ、不正制御、
  タイムアウト、残存プロセスなし）は NET-017。
- PoC 実行手順と任意の LAN 手動確認は NET-018。
- 実 LAN の 2 マシン間確認、UDP 損失・順序入れ替え補正、60 秒連続再生、
  ジッタ対策は PoC の自動テスト対象外。

## 変更ファイル

- `network/loopback/harness.go`（新規）
- `network/loopback/loopback_test.go`（新規）
- `network/central/connection.go`
- `network/central/connection_test.go`
- `network/client/audio.go`
- `network/client/client_test.go`
- `network/config/config.go`
- `network/config/config_test.go`
- `network/config/parse.go`
- `runtime/network-client/main.go`
- `runtime/network-client/main_test.go`
- `docs/network/spec.md`
- `docs/tasks/done/2026-12-24_001_network.md`
- `docs/logs/2026-12-24_008_net-016-loopback-integration.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(network): add PoC loopback integration test

- add loopback process harness building and supervising central, exec, worker, and client processes with PID, child, socket, and UDP port checks
- add four-process loopback test comparing client pseudo output with the CLAP gain golden fixture and verifying cleanup
- send stream.start to the receiving endpoint before the source in central connection.create and cover rollback paths
- add optional client -output JSON snapshot flag and tests for pseudo output persistence and failures
- document NET-016 harness, client output, and receiver start ordering; mark NET-016 complete
- add NET-016 work log
```
