# 作業ログの日付別連番プレフィックス化と参照パス追従

- 日付: 2026-12-27
- ブランチ: `documents-organization`
- 対応項目: `docs/logs/` の作業ログを日付ごとの連番プレフィックスで整列し、文書内の参照パスを追従させる
- スコープ: `docs/logs/`、`docs/tasks/done/2026-12-27_001_current-tasks.md`、`docs/tasks/done/2026-12-27_002_speed-up-tests.md`、本ログ

## 目的

`docs/logs/` のログをファイル名の昇順で並べたときに作業順になるよう、
プレフィックスを `YYYY-mm-dd_NNN_` 形式へ変更した。`NNN` は日付ごとに
区切り、`git reflog` に追加された順番で 3 桁ゼロ詰めの連番とした。

あわせて、ファイル名変更に追従するよう、文書内に含まれるログの
ファイルパスを新しいファイル名へ更新した。

## 変更内容

### ログファイル名

- `docs/logs/` の全 82 ファイルを `YYYY-mm-dd_<title>.md` から
  `YYYY-mm-dd_NNN_<title>.md` へリネームした。
- `NNN` はファイル名の日付プレフィックスごとに分け、各ファイルを追加した
  コミットが `git reflog` に最初に現れた順番（古い順）で `001` から割り当てた。
  コミット日時が日付をまたいでいても、従来のファイル名の日付グループを維持している。
- 日付ごとの連番は次のとおり。

| 日付 | 件数 | 連番 |
| --- | ---: | --- |
| 2026-12-02 | 5 | 001〜005 |
| 2026-12-03 | 4 | 001〜004 |
| 2026-12-04 | 6 | 001〜006 |
| 2026-12-05 | 6 | 001〜006 |
| 2026-12-09 | 2 | 001〜002 |
| 2026-12-12 | 10 | 001〜010 |
| 2026-12-13 | 2 | 001〜002 |
| 2026-12-14 | 5 | 001〜005 |
| 2026-12-15 | 3 | 001〜003 |
| 2026-12-23 | 13 | 001〜013 |
| 2026-12-24 | 11 | 001〜011 |
| 2026-12-25 | 11 | 001〜011 |
| 2026-12-27 | 4 | 001〜004 |

- `2026-12-25` の `speed-008` / `speed-009` は `git reflog` の追加順に従い、
  `speed-009` が `006`、`speed-008` が `007` となった。
- 本ログは `2026-12-27` の次の連番である `005` として追加した。
- `docs/logs/` に残っていた未追跡の重複ファイル（`YYYY-mm-dd_HHMMSS_<title>.md` 形式）を削除した。

### 文書内の参照パス

- `docs/logs/` 内の自己参照と関連ログへのパスを新しいファイル名へ更新した。
- `docs/tasks/done/2026-12-27_001_current-tasks.md` のログ参照パスを更新した。
- `docs/tasks/done/2026-12-27_002_speed-up-tests.md` の記録ログ参照パスを更新した。
- `docs/tasks/done/2026-12-27_001_current-tasks.md` の日付ワイルドカードの参照は新しいファイル名にも
  一致するためそのまま維持した。

## 検証

- `docs/logs/` の全 82 ファイルが `YYYY-mm-dd_NNN_<title>.md` に一致し、
  日付ごとの `NNN` が `001` から欠番なく連続していることを確認した。
- `docs/logs/` を参照する全追跡ファイルについて、参照先ファイルが存在することを確認した。
- 変更前の完全なログファイル名が追跡ファイル内に残っていないことを確認した。
  `docs/tasks/done/2026-12-27_001_current-tasks.md` の日付ワイルドカードのみ、新ファイル名に一致する形で残している。
- ドキュメントのみの変更のため、Go のテストは実行していない。

## 変更ファイル

- `docs/logs/` の全 82 ログファイル（リネームおよび参照パス更新）
- `docs/logs/2026-12-27_005_log-prefix-sequence.md`（本ファイル）
- `docs/tasks/done/2026-12-27_001_current-tasks.md`
- `docs/tasks/done/2026-12-27_002_speed-up-tests.md`

## コミット

本ログを含むコミットのメッセージ:

```
docs(logs): add per-date sequence prefixes to work logs

- rename work logs to YYYY-mm-dd_NNN_ prefixes ordered by git reflog per date
- update log file path references in logs and task documents
- remove stale untracked timestamped duplicate logs
- add work log for the log organization
```
