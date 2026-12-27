# X-25 不明な `Kind` を VST2 の Effect にしない

- 日付: 2026-12-15
- ブランチ: `remaining-tasks`
- 対応項目: `docs/tasks/done/2026-12-27_001_current-tasks.md` X-25
- スコープ: `runtime/pluginhost`、`docs/tasks/done/2026-12-27_001_current-tasks.md`

## 目的

- **X-25**: `runtime/pluginhost/pluginhost.go` の `vst2Category` は default が
  `return 1`（VST2 `kPlugCategEffect`）で、`KindEffect` の明示的な分岐が
  なかった。分類できない VST3 / CLAP 内部プラグインが VST2 ホストに Effect
  として見え、ホストのカテゴリ別 UI や MIDI ポート判定が誤る可能性があった。

## 実装

- `runtime/pluginhost/pluginhost.go`
  - `vst2Category` に `host.KindEffect` → `vst2.PluginCategoryEffect`（1）の
    分岐を追加した。
  - 既知の `Kind` の対応は従来どおり `lib/vst2` のカテゴリ定数を使う形に
    そろえた。
  - default を `vst2.PluginCategoryUnknown`（0）に変更し、`KindUnknown`、
    空文字、未知の `Kind` 文字列が Effect 扱いにならないようにした。
- `runtime/pluginhost/category_test.go`（新規）
  - 全既知 `host.Kind`、`KindUnknown`、空文字、未知文字列について
    `vst2Category` の変換結果を検証する `TestVST2Category` を追加した。

### ドキュメント

- `docs/tasks/done/2026-12-27_001_current-tasks.md`
  - X-25 を完了にし、チェックリストの該当箇所（横断、VST2 / VST3 / CLAP の
    各ラッパー）を `[x]` に更新した。
  - 解決済み課題の節に問題だった点・解決手法・検証・残スコープを追加し、
    未解決課題の節から削除した。

## テスト

- Caster による独立検証: 合格。
  - `gofmt -l .` 出力なし、`git diff --check` 成功、`go vet ./...` 成功。
  - `CGO_LDFLAGS=-L/lib go test ./runtime/pluginhost -run TestVST2Category -v -count=1`
    で 14 サブケースすべて成功。
  - `CGO_LDFLAGS=-L/lib go test ./runtime/pluginhost -count=1` と
    `-race` が成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` と
    `CGO_LDFLAGS=-L/lib go test ./... -count=1` が全パッケージ成功。
  - `KindEffect` → Effect（1）、未知の `Kind` → Unknown（0）の変換と、
    `inner_vst3.go` / `inner_clap.go` の `Describe().Category` から
    `runtime/vst2plugin/plugin.go` の `effGetPlugCategory` までの伝播経路を
    確認した。
- 実 VST2 ホスト上でのカテゴリ別 UI / MIDI ポート判定は未確認。

## 動作

- `KindEffect` は従来どおり VST2 Effect（1）として公開される。
- 分類できない VST3 / CLAP 内部プラグインの VST2 カテゴリは
  `PluginCategoryUnknown`（0）になり、Effect として扱われない。
- 内部 VST2 のカテゴリは `format/vst2.Info.Category` の値をそのまま
  `Description.Category` に渡すため、この変更の影響を受けない。

## 残スコープ

- 外側 VST2 ホストのカテゴリ別表示や MIDI ポート判定の実機確認は未実施。
- 未設定・ロード失敗時のパススルー `nullHosted.Describe()` は従来どおり
  `Category: 1`（Effect）のまま。これは `host.Kind` からの変換ではないため
  今回のスコープ外とした。
- `category_test.go` の期待値は `lib/vst2` のカテゴリ定数で比較している。
  upstream の定数値が変わった場合の検出は行わない。

## 変更ファイル

- `runtime/pluginhost/pluginhost.go`
- `runtime/pluginhost/category_test.go`
- `docs/tasks/done/2026-12-27_001_current-tasks.md`
- `docs/logs/2026-12-15_002_x-25-unknown-kind-category.md`（本ファイル）

## コミット

本ログを含むコミット:

```
fix(pluginhost): map unknown kinds to VST2 unknown category

- map host.KindEffect explicitly to VST2 PluginCategoryEffect
- return VST2 PluginCategoryUnknown for unknown or empty kinds
- add category conversion tests and update X-25 docs and work log
```
