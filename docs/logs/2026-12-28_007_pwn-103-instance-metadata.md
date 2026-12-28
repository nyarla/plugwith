# PWN-103 インスタンスメタデータ・実ポート・latency 情報の返却

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-103
- スコープ: `runtime/pluginhost`、`runtime/pwnet-plugin-host`、`network/agent`、`network/daemon`、関連テストと `docs/`
- テスト担当: Caster（subagent）

## 目的

実プラグインの形式・プラグイン ID・名前・ベンダー・実音声チャネル数・MIDI
ポート有無・latency / tail・サンプル形式・サンプルレート・フレームサイズを
プラグインホストの `Info()` から返し、エージェント・デーモンを経由して
`instance.create` 応答まで欠落なく引き継ぐようにした。非対称チャネルを実ポート
として保持し、`stream.open` のチャネル検証をエージェント側でも実ポートに
対して行う。latency / tail がホストから不明な場合は nil / 省略とし、既知の 0 と
区別する既存プロトコル表現を維持した。

## 変更内容

### プラグインホストのメタデータ取得

- `runtime/pluginhost/inner_clap.go` / `inner_vst3.go` / `inner_vst2.go` の
  `Describe()` に `SourcePath` と実プラグインの `SourceID`（CLAP は descriptor ID、
  VST3 は class UniqueID）を設定した。単一プラグインの CLAP / VST3 を ID 指定
  なしで開いた場合も、`PluginInstance.Info()` が実際に選択されたプラグイン ID を
  返す。
- `runtime/pwnet-plugin-host/plugin.go` の `PluginInstance.Info()` はライブの
  `Hosted` から名前・ベンダー・実入出力チャネル・MIDI 能力・latency / tail・
  float32 / float64 対応を取得するようにした。`Latency()` / `Tail()` の `ok`
  が false ならポインタを nil のままにし、既知の 0 は 0 を指すポインタとして
  返す。再起動 / rescan 後の値も反映される。
- `vst2Hosted.SupportsDouble()` は float32 / float64 のどちらかで開けた場合に
  ホスト向け double 処理を提供可能として true を返すようにし、VST3 / CLAP と
  整合させた（`ProcessDouble` は内部形式との相互変換を行う）。

### エージェントの実ポート保持と検証

- `network/agent/instance.go` の `managedInstance` に形式・名前・ベンダー・
  プラグイン ID・latency / tail・サンプル形式・サンプルレート・フレームサイズ
  を保持し、`instance.create` 応答をローカル IPC の情報から構築する。
- ローカル IPC の `InstanceInfo` について必須メタデータ（format / name /
  sampleRate / framesPerPacket）と値域、要求されたサンプルレート・フレーム
  サイズとの一致、形式ごとの pluginId 規則を検証し、不正時はプラグインホストを
  終了して `invalid_message` を返すようにした。
- `handleStreamOpen` で音声ストリームの要求チャネル（対称 `channels` または
  非対称 `audioIn` / `audioOut`）をインスタンスの実ポートと照合し、一致時は
  解決済みチャネルをローカル IPC の `stream.open` へ明示的に転送する。MIDI
  ポートなしプラグインへの MIDI `stream.open` 拒否は維持した。

### デーモンの中継と検証

- `network/daemon/session.go` の `instanceState` と公開 `Instance` スナップショット
  に形式・名前・ベンダー・プラグイン ID・latency / tail・サンプル形式・
  サンプルレート・フレームサイズを追加し、クライアントへ返す `InstanceInfo` に
  全フィールドをコピーして引き継ぐようにした。
- エージェント応答の必須メタデータ欠落・不正形式・名前欠落・サンプルレート
  不一致・フレームサイズ欠落・値域不正を `invalid_message` として拒否し、
  結果不明時と同様に対象ノードへ `session.close` を送ってインスタンスを残さない
  ようにした。snapshot と応答は可変なポインタ / スライスを複製する。

### テストとドキュメント

- `runtime/pwnet-plugin-host/pwn103_test.go` を追加し、VST2 / VST3 / CLAP の
  実フィクスチャで Info（名前・ベンダー・ID・実チャネル・MIDI・latency / tail・
  サンプル形式・サンプルレート・フレームサイズ）と、ローカル IPC
  `instance.create` 応答、VST3 3 in / 2 out 非対称チャネルを検証した。
- `network/agent/pwn103_test.go` を追加し、3 形式と非対称フィクスチャの
  `instance.create` 応答、必須メタデータ欠落・不正値の拒否とプラグインホスト
  終了、任意メタデータ（latency / tail など）省略時の扱い、実ポートに対する
  `stream.open` 検証と非対称チャネル転送を確認した。
- `network/daemon/pwn103_test.go` を追加し、メタデータの応答・セッション
  スナップショットへの引き継ぎとコピー、必須メタデータ欠落・サンプルレート
  不一致時の `invalid_message` と後始末を確認した。
- 既存の fake agent 応答（`network/daemon`、`network/ctl`、`runtime/pwnetctl`、
  `network/agent`）に新必須メタデータを追加した。
- `docs/tasks/plugin-with-network.md` の PWN-103 を完了に更新し、
  `docs/network/features.md` の現状記述を PWN-103 完了に合わせた。

## Caster によるテスト

### 1 回目: 不合格

- `runtime/pwnet-plugin-host` の VST2 Info で `sampleFormats` が `["float32"]`
  になり、`["float32","float64"]` 期待と不一致。
- `network/agent` の VST2 応答も同じ理由で `sampleFormats` が不足。
- `network/ctl` 6 テストと `runtime/pwnetctl` 4 テストが、fake agent 応答に
  必須メタデータ（format など）がないため `invalid_message` やタイムアウトで失敗。
- 修正: VST2 `SupportsDouble()` を float32 / float64 いずれかを開けた場合に
  true とし（`ProcessDouble` の相互変換と整合）、`network/ctl/ctl_test.go` と
  `runtime/pwnetctl/main_test.go` の fake agent 応答へ必須メタデータを追加した。
- `go vet`、`gofmt`、`git diff --check`、`-race` は成功していた。

### 2 回目: 合格

- `CGO_LDFLAGS=-L/lib go test ./runtime/pwnet-plugin-host ./runtime/pluginhost ./network/agent ./network/daemon ./network/pluginhost ./network/proto ./network/loopback ./network/ctl ./runtime/pwnetctl -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./runtime/pwnet-plugin-host ./network/agent ./network/daemon -count=1 -race`: 成功、race 検出なし
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功
- 変更・新規 Go ファイルの `gofmt -l`: 出力なし、`git diff --check`: 成功
- `-run PWN103 -v` で追加した全 PWN-103 テストと 3 形式・非対称・欠落/不正
  メタデータ・stream.open 実ポート検証のサブテストが成功。
- 判定: 合格（必須の修正要求なし）。残余の任意改善提案として、0 チャネル方向
  の非対称ポート返却・stream.open 検証、デーモン側の負値ポート / VST2 pluginId /
  負 latency / 不正 sampleFormats の直接拒否テストが挙げられた（proto 側検証と
  agent 側テストで範囲は担保、PWN-105 以降で拡充可能）。

## 変更ファイル

- `runtime/pluginhost/inner_clap.go`
- `runtime/pluginhost/inner_vst2.go`
- `runtime/pluginhost/inner_vst3.go`
- `runtime/pwnet-plugin-host/plugin.go`
- `runtime/pwnet-plugin-host/pwn103_test.go`
- `network/agent/instance.go`
- `network/agent/pwn103_test.go`
- `network/agent/supervisor_pluginhost_test.go`
- `network/daemon/session.go`
- `network/daemon/pwn103_test.go`
- `network/daemon/session_test.go`
- `network/daemon/connection_test.go`
- `network/ctl/ctl_test.go`
- `runtime/pwnetctl/main_test.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/features.md`
- `docs/logs/2026-12-28_007_pwn-103-instance-metadata.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(pluginhost): report real instance metadata for PWN-103

- expose actual CLAP/VST3 plugin IDs and live Hosted metadata from PluginInstance.Info with nil latency/tail for unknown
- validate plugin host instance metadata and enforce real-port channel checks for agent stream.open
- retain and propagate instance metadata, clone values, and reject missing/invalid metadata in the daemon
- make VST2 report float64 host capability consistently with its conversion path
- add PWN-103 runtime/agent/daemon tests, update fake stubs, docs and task status, and record the Caster test log
```
