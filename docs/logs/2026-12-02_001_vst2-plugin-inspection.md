# VST2 プラグイン情報表示 CLI の実装

- 日付: 2026-12-02
- ブランチ: `create-vst2-host`
- コミット: `feat(cli): add VST2 plugin inspection command`

## 目的

VST2 プラグインホストを作る第一歩として、standalone の `cmd/plugwith` を作り、
VST2 プラグインの情報を表示できる状態にする。

この時点のスコープは「情報表示」のみで、音声処理・GUI・リアルタイム再生は
対象外。

## 成果物

```
cmd/plugwith/main.go     サブコマンド (info / scan / paths / version / 隠し __probe)
cmd/plugwith/format.go   テキスト表示 (text/tabwriter) と JSON のエントリ型
cmd/plugwith/sandbox.go  子プロセスでの走査とタイムアウト
host/host.go             ホストコールバック実装 (Host)
host/inspect.go          Probe / Info / Parameter / Capability
host/effect.go           AEffect 先頭部のミラーと UniqueID の整形
host/names.go            カテゴリ名・フラグ名
host/preflight.go        ELF と VSTPluginMain シンボルの検証
host/scan.go             PluginPaths / Scan / ExistingDirs
host/host_test.go        ASCII 変換・フラグ名・ホストコールバックの単体テスト
host/inspect_test.go     C フィクスチャをビルドして Probe / Scan を検証
host/testdata/gain.c     テスト用の最小ネイティブ VST2 プラグイン
README.md                使い方・設計メモ・制限・ロードマップ
.gitignore               ビルドしたバイナリと共有ライブラリ
```

## 実装内容

### CLI (`cmd/plugwith`)

- `plugwith info <plugin>...` — 情報表示。`plugwith <plugin>` はショートカット。
- `plugwith scan [dir]...` — ディレクトリを走査して一覧表示。引数なしの場合は
  `vst2.ScanPaths()` のうち実在するディレクトリだけを使う。
- `plugwith paths` — 既定の VST2 ディレクトリを表示。
- オプション: `-json` / `-short` / `-debug` / `-timeout`。
  オプションは位置引数の後ろに書いても効くように `reorderArgs` で並べ替えている
  （`flag` パッケージは最初の非フラグ引数で解析を止めるため）。

表示項目: Path / Format (VST 2.4) / Name / Product / Vendor / Category /
Unique ID / Version / Vendor version / Inputs-outputs / Parameters / Programs /
Current program / Precision / Flags / Capabilities / Parameters 一覧 / Programs 一覧。

JSON 出力は 1 プラグインならオブジェクト、複数なら配列。`scan -json` は
失敗したエントリも `error` フィールド付きで含める。

### host パッケージ

- `Host.Callback()` が `pipelined.dev/audio/vst2` の `HostCallbackFunc` を返す。
  応答する opcode: サンプルレート、バッファサイズ、プロセスレベル、
  オートメーション状態、言語、ベンダー名/製品名/バージョン、タイム情報、
  `HostIOChanged` などの一部。
- `Probe` / `ProbeWith` はプラグインをロードし、`Plugin.Start()` 後に
  dispatch で名前・ベンダー・カテゴリ・VST バージョン・CanDo を問い合わせ、
  AEffect から入出力数・UniqueID・バージョンを読む。
- パラメータは名前・値・表示値・単位・自動化可否・`PlugGetParameterProperties`
  の内容（switch / 整数範囲 / ステップ）を収集する。
- プログラム名は `PlugGetProgramNameIndexed` で列挙する。一覧は
  パラメータ・プログラムとも 4096 件で打ち切る。

## 設計判断と根拠

### AEffect を `unsafe` で読む (`host/effect.go`)

`pipelined.dev/audio/vst2` はホスト側に `Plugin` の内部 `*C.CPlugin` を公開して
おらず、入出力数・UniqueID・AEffect のバージョンを取得する exported API もない。
そこで SDK の `AEffect` 先頭部分だけをミラーした構造体を定義し、
`vst2.Plugin` の先頭ワードから `CPlugin` ポインタを取り出して読んでいる。

- マジック値 `vst2.EffectMagic` (`VstP`) を検証し、一致しなければ読まない。
- ポインタと `int64` のサイズが異なる 32bit 環境では読まず、
  `Info.HeaderAvailable = false` として「不明」を表示する。

### 子プロセスでの走査 (`cmd/plugwith/sandbox.go`)

プラグインはネイティブコードで、クラッシュやハングを起こし得る。`info` / `scan`
は自分自身を `__probe` サブコマンドとして子プロセス起動し、
- 結果 JSON を fd 3 のパイプで受け取る（プラグインの stdout 出力で壊れない）
- `-timeout`（既定 30s）で打ち切る
- クラッシュ時は `probe process failed: signal: ...` として報告する
- `-debug` のときだけ子プロセスの出力をそのまま stderr に流す

ことで、壊れたプラグインがホスト全体を巻き込まないようにした。

### ロード前の検証 (`host/preflight.go`)

依存ライブラリには `dlerror()` の戻り値を `free` するバグがあり、
`dlopen` / `dlsym` が失敗するとプロセスが abort する（テスト中に再現）。
`Preflight` が Linux で ELF (ET_DYN) と `VSTPluginMain` シンボルを確認し、
明らかにプラグインでないファイルは依存ライブラリに渡さない。
依存解決に失敗するプラグインは子プロセス側で落ちる。

## 検証

```console
$ go vet ./...
$ go test -race ./...
$ go build -o plugwith ./cmd/plugwith

$ ./plugwith info host/testdata でビルドした gain.so   # C フィクスチャ
$ ./plugwith scan ~/.vst
$ ./plugwith info -json -short gain.so | jq .
```

`host/inspect_test.go` は `cc -shared -fPIC` で `testdata/gain.c` をビルドして
から `Probe` / `Scan` / `PluginPaths` / `ExistingDirs` を検証する
（`-short` または C コンパイラが無い場合はスキップ）。

手動で以下も確認:

- 正常な `.so`（C フィクスチャ、Go 製 c-shared プラグイン）で info/scan/JSON が動作
- 非プラグインの `.so` が scan を止めず `error` として報告される
- `abort()` するプラグインで子プロセスだけが落ち、エラー表示になる
- 無限ループするプラグインが `-timeout` で打ち切られる

## 既知の制限・上流の注意点

- 音声処理は未実装（情報表示のみ）。
- GUI (エディタ) は未対応。
- Linux のみ検証済み。macOS の `.vst` バンドル、Windows の `.dll` は未検証。
- 上流の `pipelined.dev/audio/vst2` の注意点:
  - `dlerror()` の戻り値を `free` する（ロード失敗で abort）。
  - `Plugin.Close()` が `callbacks` マップから `unsafe.Pointer(p)`（`*Plugin`）で
    削除しており、`*CPlugin` をキーにしたエントリが残る（リーク）。
  - ホスト側に AEffect のフィールドを公開する API がない。
  今後ホスト機能を増やすなら、`replace` で fork を同梱するか、
  ホスト側実装を自前パッケージに移すことを検討する。

## 次回の作業

1. 音声処理（オフラインレンダリング、WAV 入出力）— `vst2.NewFloatBuffer` /
   `vst2.NewDoubleBuffer` と `ProcessFloat` / `ProcessDouble` を使う。
2. パラメータ設定とプリセット（`GetProgramData` / `SetProgramData`）の保存。
3. リアルタイム再生と MIDI 入力（`vst2.Events`）。
4. 複数プラグインのチェイン。

`host.Info` が取得済みの情報を保持しているので、次の段階では
`host.Probe` の結果を使ってプラグインを再ロードするか、
`Probe` を「ロード済みインスタンスを返す」形に拡張するのが入口になる。
