# SPEED-002 runtime/pluginhost のネイティブフィクスチャ再利用

- 日付: 2026-12-25
- ブランチ: `speed-up-tests`
- 対応項目: SPEED-002（`runtime/pluginhost` のネイティブフィクスチャ再利用）
- スコープ: `runtime/pluginhost/*_test.go`、`runtime/pluginhost/fixture_test.go`
- テスト担当: Caster（subagent）

## 目的

`runtime/pluginhost` のネイティブプラグインテストが、テストごとに同じ VST2 / VST3 / CLAP フィクスチャを `t.TempDir()` へ再コンパイルしていた無駄をなくし、テスト検出力を維持したままパッケージ実行時間を短縮する。

## 変更内容

### 共有フィクスチャキャッシュ

- `runtime/pluginhost/fixture_test.go` を追加し、全フィクスチャのコンパイル仕様とキャッシュを集約した。
- キャッシュキーはコンパイラの解決済みパス、出力名、コンパイル flags、入力ソース・ライブラリ指定で構成する。
- 同一キーはパッケージスコープの `sync.Once` で 1 回だけコンパイルし、`TestMain` が作成し終了時に削除する共有一時ディレクトリへ出力する。
- `TestMain` は通常実行時（`-short` なし、Linux、`-run` 未指定）に既知の 13 フィクスチャを goroutine で並列にプレウォームする。`-run` 指定時はプレウォームせず、テストが使うフィクスチャだけを遅延ビルドする。
- コンパイラ未検出時の skip、`-short` 時の skip、Linux 以外の skip、コンパイル失敗時の `t.Fatalf` は従来どおり各テスト側で扱う。
- 各テストファイルに重複していた次のビルダーを `fixture_test.go` へ移し、既存の関数名・呼び出し箇所は維持した。
  - `buildTracedCLAPFixture`（呼び出し元の `openCLAPGUIFixture` も同じ共有キャッシュ経由になった）
  - `buildTracedVST3Fixture`
  - `buildVST2HostedFixture`
  - `buildVST3HostedFixture`
  - `buildVST3MultiBusFixture`
  - `buildVST3ProgramChangeFixture`

### フィクスチャの隔離

- 共有フィクスチャは読み取り専用のプラグインとして使う。
- `runtime/pluginhost` のテストには sidecar や設定ファイルを書き換えるものはなかった。
- モジュールのロード／アンロード状態を直接検査する `keep_loaded_test.go` の 4 テストは、`copyFixtureForTest` でテストごとの一時ディレクトリへコピーしたパスを使う。`KeepLoaded` / モジュール登録状態のテスト間干渉を避け、従来の一意なパスでの検証を維持する。
- `path_identity_test.go` のパス差し替えテストは従来どおり `copyPluginFixture` でコピーを使う。

## 検証結果

Caster が次を実行し、すべて合格した。

| コマンド | 結果 | パッケージ elapsed | wall time |
| --- | --- | ---: | ---: |
| `CGO_LDFLAGS=-L/lib go test ./runtime/pluginhost -count=1` | PASS | 0.947 s | 1.71 s |
| `CGO_LDFLAGS=-L/lib go test ./runtime/pluginhost -race -count=1` | PASS | 2.015 s | 4.53 s |
| `CGO_LDFLAGS=-L/lib go test ./runtime/pluginhost -short -count=1` | PASS | 0.206 s | 0.98 s |
| `CGO_LDFLAGS=-L/lib go vet ./runtime/pluginhost` | PASS | — | — |
| `gofmt -l runtime/pluginhost` / `git diff --check` | 差分なし | — | — |

- 通常・race テストは 244 RUN（サブテスト含む）、111 PASS、0 SKIP、0 FAIL。
- `-short` は 238 RUN、55 PASS、56 SKIP、0 FAIL で、従来どおりネイティブフィクスチャ系のみスキップ。
- コンパイラ呼び出しをラッパーで記録したところ、フル実行のフィクスチャコンパイルは合計 13 回（VST2 1、CLAP 8 種別、VST3 4 種別）で、同一フラグの重複コンパイルは 0 件だった。
- `-run` 指定 + `-count=2` の部分実行ではプレウォームが抑止され、使用した 3 フィクスチャが各 1 回だけコンパイルされ、`-count=2` でも再コンパイルされなかった。

### 改善前後（ローカル参考値）

| 計測 | 改善前（SPEED-001 記録 / 着手前再計測） | 改善後（Caster 計測） |
| --- | ---: | ---: |
| `runtime/pluginhost` 通常 elapsed | 11.052 s / 10.430 s | 0.947 s |
| `runtime/pluginhost` race elapsed | 12.063 s | 2.015 s |

同じ作業環境でも Go のビルドキャッシュや負荷で wall time は変動するため、パッケージ elapsed とビルド回数の両方で効果を確認した。

## 補足・残課題

- このキャッシュはパッケージプロセス内の一時ディレクトリに閉じている。ソース内容やコンパイラバージョンをキーに含むパッケージ横断・プロセス横断の共有キャッシュは SPEED-004 の範囲とする。
- `TestMain` のプレウォームは `-run` 指定時のみ抑止する。`-skip` のみ指定した場合は既知フィクスチャを並列ビルドするが、機能上の問題はない。
- 実 JACK サーバ・実 X11 サーバでの確認は SPEED-002 の対象外。
