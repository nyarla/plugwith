# PWN-002 制御プロトコル（`network/proto`）の拡張

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-002
- スコープ: `network/proto`、`network/ctl/stream_test.go`、`docs/tasks/plugin-with-network.md`、本ログ
- テスト担当: Caster（subagent）

## 目的

PWN-001 で確定した仕様に従い、`network/proto` にパラメータ API、任意プラグイン選択、
インスタンスメタデータ、非対称音声/MIDI ストリーム、追加エラーコードを追加した。
既存の NET-001〜NET-018 PoC メッセージと後方互換を維持しつつ、新しい制御メッセージの
型・バリデーション・JSON エンコード/デコードを実装した。

## 変更内容

### `network/proto/protocol.go`

- `param.list` / `param.get` / `param.set` のメッセージ種別を追加した。
- `parameter_not_found` / `parameter_read_only` / `invalid_parameter_value` の
  エラーコードを追加した。
- パッケージコメントを PWN-002 実装済みの内容へ更新した。

### `network/proto/message.go`

- パラメータ要求・応答を payload/result ディスパッチと `requiresSession` に登録した。
- カスタム `UnmarshalJSON` が返す非 `invalid_message` の構造化エラー
  （`param.set` の数値オーバーフローなど）を payload/result デコードで保持するようにした。

### `network/proto/payloads.go`

- `PluginSelection` の `format` を省略可能にし、`path` / `id` の必須・NUL・空白・
  VST2 での ID 禁止を検証した。`CatalogEntry` の VST2 ID も拒否した。
- `InstanceCreate` に `framesPerPacket` を追加した。
- `InstanceInfo` に `format` / `name` / `vendor` / `pluginId` / `latencySamples` /
  `tailSamples` / `sampleFormats` / `sampleRate` / `framesPerPacket` を追加し、
  負の latency、`-1` 未満の tail、未知・重複・`float32` 欠落の sampleFormats を
  検証した。旧 PoC 応答のフィールド省略は受理する。
- `ConnectionCreate` / `StreamOpen` に `media`、`audioIn`、`audioOut` を追加し、
  `audioIn` / `audioOut` の省略と明示的な 0 を区別する検証、既存対称 `channels`
  との整合性、片方向 0 チャネル許可、両方向 0 拒否、MIDI の音声チャネル 0 と
  `sampleRate` / `framesPerPacket` 必須を実装した。
- 音声ストリームの MTU 上限（既定 `MaxPacketSize` / ヘッダ / float32 サイズ）を
  `ConnectionCreate` / `StreamOpen` で検証した。`ConnectionCreate` は省略時に既定の
  フレーム数・チャネル数を使って対称に検証する。
- `StreamStartResult` に任意の `startSamplePos` を追加した。
- `EventParamChanged` に任意の `index` / `display` を追加し、`value` の必須・
  有限・`[0, 1]` 検証と、欠落・`null` を拒否するカスタム `UnmarshalJSON` を実装した。
  既存 PoC の非正規 `parameterId`（例: `"gain"`）は後方互換のため受理し、コメントで
  明文化した。
- `ParamList` / `ParamInfo` / `ParamListResult` / `ParamGet` / `ParamSet` /
  `ParamValue` を追加した。
  - 値は正規化 `[0, 1]`、`param.set` の NaN / Inf / 範囲外 / 数値オーバーフローは
    `invalid_parameter_value`、欠落・型不正は `invalid_message` とした。
  - `parameterId` は `index:<n>` / `id:<n>` の構文（先頭ゼロ・uint32 範囲外を拒否）、
    `index` はポインタで 0 と省略を区別した。
  - `ParamInfo` / `ParamValue` は必須フィールドの欠落を検出し、`ParamListResult` は
    `parameters` 必須・空配列許可・index 昇順を検証する。

### テストと既存テストの調整

- `network/proto/proto_test.go` に PWN-002 のラウンドトリップ、パラメータ検証、
  プラグイン選択・インスタンスメタデータ、非対称・MIDI・MTU 境界、イベント拡張、
  後方互換、未知フィールド無視のテストを追加した。
- `network/ctl/stream_test.go` の `stream.open` 入力検証テストを、プロトコル層で
  不正になった組み合わせ（MTU 超過チャネル数、MIDI で非 0 チャネル）を避けつつ
  ctl ハンドラの検証を引き続き確認する形へ最小修正した。
- `docs/tasks/plugin-with-network.md` の PWN-002 を完了に更新した。

## 仕様上の判断

- `parameterId` の構文は PWN-001 のエンコード規則に合わせ、先頭ゼロなし・uint32
  範囲内を有効とした。構文不正は `invalid_message` とし、実在しない ID は
  後続の解決処理で `parameter_not_found` とする。
- `ConnectionCreate` の MTU 検証は既定設定値（1200 バイト、2 チャネル、128 フレーム）
  を使用した。設定でこれらを差し替える場合の検証責務は PWN-104 / PWN-301 で扱う。
- 制御プレーンの `event.param_changed` は既存 PoC 互換のため非空 `parameterId` を
  受理し続ける。ローカル IPC イベントの厳格な構文検証は PWN-003 で行う。
- `param.set` の JSON 数値 `1e309` のような float64 範囲外は
  `invalid_parameter_value` として扱う。

## Caster によるテストと修正ループ

### 1 回目: 不合格

- 実行結果: `network/proto` / `network/audio`、`go test ./... -short -count=1`、
  `go vet ./...`、`gofmt -l`、`git diff --check`、非 `-short` のネットワーク・
  ランタイムテストはすべて成功。
- 指摘:
  1. `event.param_changed` の必須 `value` が JSON で欠落・`null` の場合に
     `Value: 0` として受理され、PWN-001 の必須・有限・`[0,1]` 契約に反する。
  2. 改善提案: `ConnectionCreate` の channels 指定 + frames 省略時の MTU 検証、
     `parameterId` の先頭ゼロ・過大桁の扱い、`param.set` の `1e309` の
     エラーコード、`EventParamChanged` のレガシー `parameterId` の明文化。

### 修正

- `EventParamChanged` にカスタム `UnmarshalJSON` を追加し、`value` 欠落・`null`・
  型不正を `invalid_message` で拒否するテストを追加した。
- `validParameterID` で先頭ゼロと uint32 範囲外を構文不正として拒否し、テストを追加した。
- `ConnectionCreate` の MTU 検証を既定 frames / channels を使う対称な検証にし、
  チャネル指定 + frames 省略のケースをテストに追加した。
- `param.set` の範囲外 JSON 数値を `invalid_parameter_value` として保持し、
  `decodePayload` / `decodeResult` で構造化エラーを維持するようにしてテストを追加した。
- レガシー `event.param_changed` の `parameterId` 許容をコメントで明文化した。

### 2 回目: 合格

- `CGO_LDFLAGS=-L/lib go test ./network/proto ./network/audio -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`: 全パッケージ成功
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功
- 変更 Go ファイルの `gofmt -l`: 出力なし
- `git diff --check`: 成功
- 非 `-short` の `network/loopback` / `network/daemon` / `network/agent` /
  `network/ctl` / `runtime/pwnet*` テスト: すべて成功
- 前回指摘の再現プローブ、境界値、後方互換の再確認: すべて期待どおり
- 残る項目は PWN-003 / PWN-104 / PWN-301 / PWN-304 / PWN-307 の後続スコープのみ

## 変更ファイル

- `network/proto/protocol.go`
- `network/proto/message.go`
- `network/proto/payloads.go`
- `network/proto/proto_test.go`
- `network/ctl/stream_test.go`
- `docs/tasks/plugin-with-network.md`
- `docs/logs/2026-12-28_003_pwn-002-control-protocol.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(proto): extend control protocol for PWN-002

- add param.list/get/set messages, parameter payloads, and validation
- add parameter_not_found, parameter_read_only, and invalid_parameter_value errors
- allow catalog-resolved plugin selection and extend instance metadata
- add asymmetric audio/MIDI stream fields, MTU checks, and startSamplePos
- extend event.param_changed with optional index/display and required value validation
- update protocol tests, ctl stream test, task checklist, and work log
```
