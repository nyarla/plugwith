# PWN-101 エージェントカタログとプラグイン選択の汎用化

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-101
- スコープ: `network/agent`、`docs/network/spec.md`、`docs/tasks/plugin-with-network.md`、本ログ
- テスト担当: Caster（subagent）

## 目的

PWN-001 で確定したプラグイン選択規則と実ポート規則に合わせて、エージェントの
カタログ構築・プラグイン選択・インスタンス作成・MIDI ポート公開を汎用化した。
プラグインホスト自体の任意プラグイン読み込み（PWN-102）やメタデータ返却の
最終整備（PWN-103）は後続タスクのスコープとして維持し、エージェントが選択と
実ポート検証を正しく行える状態にした。

## 変更内容

### `network/agent/catalog.go`

- `BuildCatalog` は従来どおり設定順に `format.Detect` だけを使って VST2 / VST3 /
  CLAP を判定し、ネイティブコードをロードしない。
- カタログの `path` は設定文字列そのまま、`name` はベース名から拡張子を除いた
  表示名、`id` はネイティブコードをロードせず取得できないため空のまま公開する
  ことをコメントで明示した。

### `network/agent/instance.go`

- `selectAllowedPlugin` を PWN-001 の選択規則に合わせて更新した。
  - `format` 省略時はカタログ項目から一意に解決し、0 件は `plugin_not_found`、
    複数件は `invalid_message` にする。
  - `path` はカタログ登録値との完全一致で照合する。
  - ID のみの選択はカタログに非空 ID がある場合だけ許可し、カタログ ID がない
    場合は `path` 併用を案内する `plugin_not_found` にする。
  - VST2 への ID 指定は `format` 明示・省略のどちらでも `invalid_message` で拒否する。
  - カタログ ID が空の VST3 / CLAP に対して `path` + `id` が指定された場合は、
    要求された `id` を確定値としてプラグインホストへ転送する。
- `localInstanceCreate` で確定した形式・パス・ID と、要求された `sampleRate` /
  `framesPerPacket` をローカル IPC の `instance.create` に渡すようにした。
- `validateInstanceRequest` から設定チャンネル数との比較と MIDI 禁止を削除し、
  ターゲット検証とサンプルレート一致検証を維持した。
- `instance.create` 後に `validateRequestedPorts` で `channels` の非 0 フィールドを
  実プラグインの `audioIn` / `audioOut` / `midiIn` / `midiOut` と照合する。
  不一致時はプラグインホストを終了してプラグインを閉じ、インスタンスを残さず
  `invalid_message` を返す。プラグインホストが返した形式が選択形式と異なる場合も
  同様に拒否して後始末する。
- 成功応答の `InstanceInfo` に形式・名前・ベンダー・プラグイン ID・実ポート
  （`Ports.MidiIn` / `MidiOut` を含む）・latency / tail・サンプル形式・サンプル
  レート・フレームサイズを設定する。
- `managedInstance` に実ポートを保持し、`stream.open` の `media = midi` は
  MIDI ポートを持つプラグインだけに許可する。MIDI ポートがない場合は
  ローカル IPC へ転送せず `port_not_found` を返し、ポートがある場合は
  `media = midi` と `streamId` をプラグインホストへ転送する。

### テストとドキュメント

- `network/agent/pwn101_test.go` を追加し、以下を検証した。
  - VST2 / VST3 / CLAP のカタログ構築、形式省略時の一意解決、曖昧・未許可・
    存在しないパス、ID のみ選択の拒否と案内、VST3 / CLAP の `path` + `id` 転送、
    VST2 の ID 拒否。
  - 非対称チャネル（1 in / 2 out）を実ポートとして受理すること、音声・MIDI の
    要求ポート不一致を `invalid_message` で拒否しプラグインホストを後始末すること。
  - `InstanceInfo.Ports` への MIDI ポート反映、MIDI 非対応プラグインへの
    `stream.open` 拒否と、MIDI ポートありプラグインへの転送。
  - トレース付き CLAP フィクスチャで `BuildCatalog` が `clap_entry.init` を
    呼ばない（ネイティブコードをロードしない）こと。
- `network/agent/supervisor_pluginhost_test.go` の起動前チャネル検証テストを、
  実ポート検証が新テスト側で行われることに合わせて整理した。
- `docs/network/spec.md` の選択規則に、カタログ ID が空の VST3 / CLAP での
  `path` + `id` 転送規則を追記し、NET-010 の旧記述を PWN-101 の現行挙動へ更新した。
- `docs/tasks/plugin-with-network.md` の PWN-101 を作業・完了条件とも完了に更新した。

## Caster によるテスト

### 1 回目: 合格

- `CGO_LDFLAGS=-L/lib go test ./network/agent -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./network/agent -short -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./network/proto ./network/pluginhost ./runtime/pwnet-plugin-host -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./network/agent -count=1 -race`: 成功
- `CGO_LDFLAGS=-L/lib go test ./network/... -short -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功
- `gofmt -l network/agent`: 出力なし
- `git diff --check`: 成功
- 追加プローブ（`-overlay` でリポジトリ外から注入）で、不一致拒否後の同一セッション
  再作成成功、プラグインホスト形式不一致の拒否と回収、パス完全一致、0 チャネル制約、
  MIDI 出力ポートのみのプラグインへの MIDI `stream.open` を確認し全件合格。
- 判定: 合格（必須の修正要求なし）。任意の改善提案として、拒否後の再試行成功と
  形式不一致拒否の回帰テスト追加、仕様の旧 NET 節更新、タスク状態更新が挙げられ、
  仕様・タスク・ログは本作業で更新した。PWN-102 のプラグイン ID 実使用と
  PWN-104 のデーモン側解決は後続タスクのスコープ。

## 変更ファイル

- `network/agent/catalog.go`
- `network/agent/instance.go`
- `network/agent/pwn101_test.go`
- `network/agent/supervisor_pluginhost_test.go`
- `docs/network/spec.md`
- `docs/tasks/plugin-with-network.md`
- `docs/logs/2026-12-28_005_pwn-101-agent-catalog-selection.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(agent): generalize catalog plugin selection for PWN-101

- resolve omitted plugin format and path+ID selection from the agent catalog
- forward resolved selection, sample rate, and frames per packet to the plugin host
- validate required audio/MIDI ports against the loaded plugin and publish MIDI ports
- reject MIDI stream.open for plugins without MIDI ports and keep BuildCatalog free of native loading
- add PWN-101 tests, update spec/task docs, and record the work log
```
