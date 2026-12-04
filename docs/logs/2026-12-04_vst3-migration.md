# VST3 実装の `lib/vst3` 移行

- 日付: 2026-12-04
- ブランチ: `vst3-library-migration`
- スコープ: ホスト側 VST3 実装の `lib/vst3` への移行

## 目的

`format/vst3` が持っていた VST3 SDK ブリッジ（`shim.cpp` / `shim.h`）と
モジュール・インスタンス管理を削除し、プロジェクト内の
`github.com/nyarla/plugwith/lib/vst3` に一本化する。

`format/vst3` は CLI / JACK / ラッパーが使う `Info` / `Parameter` /
`ProgramList` の形を保つ薄いアダプタにし、C++ や cgo を直接持たない状態を
移行の境界とする。

## スコープ

- `format/vst3` の Probe / Open / Instance / パラメータ / エディタ /
  preflight
- `format/vst3` の C++ shim の削除
- `lib/vst3` の公開 API に合わせた変換とエラー処理
- 上記を固定する単体・ネイティブフィクスチャ結合テスト
- README / `lib/vst3` のパッケージドキュメント更新

非スコープ:

- `runtime/vst3plugin` のプラグイン側 VST3 ABI。これは VST3 ホストから
  読み込まれる側の実装で、`lib/vst3`（ホスト側）とは役割が異なる。
- `runtime/jack`、`runtime/pluginhost`、`runtime/standalone`、`gui/x11`
  の API 変更。これらは引き続き `format/vst3` を経由する。
- VST3 の state 保存など、`format/vst3` に公開 API がない機能の追加。
- 実在する第三者 VST3 プラグインでの検証。

## 移行内容

### `format/vst3`

- `shim.cpp` と `shim.h` を削除した。`format/vst3` の Go ファイルは
  `import "C"` も `#cgo` ディレクティブも持たない。
- `Probe` / `ProbeWith` は `lib/vst3` の `Module` を開き、
  `AudioClasses` ごとに `Module.Open` + `Describe` を呼ぶ。
- `Options.KeepProbeAlive` は成功したインスタンスとモジュールをプロセス
  終了まで保持する。子プロセス probe でプラグインの後始末に起因する
  クラッシュを避ける、従来の意図を維持する。
- `Open` は `lib/vst3` の `Module.Open` を使い、インスタンスがモジュール
  参照を所有するためモジュールハンドルはすぐ閉じる。
- `Instance` は `lib/vst3.Instance` を保持し、mutex で `Close` と各操作を
  直列化する。`MIDIEvent` は `lib/vst3.MIDIEvent` の alias にしたため、
  `runtime/jack` / `runtime/pluginhost` の変換コードはそのまま動く。
- `Parameter` は `lib/vst3.Parameter` に plain 値・表示文字列・フラグ名を
  付加する。`SetParameterValue` の read-only / NaN / Inf の拒否は
  `lib/vst3` の検証をそのまま使う。
- `ModulePath` / `LooksLikeVST3` / `Preflight` は `lib/vst3` へ委譲する。
  このため `ModulePath` は常に絶対パスを返し、`LooksLikeVST3` は任意の
  ディレクトリを受け入れなくなった（`docs/current-tasks.md` の X-01 に
  相当する挙動の改善）。
- エディタ操作（`CreateView` / `AttachView` / `ViewSize` / `OnViewSize` /
  `DestroyView` / `IRunLoop`）は `lib/vst3` の `IPlugView` 実装へ委譲する。

### `lib/vst3`

- パッケージドキュメントから「`format/vst3` の移行は対象外」という記述を
  削除し、`format/vst3` がアダプタであることを明記した。
- コード変更はない。既存の `Probe` / `Module` / `Instance` / `Describe` /
  `ParameterToPlain` / `ParameterString` / `RunLoopFDs` などをそのまま
  利用する。

### ヘッダの一本化

- ルートの `include/vst3` を削除し、VST3 の C++ ヘッダを
  `lib/vst3/include` に一本化した。両ディレクトリの内容が同一であることを
  確認してから削除した。
- `runtime/vst3plugin` の cgo `CXXFLAGS`、format / lib のテストフィクスチャ、
  README、`docs/current-tasks.md` の参照を `lib/vst3/include` へ更新した。
- `format/vst3/imports_test.go` の `TestVST3HeadersAreOnlyInLib` で
  `include/vst3` が再作成されないことを固定した。

### 互換性

公開 API と JSON のフィールド名は維持した。挙動が変わるのは次の点:

- `Probe` の `HasEditor` は従来どおり常に false。`Open` の `Info.HasEditor`
  は edit controller の有無を表す。
- `Info.Details.ModulePath` は絶対パスになった。
- `LooksLikeVST3` は `.vst3` 拡張子か、実際に `GetPluginFactory` を持つ
  モジュールだけを受け入れる。
- `SetParameterValue` は read-only、未知の ID、NaN / Inf を拒否する。
- エラーは `lib/vst3` の `*Error` を返すため、`errors.Is` で
  `lib/vst3.ErrClosed` などを判定できる。従来の文字列メッセージだけを
  前提にしたコードはメッセージが変わる。
- `Probe.NumParams` は `getParameterInfo` に成功したパラメータ数になった。
  旧 shim の生の `getParameterCount()` と異なるのは、一部 index が失敗する
  プラグインだけである。
- `Probe.NumPrograms` は program list が 0 件のとき nil になる。旧 shim は
  IUnitInfo を持つ場合は `&0` を返していた。
- `LatencySamples` / `TailSamples` は常に非 nil になる。`lib/vst3` は
  IAudioProcessor を持たないコンポーネントを開かないため、成功した
  instance では値が既知である。

## テスト

`format/vst3` のテストはネイティブ VST3 モジュールをテスト時にビルドして
使う。`testing.Short()` または Linux 以外ではネイティブ系を skip する。

主な追加・拡張:

- `fixture_test.go` — 最小フィクスチャと `lib/vst3` の
  multi-class / 部分失敗 / float-only / controller-only / エントリなし
  フィクスチャを `TestMain` で一括ビルドする。
- `inspect_test.go` — Probe の全フィールド、plain / display / フラグ名、
  Debug コールバック、複数クラス、部分失敗、controller-only、preflight、
  `KeepModuleLoaded` / `KeepProbeAlive`。
- `instance_test.go` — 無効な activate、再 activate、float-only の
  double 拒否、バッファ・チャネル・ブロック境界の検証、in-place 処理、
  restart flags、Close 後 / nil レシーバの全メソッド、並行 Process。
- `params_test.go` — フラグ、範囲外インデックス、NaN / Inf、read-only、
  クランプ、値の永続化、Close 後。
- `info_test.go` — `lib/vst3.Info` からの変換、Probe の有無による
  NumParams / NumPrograms、プログラム一覧のコピー、Kind 写像、
  JSON 往復。
- `gui_test.go` — view 未作成・サイズ不正・idempotent な破棄・view を
  開いたままの Close。
- `preflight_test.go` — バンドル解決、絶対パス、アーキテクチャ優先、
  `.vst3` / ELF 判定、エラー理由。
- `imports_test.go` — `format/vst3` の production ファイルが C を
  import せず `lib/vst3` を使うこと、`shim.cpp` / `shim.h` が存在しない
  こと、`MIDIEvent` が alias であること。

## 検証

この環境では `-ljack` の探索に `CGO_LDFLAGS=-L/lib` が必要。

```console
CGO_LDFLAGS='-L/lib' go build ./...
CGO_LDFLAGS='-L/lib' go vet ./...
CGO_LDFLAGS='-L/lib' go test ./... -count=1
CGO_LDFLAGS='-L/lib' go test ./... -count=1 -race
CGO_LDFLAGS='-L/lib' go test ./... -count=1 -short
```

`format/vst3` 単体では次も実行する。

```console
go test ./format/vst3 -count=1
go test ./format/vst3 -count=1 -race
go test ./format/vst3 -count=1 -short
go vet ./format/vst3
gofmt -l format/vst3
```

### Caster による検証

subagent Caster に独立レビューとテストを依頼し、最終判定 **PASS** を得た。
初回検証で PASS したうえで、非ブロッカーの指摘（component-only フィクスチャ、
並行 Close/Process、ドキュメント追従、mutex のドキュメント化）を反映し、
最終ツリーで再検証しても再度 PASS を確認した。

確認項目:

- `format/vst3` の cgo / C++ 非依存と `shim.cpp` / `shim.h` の不在
- build / vet / test / race / short / gofmt
- `format/vst3` 単体の 57 tests（short ではネイティブフィクスチャのみ skip）
- component-only / multi-class / 部分失敗 / float-only のネイティブ経路
- 並行 Process / Parameter / Close の `-race`（複数回）
- `runtime/jack` / `runtime/pluginhost` / `runtime/standalone` / `gui/x11`
  の消費者互換
- CLI `info` / `info -json` の出力形状
- `docs/current-tasks.md` の削除済み shim 参照の追従

## 既知の制限と残課題

- `format/vst3` の公開 API は従来の範囲のまま。`lib/vst3` が持つ state、
  output parameter changes、process context、バス一覧は露出していない。
- `runtime/jack` / `runtime/pluginhost` / `gui/x11` は引き続き
  `format/vst3` を経由するため、`lib/vst3` の新 API を使うには個別の
  移行が必要。
- `runtime/vst3plugin` はプラグイン側 ABI のため、今回の移行対象外。
- 実在する第三者 VST3 プラグインと実 X11 サーバーでの検証は未実施。
- この環境には `nix` コマンドがないため、`nix build` 自体は未実行。
