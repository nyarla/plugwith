# `tmp/` 参照の一時ファイル表現への書き換え

- 日付: 2026-12-27
- ブランチ: `documents-organization`
- 対応項目: 削除予定のリポジトリ直下 `tmp/` への言及を文脈に応じた一時ファイル表現へ変更
- スコープ: `docs/logs/` の関連ログ、本ログ

## 目的

リポジトリ直下の `tmp/` を削除するため、追跡文書内に残る相対パス
`tmp/...` への言及を、それぞれの文脈に合った「○○のための一時ファイル」
という表現へ書き換える。システムの `/tmp` や `.tmp-arion-*`、コード内の
変数名 `tmp` は対象外とした。

## 変更内容

- `docs/logs/2026-12-25_001_speed-001-test-baseline.md` の使用データ欄から
  `tmp/` 配下のパスを削除し、次の表現へ変更した。
  - GitHub Actions `test.yml` job ログ取得のための一時ファイル
  - GitHub Actions 計測 workflow artifact 取得のための一時ファイル
- `tmp/` を未追跡の一時成果物として説明していた次の 8 ログの記述を、
  「SPEED-001 テストベースライン計測のための一時ファイル」へ変更した。
  - `docs/logs/2026-12-25_008_logging-foundation.md`
  - `docs/logs/2026-12-25_009_jack-client-logging.md`
  - `docs/logs/2026-12-25_010_vst2-wrapper-logging.md`
  - `docs/logs/2026-12-25_011_vst3-wrapper-logging.md`
  - `docs/logs/2026-12-27_001_pwnet-daemon-logging.md`
  - `docs/logs/2026-12-27_002_pwnet-agent-logging.md`
  - `docs/logs/2026-12-27_003_pwnet-plugin-host-logging.md`
  - `docs/logs/2026-12-27_004_logging-consistency.md`

## 検証

- リポジトリ内にディレクトリを指す相対パス `tmp/` への言及が残っていないことを
  `rg` で確認した（`/tmp`、`.tmp-arion-*`、`lib/vst3/include` のベンダー
  ヘッダ、`runtime/jack/state.go` の変数名 `tmp` は対象外）。
- `git diff --check` で空白エラーがないことを確認した。
- ドキュメントのみの変更のため、Go のテストは実行していない。
- 未追跡の `tmp/` ディレクトリはコミット対象から除外した。

## 変更ファイル

- `docs/logs/2026-12-25_001_speed-001-test-baseline.md`
- `docs/logs/2026-12-25_008_logging-foundation.md`
- `docs/logs/2026-12-25_009_jack-client-logging.md`
- `docs/logs/2026-12-25_010_vst2-wrapper-logging.md`
- `docs/logs/2026-12-25_011_vst3-wrapper-logging.md`
- `docs/logs/2026-12-27_001_pwnet-daemon-logging.md`
- `docs/logs/2026-12-27_002_pwnet-agent-logging.md`
- `docs/logs/2026-12-27_003_pwnet-plugin-host-logging.md`
- `docs/logs/2026-12-27_004_logging-consistency.md`
- `docs/logs/2026-12-27_007_tmp-reference-rewrite.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
docs(logs): rewrite tmp directory references as temporary files

- replace tmp path references in baseline log with CI log/artifact temp file descriptions
- describe untracked tmp mentions as temporary files for SPEED-001 baseline measurement
- add work log for the reference rewrite
```
