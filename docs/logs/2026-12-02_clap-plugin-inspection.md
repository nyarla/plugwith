# CLAP プラグインの読み込みと概要表示の実装

- 日付: 2026-12-02
- ブランチ: `initial-clap-support`
- コミット: `feat(clap): add CLAP plugin loading and info display`

## 目的

`docs/clap-support-plan.md` の最初の段階として、`plugwith info` から CLAP
プラグインを読み込み、descriptor から得られる概要を表示できる状態にする。

今回のスコープは次のとおり。

- `.clap` 共有ライブラリのロードと `clap_entry` の初期化
- プラグインファクトリからの descriptor 列挙
- `Info` / `Details` への写像と `plugwith info` での表示
- `-json` / `-short` / `-debug` / `-timeout` を VST2 と同じ意味で使う

音声処理、音声ポート・パラメータの収集、`scan` の CLAP 対応、GUI、state
保存、macOS バンドルは対象外。

## 成果物

```
host/clap/clap.go                 パッケージ doc、cgo フラグ
host/clap/shim.h                  C 側シムの宣言
host/clap/shim.c                  dlopen / entry / factory / descriptor の薄いラッパ
host/clap/types.go                Format、Version
host/clap/preflight.go            ELF と clap_entry シンボルの検証
host/clap/entry.go                dlopen / init / deinit / dlclose / ファクトリ取得
host/clap/plugin.go               ファクトリと descriptor の列挙
host/clap/info.go                 Probe / Info / Details / descriptor の写像
host/clap/kind.go                 features から host.Kind を判定
host/clap/inspect_test.go         C フィクスチャをビルドして Probe / Preflight を検証
host/clap/kind_test.go            features と Kind の対応表テスト
host/clap/testdata/minimal.c      テスト用の最小ネイティブ CLAP プラグイン
host/clap/include/clap/           CLAP 1.2.10 のヘッダを vendor
LICENSES/clap/LICENSE             vendor したヘッダの MIT ライセンス
cmd/plugwith/sandbox.go           形式判定、probe 子プロセスの配列プロトコル
cmd/plugwith/format.go            CLAP 用のテキスト表示
cmd/plugwith/main.go              info の複数プラグイン対応、usage 更新
README.md                         CLAP の使い方、構成、制限、ライセンスの追記
```

## 実装内容

### ヘッダの vendor

`/include/clap` にあった CLAP 1.2.10 のヘッダを `host/clap/include/clap` に
実体コピーした（元は Nix store への symlink）。cgo からは
`#cgo CFLAGS: -I${SRCDIR}/include` で参照する。

CLAP ヘッダは MIT なので、著作権表示と全文を `LICENSES/clap/LICENSE` に
同梱し、README のライセンス節にも追記した。リンク対象のライブラリは無く、
追加したビルド依存は `libdl` だけ（`#cgo LDFLAGS: -ldl`）。

### `host/clap` パッケージ

- `Preflight` は Linux で ELF `ET_DYN` と `clap_entry` シンボルを確認する。
  ディレクトリ（macOS バンドル）は未対応としてエラーにする。
- `openEntry` は `dlopen(RTLD_NOW | RTLD_LOCAL)` と `dlsym` で entry を取得し、
  `init(plugin_path)` → `get_factory("clap.plugin-factory")` の順に進む。
  終了時は `deinit` → `dlclose` を必ず対で呼ぶ。`init` が false を返した
  場合は仕様どおり `deinit` を呼ばない。
- entry の CLAP バージョンが 1 未満なら非互換として拒否する。
- ファクトリの `get_plugin_count` / `get_plugin_descriptor` で descriptor を
  列挙し、id / name / vendor / url / manual_url / support_url / version /
  description / features を読む。id と name は必須として検証する。
- `Probe` は `[]Info` を返す。1 ファイルに複数プラグインが入る bundled
  ライブラリに対応するため。壊れた descriptor があっても、収集できた分は
  返しつつ `errors.Join` でエラーを併記する。
- プラグイン数は 4096 件で上限を設け、異常なファクトリ応答から保護する。
- `Info` は `Path` / `FileName` / `Format` / `PluginName` / `ProductName` /
  `Vendor` / `Version` / `Kind` / 各種カウント / `Details` を持つ。音声ポート・
  パラメータ・MIDI など未実装の値は `*int` の nil で「不明」を表す。
- `Details` に CLAP 固有の id、description、URL、features、ビルド時の CLAP
  バージョンを分離した。
- `Kind` は features の `instrument` / `note-detector` / `analyzer` /
  `mastering` / `audio-effect` / `note-effect` から `host.Kind` に写像する。
- probe 中は `runtime.LockOSThread` で OS スレッドを固定する。プラグインが
  メインスレッドからの呼び出しを前提に assert を持つことがあるため。
- `-debug` 用に entry / factory / descriptor の呼び出しをログ出力する
  `Options.Debug` を用意した。

### cgo の境界

CLAP は関数ポインタテーブルで API を公開するため、Go から直接呼べない。
`shim.c` に `dlopen` / entry / factory / descriptor のラッパを置き、Go 側は
`shim.h` の宣言だけを見る。`clap_plugin_entry_t` や descriptor の文字列
フィールドは cgo の構造体アクセスで読む。

`dlerror` は一切呼ばない。既存の VST2 ローダが `dlerror` の戻り値を
`free` してヒープを壊す問題（`host/preflight.go` に記録済み）を避けるため、
`dlopen` 失敗時は依存ライブラリに触れず汎用のエラーを返す。

シム側では entry の `init` / `deinit` / `get_factory` と、ファクトリの
`get_plugin_count` / `get_plugin_descriptor` が NULL でないことを確認してから
呼ぶ。壊れたプラグインでも即クラッシュしないようにするため。

### CLI (`cmd/plugwith`)

- `.clap` 拡張子（大文字小文字を無視）で CLAP、それ以外を VST2 として扱う。
- probe 子プロセスの出力を単一オブジェクトから配列へ変更した。1 応答が
  1 プラグインに対応し、`format` を明示的に持つ。bundled の CLAP では同じ
  `path` を持つ応答が複数並ぶ。
- 親プロセスは `format` に応じて `host.Info` または `clap.Info` にデコード
  する。最終的な `-json` 出力は従来の `{path, info?, error?}` 形状を維持し、
  bundled の場合は同じ `path` を持つ要素が複数並ぶ。
- テキスト表示は `writeCLAPInfo` を追加。Path / Format / Name / Product /
  Vendor / Kind / Unique ID / Version / Inputs-outputs / MIDI / Parameters /
  Programs / Editor を表示し、`-short` 以外では Description / URL / Manual /
  Support / Features も表示する。
- 子プロセス probe、fd 3 経由の結果受け渡し、`-timeout`、クラッシュ時の
  エラー処理は VST2 と共通のまま使う。
- `scan` は VST2 専用のまま。ディレクトリ走査で `.clap` は探索せず、
  `.clap` を明示的に渡した場合は「CLAP scanning is not implemented yet」と
  報告する。

### テスト

`host/clap/testdata/minimal.c` は descriptor を 1 件返す最小の CLAP
ライブラリで、`init` / `deinit` / `get_factory` / `clap_entry` を実装する。
`-DPLUGWITH_BUNDLED` を付けると 2 件目の descriptor を返す。

`inspect_test.go` は `cc -shared -fPIC` でフィクスチャをビルドし、以下を
検証する。

- `Probe` が名前・ベンダー・バージョン・Kind・features・URL を読める
- bundled フィクスチャから 2 件返る
- テキストファイルを `Preflight` が拒否する
- `clap_entry` を持たない共有ライブラリを `Preflight` が拒否する

C コンパイラが無い場合や `-short` の場合はビルドをスキップする。

## 設計判断と根拠

### 公式ヘッダを vendor して cgo で自前ラップする

`docs/clap-support-plan.md` の D1 のとおり。CLAP は C ABI のヘッダオンリー
なので、既成バインディングを追加せずに済み、リンク対象のライブラリも無い。
`host/effect.go` で VST2 の構造体を自前で読んでいる手法と一貫している。

シムを `shim.c` / `shim.h` に分けたのは、cgo の C 定義はファイルごとに
独立しており、複数の Go ファイルから同じラッパを使うには共通の宣言が必要
だったため。当初は `clap.go` の preamble にすべて書いたが、他のファイルから
参照できずビルドが通らなかった。

### `host/clap` を `host` と並置する

`docs/clap-support-plan.md` の D2 のとおり。`host.Info` は VST2 固有の
フィールド（カテゴリ、フラグ、パラメータなど）を多く持つため、CLAP を
同居させるとフォーマット分岐が `Info` に漏れる。今回は `host/clap` に
独立した `Info` を置き、`host.Kind` だけを共通化した。`host` と
`host/clap` は相互 import せず、`host/clap` → `host` の一方向依存にしている。

### `Probe` が `[]Info` を返す

CLAP は 1 ファイルに複数プラグインを含められる。`docs/clap-support-plan.md`
のデータモデル方針に合わせ、`Info` を 1 パス 1 件とせず配列にした。
CLI 側も同じ `path` の要素を複数出せるようにし、既存の
`len(entries) == 1` による単一/複数判定を維持している。

### `dlerror` を避ける

VST2 側で確認済みの上流バグを避けるため、CLAP のロードでも `dlerror` を
呼ばない。`Preflight` で明らかな不一致を先に弾き、`dlopen` 失敗時は
「読み込めなかった」以上の情報を出さない。詳細な原因が必要になった場合は、
`dlerror` を `free` しない独自ラッパを追加する。

### 子プロセス probe をそのまま使う

プラグインはネイティブコードでクラッシュやハングを起こし得る。
`cmd/plugwith/sandbox.go` の子プロセス probe を CLAP にも適用し、
`-timeout` と fd 3 の結果受け渡しを共通化した。probe 結果の形式だけを
配列に変え、VST2 の挙動は変えていない。

## 検証

```console
$ go build ./cmd/plugwith ./host/...
$ go vet ./cmd/plugwith ./host/...
$ go test -race ./host/...
ok  github.com/nyarla/plugwith/host
ok  github.com/nyarla/plugwith/host/clap

$ cc -shared -fPIC -I host/clap/include -o /tmp/minimal.clap \
    host/clap/testdata/minimal.c
$ ./plugwith info /tmp/minimal.clap
$ ./plugwith info -json /tmp/minimal.clap
$ ./plugwith info -debug /tmp/minimal.clap
```

手動で確認した内容:

- C フィクスチャの `info` / `-json` / `-short` / `-debug` が表示できる
- `-DPLUGWITH_BUNDLED` のフィクスチャで 2 件表示され、`-json` が配列になる
- 壊れた `.clap`（ELF でないファイル）が `not a CLAP plugin` として
  子プロセス内でエラーになる
- VST2 の `gain.so` が従来どおり `info` / `scan` で表示される
- `.clap` を明示的に `scan` すると未対応のエラーになる

この環境には JACK の開発ヘッダが無いため `go test ./...` は
`go-jack` のビルドで失敗する（既存の環境要因）。CLAP と VST2 のホスト、
および `cmd/plugwith` は個別にビルド・テスト済み。

実在の CLAP プラグインは環境に無いため、サードパーティ製プラグインでの
確認は未実施。`nix build .` もこの環境に `nix` が無いため未実行。Go の
依存は増えていないので `vendorHash` の再計算は不要なはず。

## 既知の制限・上流の注意点

- 今回の CLAP 対応は `info` のみ。音声ポート数・パラメータ数・MIDI・
  レイテンシ・state 対応は未収集で、表示は `unknown` になる。
- `plugwith scan` は `.clap` を探索しない。既定の CLAP パス
  （`/usr/lib/clap`、`~/.clap`、`CLAP_PATH`）も未対応。
- macOS の `.clap` バンドル（ディレクトリ）は `Preflight` で拒否する。
  Linux の `.clap` 共有ライブラリのみを対象にしている。
- 1 ファイル複数プラグインの CLI 表示と JSON 形状は実装したが、実プラグイン
  での確認は未実施。
- プラグインの `init` 中にホストコールバックを要求されても、今回はホスト
  構造体を公開していないため応答しない。`clap_host` の実装は音声処理や
  拡張を扱う段階で必要になる。
- `pipelined.dev/audio/vst2` の既知の注意点（`dlerror` の `free`、
  `Plugin.Close` の callback マップ削除、AEffect の非公開）は変わらず残る。

## 次回の作業

1. 音声ポート・パラメータ・レイテンシ・state の収集。
   `clap.ext.audio-ports` / `clap.ext.params` / `clap.ext.latency` /
   `clap.ext.state` を列挙し、入出力数・パラメータ数・レイテンシ・state
   対応を `Info` に反映する。プラグインインスタンスの create / init /
   destroy もここで実装する。
2. `scan` の `.clap` 対応。拡張子と ELF シンボルによる形式判定を
   `host` 側へ寄せ、CLAP の既定ディレクトリと `CLAP_PATH` を扱う。
3. bundled の JSON 形状を実プラグインで確認し、README の出力例を更新する。
4. 音声処理と `plugwith-jack-client` 対応。スレッドモデル
   （`clap_host_thread_check` の答え方、リアルタイム安全性）を別 ADR で決める。
