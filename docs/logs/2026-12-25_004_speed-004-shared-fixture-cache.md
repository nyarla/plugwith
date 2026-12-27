# SPEED-004 パッケージ横断のテストフィクスチャ共有キャッシュ

- 日付: 2026-12-25
- ブランチ: `speed-up-tests`
- 対応項目: SPEED-004（パッケージ横断のテストフィクスチャ共有キャッシュ）
- スコープ: `internal/fixturecache`、`internal/clapfixture`、`internal/vst2fixture`、`internal/vst3fixture`、`lib/*/fixture_test.go`、`format/*/fixture_test.go`、`runtime/*`、`network/*` のネイティブフィクスチャビルダー
- テスト担当: Caster（subagent）

## 目的

複数パッケージで重複してビルドされていた C / C++ ネイティブフィクスチャを、ソース・ヘッダ・flags・コンパイラに基づく内容アドレスの共有キャッシュへ集約し、ローカルと CI の両方で再利用できるようにする。テスト検出力・スキップ条件・エラー条件は維持する。

## 変更内容

### 汎用フィクスチャキャッシュ `internal/fixturecache`

- `fixturecache.Build(Spec)` を追加し、ネイティブ共有ライブラリを内容アドレスのキャッシュへビルドする仕組みを実装した。
- キャッシュキーには次を含めた。
  - キャッシュ形式のスキーマバージョンと出力名
  - コンパイラの解決済みパスと `--version` 出力
  - コンパイル flags・後置引数
  - 同梱ヘッダディレクトリ配下の全ファイルパスと内容
  - ソースファイルのパスと内容（インライン生成ソースにも対応）
- `PLUGWITH_TEST_FIXTURE_DIR` でキャッシュディレクトリを指定できるようにした。相対パスは各パッケージの cwd ではなくリポジトリルート基準で解決する。未指定時は `$TMPDIR/plugwith-test-fixtures-<uid>` へフォールバックする。
- 同時ビルドの破損を防ぐため、エントリごとの `flock` ロック、同一ファイルシステム内の一時ディレクトリでのコンパイル、`os.Rename` による原子的配置を実装した。
- キャッシュエントリにはフィクスチャ本体と `.lock` のみを作る。共有フィクスチャは読み取り専用として扱い、隣接ファイルを書くテストはコピーを使う規約とした。
- `internal/fixturecache/fixturecache_test.go` を追加し、ソース・ヘッダ・flags・コンパイラパス・コンパイラバージョン変更による無効化、相対キャッシュディレクトリ解決、同時ビルド時のコンパイル 1 回、未指定時フォールバックを確認した。

### 形式別の共通ヘルパー

- `internal/clapfixture` を共有キャッシュ経由へ変更し、`lib/clap` と `format/clap` で重複していたフィクスチャ定義を `Variants()` に集約した。`TracedSpec` で thread trace 付き gain も共通化した。
- `internal/vst2fixture` を追加し、`Gain()`（`format/vst2/testdata/gain.c`）、`Plugin()`（`lib/vst2/testdata/plugin.c`）、`Testdata()`、汎用 `Build()` を提供した。C コンパイル flags は `-std=c11 -shared -fPIC -O0` に統一した。
- `internal/vst3fixture` を追加し、VST3 gain バリアント・minimal・badfactory 等を `BuildVariant()` に集約した。生モジュールの拡張子は従来どおり `.so` とし、`LooksLikeVST3` の拡張子判定・エントリポイント検査の意味を維持した。
- `format/detect_test.go` の生成スタブも `fixturecache` のインラインソース経由へ移した。

### 各パッケージの移行とフィクスチャ隔離

- 次のフィクスチャビルダーを共通キャッシュへ移行した。
  - `lib/clap`、`format/clap`、`lib/vst2`、`format/vst2`、`lib/vst3`、`format/vst3`
  - `runtime/pluginhost`、`runtime/jack`、`runtime/standalone`
  - `runtime/vst2plugin`、`runtime/vst3plugin`、`runtime/pwnet-plugin-host`
  - `network/fixture`、`network/agent`、`network/loopback`、`network/pluginhost`
- `network/fixture.BuildGainCLAP` はディレクトリ引数を廃止し、共有キャッシュの path を返すようにした。
- 共有キャッシュの隣にファイルを書いていた次のテストを、`t.TempDir()` へコピーしたフィクスチャを使うよう修正した。
  - `format/vst2/inspect_test.go` の `TestScan` / `TestPluginPaths`
  - `runtime/vst2plugin/state_selection_test.go` の `TestSetChunkDoesNotLoadAnotherPlugin`
  - `runtime/vst3plugin/state_selection_native_test.go` の `TestBridgeSetStateKeepsTheLoadedVST3Plugin`
- 既存の `-short` / Linux 以外の skip、コンパイラ未検出時の skip、テスト期待値は維持した。

### テスト中に判明した問題と修正

- 初回 Caster 検証で、生 VST3 モジュールを `.vst3` 拡張子で出力したため `LooksLikeVST3` が `noentry` を true と判定する回帰と、共有キャッシュディレクトリへテストが隣接ファイルを書いて汚染する問題を検出した。
- VST3 出力を `.so` に戻し、隣接ファイルを作る 3 テストをコピー利用へ変更し、相対 `PLUGWITH_TEST_FIXTURE_DIR` をリポジトリルート基準に解決するよう修正した。再検証で全項目合格した。

## 検証結果

Caster が最終作業ツリーに対して実行し、すべて合格した。

| コマンド | 結果 | wall time |
| --- | --- | ---: |
| `CGO_LDFLAGS=-L/lib go test ./... -count=1` | PASS（exit 0） | 11.202 s |
| `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` | PASS（exit 0） | 4.199 s |
| `CGO_LDFLAGS=-L/lib go test -race ./... -count=1` | PASS（exit 0、DATA RACE なし） | 13.423 s |
| `CGO_LDFLAGS=-L/lib go test -race ./... -short -count=1` | PASS（exit 0、DATA RACE なし） | 5.999 s |
| `CGO_LDFLAGS=-L/lib go vet ./...` | PASS | — |
| `gofmt -l`（変更・新設ファイル）/ `git diff --check` | 差分なし | — |

- `internal/fixturecache` 単体テスト: 通常・race とも 5 テストすべて PASS（ソース・ヘッダ・flags・コンパイラパス・コンパイラバージョン変更での無効化、相対ディレクトリ、同時ビルド、一時ディレクトリフォールバック）。
- 初回失敗のあった `format/vst2`、`format/vst3`、`lib/vst3` を含む修正対象パッケージの `-count=2` 再実行も PASS。
- キャッシュエントリの汚染検査: 全 78 エントリがフィクスチャ本体と `.lock` の 2 ファイルのみで、`other.so` 等の混入なし。

### キャッシュミス・ヒットとパッケージ間共有

`CC` / `CXX` ラッパーでコンパイル呼び出しを記録し、新規 `PLUGWITH_TEST_FIXTURE_DIR` で計測した。

| 条件 | 結果 | フィクスチャコンパイル数 |
| --- | --- | ---: |
| 通常・キャッシュミス | PASS | 78（78 ユニーク、重複 0） |
| 通常・キャッシュヒット再実行 | PASS | 0 |
| race・通常キャッシュ再利用 | PASS | 0 |
| race・キャッシュミス | PASS | 78（78 ユニーク、重複 0） |
| race・キャッシュヒット再実行 | PASS | 0 |

- `lib/clap` 実行後の `format/clap`: 追加コンパイル 0 件（CLAP バリアントを共有）。
- `lib/vst3` 実行後の `format/vst3`: 追加コンパイル 2 件のみ（`minimal.so`、`gain-programchange-empty.so`）。残りは共有。
- `runtime/pluginhost` 実行後の `runtime/jack`: 追加コンパイル 3 件のみ（`gain.so` と traced CLAP 2 件）。`minimal-traced`、`gain`、`plugin.so` 等は共有。
- 相対 `PLUGWITH_TEST_FIXTURE_DIR` 指定でもリポジトリルート基準で同一キャッシュに集約されることを実パッケージで確認。
- `PLUGWITH_TEST_FIXTURE_DIR` 未指定 + 新規 `TMPDIR` のフォールバックでも主要 6 パッケージが PASS し、`$TMPDIR/plugwith-test-fixtures-0` にキャッシュが生成された。

### 参考計測

実コンパイラ（ラッパーなし、Go build cache 温まり済み）での制御計測:

| 条件 | wall time |
| --- | ---: |
| 通常・キャッシュミス | 5.824 s |
| 通常・キャッシュヒット | 5.701 s |
| race・キャッシュミス | 8.394 s |
| race・キャッシュヒット | 8.306 s |

- 全パッケージ並列実行ではフィクスチャビルドが他パッケージのビルド・テストと重なり、wall time の差は小さい。効果はフィクスチャのコンパイル呼び出しがキャッシュミス 78 回からキャッシュヒット 0 回へ減少したことで確認した。
- キャッシュヒット状態の主なパッケージ elapsed: `runtime/pluginhost` 1.032 s、`runtime/jack` 0.526 s、`runtime/vst2plugin` 1.390 s、`runtime/vst3plugin` 1.425 s、`lib/clap` 3.859 s、`format/clap` 3.831 s、`lib/vst3` 2.229 s、`format/vst3` 2.321 s。

## 補足・残課題

- 実 JACK サーバ・実 X11 サーバ・実 DAW での結合確認は SPEED-004 の対象外。
- CI 上でのフィクスチャキャッシュ保存・job 間共有は SPEED-006 の範囲とし、`PLUGWITH_TEST_FIXTURE_DIR` を接続点とする。
- 共有キャッシュは内容アドレスなので古いソース・ヘッダ・flags・コンパイラのエントリは再利用されないが、自動削除は行わない。必要に応じてキャッシュディレクトリごと削除できる。

## 追記: `runtime/jack` の `KeepModuleLoaded` 回帰修正

- 共有キャッシュ導入後、`runtime/jack` の `TestCLAPRuntimeKeepLoadedOnStartupFailure` を `-count=2` 以上で反復すると、共有キャッシュの同一 `.clap` パスを再利用したため 2 回目以降に `clap_entry.init` が再実行されず、`entry-trace` が生成されない回帰を検出した。
- `runtime/jack` のすべてのネイティブフィクスチャビルダー（CLAP / VST2 / VST3）が共有キャッシュのパスを直接返さず、`copyFixtureForTest` でテストごとの一時ディレクトリへコピーした一意パスを返すよう修正した。コンパイル自体は従来どおり共有キャッシュを再利用する。
- Caster が次を確認し、すべて合格した。
  - `CGO_LDFLAGS=-L/lib go test -race ./runtime/jack -run TestCLAPRuntimeKeepLoadedOnStartupFailure -v -count=3`: PASS
  - `CGO_LDFLAGS=-L/lib go test -race ./... -count=1` / `-count=3`: PASS（DATA RACE なし）
  - 通常・short・race-short の全テスト、`go vet ./...`、`gofmt -l`、`git diff --check`: すべて成功
  - `runtime/jack` 実行時の新規フィクスチャコンパイル: 0 件（共有キャッシュ再利用を維持）
