# SPEED-003 VST2 / VST3 ラッパー c-shared ビルドの再利用

- 日付: 2026-12-25
- ブランチ: `speed-up-tests`
- 対応項目: SPEED-003（VST2 / VST3 ラッパー c-shared ビルドの再利用）
- スコープ: `internal/wrapperfixture`、`runtime/vst2plugin/*_test.go`、`runtime/vst3plugin/*_test.go`、`cmd/plugwith-vst2/main_test.go`、`cmd/plugwith-vst3/main_test.go`
- テスト担当: Caster（subagent）

## 目的

VST2 / VST3 のラッパー結合テストがテストごとに `go build -buildmode=c-shared` を実行していたコストを削減し、テスト検出力・孤立性を維持したままパッケージ実行時間を短縮する。

## 変更内容

### 共有ラッパービルダー `internal/wrapperfixture`

- `internal/wrapperfixture/wrapperfixture.go` を追加し、VST2 / VST3 ラッパーのビルドと事前ビルド済み `.so` の解決を集約した。
- 同一テストプロセス内では出力名ごとに `sync.Once` で 1 回だけコンパイルし、`TestMain` が終了時に削除する共有一時ディレクトリへ出力する。
- `Cleanup` は共有ディレクトリとビルドキャッシュ（`builds`）の両方をクリアする。
- 環境変数で事前ビルド済み `.so` のパスを受け取れるようにした。
  - `PLUGWITH_TEST_VST2_WRAPPER`: VST2 ラッパー `.so`
  - `PLUGWITH_TEST_VST3_WRAPPER`: VST3 ラッパー `.so`
- 環境変数が指すパスが存在する通常ファイルならそれを信頼して使い、未設定・存在しない・通常ファイルでない場合は自己ビルドへフォールバックする。相対パスは `filepath.Abs` で解決する。`SPEED-006` の CI artifact 共有では、この環境変数へ artifact のパスを渡す想定とする。
- `Copy(src, dir)` を追加し、テストごとに専用ディレクトリへ `.so` をコピーできるようにした。
- コンパイラ／`go` ツール未検出時の skip 挙動を維持するため、`ErrGoToolUnavailable` を返す。
- 単体テストで環境変数の解決（既存通常ファイル・欠損パス・ディレクトリ）、`Copy`、`Cleanup` のディレクトリ削除とキャッシュクリアを確認した。

### `runtime/vst2plugin`

- `wrapper_fixture_test.go` を追加し、`TestMain` で `wrapperfixture.Cleanup()` を実行するようにした。
- `mainthread_integration_test.go` の `buildVST2Wrapper` を共有ビルダーへ移し、`wrapperfixture.BuildVST2()` の結果をテストごとの `t.TempDir()` へコピーして返すようにした。
- すべての VST2 ラッパー結合テストは sidecar `.conf` を書くため、共有 `.so` の隣ではなくテスト専用ディレクトリのコピーへ sidecar を書く。これにより共有ビルドと sidecar・複数インスタンスの分離を両立する。
- 従来どおり `buildVST2Wrapper` 自体には `-short` / GOOS 判定を追加せず、`-short` でも `TestVST2WrapperRejectsStateAfterLoadFailure` が実行される既存挙動を維持した。

### `runtime/vst3plugin`

- `wrapper_fixture_test.go` を追加し、`TestMain` で `wrapperfixture.Cleanup()` を実行するようにした。
- 共有ビルダー `buildVST3Wrapper` を追加し、以下に重複していた c-shared ビルドをすべて置き換えた。
  - `wrapper_integration_test.go` の `buildVST3WrapperIntegration`
  - `mainthread_integration_test.go` の `buildVST3WrapperForThreadTest`
  - `integration_test.go` の 2 テスト内ビルド
  - `edits_integration_test.go`、`gesture_service_integration_test.go`、`load_failure_integration_test.go`、`programs_integration_test.go` のテスト内ビルド
- 各テストは共有ビルドのコピーを専用ディレクトリで使う。c-shared ラッパーはロード時に `templateState.once` で設定を保持するため、テストごとに別パスへコピーしてプロセス内のグローバル状態・環境変数・ロード失敗の分離を維持する。
- 既存の `-short` / Linux 以外の skip 条件は維持した。

### `cmd/plugwith-vst2` / `cmd/plugwith-vst3`

- `main_test.go` の c-shared ビルドを `wrapperfixture.BuildVST2()` / `wrapperfixture.BuildVST3()` に置き換え、環境変数で事前ビルド済み `.so` を受け取れるようにした。
- 各パッケージ 1 テスト・1 ビルドの構成は従来どおりで、`TestMain` で共有ディレクトリを削除する。
- シンボル確認の `go tool nm` はビルドした `.so`（事前ビルド指定時はその `.so`）に対して実行する。

### race テストでの扱い

- 変更前のテスト内ビルドも `go build -buildmode=c-shared` に `-race` を渡していなかった。共有ビルダーも同じ引数でビルドするため、race テストの検出範囲・意味は変わらない。
- race 用ラッパーを別にビルドする変更は行わない（従来の検出範囲を維持し、ビルドコスト増を避ける）。

## 検証結果

Caster が最終作業ツリーに対して次を実行し、すべて合格した。

| コマンド | 結果 | 主な内訳 |
| --- | --- | --- |
| `CGO_LDFLAGS=-L/lib go test ./internal/wrapperfixture ./runtime/vst2plugin ./runtime/vst3plugin ./cmd/plugwith-vst2 ./cmd/plugwith-vst3 -count=1` | PASS | wall 3.702 s、280 pass / 0 skip / 0 fail |
| 上記対象の `-race -count=1` | PASS | wall 5.247 s、280 pass / 0 skip / 0 fail |
| 上記対象の `-short -count=1` | PASS | wall 1.900 s。vst2plugin 94 pass / 10 skip（`TestVST2WrapperRejectsStateAfterLoadFailure` は pass）、vst3plugin 157 pass / 9 skip、cmd 各 1 skip |
| `CGO_LDFLAGS=-L/lib go vet`（対象 5 パッケージ） | PASS | — |
| `gofmt -l` / `git diff --check` | 差分なし | — |

### ビルド回数・環境変数の確認（Caster 計測）

- `go test -c` のテストバイナリを `PATH` 先頭の `go` ラッパースクリプト付きで実行し、c-shared ビルド回数を確認した。
  - `runtime/vst2plugin`: 1 回
  - `runtime/vst3plugin`: 1 回
  - `cmd/plugwith-vst2`: 1 回（別に `go tool nm` 1 回）
  - `cmd/plugwith-vst3`: 1 回（別に `go tool nm` 1 回）
  - `internal/wrapperfixture`: 0 回
- `-race` テストバイナリでも `runtime/vst2plugin` / `runtime/vst3plugin` の c-shared ビルドは各 1 回で、ビルド引数に `-race` は付かなかった（従来と同じ）。
- `-short` の `runtime/vst2plugin` でも、skip されない `TestVST2WrapperRejectsStateAfterLoadFailure` のために c-shared ビルドが 1 回だけ実行された。
- `PLUGWITH_TEST_VST2_WRAPPER` / `PLUGWITH_TEST_VST3_WRAPPER` に事前ビルドした `.so` を指定すると、`runtime/vst2plugin` / `runtime/vst3plugin` / `cmd/*` のいずれもビルド 0 回で合格した。事前ビルド `.so` の隣に sidecar は作られず、`.so` のサイズ・mtime も不変だった。
- 存在しないパス、ディレクトリ、壊れたシンボリックリンク、空文字では自己ビルドへフォールバックして合格した。相対パスと有効なシンボリックリンクは事前ビルドとして受理された。
- 終了後、`/tmp/plugwith-wrapper-fixtures-*` の残留はなかった。

### 改善前後（ローカル参考値・warm Go build cache）

| パッケージ | 通常 elapsed（着手前 → 改善後） | race elapsed（SPEED-001 参考値 → 改善後） |
| --- | ---: | ---: |
| `runtime/vst2plugin` | 6.682 s → 2.767 s | 8.460 s → 4.039 s |
| `runtime/vst3plugin` | 8.313 s → 2.589 s | 10.146 s → 3.987 s |
| `cmd/plugwith-vst2` | 0.891 s → 0.919 s | 2.185 s → 1.946 s |
| `cmd/plugwith-vst3` | 0.902 s → 0.949 s | 2.210 s → 1.971 s |

- 着手前の通常 elapsed は実装直前に同じ作業環境で `go test -json` を再計測した値（`runtime/pluginhost` の SPEED-002 完了後）。race の着手前値は `SPEED-001` のローカル参考値で、対象テストコードは SPEED-002 で変更されていない。
- `cmd/plugwith-vst2` / `cmd/plugwith-vst3` は従来から各パッケージ 1 回ビルドなので、ビルド回数は変わらない。通常 elapsed の差は計測揺らぎの範囲で、環境変数による事前ビルド受け取りと共有ヘルパー化が主な変更点である。
- `runtime/vst2plugin` の通常テストは約 4.0 秒、`runtime/vst3plugin` は約 5.6 秒短縮した。

## 補足・残課題

- パッケージ横断・プロセス横断のフィクスチャ共有キャッシュは SPEED-004、CI artifact 共有は SPEED-006 の範囲とする。SPEED-003 では各テストパッケージ内で 1 回のビルドに集約し、環境変数で事前ビルド `.so` を受け取れる接続点までを実装した。
- 環境変数が指す既存の通常ファイルは事前ビルドとして信頼する。存在するがラッパーでないファイルを指定した場合は自己ビルドへフォールバックせずテスト失敗となる（破損・誤設定を隠さないため）。欠損・ディレクトリなどは自己ビルドへフォールバックする。
- ネイティブの内部フィクスチャ（VST3 gain、CLAP gain、`edit_events.c` など）のテスト内ビルド重複は SPEED-003 の対象外とし、SPEED-004 で扱う。
- 実 JACK サーバ・実 X11 サーバでの確認は SPEED-003 の対象外。
