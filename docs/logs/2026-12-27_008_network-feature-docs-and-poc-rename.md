# ネットワーク機能一覧の再構築と PoC 仕様ドキュメントの更新

- 日付: 2026-12-27
- ブランチ: `documents-organization`
- 対応項目: 現行コードベースを元にした `docs/network/` 機能仕様の再構築、仕様・実行手順の更新、PoC 仕様文書のリネーム
- スコープ: `docs/network/`、`docs/tasks/done/`、`docs/logs/` の参照、本ログ

## 目的

`docs/network/` の仕様・試案・実行手順に散在していた機能情報を整理し、現行コード
ベースと照合した機能一覧を作る。あわせて `docs/network/spec.md` と
`docs/network/runbook.md` を現行実装に合わせて更新し、PoC ドメイン仕様文書の
ファイル名を `PoC.md` に統一する。

pwnet は PoC 完了済みのため、機能一覧では PoC の非目標をそのまま「予定なし」と
せず、`docs/network/draft.md` の実装フェーズ 0〜6 と `docs/network/spec.md` の
PoC 後要望を最終ゴールとして、現行実装との差分を整理した。

## 変更内容

### 機能一覧の追加

- `docs/network/features.md` を追加した。
  - plugwith の共通基盤と `plugwith` / `plugwith-jack-client` /
    `plugwith-vst2` / `plugwith-vst3` の現状仕様、実行形態別機能比較表、
    VST2 / VST3 / CLAP の形式別機能比較表、将来的に実装する機能、非目標を記載した。
  - pwnet の最終ゴール（実装フェーズ 0〜6）、現行実装の全体像、実装済み・
    未実装・予定なしの機能表、実装前に確定が必要な論点を記載した。

### 仕様・実行手順の更新

- `docs/network/spec.md` を現行コードベースに合わせて更新した。
  - PoC（NET-001〜NET-018）が実装済みであるステータス、参照リビジョン
    `fadb9cf`、関連文書を更新した。
  - `CtlConfig.OutputPath`、`-output` フラグ、設定検証を仕様へ反映した。
  - `event.param_changed` は型と検証のみ定義して現行実装では送出しないこと、
    `event.stream_state` の任意統計フィールドを補足した。
  - WebSocket の `OriginPatterns` / `InsecureSkipVerify` と書き込みタイムアウト
    既定値、環境変数の不正ログレベルを `-log-level` が上書きする挙動を追記した。
  - デーモン CLI のログフラグ、`-output` の保存手順、CLAP 固定・Gain 初期値固定
    の制限を追記した。
- `docs/network/runbook.md` を更新した。
  - 最終更新日と関連文書を更新した。
  - エージェントカタログのプラグイン ID が空のため、`gain.clap` は `-plugin`
    のパス指定で選ぶことを明記した。
  - 既知の制限に CLAP 固定、Gain パラメータ ID `1` の `-6 dB` 固定、
    コントロールクライアントの 1 セッション・1 インスタンス・1 接続制限を追記した。

### PoC 仕様文書のリネームと参照追従

- `docs/network/0000-poc.md` を `docs/network/PoC.md` へリネームした。
- `docs/network/spec.md`、`docs/network/runbook.md`、`docs/network/draft.md`、
  `docs/tasks/done/2026-12-24_001_network.md`、関連する `docs/logs/` の参照を
  `docs/network/PoC.md` へ更新した。

## 検証

- `rg` でリポジトリ内に `0000-poc` への参照が残っていないことを確認した
  （未追跡の `tmp/` は対象外）。
- `git diff --check` で空白エラーがないことを確認した。
- ドキュメントのみの変更のため、Go のテストは実行していない。
- 未追跡の `tmp/` ディレクトリはコミット対象から除外した。

## 変更ファイル

- `docs/network/features.md`（新規）
- `docs/network/spec.md`
- `docs/network/runbook.md`
- `docs/network/draft.md`
- `docs/network/0000-poc.md` → `docs/network/PoC.md`
- `docs/tasks/done/2026-12-24_001_network.md`
- `docs/logs/2026-12-23_004_net-003-udp-audio-packet.md`
- `docs/logs/2026-12-23_008_net-005-gain-fixture-golden.md`
- `docs/logs/2026-12-23_012_net-007-worker-plugin.md`
- `docs/logs/2026-12-24_010_net-018-runbook-lan.md`
- `docs/logs/2026-12-24_011_network-finalize-rename.md`
- `docs/logs/2026-12-27_008_network-feature-docs-and-poc-rename.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
docs(network): rebuild feature docs and rename PoC specification

- add features.md with plugwith implementation/format comparisons and pwnet status tables
- update spec.md and runbook.md for current CtlConfig, logging, transport, and limitations
- rename 0000-poc.md to PoC.md and update references under docs
- add work log for the network documentation update
```
