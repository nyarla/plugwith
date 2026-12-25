# SPEED-009 安全な範囲での `t.Parallel()` 導入

- 日付: 2026-12-25
- ブランチ: `speed-up-tests`
- 対応項目: SPEED-009（安全な範囲での `t.Parallel()` 導入）
- スコープ: `runtime/pluginhost`、`runtime/vst2plugin`、`runtime/vst3plugin`、`runtime/jack`、`runtime/standalone`、`lib/clap`、`lib/vst2`、`lib/vst3`、`format/clap`、`format/vst2`、`format/vst3` の `*_test.go`（128 ファイル）
- テスト担当: Caster（subagent）

## 目的

テスト数の多いパッケージで直列実行されていた独立テストを `t.Parallel()` で並列化し、テスト検出力を維持したままパッケージおよび全体の実行時間を短縮する。環境変数・作業ディレクトリ・OS スレッド・共有グローバル状態に依存するテストは並列化対象から除外する。

## 変更内容

### 並列化の範囲

- 上記 11 パッケージのトップレベルテスト 729 件に `t.Parallel()` を追加した。
- `t.Setenv` / `t.Chdir` / `runtime.LockOSThread`（およびこれらを推移的に呼ぶテストヘルパー）を使うテストは対象から除外した。対象パッケージでは次の 114 テストが除外対象になった。
  - 環境変数によるフィクスチャ挙動・ラッパー設定・トレースを検証するテスト
  - `t.Chdir` で相対パス解決を検証するテスト
  - `runtime.LockOSThread` でメインスレッド契約や VST3/CLAP のスレッド動作を検証するテスト
  - `os.Stderr` を差し替えるテスト
- プロセス全体の状態を検査するため、次のテストも並列化から除外した。
  - `lib/vst2` の全体コールバック登録数（`callbackCount`）を検証するテスト
  - `runtime/jack` の `testing.AllocsPerRun` を使うテスト
  - `runtime/standalone` の実行可能スクリプトを書き込んで exec する 7 テスト
    （`TestProbeWithExecutableDecodesScriptedResult`、`TestProbeWithExecutableIgnoresPluginOutput`、`TestProbeWithExecutableWithoutTimeout`、`TestProbeWithExecutableVeryShortTimeout`、`TestProbeWithExecutableReportsChildExitFailure`、`TestProbeWithExecutableRejectsInvalidJSON`、`TestProbeWithExecutableRejectsEmptyOutput`）
- 共有フィクスチャは読み取り専用として利用し、sidecar や相対パスを扱うテストは従来どおりテスト固有の一時ディレクトリへコピーして実行した。
- `format/clap` の `TestProbeDebug` と `TestOpenDebug` は、モジュールのデバッグコールバックが最初にロードした呼び出し元に紐づくため、`uniqueFixtureModule(t, "gain")` でテスト固有パスへコピーして並列実行するよう変更した。

### Caster 指摘による修正

- 初回検証: `format/clap` の `TestProbeDebug` / `TestOpenDebug` が、先行テストに共有 CLAP モジュールをロードされて debug コールバックへ `"loaded CLAP library"` が届かず失敗した。両テストを `uniqueFixtureModule` 利用へ変更し、再検証で解消した。
- 2 回目検証: `runtime/standalone` の実行可能スクリプトを並列に書き込むと、別テストの fork が書き込み中 fd を継承して `fork/exec .../probe.sh: text file busy`（ETXTBSY）が発生することを検出した。実行可能スクリプトを書き込む 7 テストを非並列実行へ戻し、`runtime/standalone -count=10` を 5 回（計 50 回）実行して再発しないことを確認した。
- 3 回目検証: 全項目合格。

## 検証結果

Caster が最終作業ツリーに対して実行し、すべて合格した。

| コマンド | 結果 | wall time |
| --- | --- | ---: |
| 対象 11 パッケージ `go test ... -count=1` | PASS | 2.534 s |
| 対象 11 パッケージ `go test -race ... -count=3` | PASS（DATA RACE なし） | 9.048 s |
| `go test ./... -count=1` | PASS | 5.691 s |
| `go test -race ./... -count=1` | PASS（DATA RACE なし） | 7.230 s |
| `go test ./... -short -count=1` | PASS | 4.357 s |
| `go test -race ./... -short -count=1` | PASS（DATA RACE なし） | 5.828 s |
| `go vet ./...` | PASS | — |
| `gofmt -l` / `git diff --check` | 差分なし | — |
| `go test ./runtime/standalone -count=10` を 5 回 | PASS（全 50 イテレーション、ETXTBSY なし） | 各回約 14.95〜15.00 s |

### 改善前後（ローカル参考値）

着手前の同環境での計測と Caster 検証後を比較した。ビルドキャッシュや負荷で wall time は変動するため、パッケージ elapsed と併記する。

| 指標 | 改善前 | 改善後 |
| --- | ---: | ---: |
| 全体 `go test ./... -count=1` wall | 8.114 s | 5.691 s |
| 全体 `go test -race ./... -count=1` wall | 10.020 s | 7.230 s |

パッケージ単体 elapsed（通常テスト / race 単体、改善前は着手前再計測・改善後は Caster 検証時）:

| パッケージ | 通常 改善前 | 通常 改善後 | race 改善前 | race 改善後 |
| --- | ---: | ---: | ---: | ---: |
| `runtime/pluginhost` | 0.795 s | 0.506 s | 1.835 s | 1.606 s |
| `runtime/vst2plugin` | 1.442 s | 0.984 s | 2.423 s | 2.255 s |
| `runtime/vst3plugin` | 1.480 s | 1.049 s | 2.551 s | 2.368 s |
| `runtime/jack` | 0.284 s | 0.077 s | 1.297 s | 1.140 s |
| `runtime/standalone` | 1.695 s | 1.444 s | 5.700 s | 3.237 s |
| `lib/clap` | 0.234 s | 0.097 s | 1.443 s | 1.261 s |
| `lib/vst2` | 0.060 s | 0.017 s | 1.090 s | 1.057 s |
| `lib/vst3` | 0.386 s | 0.137 s | 1.546 s | 1.213 s |
| `format/clap` | 0.185 s | 0.088 s | 1.444 s | 1.279 s |
| `format/vst2` | 0.083 s | 0.023 s | 1.131 s | 1.106 s |
| `format/vst3` | 0.140 s | 0.087 s | 1.349 s | 1.217 s |

- 対象 11 パッケージの `-race -count=3` でデータ競合・テスト間干渉・flaky は検出されなかった。
- テスト期待値・スキップ条件・エラー条件は変更していない。並列化できなかったテストは上記のとおり環境・スレッド・プロセス全体状態に依存するものに限定した。
