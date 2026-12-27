# ロギング設定・メッセージの整合性修正

- 日付: 2026-12-27
- ブランチ: `add-logger-support`
- 対応項目: `plugwith-*` / `pwnet-*` コマンド群のログ設定環境変数と CLI 優先順位の整合性修正
- スコープ: `logging/`、`network/config/`、`runtime/jack/`、`runtime/vst2plugin/`、`runtime/vst3plugin/` の確認、`runtime/pwnet-*` のテスト、`README.md`、`docs/network/`、本ログ
- テスト担当: Caster（subagent）

## 目的

このブランチで追加したロギング機構について、対象コマンド群のログ設定・
メッセージ・ドキュメントの整合性を確認し、次を満たすように修正した。

- 対象は `plugwith-` で始まるコマンド（`plugwith-jack-client` / `plugwith-vst2` /
  `plugwith-vst3`）と `pwnet-` で始まるコマンド（`pwnet-agent` / `pwnet-daemon` /
  `pwnet-plugin-host`）とし、CLI ツールの `plugwith` と `pwnetctl` は除外する。
- 環境変数は各コマンド名を部分的に含むコマンド固有の名前を使い、未設定の項目は
  グループ共通、さらに共通のフォールバックへ順に解決する。
- 環境変数とコマンド引数の両方がある場合は、実行時にコマンド引数を優先する。
  不正な環境変数レベルが設定されていても、明示的な `-log-level` や `-debug` で
  上書きできるようにする。

## 実装

### `logging` パッケージ

- `EnvPrefix = "PLUGWITH"` を追加し、既存の `EnvLevel` / `EnvFile` を
  `PLUGWITH_LOG_LEVEL` / `PLUGWITH_LOG_FILE` の共通フォールバックとして維持した。
- `EnvLevelName(prefix)` / `EnvFileName(prefix)` を追加し、接頭辞から
  `<prefix>_LOG_LEVEL` / `<prefix>_LOG_FILE` を組み立てられるようにした。
- `ConfigFromEnvFor(lookup, prefixes...)` を追加した。レベルとファイルを
  独立に、指定した接頭辞の優先順で最初の非空値から解決する。空値は無視する。
  上位のレベルが不正な場合はエラーを返しつつ、解決済みのファイルと既定レベルを
  返すため、CLI フラグの解析後に明示指定で上書きできる。
- `FlagProvided(fs, name)` を追加し、`flag.FlagSet.Visit` で明示指定された
  フラグを判定できるようにした。既存の `ConfigFromEnv` / `RegisterFlags` は
  互換性を維持した。

### コマンド別の環境変数と優先順位

| コマンド | コマンド固有 | グループフォールバック | 共通フォールバック |
| --- | --- | --- | --- |
| `plugwith-jack-client` | `PLUGWITH_JACK_CLIENT_LOG_*` | `PLUGWITH_LOG_*` | — |
| `plugwith-vst2` | `PLUGWITH_VST2_LOG_*`（既存） | `PLUGWITH_LOG_*` | — |
| `plugwith-vst3` | `PLUGWITH_VST3_LOG_*`（既存） | `PLUGWITH_LOG_*` | — |
| `pwnet-agent` | `PWNET_AGENT_LOG_*` | `PWNET_LOG_*` | `PLUGWITH_LOG_*` |
| `pwnet-daemon` | `PWNET_DAEMON_LOG_*` | `PWNET_LOG_*` | `PLUGWITH_LOG_*` |
| `pwnet-plugin-host` | `PWNET_PLUGIN_HOST_LOG_*` | `PWNET_LOG_*` | `PLUGWITH_LOG_*` |

- `runtime/jack/run.go` は `PLUGWITH_JACK_CLIENT_LOG_*` を最初に読み、
  `PLUGWITH_LOG_*` へフォールバックするようにした。環境変数解析エラーは
  `-log-level` または `-debug` が明示された場合に無視し、CLI を優先する。
  `-version` と `-h` は不正な環境変数があっても先に処理される。
- `network/config/parse.go` は `ParseDaemon` / `ParseAgent` / `ParsePluginHost`
  で `PWNET_<COMMAND>_LOG_*` → `PWNET_LOG_*` → `PLUGWITH_LOG_*` の順に解決し、
  `-log-level` 明示時は環境変数の不正レベルエラーを上書きするようにした。
- VST2 / VST3 ラッパーは既存のコマンド固有変数と共通フォールバック、
  `*_DEBUG` の優先順位を確認し、実装変更は不要だった。
- ログメッセージのレベル・出力形式・用語を対象コマンド全体で確認し、
  ログメッセージ自体の不整合は見つからなかった。

### ドキュメント

- `README.md` の JACK クライアント節、ネットワーク PoC 節、`logging` パッケージ節に
  コマンド固有環境変数とフォールバック順を追記した。
- `docs/network/runbook.md` のデーモン・エージェント・プラグインホスト起動手順に
  コマンド固有環境変数とフォールバックを追記した。
- `docs/network/spec.md` の設定型表へ `DaemonConfig.Logging` /
  `AgentConfig.Logging` を追加し、CLI フラグ表のデーモン・エージェントに
  `-log-level` / `-log-file` を追加した。プラグインホスト・エージェント・
  デーモンのログ設定記述も新しい環境変数名へ揃えた。

## テスト

テスト実行とレビューは Caster に委譲し、1 回目で合格した。

- 追加・更新したテスト:
  - `logging/logging_test.go`: 環境変数名生成、`ConfigFromEnvFor` の
    コマンド固有 → グループ → 共通の優先順位、レベルとファイルの独立解決、
    空値のフォールバック、不正レベルの部分設定、`FlagProvided` を検証。
  - `network/config/logging_test.go`: デーモン・エージェント・プラグインホストの
    コマンド固有 / グループ / 共通フォールバック、CLI フラグによる不正な
    環境変数の上書き、フラグ未指定時の不正レベル拒否を検証。
  - `runtime/jack/logging_test.go`: コマンド固有環境変数、共通フォールバック、
    `-log-level` / `-log-file` による環境変数上書きと環境変数ログファイルが
    作成されないことを検証。
  - `runtime/pwnet-agent/logging_test.go`、`runtime/pwnet-daemon/logging_test.go`、
    `runtime/pwnet-plugin-host/logging_test.go`: CLI の環境変数テストを各コマンドの
    固有環境変数へ更新。
- Caster 1 回目: 合格。必須修正なし。
  - `gofmt -l` 出力なし、`git diff --check` 成功、`go vet ./...` 成功。
  - 対象 8 パッケージの `go test -count=1`、`go test ./... -short -count=1`、
    非 short の `go test ./... -count=1`、対象パッケージの `-race` がすべて成功。
  - ビルドした `plugwith-jack-client` / `pwnet-daemon` / `pwnet-agent` /
    `pwnet-plugin-host` で、コマンド固有・グループ・共通フォールバック、
    CLI 上書き、不正環境変数の拒否、`-debug` による上書きを実動作確認。
  - ログメッセージのレベル・書式に不整合なしとの判定。
- 任意提案（今回は未変更）:
  - `runtime/jack/logging_test.go` に不正環境変数単独拒否と `-debug` 上書きの
    自動テストを追加するとより堅牢。
  - `network/config/logging_test.go` のフォールバックテストで上位環境変数を
    明示的にクリアすると、実行環境の影響を受けにくい。
  - VST2 の README に VST3 と同様の `*_DEBUG` と共通レベルの優先順位を追記。
  - 過去の作業ログは当時の記録として更新しない。

## 残スコープ

- 実 VST2 / VST3 ホスト（DAW）上でのラッパーの環境変数切り替え手動確認は、
  実ホストが必要なため未実施。native fixture を含む非 short テストで代替した。
- 作業ツリーの未追跡の SPEED-001 テストベースライン計測のための一時ファイルは既存の成果物のためコミット対象外。

## 変更ファイル

- `README.md`
- `docs/network/runbook.md`
- `docs/network/spec.md`
- `docs/logs/2026-12-27_004_logging-consistency.md`（本ファイル）
- `logging/config.go`
- `logging/logging.go`
- `logging/logging_test.go`
- `network/config/config.go`
- `network/config/logging_test.go`
- `network/config/parse.go`
- `runtime/jack/logging_test.go`
- `runtime/jack/run.go`
- `runtime/pwnet-agent/logging_test.go`
- `runtime/pwnet-daemon/logging_test.go`
- `runtime/pwnet-plugin-host/logging_test.go`

## コミット

本ログを含むコミット:

```
fix(logging): align command-specific env vars and precedence

- add command-specific logging env vars with group/common fallbacks
- let explicit CLI log flags override invalid environment values
- resolve levels and files independently across env prefixes
- add precedence and CLI override tests for plugwith/pwnet commands
- document command-specific logging configuration consistently
- record the Caster test pass and work log
```
