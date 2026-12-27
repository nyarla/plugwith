# ハードコード値の可変化

- 日付: 2026-12-23
- ブランチ: `remove-hardcoded-values`
- 対応項目: ハードコードされた値の可変化（network PoC 設定・ワーカー IPC・トランスポート・inner plugin host）
- スコープ: `network/config`、`network/worker`、`runtime/network-worker`、`network/transport`、`runtime/pluginhost`、`lib/clap`、`runtime/vst2plugin`、`runtime/vst3plugin`、`docs/network/spec.md`

## 目的

ネットワーク PoC の設定・ワーカー IPC・トランスポート、および inner plugin host に
含まれていたハードコード値を、既定値を維持したまま設定・オプション・引数として
渡せるように変更する。CLI フラグ、構造体フィールド、または `Options` の指定が
ない場合は従来の値・挙動を使い、指定時は検証済みの値が下位の実行形態まで届く
ようにする。

## 実装

### `network/config`

- `AudioConfig` に任意の `MaxPacketSize` / `Version` / `Magic` を追加した。
  ゼロ値・空文字は `network/audio` の既定値（`1200` bytes / `1` / `PWDP`）を
  使う。`AudioConfig.Validate()` は指定値で `audio.Config` を組み立てて検証し、
  負の `MaxPacketSize` や不正な magic / version を `ErrInvalidAudio` で拒否する。
- 音声フラグとして `-max-packet-size` / `-packet-version` / `-magic` を全プロセス
  のパーサへ追加し、uint64 で受け取って `int` / `uint8` の上限を検証する。
- `WorkerConfig` に `MaxFrameBytes` を追加し、ワーカー CLI フラグ
  `-max-frame-bytes` で指定できるようにした。負値は `ErrInvalidConfig`、
  `int` 上限超過は `ErrInvalidConfig` で拒否する。

### `network/worker`

- `DefaultStderrCaptureBytes`（64 KiB）、`DefaultRequestIDPrefix`（`req-`）を
  公開し、`ProcessOptions` に `StderrCaptureBytes` / `AbortTimeout` /
  `RequestIDPrefix` を追加した。未指定時は従来の既定値を使う。
- `StartProcess` で解決した `MaxFrameBytes` をワーカー CLI の
  `-max-frame-bytes` として渡し、スーパーバイザとワーカーの上限を一致させた。
  `ProcessOptions.MaxFrameBytes` を指定した場合は `Config.MaxFrameBytes` より
  優先する。未指定時は `Config.MaxFrameBytes`、それも未指定なら
  `DefaultMaxFrameBytes` を使う。
- 起動失敗後の回収待ち `abortStart` の固定 5 秒を廃止し、`AbortTimeout`
  （未指定時は `ShutdownTimeout`）で制限するようにした。
- 要求 ID の接頭辞を `ProcessOptions.RequestIDPrefix` から組み立てるように
  した。

### `runtime/network-worker`

- `Options` に `IDPrefix`（既定 `worker-`）と `PID`（既定 `os.Getpid()`）を
  追加し、`ready` / `ping` の ID と PID を差し替え可能にした。
- `MaxFrameBytes` は `Options` → `cfg.MaxFrameBytes` → `worker.DefaultMaxFrameBytes`
  の順で解決する。`runCLI` は解析済み設定の `MaxFrameBytes` を `Run` へ渡す。

### `network/transport`

- 既定 ID 接頭辞を `DefaultIDPrefix`（`msg-`）として公開し、`newConn` の
  直書きを廃止した。
- `ServerOptions.Path` を追加し、受理する WebSocket パスの既定を
  `DefaultPath`（`/v1/control`）としつつ差し替え可能にした。

### `runtime/pluginhost` / `lib/clap` / wrappers

- `pluginhost` に `DefaultSampleRate`（44100）、`DefaultBlockSize`（512）、
  `DefaultMaxBlockFrames`（8192）を定義し、`OpenOptions.withDefaults()` で
  ゼロ値を補完するようにした。
- `OpenOptions.SampleRate` / `BlockSize` を inner CLAP / VST3 アダプタへ実際に
  渡し、起動時のサンプルレート・ブロックサイズとして使うようにした。
- `OpenOptions.MaxBlockFrames` を追加し、inner CLAP / VST3 の activate 時の
  最大ブロックサイズとして使うようにした（未指定は 8192）。
- `lib/clap.Options` に `SampleRate` / `MinFrames` / `MaxFrames` を追加し、
  `Module.Probe` の一時インスタンス作成に固定値ではなく設定値を使うように
  した（ゼロ値は既定値）。
- VST2 / VST3 ラッパーの既定サンプルレート・ブロックサイズの直書きを
  `pluginhost.DefaultSampleRate` / `DefaultBlockSize` 参照へ置き換えた。

### ドキュメント

- `docs/network/spec.md` に任意音声フラグ、`-max-frame-bytes`、
  `ServerOptions.Path` / `DefaultIDPrefix`、ワーカー ID / PID / 要求 ID 接頭辞、
  stderr 保持量、起動失敗後の回収タイムアウトの設定方法を追記した。
- 固定のワイヤ形式（32 バイトヘッダ、float32 planar、プロトコル版、
  フィクスチャ契約）は可変対象外のまま維持した。

## テスト

テスト実行はすべて Caster に委譲し、手元ではテストを実行しなかった。

- Caster 1 回目: 不合格（FAIL）。
  - `network/config/parse.go` の `-max-packet-size` がローカル変数へ値を
    コピーしており、フラグ指定が `AudioConfig.MaxPacketSize` に反映されない
    バグを指摘された。追加テスト
    `TestParseOptionalAudioAndWorkerFrameFlags` が short / full / race で失敗。
  - 対応: `fs.Uint64Var(&f.maxPacketSize, ...)` へ直接登録し、中央ノード・
    クライアント経路のテストも追加した。
- Caster 2 回目: 合格（PASS）。前回の必須指摘の解消を確認。
  - `gofmt -l .` 出力なし、`git diff --check` 成功、`go vet ./...` 成功。
  - `go test ./... -short -count=1`、`go test ./... -count=1`、
    `go test ./... -race -count=1` が全パッケージ成功。
- pluginhost / lib/clap の可変化を追加した後の Caster 3 回目: 合格（PASS）。
  - `gofmt -l .`、`git diff --check`、`CGO_LDFLAGS=-L/lib go vet ./...` が成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`、
    `CGO_LDFLAGS=-L/lib go test ./... -count=1`、
    `CGO_LDFLAGS=-L/lib go test ./... -race -count=1` が全パッケージ成功し、
    データレースなし。追加した `OpenOptions` 既定値・CLAP/VST3 アダプタへの
    値到達テストも成功。
  - 必須指摘なし。

## 動作

- 既定値・既定挙動は従来どおり。`Default*` 値は変更していない。
- 指定した音声コーデックの任意項目、ワーカーのフレーム上限、stderr 保持量、
  起動失敗後の回収タイムアウト、要求・メッセージ ID 接頭辞、PID、
  トランスポートの受理パス、pluginhost の sample rate / block size /
  最大ブロックサイズ、lib/clap Probe の既定値が下位へ渡る。
- 不正な設定・上限超過は構造化エラーまたは `flag` エラーとなり、パニックや
  桁あふれによる巻き戻りは起こさない。
- 既存のプラグイン読み込み・JACK・ラッパー・ネットワーク制御の既定動作には
  影響しない。

## 残スコープ

- 固定のワイヤ形式・プロトコル版・エラーコード・CLAP フィクスチャ契約・
  SDK 由来の固定上限は可変対象外。
- pluginhost のメインスレッドサービス周期、パラメータキャッシュ上限、
  エディタ既定サイズ、JACK / standalone / X11 の内部周期・上限は今回の
  対象外。

## 変更ファイル

- `network/config/config.go`
- `network/config/parse.go`
- `network/config/config_test.go`
- `network/worker/process.go`
- `network/worker/process_test.go`
- `runtime/network-worker/worker.go`
- `runtime/network-worker/worker_test.go`
- `network/transport/conn.go`
- `network/transport/server.go`
- `network/transport/transport_test.go`
- `runtime/pluginhost/pluginhost.go`
- `runtime/pluginhost/inner_clap.go`
- `runtime/pluginhost/inner_vst3.go`
- `runtime/pluginhost/inner_vst2.go`
- `runtime/pluginhost/options_test.go`
- `runtime/pluginhost/options_native_test.go`
- `lib/clap/module.go`
- `runtime/vst2plugin/plugin.go`
- `runtime/vst3plugin/bridge.go`
- `docs/network/spec.md`
- `docs/logs/2026-12-23_011_remove-hardcoded-values.md`（本ファイル）

## コミット

本ログを含むコミット:

```
refactor(runtime): make hardcoded values configurable

- expose network config audio codec options, worker frame limit, stderr capture, abort timeout, IDs, PID, and transport server path
- pass network worker frame limit through config and CLI and preserve defaults
- pass pluginhost sample rate, block size, and max block size to inner CLAP/VST3 adapters and expose lib/clap probe options
- update network spec, add regression/options tests, and record Caster verification log
```
