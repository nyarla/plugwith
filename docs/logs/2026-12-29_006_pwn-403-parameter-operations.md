# PWN-403 検証用パラメータ操作（`pwnetctl` / `pwnet-jack`）

- 日付: 2026-12-29
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-403
- スコープ: `network/config`、`runtime/pwnet-jack`、`runtime/pwnetctl`、関連テストと `docs/`
- テスト担当: Caster（subagent）

## 目的

`pwnet-jack` と `pwnetctl` から任意 VST2 / VST3 / CLAP プラグインのパラメータ一覧取得・
正規化値設定・プラグイン起点の `event.param_changed` 確認を行えるようにした。
パラメータ設定は音声・MIDI ストリーム開始前（処理ポンプ開始前）に適用し、失敗時は
起動エラーとしてクリーンアップする。

## 変更内容

### 設定（`network/config`）

- `CtlConfig` に `PluginFormat` と `ListParams` を追加した。
- `ParseCtl` に `-format vst2|vst3|clap` と `-list-params` を追加した。
- `CtlConfig.Validate` で形式値と明示的な VST2 指定での `-plugin-id` 禁止を検証するようにした。

### `runtime/pwnet-jack`

- 起動時に `param.list` を取得し、`info` で件数、`debug` で各パラメータの index / ID /
  名前 / 短縮名 / モジュール / 単位 / 値 / 表示値 / 既定値 / ステップ数 / 自動化可否 /
  読み取り専用をログ出力するようにした（`params.go`）。
- `-param` の `param.set` を指定順に適用し、設定結果をログへ出力する。失敗は
  `param.set <selector>: <error>` として起動エラーにし、既存のクリーンアップ経路で
  インスタンス・セッション・JACK クライアントを解放する。
- `event.param_changed` を `parameter changed: index=... id=... value=... display=...`
  としてログ出力する。イベントに表示値が無い場合は `param.get` または既知の一覧値を
  使い、直前の既知値と同じ値のイベントは `duplicate=true` を付けて明示する。
- ポートなし・MTU 超過などの検証をパラメータ取得・設定より前に移し、不要な要求を
  送らないようにした。

### `runtime/pwnetctl`

- 固定の `Format: FormatCLAP` を廃止し、`resolveSelection` で `-format` の明示値、
  ローカル `format.Detect`、デーモンのカタログ解決の順にプラグイン選択を解決するようにした。
- ローカル検出で VST2 と判定された場合の `-plugin-id` 併用も実行開始前に拒否する。
- `-list-params` で `param.list` の結果を `ParamInfo` 配列の JSON として標準出力へ出す。
- `-param` を `connection.create` より前に適用し、失敗時は操作名・セレクタ・構造化エラーを
  stderr に出して終了コード 1 で終了するようにした。
- `-duration` 中の `event.param_changed` を
  `pwnetctl: param_changed id=... [index=...] value=... display=...` として stderr へ出す。
- 標準出力を注入できる `runCLIWithWriters` を追加し、既存の CLI フラグ・疑似入出力・
  ゴールデン経路はフラグ未指定時に維持した。

### テスト

- `network/config/config_test.go` に `-format` / `-list-params` / 不正形式 / VST2+ID の検証を追加した。
- `runtime/pwnet-jack/pwn403_test.go` を追加し、起動時一覧ログ、INFO での詳細抑制、
  `-param` 設定ログ、未知 ID・読み取り専用・index 範囲外・`param.list` 失敗の起動エラーと
  クリーンアップ、`event.param_changed` ログと重複明示を検証した。
- `runtime/pwnetctl/pwn403_test.go` を追加し、形式解決、3 形式（CLAP / VST3 / VST2）の
  選択・一覧 JSON 出力・`param.set` 適用順、未知 ID・読み取り専用・一覧失敗のエラー終了、
  実行中の `event.param_changed` 表示、既存の疑似入出力ゴールデン維持を検証した。
- 既存の `pwnet-jack` テストサーバへ `param.list` / `param.get` / `param.set` 応答と
  パラメータエラー処理を追加し、起動シーケンス期待値を新順序へ更新した。
- 既存の `pwnetctl` テスト用エージェントへパラメータ API 応答を追加した。

### ドキュメント

- `docs/tasks/plugin-with-network.md` の PWN-403 を完了に更新し、ステータスを
  PWN-403 完了・PWN-404 以降未着手へ変更した。
- `docs/network/spec.md` に `pwnetctl` / `pwnet-jack` のパラメータ操作、ストリーム開始前の
  適用順、一覧ログ・JSON 出力、`event.param_changed` のログと重複明示を追記し、
  固定 CLAP の記述を更新した。
- `docs/network/features.md` と `docs/network/runbook.md` の実装状況・互換性メモを更新した。

## Caster によるテスト

### 1 回目: 合格

指定コマンドはすべて成功:

- `CGO_LDFLAGS=-L/lib go build -o /tmp/pwnet-jack-caster403 ./cmd/pwnet-jack`
- `CGO_LDFLAGS=-L/lib go build -o /tmp/pwnetctl-caster403 ./cmd/pwnetctl`
- `CGO_LDFLAGS=-L/lib go test ./network/config ./runtime/pwnet-jack ./runtime/pwnetctl -count=1 -timeout 300s`
- `CGO_LDFLAGS=-L/lib go test -race ./network/config ./runtime/pwnet-jack ./runtime/pwnetctl -count=1 -timeout 300s`
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1 -timeout 300s`
- `CGO_LDFLAGS=-L/lib go vet ./...`
- `gofmt -l network/config runtime/pwnet-jack runtime/pwnetctl`
- `git diff --check`
- PWN-403 テストの `-count=20` 反復、3 形式の既存パラメータ結合テスト
  （`network/agent` PWN-203/204、`network/loopback` PWN-305/310、
  `runtime/pwnet-plugin-host` PWN-204）も成功。

非ブロッキング所見として、`pwnetctl` のローカル VST2 検出と `-plugin-id` 併用の
一致、仕様中の `param_changed` ログ例の `index` 任意表記が挙げられた。

### 2 回目: 合格

上記の非ブロッキング所見 2 点（`runtime/pwnetctl/main.go` の VST2+ID 拒否、
`docs/network/spec.md` の表記と拒否条件）を修正して Caster に再テストを依頼し、
上記のビルド・対象テスト・`-race`・全 `-short`・`go vet`・`gofmt`・`git diff --check`
がすべて成功した。必須修正点なし、同じ指摘の繰り返しなし。判定: 合格。

## 変更ファイル

- `network/config/config.go`
- `network/config/config_test.go`
- `network/config/parse.go`
- `runtime/pwnet-jack/main.go`
- `runtime/pwnet-jack/main_test.go`
- `runtime/pwnet-jack/params.go`
- `runtime/pwnet-jack/pwn403_test.go`
- `runtime/pwnetctl/main.go`
- `runtime/pwnetctl/main_test.go`
- `runtime/pwnetctl/pwn403_test.go`
- `docs/network/spec.md`
- `docs/network/features.md`
- `docs/network/runbook.md`
- `docs/tasks/plugin-with-network.md`
- `docs/logs/2026-12-29_006_pwn-403-parameter-operations.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(pwnet): implement PWN-403 parameter verification operations

- fetch and log instance parameters at pwnet-jack startup and apply -param before streams start
- log runtime event.param_changed with id/value/display and mark duplicate values
- remove fixed CLAP selection from pwnetctl and add -format, -list-params, and pre-stream -param handling
- document parameter application timing, CLI behavior, and duplicate event marking
- add config, pwnet-jack, and pwnetctl tests and record Caster verification
```
