# PWN-401 `cmd/pwnet-jack` の CLI・設定・制御シーケンス

- 日付: 2026-12-29
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-401
- スコープ: `network/config`、`network/ctl`、`runtime/pwnet-jack`、`cmd/pwnet-jack`、関連テストと `docs/`
- テスト担当: Caster（subagent）

## 目的

`cmd/pwnet-jack` の入口と `runtime/pwnet-jack` の実装パッケージを追加し、
JACK クライアントの起動から pwnet 制御プレーンのセッション・インスタンス・
音声/MIDI 接続開始までの制御シーケンス、起動失敗時のロールバック、終了時の
クリーンアップを実装した。JACK 音声/MIDI のリアルタイムブリッジと process
callback は PWN-402 の対象であり、今回は薄い JACK インターフェースと
ポート登録・activate までを実装している。

## 変更内容

### 設定・フラグ（`network/config`）

- `JackConfig`、`DefaultJackConfig`、`DefaultJackUDPConfig`、`ParseJack` を追加した。
- `-daemon-url`、`-node-id`、`-target-node-id`、`-plugin`、`-plugin-id`、
  `-format`、`-name`、`-frames-per-packet`、`-param`、`-log-level`、`-log-file`、
  `-debug`、`-version` と UDP バインド用フラグを実装した。
- ログ環境変数は `PWNET_JACK_LOG_*` → `PWNET_LOG_*` → `PLUGWITH_LOG_*` の順で
  解決し、`-debug` は環境変数より優先して debug レベルにする。
- プラグイン選択（path / ID の必須、形式の値、VST2 の ID 禁止）と
  `framesPerPacket` の MTU 検証（1 チャネルで妥当な上限、実チャネル数は
  インスタンス情報取得後に検証）を追加した。
- テスト `network/config/jack_test.go` を追加し、既定値・フラグ・必須チェック・
  形式/MTU/パラメータ検証・ログ環境変数の優先順位を確認した。

### 制御クライアント拡張（`network/ctl`）

- `Client.CreateInstanceWithFramesPerPacket` を追加し、`instance.create` に希望
  `framesPerPacket` を渡せるようにした。既存の `CreateInstance` は互換を維持して
  新しいメソッドへ委譲する。

### `runtime/pwnet-jack` / `cmd/pwnet-jack`

- `cmd/pwnet-jack/main.go` と `runtime/pwnet-jack` パッケージを追加した。
- JACK 依存を `Jack` インターフェース（サンプルレート、バッファサイズ、ポート登録・
  解除、activate、close、shutdown チャネル）で包み、実装は既存の go-jack を利用する。
  テストでは偽 JACK を注入できる。
- 起動順序を実装した: JACK 接続とサンプルレート取得 → `session.create`（JACK の
  サンプルレート）→ `instance.create`（選択・`framesPerPacket`・target）→ 実ポート・
  サンプルレート・フレームサイズの検証 → `-param` の `param.set` → 実ポートに応じた
  `audio_in_N` / `audio_out_N` / `midi_in` / `midi_out` 登録と activate →
  音声ストリームと MIDI ストリームの `connection.create`。
- `-format` 省略時はローカルの `format.Detect` で解決できればその形式を使い、
  ローカルで判定できない remote path は空のままデーモンのカタログ解決へ委ねる。
- 起動途中の失敗（JACK 接続失敗、セッション/インスタンス作成失敗、サンプルレート
  不一致、ポートなし、MTU 超過、ポート登録/activate 失敗、音声/MIDI 接続失敗）で、
  作成済み接続の `connection.remove`、`instance.destroy`、`session.close`、JACK
  ポート解除と close を実行する。
- `SIGINT` / `SIGTERM`、JACK shutdown、制御接続断、`event.instance_lost`、
  `event.stream_state`（failed）を検知して終了し、接続削除・インスタンス破棄・
  セッション終了・UDP ソケット/JACK リソース解放を行う。ポート自動接続は行わない。
- `-version` はバージョンを出力して終了し、`-h`/設定エラーは既存 CLI と同様の
  終了コードにした。
- テスト `runtime/pwnet-jack/main_test.go` を追加し、ダミー制御サーバと偽 JACK で
  想定要求順序、非対称/MIDI 専用/ジェネレータ構成、パラメータ設定、終了時
  クリーンアップ、JACK shutdown、イベント終了、各起動失敗のロールバック、
  形式解決、バージョン/ヘルプ/設定エラーを確認した。

### ドキュメント

- `docs/tasks/plugin-with-network.md` の PWN-401 を完了にし、ステータスを
  PWN-401 完了・PWN-402 以降未着手へ更新した。
- `docs/network/spec.md` に PWN-401 の起動順序・フォールバック・終了条件と
  PWN-402 でブリッジを追加する旨を追記した。
- `docs/network/features.md` の JACK ブリッジ実装状況を PWN-401 の部分実装に合わせて
  更新した。

## Caster によるテスト

### 1 回目: 合格

指定コマンドはすべて成功:

- `CGO_LDFLAGS=-L/lib go build -o /tmp/pwnet-jack-test ./cmd/pwnet-jack`
- `CGO_LDFLAGS=-L/lib go test ./network/config ./network/ctl ./runtime/pwnet-jack ./runtime/pwnetctl -count=1 -timeout 300s`
- `CGO_LDFLAGS=-L/lib go test -race ./network/config ./network/ctl ./runtime/pwnet-jack -count=1 -timeout 300s`
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1 -timeout 300s`
- `CGO_LDFLAGS=-L/lib go vet ./...`
- `gofmt -l network/config network/ctl runtime/pwnet-jack cmd/pwnet-jack`
- `git diff --check`
- 追加確認: `runtime/pwnet-jack` の `-count=100` / `-race -count=20`、
  `/tmp/pwnet-jack-test -version` と `-h` の出力確認

判定: 合格。必須修正点なし。

非ブロッキングの所見（必須修正ではない）:

- `planPorts`（ポートなし検証）が `param.set` の後にある。ポートなしプラグインに
  `-param` を指定すると `param.set` が先に送られるが、ロールバックは行われる。
- `-version` でも不正な `PWNET_JACK_LOG_LEVEL` があると環境変数エラーになる。
- PWN-401 の JACK callback はプレースホルダであり、実 JACK での音声出力は
  PWN-402 のブリッジ実装後に確認する必要がある。
- 実 JACK サーバ・実プラグイン経由のエンドツーエンド確認は PWN-402/PWN-404 で行う。

## 変更ファイル

- `network/config/config.go`
- `network/config/parse.go`
- `network/config/jack_test.go`
- `network/ctl/ctl.go`
- `runtime/pwnet-jack/main.go`
- `runtime/pwnet-jack/control.go`
- `runtime/pwnet-jack/jack.go`
- `runtime/pwnet-jack/main_test.go`
- `cmd/pwnet-jack/main.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/spec.md`
- `docs/network/features.md`
- `docs/logs/2026-12-29_003_pwn-401-pwnet-jack-cli.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(pwnet-jack): implement PWN-401 CLI and control sequence

- add pwnet-jack config/flags, logging env prefix, plugin selection and MTU validation
- add runtime/pwnet-jack JACK interface, startup sequence, rollback, event/shutdown handling and cmd/pwnet-jack
- extend ctl.CreateInstance with optional framesPerPacket forwarding
- add config and dummy-control-server/fake-JACK tests
- update PWN-401 task status, network spec/features and Caster verification log
```
