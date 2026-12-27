# 完了済みタスク文書の done ディレクトリへの移動と参照パス追従

- 日付: 2026-12-27
- ブランチ: `documents-organization`
- 対応項目: 完了済みタスク文書を `docs/tasks/done/YYYY-mm-dd_NNN_<title>.md` へ移動し、参照パスを追従させる
- スコープ: `docs/tasks/`、`AGENTS.md`、`docs/logs/`、`docs/network/runbook.md`

## 目的

作業が終了した次のタスク文書を、ファイルへの最終コミット日時を基準にした
日付別連番付きのファイル名で `docs/tasks/done/` へ移動する。

- `docs/current-tasks.md`
- `docs/tasks/network.md`
- `docs/tasks/speed-up-tests.md`

`NNN` は日付ごとに区切り、3 桁ゼロ詰めの連番とした。同じ日付では既存の
文書追加順に従い、`current-tasks` を `001`、`speed-up-tests` を `002` とした。

あわせて、これら 3 ファイルを参照する文書内のパスを新しいファイル名へ更新した。

## 変更内容

### タスク文書の移動

| 移動前 | 移動後 | 最終コミット日時 |
| --- | --- | --- |
| `docs/current-tasks.md` | `docs/tasks/done/2026-12-27_001_current-tasks.md` | 2026-12-27 05:38:41 +0000 |
| `docs/tasks/network.md` | `docs/tasks/done/2026-12-24_001_network.md` | 2026-12-24 11:02:31 +0000 |
| `docs/tasks/speed-up-tests.md` | `docs/tasks/done/2026-12-27_002_speed-up-tests.md` | 2026-12-27 05:38:41 +0000 |

### 参照パスの更新

- `AGENTS.md` の現行タスク文書への参照を新しいパスへ更新した。
- `docs/network/runbook.md` の対応項目の参照を新しいパスへ更新した。
- `docs/logs/` 内の関連ログと自己参照を新しいパスへ更新した。
- 移動したタスク文書内の自己参照および相互参照を新しいパスへ更新した。

## 検証

- 3 ファイルが `docs/tasks/done/` に移動していることを確認した。
- 旧パス `docs/current-tasks.md`、`docs/tasks/network.md`、
  `docs/tasks/speed-up-tests.md` への参照が追跡ファイル内に残っていないことを確認した。
- 新しいパスを参照する全ファイルについて、参照先ファイルが存在することを確認した。
- `git diff --check` で空白エラーがないことを確認した。
- ドキュメントのみの変更のため、Go のテストは実行していない。

## 変更ファイル

- `docs/tasks/done/2026-12-24_001_network.md`（旧 `docs/tasks/network.md`）
- `docs/tasks/done/2026-12-27_001_current-tasks.md`（旧 `docs/current-tasks.md`）
- `docs/tasks/done/2026-12-27_002_speed-up-tests.md`（旧 `docs/tasks/speed-up-tests.md`）
- `AGENTS.md`
- `docs/network/runbook.md`
- `docs/logs/` の関連ログファイル
- `docs/logs/2026-12-27_006_tasks-done-rename.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
docs(tasks): move completed task documents to done

- move current-tasks, network, and speed-up-tests into docs/tasks/done with date and sequence prefixes
- update references to the moved task documents across docs, logs, and AGENTS.md
- add work log for the task document archival
```
