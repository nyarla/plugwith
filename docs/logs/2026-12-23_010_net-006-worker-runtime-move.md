# NET-006 ワーカーアプリケーションの runtime/network-worker への移動

- 日付: 2026-12-23
- ブランチ: `network-poc-006`
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-006 の構成整理
- スコープ: `runtime/network-worker`、`cmd/plugwith-net-worker`、`network/worker`、`docs/network/spec.md`、`docs/tasks/done/2026-12-24_001_network.md`

## 目的

NET-006 で `network/worker` に置いていたワーカープロセスの
アプリケーション実装（制御ループと CLI エントリポイント）を
`runtime/network-worker` へ移動し、`network/worker` は中央ノード・実行ノード・
ワーカーで共有するローカル IPC プロトコル、フレーム処理、スーパーバイザ側の
プロセス管理に限定する。あわせて `cmd/plugwith-net-worker` のエントリポイントを
`cmd/plugwith/main.go` と同じ `Main(os.Args[1:])` の形に揃える。

## 実装

- `runtime/network-worker/worker.go`（`network/worker/worker.go` から移動）
  - パッケージ名を `networkworker` とし、`Run`（制御ループ）、`Options`、
    `Main(args []string) int` を公開した。`Main` は
    `os.Stdin` / `os.Stdout` / `os.Stderr` を使う `runCLI` に委譲する。
  - 制御ループの挙動は移動前と同じ（`ready` 通知、`ping` / `shutdown`、
    構造化エラー応答、EOF / 切り詰め / 上限超過の扱い、ID 連番）。
  - `network/worker` の公開 API（`FrameReader` / `FrameWriter` / `Message` /
    `Ready` / `Ping` / `Shutdown` など）を使う形に変更した。
  - テスト `worker_test.go` も同ディレクトリへ移動し、新しいパッケージと
    公開 API に合わせて更新した。
- `cmd/plugwith-net-worker/main.go`
  - `networkworker.Main(os.Args[1:])` を呼び出して終了コードを返す形に変更し、
    `cmd/plugwith/main.go` の `standalone.Main(os.Args[1:])` と同じ構成に揃えた。
- `network/worker`
  - 共有ライブラリ部分（`protocol.go`、`frame.go`、`process.go` と各テスト）を
    残し、パッケージコメントを IPC・スーパーバイザ側の責務に合わせて更新した。
- ドキュメント
  - `docs/network/spec.md` の NET-006 節で、ワーカーアプリケーションを
    `runtime/network-worker`（パッケージ名 `networkworker`）、共有 IPC・
    プロセス管理を `network/worker` とする分担と `Main` の呼び出し形を記載した。
  - `docs/tasks/done/2026-12-24_001_network.md` の NET-006 状態に `runtime/network-worker` を追記した。

## テスト

テスト実行はすべて Caster に委譲し、手元ではテストを実行しなかった。

- Caster 1 回目: 合格（PASS）。必須指摘なし。
  - `gofmt` 出力なし、`git diff HEAD --check` 成功、
    `CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`、
    `CGO_LDFLAGS=-L/lib go test ./... -count=1`、
    `CGO_LDFLAGS=-L/lib go test -race ./... -count=1` が全パッケージ成功。
  - `network/worker` と `runtime/network-worker` の全テストが成功し、
    `process_test.go` が `cmd/plugwith-net-worker` をビルドして子プロセス起動・
    IPC・終了・kill・タイムアウトを検証できることを確認した。
  - 実行ファイルをビルドして `-h` / `--help` の終了コード 0、
    `-unknown` と設定エラーの終了コード 2、正常終了 0、切り詰めエラー 1 を
    実測し、仕様と一致することを確認した。
  - 旧 `network/worker/worker.go` / `worker_test.go` が残っていないこと、
    `cmd/plugwith-net-worker/main.go` が `cmd/plugwith/main.go` と同じ
    `Main(os.Args[1:])` パターンであること、ドキュメント参照が現行構成と
    一致することを確認した。
  - 非ブロッカーの所見として、`network/worker` の非公開エラー生成ヘルパと
    `runtime/network-worker` 側のローカルヘルパの重複、テスト名
    `TestRunCLI` の残存、過去ログの旧パス記載、古い試案文書のパス説明が
    挙げられた。

## 動作

- `plugwith-net-worker` の実行ファイル構成・CLI 引数・終了コード・IPC の
  振る舞いは移動前と同じ。
- `cmd/plugwith-net-worker` は他実行ファイルと同じくランタイムパッケージの
  `Main` を呼び出すだけの薄いエントリポイントになった。
- `network/worker` はローカル IPC プロトコルとスーパーバイザ側プロセス管理の
  共有パッケージとして利用できる。

## 残スコープ

- ワーカーでの CLAP `gain` のロードと音声処理は NET-007。
- ワーカーの UDP 音声ストリームは NET-008。
- 実行ノードのワーカー起動監視とローカル IPC 中継は NET-010。

## 変更ファイル

- `runtime/network-worker/worker.go`
- `runtime/network-worker/worker_test.go`
- `cmd/plugwith-net-worker/main.go`
- `network/worker/protocol.go`
- `network/worker/worker.go`（削除）
- `network/worker/worker_test.go`（削除）
- `docs/network/spec.md`
- `docs/tasks/done/2026-12-24_001_network.md`
- `docs/logs/2026-12-23_010_net-006-worker-runtime-move.md`（本ファイル）

## コミット

本ログを含むコミット:

```
refactor(network): move worker application to runtime/network-worker

- move worker control loop and CLI entry point from network/worker to runtime/network-worker
- expose Main(args) and align cmd/plugwith-net-worker with cmd/plugwith
- keep shared local IPC protocol, framing, and supervisor process handling in network/worker
- update docs and add relocation work log
```
