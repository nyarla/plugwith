# X-30 CLAP GUI コールバックのロック保持修正

- 日付: 2026-12-12
- ブランチ: `tasks-p0`
- 対応項目: `docs/current-tasks.md` X-30
- スコープ: `runtime/pluginhost` の内部 CLAP アダプタ、GUI 回帰テスト、
  `docs/current-tasks.md`
- コミット: このログを含むコミット
  （`fix(pluginhost): call CLAP SizeWindow outside the adapter lock`）

## 目的

`runtime/pluginhost` の `clapHosted` は、ラッパー内で CLAP プラグインの
GUI を管理する。`OpenEditor` と `EditorIdle` は `a.mu` を保持したまま、
外側ホストへサイズ変更を通知する `a.callbacks.SizeWindow` を呼んでいた。
VST2 ラッパーの `SizeWindow` は `audioMaster(hostSizeWindow, ...)` として
外側ホストへ同期コールバックするため、外側ホストが `sizeWindow` から
同期的に wrapper の editor 操作へ再入すると、`clapHosted.mu` の再取得で
デッドロックし得た（X-30）。

本作業では、`SizeWindow` を `a.mu` の外へ出し、コールバックからの再入を
検証する回帰テストを追加した。

## 方針

- `OpenEditor` / `EditorIdle` のプラグイン操作と GUI 状態の更新は従来どおり
  `a.mu` で直列化する。
- 外側ホストへ出る `SizeWindow` だけを、`a.mu` を解放する `defer` の後半で
  呼ぶ。パニック時も unlock が先に走る。
- 呼び出すサイズとコールバック関数は、ロック内でローカル変数へ退避する。
  コールバック実行時に `a.width` / `a.height` を読まない。
- 再入テストは `clapHosted.mu.TryLock` で「コールバック時にロックが
  解放されている」ことを確かめる。旧実装へ戻した場合は再入でハングせず、
  テストを失敗させる。その後に `EditorRect` / `EditorIdle` へ実際に再入する。

## 変更内容

### `runtime/pluginhost/inner_clap.go`

- `OpenEditor` の `defer` を、`a.mu.Unlock()` の後に `SizeWindow` を呼ぶ
  クロージャに変更した。`editorOpen` の早期 return、`CreateGUI` 失敗、
  `SetGUIParent` 失敗ではコールバックを設定せず、成功時だけサイズと関数を
  退避して unlock 後に 1 回通知する。
- `EditorIdle` も同じ形にした。`inst == nil`、`closed`、`hide` / `show`、
  `SetGUISize` 失敗では通知せず、resize 要求の `SetGUISize` が成功したとき
  だけ、unlock 後に新しいサイズを通知する。
- `a.callbacks` の参照はロック内で行い、呼び出しはロック外に限定した。
  これにより `SizeWindow` から `EditorRect` / `EditorIdle` へ再入しても
  `a.mu` を再取得しない。

通知順序は、resize 成功直後から `EditorIdle` の残処理（`retryShowLocked`、
`TakeRequests` による restart など）の後へ変わる。通知値はロック内で
確定済みで、残処理が新たな resize を積んだ場合は次回の `EditorIdle` で
通知されるため、実害はないと判断した。

### `runtime/pluginhost/clap_gui_test.go`

- `clapGUIReentry` ヘルパを追加した。`SizeWindow` 内で
  `host.mu.TryLock()` を試し、失敗したら「ロック保持中のコールバック」と
  して記録する。成功した場合は unlock してから `EditorRect` と
  `EditorIdle` へ再入する。再入は 1 回だけに制限し、再入先の `EditorIdle` が
  別の resize を処理しても無限再帰しない。
- `TestCLAPHostedOpenEditorSizeWindowReentry`
  - `OpenEditor` の `SizeWindow` がロック外で呼ばれること。
  - コールバックから `EditorRect` / `EditorIdle` へ再入できること。
  - `EditorRect` が有効なサイズを返し、最終状態が open / shown であること。
- `TestCLAPHostedEditorIdleResizeReentry`
  - フィクスチャの `show()` が積む `request_resize` を `EditorIdle` が処理し、
    `SetGUISize` 成功後の `SizeWindow` がロック外で呼ばれること。
  - そのコールバックから再入できること。

### `docs/current-tasks.md`

- X-30 を 1.3 の解消済みリスト、3.1 の横断チェックリスト、3.4.4 / 3.4.5 の
  ラッパーチェックリストで `[x]` にした。
- P0 から X-30 の項目を外し、以降の番号を繰り上げた。
- 4 章に X-30 の「問題だった点 / 解決した手法 / 検証 / 残スコープ」を追加し、
  5.1 の未解決詳細から削除した。
- 残スコープとして、VST2 ラッパー自身の `p.mu` 保持中の `audioMaster` 呼び出し
  と、`inner_vst3.go` の同型 `SizeWindow` 呼び出しを明記した。

## 検証

- `CGO_LDFLAGS=-L/lib go test ./runtime/pluginhost -run 'TestCLAPHosted' -count=1 -v`:
  20 テスト成功。
- `CGO_LDFLAGS=-L/lib go test ./runtime/pluginhost -count=1`: 成功。
- `CGO_LDFLAGS=-L/lib go test -race ./runtime/pluginhost -run 'TestCLAPHosted' -count=1`:
  成功、データレースなし。
- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 全パッケージ成功。
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功。
- `gofmt -l runtime/pluginhost`: 出力なし。
- ローカルの変異テスト: `OpenEditor` / `EditorIdle` のコールバックをロック内へ
  戻すと、それぞれ対応する新規テストが
  `called SizeWindow while clapHosted.mu was held` で失敗することを確認した。
- Caster による独立検証（1 回目で合格）:
  - 指定のテスト、パッケージ全体、`-race`、`./...`、`go vet`、`gofmt` が
    すべて成功。対象 2 テストの `-race -count=5` も成功。
  - `/tmp` の複製で変異テストを実施し、HEAD 版では両テストが失敗、
    `OpenEditor` のみ旧実装では OpenEditor テストだけが失敗、
    `EditorIdle` のみ旧実装では EditorIdle テストだけが失敗することを確認。
  - カバレッジは `clapHosted.OpenEditor` 96.0%、`EditorIdle` 88.6%、
    `EditorRect` 100%。`a.callbacks` の参照がロック内の退避だけで、ロック内
    呼び出しが残っていないことを確認。
  - docs の X-30 記述が各章で矛盾しないことを確認。
- Caster の非ブロッカー所見:
  - 再入と `TryLock` 検証が初回コールバックに限られる。2 回目以降の
    「ロック内コールバック」への退行は検出しない。
  - 通知順序が `retryShowLocked` / `TakeRequests` の後へ変わる。
  - `OpenEditor` の `CreateGUI` 失敗経路はフィクスチャにフラグがなく未到達。
  - `SetCallbacks` の `a.callbacks` 書き込みは以前から `a.mu` を取らない。

## 残スコープ

- VST2 ラッパーの `dispatch` は全 opcode で `p.mu` を保持し、その中で
  `audioMaster(hostSizeWindow, ...)` を呼ぶ。外側ホストが `sizeWindow` から
  同期的に wrapper の `dispatch`（例: `effEditGetRect`）へ再入すると、今度は
  `p.mu` でデッドロックし得る。本項目は `clapHosted.mu` の解消までで、
  ラッパー側の mutex は未修正。
- `runtime/pluginhost/inner_vst3.go` の `vst3Hosted.OpenEditor` /
  `EditorIdle` も `a.mu` 保持中に `SizeWindow` を呼ぶ同型パターンを持つ。
  X-30 のタイトルは CLAP 限定のため対象外とした。
- 実 VST2 ホスト（Ardour など）が `sizeWindow` から同期再入する実環境は
  未検証。今回のテストは `clapHosted` を直接叩く単体レベルまで。
- X-30 の修正は、GUI のサイズ通知経路だけを対象にしている。VST2 ラッパーの
  `p.mu` 再入を解消するには、dispatch から外側ホストコールバックを出す
  キューイングまたはロック分割が別途必要。
