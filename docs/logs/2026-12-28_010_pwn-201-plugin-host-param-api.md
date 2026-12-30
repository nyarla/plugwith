# PWN-201 プラグインホストのパラメータ API

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-201
- スコープ: `runtime/pwnet-plugin-host`、`docs/tasks/plugin-with-network.md`、`docs/network/features.md`、本ログ
- テスト担当: Caster（subagent）

## 目的

PWN-003 で追加したローカル IPC の `param.list` / `param.get` / `param.set` と
`PluginInstance` のパラメータ処理を、PWN-001 で確定した仕様と PWN-201 の完了条件に
合わせて仕上げた。安定 `parameterId` と `index` の解決、リクエスト時のメインスレッド
更新、入力検証、読み取り専用・未知パラメータのエラー、activate / rescan / restart
後の再取得、および 3 形式と並行処理の検証を追加した。

## 変更内容

### `runtime/pwnet-plugin-host/params.go`

- `parameterId` の構文と値を厳密に検証する `parseParameterID` /
  `validateParamSelector` を追加した。`index:<n>` / `id:<n>` の uint32・先頭ゼロなし
  を要求し、構文不正・欠落・負 index を `invalid_message` にする。形式に合わない
  名前空間や未知の ID / index は `parameter_not_found` のまま維持した。
- `SetParam` に有限値・`[0,1]` の検証を追加し、NaN / Inf / 範囲外を
  `invalid_parameter_value` で拒否するようにした。IPC のデコード検証を経由しない
  直接呼び出しでも同じエラーになる。
- `param.list` / `param.get` / `param.set` の要求時に `Hosted.EditorIdle` を
  プラグインメインスレッドで実行してパラメータテーブルと値を最新化する
  `refreshParamsLocked` を追加した。rescan / restart で消えた古い ID は
  `parameter_not_found` になる。
- `SetParam` は書き込み後にメインスレッドをフラッシュして実際の値を再取得し、
  応答の `value` / `display` を確定値から作るようにした。CLAP のステップ付き
  パラメータの量子化結果も正しく返る。
- パラメータ操作を直列化する `PluginInstance.paramMu` を追加し、既存の `p.mu`
  （`ProcessFloat` / `Close` とのライフサイクル保護）と組み合わせた。
- `runtimeState.getParam` / `setParam` に nil payload の防御を追加した。

### テスト

- `runtime/pwnet-plugin-host/pwn201_test.go` を追加した。
  - CLAP / VST2 / VST3 の実フィクスチャで `ListParams` / `GetParam` / `SetParam`、
    一覧順序、`index`・`parameterId`・両方指定、表示値、読み取り専用、未知 ID、
    未知 index、構文不正、NaN / Inf / 範囲外、未作成・破棄後・Close 後を検証した。
  - CLAP ステップ付きパラメータの量子化（`value` / `display` 応答）を検証した。
  - CLAP activate 時 rescan、VST3 `restartComponent` 後 rescan、リクエスト時の
    テーブル更新と古い ID 拒否（フェイク Hosted で削除を再現）を検証した。
  - 3 形式で `ProcessFloat` とパラメータ操作を並行実行し、`-race` で競合がない
    ことを確認した。

### ドキュメント

- `docs/tasks/plugin-with-network.md` の PWN-201 を完了（作業・完了条件のチェック）に
  更新し、冒頭ステータスを PWN-201 まで完了へ変更した。
- `docs/network/features.md` のプラグイン実行・パラメータ行を PWN-201 の実装状況に
  合わせて更新した。

## Caster によるテスト

### 1 回目: 合格

- `CGO_LDFLAGS=-L/lib go test ./runtime/pwnet-plugin-host -count=1 -v`: 成功
- `CGO_LDFLAGS=-L/lib go test ./runtime/pwnet-plugin-host -count=1 -race`: 成功
- `CGO_LDFLAGS=-L/lib go test ./network/proto ./network/pluginhost ./network/agent ./network/daemon ./network/loopback -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功
- `gofmt -l .`: 出力なし、`git diff --check`: 成功
- `/tmp` のオーバーレイプローブ（リポジトリ非変更）でも 3 形式の全パラメータ取得・
  設定・表示値、ローカル IPC の構造化エラー、空パラメータ一覧、非自動化パラメータの
  手動設定、VST3 rescan、`ProcessFloat` / パラメータ操作 / `Close` の並行実行と
  `-race` を確認した。
- 必須修正点なし。判定: 合格。
- 非ブロッカーの確認事項: インスタンス未作成時のリクエスト形式検証と
  `unknown_instance` の優先順位は既存のデコード検証に沿って形式検証が先行する。
  実フィクスチャではパラメータ削除の rescan を再現しないため、削除ケースは
  フェイク Hosted の単体テストで確認している。

## 変更ファイル

- `runtime/pwnet-plugin-host/plugin.go`
- `runtime/pwnet-plugin-host/params.go`
- `runtime/pwnet-plugin-host/pwn201_test.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/features.md`
- `docs/logs/2026-12-28_010_pwn-201-plugin-host-param-api.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(pluginhost): complete PWN-201 plugin host parameter API

- validate parameter selectors, IDs, finite normalized values, and read-only/unknown errors
- refresh the Hosted parameter table on the plugin main thread for list/get/set and after rescan/restart
- return the actual normalized value and display after set, including stepped CLAP parameters
- add PWN-201 three-format, IPC, rescan, stale-ID, and concurrent process tests
- update task status, feature docs, and record the Caster test log
```
