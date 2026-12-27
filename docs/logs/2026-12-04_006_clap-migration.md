# CLAP 実装の `lib/clap` 移行

- 日付: 2026-12-04
- ブランチ: `clap-library-migration`
- スコープ: ホスト側 CLAP 実装の `lib/clap` への移行

## 目的

`format/clap` が持っていた CLAP の C ブリッジ（`shim.c` / `shim.h`）と
モジュール・インスタンス管理を削除し、プロジェクト内の
`github.com/nyarla/plugwith/lib/clap` に一本化する。

`format/clap` は CLI / JACK / ラッパー / `gui/x11` が使う `Info` /
`Instance` / `MIDIEvent` / パラメータ / GUI の形を保つ薄いアダプタにし、
cgo と C ソースを直接持たない状態を移行の境界とする。

## スコープ

- `format/clap` の Probe / Open / Instance / パラメータ / エディタ /
  preflight / kind 写像
- `format/clap` の C shim と旧ネイティブフィクスチャの削除
- `lib/clap` の公開 API に合わせた型変換とエラー処理
- 上記を固定する単体・ネイティブフィクスチャ結合テスト
- CLAP ヘッダの `lib/clap/include` への一本化
- README / `docs/tasks/done/2026-12-27_001_current-tasks.md` / `lib/clap` のドキュメント更新

非スコープ:

- `runtime/jack`、`runtime/pluginhost`、`runtime/standalone`、`gui/x11`
  の API 変更。これらは引き続き `format/clap` を経由する。
- `format/clap` に公開 API がない機能（state、double 処理、transport、
  latency / tail、note dialect 変換）の追加。
- 実在する第三者 CLAP プラグインでの検証。

## 移行内容

### `format/clap`

- `shim.c` / `shim.h` と `testdata/gain.c` / `testdata/minimal.c` を削除した。
  `format/clap` の Go ファイルは `import "C"` も `#cgo` ディレクティブも
  持たない。
- `Probe` / `ProbeWith` は `lib/clap.Open` + `Module.Plugins` を使い、
  descriptor のみを列挙する。インスタンスを作らない従来の契約は維持した。
  壊れた descriptor は `Module.DescriptorErrors` から取得し、成功分と
  `errors.Join` でまとめて返す。`Probe` は probe 全体を
  `runtime.LockOSThread` で固定する。
- `Open` は `lib/clap.Open` / `Module.Open` / `Module.OpenIndex` を使う。
  `PluginID` が指定された場合は ID を優先し、空の場合は `PluginIndex` を
  使う。`PluginIndex` は壊れた descriptor を除いた「使用可能な descriptor
  の並び」の添字である。インスタンスがライブラリ参照を所有するため、
  モジュールはすぐ閉じる。
- `Instance` は `lib/clap.Instance` を保持し、`AudioInputs` / `NoteInputs` /
  `Activate` / `Process` / `QueueParameter` / GUI / timer / host requests を
  委譲する。
- `lib/clap` の `moduleEntry` に参照カウントを追加した。`Module.Open` /
  `OpenIndex` はモジュールの `clap_entry` を共有し、`Module.Close` と
  `Instance.Close` は最後の参照が消えるまで `deinit` / `dlclose` しない。
  これにより `format/clap.Open` は旧実装と同じく `init` を 1 回だけ呼び、
  インスタンス使用中に `deinit` されることがなくなった。
  `KeepModuleLoaded` はインスタンス生成が成功した後だけ sticky にし、
  失敗した Open がライブラリを初期化したまま残さないようにした。
- `Info` は `lib/clap.Info` から変換する。`Open` 後は `Inputs` / `Outputs` /
  `MIDIInputChannels` / `MIDIOutputChannels` / `NumParams` / `HasEditor` を
  埋める。`Probe` は descriptor のみなので nil / false のまま。
  `NumPrograms` は CLAP に対応概念がないため常に nil。
- `AudioPort` / `NotePort` / `Version` / `ParamInfo` / `GUIRequests` は
  `lib/clap` の型 alias にした。`Requests` は旧来の比較可能な
  `Restart` / `Process` / `Callback` の 3 フラグを保ち、`lib/clap` が返す
  追加の要求は消費して捨てる。
- `MIDIEvent` は独自型のまま。`lib/clap.Event` との変換で、SysEx は
  `SysExEvent`、それ以外は 3 バイトに切り詰めた MIDI 1.0 として送る。
  プラグイン出力は MIDI / SysEx / note on/off だけを `MIDIEvent` に戻す。
- `Preflight` と kind 写像は `lib/clap` へ委譲する。kind は
  `lib/clap.Kind` から `host.Kind` に変換する。

### ヘッダの一本化

- ルートの `include/clap` を削除し、CLAP ヘッダを `lib/clap/include/clap`
  に一本化した。両ディレクトリの内容が同一（69 ファイル、sha256 一致）で
  あることを確認してから削除した。
- `format/clap` のテストフィクスチャは `lib/clap/include` と
  `lib/clap/testdata` を使う。`runtime/vst2plugin` の CLAP フィクスチャも
  同じ場所へ更新した。

### 互換性

公開 API と JSON のフィールド名は維持した。挙動が変わるのは次の点:

- `Open` 後の `Info` は MIDI チャンネル数とパラメータ数も埋める。
- `Probe` は壊れた descriptor をスキップしつつ、成功した descriptor と
  `errors.Join` のエラーを返す。CLI の終了コードと `error` フィールドは
  旧実装と同じ。
- `Preflight` のエラーメッセージは `lib/clap` の `*Error` になり、
  `errors.Is(err, core.ErrNotCLAP)` で判定できる。
- `Process` の入力は 3 バイトを超える非 SysEx メッセージを切り詰める
  （旧 shim と同じ）。`QueueParameter` は未知 ID、read-only、NaN / Inf を
  無視し、範囲外を clamp、stepped を丸める。保留中の変更は次の `Process`
  の最初のブロックで 1 回だけ送られ、`PendingParameterCount` で件数を
  参照できる。
- GUI のサイズ / resize / parent / transient は `create()` 後の正しい
  状態でのみ成功する。floating GUI の `SetGUISize` / `SetGUIParent` は
  `ErrUnsupported` を返す。
- `Requests` は 3 フラグのまま。`lib/clap` の params / state / latency /
  tail / port rescan 要求はアダプタが消費する。

## テスト

`format/clap` のテストは `lib/clap/testdata` のネイティブ C フィクスチャを
`TestMain` で一括ビルドして使う。`testing.Short()` または Linux 以外では
ネイティブ系を skip する。

主な追加・拡張:

- `fixture_test.go` — 21 種類のフィクスチャ（bundled / 部分破損 /
  multi-port / no-audio / no-params / no-gui / bad init / bad entry /
  process status / floating / GUI closed / long names / 壊れた factory）。
- `imports_test.go` — cgo / C ソース / `shim.*` の不在、`lib/clap` 依存、
  ヘッダの一本化、型 alias の compile-time 契約。
- `info_test.go` — descriptor / capability 変換、kind 写像、JSON 形状、
  omitempty、round-trip。
- `inspect_test.go` — Probe の全フィールド、bundled、部分破損、Debug、
  Probe / Preflight の失敗経路、`lib/clap.Error` の型。
- `instance_test.go` — Open by ID / index、絶対パス、multi-port、
  no-audio / no-params / no-gui、close / nil レシーバ、timer、
  main thread、thread-check。
- `process_test.go` — 音声コピー、MIDI / SysEx / program change の変換、
  ブロック分割、イベント時刻フィルタ、in-place、パラメータ、status 全値、
  Reset、並行 Process。
- `params_test.go` — フラグ、範囲、表示文字列、normalize / denormalize。
- `gui_test.go` — embedded / floating、create / destroy、scale、size、
  resize hints、show / hide、closed 要求、失敗経路、`ErrUnsupported`。
- `requests_test.go` — `TakeRequests` の 3 フラグとクリア。
- `events_test.go` — `MIDIEvent` ⇔ `lib/clap.Event` の変換、3 バイト
  切り詰め、note on/off 変換、SysEx、空イベント、velocity の境界値 /
  NaN。
- `lifecycle_test.go` — `clap_entry.init` / `deinit` の回数と順序。
  `Open` 直後は init 1 回 / deinit 0 回、`Close` 後に deinit 1 回。
  `Probe` と失敗した Open の後始末も含む。
- `edge_test.go` — `OpenOptions` の既定値と min/max clamp、`Activate` の
  上限と NaN / Inf サンプルレート、入力イベント上限、保留パラメータ上限、
  ブロック途中の process error、ブロック境界のイベント時刻。

## 検証

この環境では `-ljack` の探索に `CGO_LDFLAGS=-L/lib` が必要。

```console
CGO_LDFLAGS='-L/lib' go build ./...
CGO_LDFLAGS='-L/lib' go vet ./...
CGO_LDFLAGS='-L/lib' go test ./... -count=1
CGO_LDFLAGS='-L/lib' go test ./... -count=1 -race
CGO_LDFLAGS='-L/lib' go test ./... -count=1 -short
```

`format/clap` 単体では次も実行する。

```console
go test ./format/clap -count=1
go test ./format/clap -count=1 -race
go test ./format/clap -count=1 -short
go vet ./format/clap
gofmt -l format/clap
```

`lib/clap` の entry 共有、KeepModuleLoaded の失敗時非 sticky、
descriptor error のコピー、並行 Module.Open / Close は次で固定する。

```console
go test ./lib/clap -count=1
go test ./lib/clap -count=1 -race
```

### Caster による検証

subagent Caster に 3 回の独立検証を依頼した。

1. 初回: `format/clap.Open` が `lib/clap.Module.Open` で同じ
   `clap_entry.init` を 2 回呼び、`Open` 中に `deinit` していたことを検出。
   不合格。`lib/clap` の `moduleEntry` に参照カウントを導入し、Module と
   Instance が entry を共有するよう修正した。`PWCLAP_ENTRY_TRACE` で
   init 1 回 / deinit 1 回を固定するテストも追加した。
2. 2 回目: 重大な回帰がないことを確認して合格。非ブロッカーの指摘として
   `KeepModuleLoaded` 失敗時の sticky、`PluginIndex` の意味、境界テスト
   不足が残った。`markKeepLoaded` を成功後だけ呼ぶよう修正し、
   `PluginIndex` を「使用可能 descriptor の添字」と明記、境界テストを追加。
3. 3 回目: 最終ツリーで合格。`gofmt` / build / vet / test / `-race` /
   `-short` / `-count=3` がすべて成功。`format/clap` 98 PASS / SKIP 0、
   `lib/clap` 102 PASS / SKIP 0。外部ハーネスでも init/deinit 順序、
   参照カウント、並行 Open/Close、CLI の部分破損 bundled の終了コードと
   JSON が旧実装と一致することを確認した。

残る非ブロッカーの提案（壊れた descriptor が先頭のフィクスチャ、
KeepModuleLoaded 成功側の trace テスト、同一 Module からの複数
インスタンス close 順テスト）は、実装の正しさに影響しないため未対応。

## 既知の制限と残課題

- `format/clap` の公開 API は従来の範囲のまま。`lib/clap` が持つ state、
  double 処理、transport、latency / tail、note dialect 変換、追加の host
  request は公開していない。
- `runtime/jack` / `runtime/pluginhost` / `runtime/standalone` /
  `gui/x11` は引き続き `format/clap` を経由する。
- `Probe` は descriptor のみで、能力情報は `Open` まで分からない。
- `lib/clap` の参照カウントは Module 単位であり、同じ `.clap` を独立した
  2 つの Module で同時に開く場合は相互の `clap_entry.deinit` を防がない。
  現状のホストは 1 プロセス 1 プラグインなので影響しないが、複数
  インスタンス化を実装するときはパス単位の entry 共有が必要になる。
- 実在する第三者 CLAP プラグインと実 X11 サーバーでの検証は未実施。
- この環境には `nix` コマンドがないため、`nix build` 自体は未実行。
