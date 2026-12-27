# 共通ロギング基盤の追加

- 日付: 2026-12-25
- ブランチ: `logger-interface`
- 対応項目: プロジェクト全体で使う共通ロギング基盤の追加
- スコープ: `logging/`、`README.md`、`docs/logs/2026-12-25_008_logging-foundation.md`
- テスト担当: Caster（subagent）

## 目的

全 runtime / コマンドから利用する共通のロギング基盤を追加する。ログ種別を
`debug` / `info` / `warn` / `error` の 4 段階に分け、既定では標準出力へ出力し、
引数または環境変数で指定された場合はファイルへ出力できるようにする。

今回は共通基盤のみを追加し、既存の `cmd/` / `runtime/` / `network/` などへ
ロギング機構を組み込む実装はスコープ外とした。

## 実装

### `logging/logging.go`

- `Level` と `LevelDebug` / `LevelInfo` / `LevelWarn` / `LevelError` を追加した。
  `LevelInfo` をゼロ値とし、既定レベルを `info` にした。
- `Level.String()` は小文字名を返し、`Level.Valid()` で範囲を検証する。
- `ParseLevel` は前後空白を無視して大文字小文字を区別せず
  `debug` / `info` / `warn` / `error` を解析し、それ以外はエラーにする。
- `Logger` と `New(Config)` を追加した。
  - 出力形式は
    `2026-12-25T10:20:30.123Z [INFO] message`（RFC3339 ミリ秒、大文字の
    レベル表記、改行付き）。空メッセージでは末尾スペースを付けない。
  - 既定の出力先は標準出力。`Config.File` が指定された場合は
    `O_CREATE|O_WRONLY|O_APPEND`（モード `0644`）でファイルを開き、
    標準出力の代わりに追記する。`Config.Output` は `File` 未指定時の
    出力先差し替えに使う。
  - `Debug` / `Debugf` / `Info` / `Infof` / `Warn` / `Warnf` /
    `Error` / `Errorf` / `Log` / `Logf` / `Enabled` を提供する。
    無効レベルのメッセージはフォーマットせず破棄する。
  - `Close` は所有するファイルを閉じて以後の出力を停止する。冪等で、
    `Close` 後は `Enabled` が false を返す。
  - `nil` の `*Logger` は no-op として扱う。
  - 書き込みと `Close` は mutex、閉塞状態は atomic で保護し、並行利用に対応する。

### `logging/config.go`

- `Config`（`Level` / `File` / `Output`）と `DefaultConfig` を追加した。
- `ConfigFromEnv` は `PLUGWITH_LOG_LEVEL` と `PLUGWITH_LOG_FILE` を読み取る。
  空の環境変数は無視し、不正なレベルは環境変数名と値を含むエラーにする。
  `lookup` が nil の場合は `os.Getenv` を使う。
- `RegisterFlags` は `flag.FlagSet` に `-log-level` と `-log-file` を登録する。
  現在の `Config` を既定値にするため、環境変数から読み込んだ設定を
  コマンドライン引数で上書きできる。

### `logging/logging_test.go`

- レベル解析・文字列化・妥当性、既定設定、環境変数読み取り、フラグ登録、
  環境変数既定値のフラグ上書き、不正値、nil 引数を検証した。
- 標準出力既定、`Config.Output`、ファイル出力・追記・`Output` より `File`
  優先、ファイルオープン失敗、親ディレクトリ不在を検証した。
- レベルフィルタ、出力形式、末尾改行、空メッセージ、`Log` / `Logf`、
  不正レベル破棄、無効レベルでフォーマットしないこと、`Close` と
  `Close` 後の `Enabled`、nil ロガーを検証した。
- メモリバッファとファイルへの並行書き込み、`Close` と書き込みの並行実行を
  検証した。

### `README.md`

- 構成一覧に `logging/` を追加し、`logging` パッケージの説明を追加した。
- 出力行フォーマット、`Config.Output`、環境変数・フラグの対応を記載した。

## テスト

テスト実行は Caster に委譲した。

- Caster 1 回目: 不合格。
  - `gofmt -l logging`、`git diff --check`、`go vet ./...` は成功。
  - `go test ./logging -count=1 -race -v` で 10 件失敗。出力のレベル表記が
    `Level.String()` の小文字 `[info]` のままだったが、テストと README は
    大文字 `[INFO]` を期待していた。
  - 修正: `write` で `strings.ToUpper(level.String())` を使うようにし、
    空メッセージの末尾スペース除去、`Close` 後の `Enabled` false 化、
    ファイル並行追記・`Close` 並行・親ディレクトリ不在のテスト追加、
    README への出力形式と `Config.Output` の追記を行った。
- Caster 2 回目: 合格。修正必須の指摘なし。
  - `gofmt -l logging` 出力なし、`git diff --check` 成功。
  - `CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./logging -count=1 -race -v` 成功
    （35 テスト全件 PASS、データレースなし）。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` 全パッケージ成功。
  - リポジトリ外の独自モジュールでも境界値・異常系・並行性・追記・
    環境変数 / フラグ優先順位を `-race` 付きで確認し、9 項目すべて PASS。

## 残スコープ

- 既存の `cmd/` / `runtime/` / `network/` などへのロギング機構の組み込みは
  今回のスコープ外のため未実施。
- 任意の改善余地: 内部改行を含むメッセージの 2 行目以降への接頭辞付与、
  `msg == "\n"` の末尾スペース扱い、`PLUGWITH_LOG_FILE` の前後空白トリミングの
  仕様明記、`docs/tasks/done/2026-12-27_001_current-tasks.md` への追記。
- リポジトリ直下の未追跡の SPEED-001 テストベースライン計測のための一時ファイルは今回の作業と無関係のためコミットしない。

## 変更ファイル

- `logging/logging.go`
- `logging/config.go`
- `logging/logging_test.go`
- `README.md`
- `docs/logs/2026-12-25_008_logging-foundation.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(logging): add common leveled logging foundation

- add debug/info/warn/error levels with stdout default and append-only file output
- add ConfigFromEnv and RegisterFlags for PLUGWITH_LOG_* and -log-* settings
- add unit tests for levels, destinations, flags, env, close, and concurrency
- document the logging package and add the work log
```
