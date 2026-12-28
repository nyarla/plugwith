# PWN-104 エージェント・デーモン中継の汎用化

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-104
- スコープ: `network/agent`、`network/daemon`、関連テストと `docs/`
- テスト担当: Caster（subagent）

## 目的

任意の VST2 / VST3 / CLAP プラグインを 1 つ選んで実行するための制御経路を、
グローバルなチャネル数・単一形式固定の PoC 経路から一般化した。エージェントは
インスタンスごとのプラグイン選択・サンプルレート・フレームサイズ・チャネル数を
プラグインホストへ渡し、デーモンは形式省略のカタログ解決、実ポートの検証と
保存、非対称音声チャネル・media 種別・接続ごとのフレームサイズの中継を行う。
MIDI ストリームの実処理（PWN-307）とプラグインホスト側の連続処理・可変フレーム
実処理（PWN-301〜303）は後続タスクのスコープとして維持した。

## 変更内容

### エージェント

- `startPluginHostLocked` に解決済みの `CatalogEntry` と `InstanceCreate` を渡し、
  プラグインホスト起動設定へ形式・ID・サンプルレート・フレームサイズ・
  インスタンス要求に応じたチャネル既定値を反映するようにした。要求チャネルが
  設定の MTU を超える場合は安全な既定値へフォールバックし、グローバルな
  `cfg.Audio.Channels` と実プラグインのポートを比較しない。
- `handleInstanceCreate` で有効なサンプルレート・フレームサイズを確定してローカル
  IPC の `instance.create` に明示的に渡すようにした。
- `handleStreamOpen` でストリームのサンプルレートをインスタンスの値と照合し、
  `sendEndpoint` / `receiveEndpoint` をローカル IPC へ転送するようにした。
  非対称チャネルは `audioIn` / `audioOut` を明示し、対称時のみ互換用の
  `channels` を設定する。音声ポートを持たないプラグインへの音声ストリームは
  `port_not_found` にした。
- インスタンス作成・ストリーム開始ログへ形式・パス・ID・実チャネル数を追加した。

### デーモン

- `handleInstanceCreate` から設定チャネル数との比較と MIDI 指定の一括拒否を外し、
  セッションサンプルレート一致は維持した。返却された実音声/MIDI ポートを検証・
  保存し、要求された非 0 チャネル/ポートやフレームサイズと不一致なら
  `invalid_message` としてインスタンスを残さず `session.close` で後始末する。
- `selectAgentNodeForPlugin` をデーモン側のカタログ選択解決へ拡張した:
  - `format` 省略時の一意解決、曖昧時の `invalid_message`、一致なしの
    `plugin_not_found`、ID のみ選択のカタログ ID 要件、`path` + `id` の
    カタログ ID 空時の要求 ID 転送、VST2 の ID 指定拒否をエージェントと同規則で
    処理する。
  - 対象エージェント指定・名前解決・登録順選択・セッション所有者検査を維持し、
    確定した形式・パス・ID をエージェントへ転送してインスタンス状態にも保存する。
- `connection.create` を非対称 `audioIn` / `audioOut`、`media`（audio/midi）、
  接続ごとの `sampleRate` / `framesPerPacket` に対応させ、デーモン設定の
  チャネル数・フレームサイズとの比較を撤去した。接続先インスタンスの実ポートと
  チャネル数、MIDI ポートの有無・`midi_in` / `midi_out` 方向、インスタンスの
  サンプルレートを検証する。
- `stream.open` へ正規化した `media`、非対称音声チャネル、接続ごとのフレーム
  サイズを転送する。`Connection` スナップショットと内部状態に `Media`、
  `AudioIn`、`AudioOut` を追加し、従来の対称 `Channels` も維持した。
- 接続作成ログへ `media`・実チャネル・サンプルレート・フレームサイズを追加した。
- 既存の単一接続・ロールバック・`connection.remove`・イベント通知経路は維持した。

### テストとドキュメント

- `network/agent/pwn104_test.go` を追加し、プラグインホスト起動引数
  （選択形式/ID、サンプルレート、フレームサイズ、要求チャネル）とローカル IPC の
  `instance.create` / 非対称 `stream.open`・エンドポイント転送・サンプルレート
  不一致拒否を検証した。
- `network/agent/pwn104_integration_test.go` を追加し、実デーモン・実エージェント・
  実プラグインホストで CLAP / VST2 / VST3（2 in / 2 out）と VST3 非対称
  （3 in / 2 out、フレーム 64）の形式省略 `instance.create` と
  `connection.create` / `remove` を確認した。
- `network/daemon/pwn104_test.go` を追加し、形式省略/ID のみ/曖昧/VST2 ID の
  選択解決と確定形式転送、実ポート・MIDI・フレームサイズ検証と失敗時クリーンアップ、
  非対称（1/2、0/2、2/0）、MIDI media、接続ごとのフレームサイズ、不正チャネル・
  未知インスタンス拒否を検証した。
- 既存の `connection_test.go` から、PWN-104 で受理するようになったフレームサイズ
  不一致の拒否期待を削除した。
- `docs/tasks/plugin-with-network.md` の PWN-104 を完了に更新し、
  `docs/network/spec.md` の NET-012 / NET-013 の旧記述と
  `docs/network/features.md` の現状記述を PWN-104 に合わせた。

## Caster によるテスト

### 1 回目: 合格

- `CGO_LDFLAGS=-L/lib go test ./network/agent ./network/daemon ./network/loopback ./network/ctl ./network/proto ./network/pluginhost -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./network/agent ./network/daemon -count=1 -race`: 成功、race 検出なし
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功
- `gofmt -l network/agent network/daemon`: 出力なし
- `git diff --check`: 成功
- `TestPWN104DaemonAgentIntegrationAllFormats` の clap / vst2 / vst3 /
  vst3-asymmetric サブテストが実フィクスチャで成功し、形式省略選択・実ポート・
  非対称 3 in / 2 out・接続ごとのフレーム 64 の中継を確認。
- 追加の overlay プローブ（リポジトリ非変更）で、daemon の 2 in / 0 out 接続成功、
  音声ポートなしへの `port_not_found`、MIDI `midi_out` 方向不足への
  `port_not_found`、agent の 0 in / 2 out・2 in / 0 out 中継を確認。
- `TestSupervisorPluginHostCrashNotifiesAndCleansUp`、
  `TestConnectionInstanceLostAndUnregisteredEvent` などで
  `event.instance_lost` / `event.stream_state` とクリーンアップ維持を確認。
- 判定: 合格（必須の修正要求なし）。

### 残課題（PWN-104 の範囲外）

- 実プラグインホストの連続処理ポンプ、0 チャネル方向の実処理、接続ごとに異なる
  `framesPerPacket` の実処理は PWN-301〜303、MIDI ストリーム実処理は PWN-307 で
  実装する。現状のプラグインホストは `framesPerPacket != InstanceInfo.FramesPerPacket`
  を拒否するため、実プラグインでの可変フレーム end-to-end は後続タスクで検証する。

## 変更ファイル

- `network/agent/instance.go`
- `network/agent/pwn104_test.go`
- `network/agent/pwn104_integration_test.go`
- `network/daemon/session.go`
- `network/daemon/connection.go`
- `network/daemon/connection_test.go`
- `network/daemon/pwn104_test.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/spec.md`
- `docs/network/features.md`
- `docs/logs/2026-12-28_008_pwn-104-agent-daemon-relay.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(network): generalize agent and daemon relay for PWN-104

- pass per-instance plugin selection, sample rate, frame size, and channel defaults to the plugin host
- resolve omitted plugin format on the daemon and forward resolved selections while validating real instance ports
- support asymmetric audio channels, media type, and per-connection frame size in daemon connections
- add PWN-104 agent/daemon tests including real three-format integration and update docs and work log
```
