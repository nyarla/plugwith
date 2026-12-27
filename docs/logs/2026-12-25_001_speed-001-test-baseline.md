# SPEED-001 テストベースライン計測とボトルネック記録

- 日付: 2026-12-25
- 対応項目: SPEED-001（CI とローカルのベースライン計測・ボトルネックの記録）
- 計測対象コミット: CI は `aff51a3`（`8fb0eee` からテストコード変更なし）、ローカルは `3591de0`（`aff51a3` からドキュメント・タスク文書のみ変更）
- 使用データ:
  - GitHub Actions `test.yml` job ログ: `tmp/logs_139786603472/Running go test/`（2026-12-25 04:18:03–04:19:51 UTC）
  - GitHub Actions 計測 workflow artifact: `tmp/plugwith-speed-measurement-51723602106-1/`（run_id `51723602106`, run_attempt `1`）
  - ローカル計測 JSON: `/tmp/speed001-local/normal.json`, `/tmp/speed001-local/race.json`（`-count=1`、全パッケージ実行）

## 目的

改善前の CI 実測値とローカルのパッケージ別・テスト別 elapsed を固定し、SPEED-002 以降の短縮効果を同じ条件で比較できる基準と数値目標を定める。

## 計測条件

### CI

- OS / runner: Ubuntu 26.04, `Linux X64`, `nproc=4`
- Go: `go1.26.11 linux/amd64`
- Compiler: `gcc (Ubuntu 15.2.0-16ubuntu1) 15.2.0`, `g++` 同バージョン
- 通常テスト: `CGO_ENABLED=1 go test -json -count=1 ./...`
- race テスト: `CGO_ENABLED=1 go test -race -json -count=1 ./...`
- `-count=1` により Go のテスト結果キャッシュは使用していない（`cached` パッケージ 0）。
- CI の `-json` 集計値は計測 workflow（`.github/workflows/measure-test.yml`, `uncached=true`）の artifact を使用した。
- step ごとの実時間は通常 `test.yml` job のログのタイムスタンプから算出した。

### ローカル

- OS / CPU: NixOS, Linux 7.3.9-xanmod1, x86_64, 32 logical CPUs
- Go: `go1.27.4 linux/amd64`
- Compiler: `gcc (GCC) 16.2.0`, `g++ (GCC) 16.2.0`
- コマンド:
  - `CGO_LDFLAGS=-L/lib go test -json ./... -count=1`
  - `CGO_LDFLAGS=-L/lib go test -race -json ./... -count=1`
- 通常テストの直後に race テストを直列実行した。
- Go・CPU 数・コンパイラが CI と異なるため、CI とローカルの絶対値は直接比較せず、それぞれの改善前後の比較に使う。

## CI ベースライン

### `test.yml` job の step 時間（通常ワークフロー、直列実行）

job は 04:18:03.036 UTC に runner を要求し、04:19:51.086 UTC に cleanup まで完了した。要求から完了までの wall time は **108.05 秒**。runner のログ開始（04:18:09.716）から cleanup 完了までは 101.37 秒。

| Step | 開始–終了 (UTC) | 実時間 | 備考 |
| --- | --- | ---: | --- |
| Set up job | 04:18:09.718–04:18:10.609 | 0.891 s | runner 起動待ちは別に約 6.7 秒 |
| Run actions/checkout | 04:18:10.679–04:18:11.661 | 0.982 s | |
| Run actions/setup-go | 04:18:11.689–04:18:23.007 | 11.319 s | Go toolchain 取得と Go cache 復元 |
| Installing JACK development files | 04:18:23.032–04:18:39.397 | 16.364 s | `apt-get update` + `install libjack-jackd2-dev` |
| Running `go test -v ./...` | 04:18:40.206–04:19:13.417 | 33.211 s | 通常テスト（完全版、`-short` なし） |
| Running `go test -race ./...` | 04:19:13.434–04:19:50.699 | 37.265 s | race テスト（完全版、`-short` なし） |
| Post actions / cleanup | 04:19:50.765–04:19:51.086 | 約 0.3 s | |
| step 間の待ち | — | 約 1.0 s | |

通常テスト step のログは約 352 KB（`-v` 出力を含む）だった。通常テストと race テストの step 合計は **70.48 秒**で、job wall time の約 65% を占める。セットアップ系（checkout + setup-go + apt）は **28.67 秒**（約 26.5%）。

### 計測 workflow の `go test` wall time（`-count=1`）

| 計測 | wall time | exit code | パッケージ数 | テスト数 | 結果 |
| --- | ---: | ---: | ---: | ---: | --- |
| apt install | 5.852 s | 0 | — | — | apt step の参考値（通常ログでは 16.364 秒） |
| `go test -json -count=1 ./...` | 29.776 s | 0 | 46 | 2045 | 2039 pass / 6 skip / 0 fail |
| `go test -race -json -count=1 ./...` | 36.473 s | 0 | 46 | 2045 | 2039 pass / 6 skip / 0 fail |

- 両計測とも non-JSON 行 0、Go の `cached` パッケージ 0。
- 同じ commit でも `test.yml` の step 時間（33.211 s / 37.265 s）と計測 workflow の wall time（29.776 s / 36.473 s）、apt 時間（16.364 s / 5.852 s）には差がある。apt はミラー・パッケージキャッシュの状態、`go test` は setup-go のビルドキャッシュ状態や runner 負荷の影響を受けるため、前後比較は同一 workflow・同一条件の計測値で行う。

### CI の遅いパッケージ・テスト

`go test -json` のパッケージ elapsed 上位（通常／race）:

| パッケージ | CI normal | CI race |
| --- | ---: | ---: |
| `runtime/pluginhost` | 8.319 | 8.432 |
| `runtime/vst3plugin` | 5.687 | 6.759 |
| `runtime/vst2plugin` | 5.620 | 6.033 |
| `cmd/plugwith-vst2` | 5.054 | 2.020 |
| `runtime/jack` | 4.178 | 4.792 |
| `cmd/plugwith-vst3` | 4.126 | 1.854 |
| `network/loopback` | 3.947 | 4.549 |
| `format/clap` | 3.712 | 3.211 |
| `network/agent` | 3.417 | 4.237 |
| `lib/clap` | 3.130 | 3.353 |
| `network/daemon` | 2.655 | 3.888 |
| `format/vst3` | 2.564 | 2.800 |
| `network/pluginhost` | 1.211 | 2.396 |
| `runtime/standalone` | 1.735 | 5.751 |

テスト elapsed 上位（通常／race）:

| テスト | CI normal | CI race |
| --- | ---: | ---: |
| `cmd/plugwith-vst2::TestSharedLibraryExportsVSTPluginMain` | 5.050 | 1.000 |
| `cmd/plugwith-vst3::TestSharedLibraryExportsGetPluginFactory` | 4.110 | 0.840 |
| `network/loopback::TestPoCLoopbackPluginLoadFailureAndCleanup` | 2.560 | 2.410 |
| `network/agent::TestSupervisorHungPluginHostTimeoutsForceKillAndNotify` | 1.870 | 1.810 |
| `network/agent::TestSupervisorInstanceLifecycleStreamRelayAndCleanup` | 1.070 | 0.910 |
| `runtime/vst2plugin::TestVST2WrapperExposesVST3Programs` | 0.950 | 0.790 |
| `runtime/vst2plugin::TestVST2WrapperStateMultipleInstancesAndEditor` | 0.940 | 0.960 |
| `runtime/vst2plugin::TestVST2WrapperForwardsTimeInfoToInnerVST2` | 0.890 | 0.770 |
| `runtime/vst2plugin::TestVST2WrapperTimeInfoFollowsOuterHost` | 0.880 | 0.610 |
| `network/daemon::TestHeartbeatTimeoutAndKeepAlive` | 0.820 | 0.880 |
| `runtime/vst2plugin::TestVST2WrapperKeepsCLAPMainThread` | 0.810 | 0.670 |
| `network/loopback::TestPoCLoopbackAudioRoundTripAndCleanup` | 0.790 | 0.650 |
| `runtime/vst3plugin::TestVST3WrapperReturnsInnerAutomationAsParameterChanges` | 0.780 | — |
| `runtime/vst3plugin::TestVST3WrapperStateMultipleInstancesAndEditor` | 0.760 | 0.720 |
| `runtime/vst3plugin::TestVST3WrapperDeliversControllerGesturesWithoutEditor` | 0.750 | — |
| `runtime/vst3plugin::TestVST3WrapperExposesVST3Programs` | 0.730 | 0.750 |
| `runtime/vst3plugin::TestVST3WrapperKeepsVST3MainThread` | 0.700 | 0.760 |
| `runtime/standalone::TestProbeWithExecutableTimesOutAndKillsProcessGroup` | 0.700 | 0.700 |
| `network/agent::TestSupervisorHungPluginHostTimeoutsForceKillAndNotify/instance_destroy_timeout` | 0.670 | — |
| `network/pluginhost::TestProcessLifecycle` | 0.670 | 0.850 |
| `runtime/standalone::TestProbePluginValidVST2` | — | 1.020 |
| `runtime/standalone::TestRunProbeChildWritesResultToFD3` | — | 1.020 |
| `runtime/standalone::TestProbePluginMissingPluginIsReported` | — | 1.010 |

## ローカルベースライン

| コマンド | wall time | 結果 |
| --- | ---: | --- |
| `CGO_LDFLAGS=-L/lib go test -json ./... -count=1` | 12.676 s | 46 packages / 2045 tests（2039 pass, 6 skip, 0 fail） |
| `CGO_LDFLAGS=-L/lib go test -race -json ./... -count=1` | 13.911 s | 46 packages / 2045 tests（2039 pass, 6 skip, 0 fail） |

`docs/tasks/done/2026-12-27_002_speed-up-tests.md` の参考値（通常 12.571 秒、race 14.505 秒）と同程度で、再計測値として妥当。両コマンドとも non-JSON 行 0、`cached` パッケージ 0。

パッケージ elapsed 上位（通常／race）:

| パッケージ | local normal | local race |
| --- | ---: | ---: |
| `runtime/pluginhost` | 11.052 | 12.063 |
| `runtime/vst3plugin` | 9.123 | 10.146 |
| `runtime/vst2plugin` | 7.377 | 8.460 |
| `runtime/jack` | 6.036 | 7.189 |
| `network/loopback` | 4.882 | 5.914 |
| `network/agent` | 4.136 | 5.174 |
| `lib/clap` | 3.896 | 5.010 |
| `format/vst3` | 3.824 | 4.835 |
| `lib/vst3` | 3.767 | 4.822 |
| `format/clap` | 3.737 | 4.844 |
| `network/daemon` | 2.765 | 4.118 |
| `network/pluginhost` | 2.005 | 2.923 |
| `runtime/standalone` | 1.764 | 5.826 |
| `cmd/plugwith-vst3` | 1.241 | 2.210 |
| `cmd/plugwith-vst2` | 1.228 | 2.185 |

テスト elapsed 上位（通常／race）:

| テスト | local normal | local race |
| --- | ---: | ---: |
| `network/loopback::TestPoCLoopbackPluginLoadFailureAndCleanup` | 3.680 | 3.670 |
| `network/agent::TestSupervisorHungPluginHostTimeoutsForceKillAndNotify` | 1.980 | 2.020 |
| `network/agent::TestSupervisorInstanceLifecycleStreamRelayAndCleanup` | 1.510 | 1.450 |
| `network/pluginhost::TestProcessLifecycle` | 1.410 | 1.290 |
| `runtime/vst2plugin::TestVST2WrapperStateMultipleInstancesAndEditor` | 1.290 | 1.360 |
| `runtime/vst2plugin::TestVST2WrapperTimeInfoFollowsOuterHost` | 1.260 | 1.190 |
| `cmd/plugwith-vst3::TestSharedLibraryExportsGetPluginFactory` | 1.230 | 1.180 |
| `cmd/plugwith-vst2::TestSharedLibraryExportsVSTPluginMain` | 1.220 | 1.150 |
| `runtime/vst3plugin::TestVST3WrapperStateMultipleInstancesAndEditor` | 1.210 | 1.210 |
| `runtime/vst3plugin::TestVST3WrapperKeepsVST3MainThread` | 1.200 | 1.200 |
| `runtime/vst3plugin::TestVST3WrapperExposesVST3Programs` | 1.200 | 1.230 |
| `runtime/vst2plugin::TestVST2WrapperExposesVST3Programs` | 1.170 | 1.190 |
| `runtime/vst3plugin::TestVST3WrapperReturnsInnerAutomationAsParameterChanges` | 1.060 | 1.000 |
| `runtime/vst3plugin::TestVST3WrapperDeliversControllerGesturesWithoutEditor` | 1.030 | 1.050 |
| `runtime/vst3plugin::TestVST3WrapperLoadsVST2Inner` | 1.030 | 0.980 |
| `runtime/vst3plugin::TestVST3WrapperSubstitutesVersionForInnerWithoutVersion` | 1.000 | 0.990 |
| `runtime/vst2plugin::TestVST2WrapperKeepsCLAPMainThread` | 1.000 | 1.000 |
| `runtime/vst2plugin::TestVST2WrapperForwardsTimeInfoToInnerVST2` | 0.920 | 0.920 |
| `runtime/vst2plugin::TestVST2WrapperRejectsStateAfterLoadFailure` | 0.900 | — |
| `network/daemon::TestHeartbeatTimeoutAndKeepAlive` | 0.880 | 0.880 |
| `runtime/standalone::TestProbePluginValidVST2` | — | 1.020 |
| `runtime/standalone::TestRunProbeChildWritesResultToFD3` | — | 1.020 |
| `runtime/standalone::TestProbePluginMissingPluginIsReported` | — | 1.020 |

## ボトルネックの特定

1. **`runtime/pluginhost` のテストごとのネイティブフィクスチャ再コンパイル**
   - CI 通常 8.319 秒 / race 8.432 秒、ローカル通常 11.052 秒 / race 12.063 秒で最大。
   - `buildVST2HostedFixture` は定義を除いて 17 箇所から呼ばれ、毎回 `t.TempDir()` に `lib/vst2/testdata/plugin.c` をコンパイルしている。
   - `buildTracedCLAPFixture` / `buildTracedVST3Fixture` も毎回 `t.TempDir()` へビルドし、`openCLAPGUIFixture` が `buildTracedCLAPFixture` を呼ぶ重複もある。
   - `buses_test.go`、`hosted_state_test.go`、`programs_test.go` の VST3 フィクスチャビルダーも同様にテストごとにビルドしている。

2. **VST2 / VST3 ラッパーの c-shared ビルドとフィクスチャビルドの重複**
   - `runtime/vst3plugin` は CI 通常 5.687 秒 / race 6.759 秒、ローカル通常 9.123 秒 / race 10.146 秒。`wrapper_integration_test.go` のほか、`edits_integration_test.go`、`gesture_service_integration_test.go`、`integration_test.go`、`load_failure_integration_test.go`、`programs_integration_test.go`、`mainthread_integration_test.go` がそれぞれテスト内で `go build -buildmode=c-shared` を実行している。
   - `runtime/vst2plugin` は CI 通常 5.620 秒 / race 6.033 秒、ローカル通常 7.377 秒 / race 8.460 秒。`mainthread_integration_test.go` の `buildVST2Wrapper` が複数テストから呼ばれ、`hosted_test.go` / `integration_test.go` などのネイティブフィクスチャもテストごとにビルドしている。
   - `cmd/plugwith-vst2` / `cmd/plugwith-vst3` は各パッケージ 1 回のビルドだが、CI 通常テストで 5.054 秒 / 4.126 秒かかり、通常テスト全体の上位を占める。race テストでは同じキャッシュが効いて 2.020 秒 / 1.854 秒に下がっている。
   - ラッパー結合テストは比較的長いテスト（0.7–1.3 秒/件）が多数あり、テストごとのビルドが critical path に乗っている。

3. **パッケージ横断のフィクスチャビルド重複**
   - `internal/clapfixture.Build` は常に呼び出し元のディレクトリへコンパイルし、内容・ヘッダ・flags・コンパイラバージョンによる共有キャッシュを持たない。
   - `lib/clap`、`format/clap`、`runtime/pluginhost`、`runtime/vst2plugin`、`runtime/vst3plugin`、`network/*`、`runtime/pwnet-plugin-host` が同じ／類似の CLAP フィクスチャをそれぞれビルドしている。
   - `network/loopback` と `network/agent` の `nativeGainFixture` は呼び出しごとに `fixture.BuildGainCLAP(t.TempDir())` を実行している。`network/loopback` は 3.947/4.549 秒、`network/agent` は 3.417/4.237 秒。
   - `lib/clap` と `format/clap` はフィクスチャ定義も重複している。

4. **固定待ち時間・タイムアウトに依存するテスト**
   - `network/loopback::TestPoCLoopbackPluginLoadFailureAndCleanup` は CI 2.560 秒 / ローカル 3.680 秒で、単一テストとして最長。`loopback_test.go` の `-duration 500ms` やポーリング待ちがある。
   - `network/agent::TestSupervisorHungPluginHostTimeoutsForceKillAndNotify` は CI 1.870 秒 / ローカル 1.980 秒。
   - `network/daemon::TestHeartbeatTimeoutAndKeepAlive` は 0.820–0.880 秒、`runtime/standalone` のタイムアウトテストも通常 0.700 秒、race では 1.0 秒前後かかる。

5. **CI の直列実行とセットアップ時間・ログ量**
   - `test.yml` は通常テスト（33.211 秒）と race テスト（37.265 秒）を 1 job 内で直列実行しており、テスト step だけで 70.48 秒。
   - `apt-get update` + install が 16.364 秒（計測 workflow では 5.852 秒）、`setup-go` が 11.319 秒、checkout が 0.982 秒。job wall time 108.05 秒のうち約 29 秒がセットアップ系で、job 分割時はさらに重複し得る。
   - 通常テストは `-v` 付きで約 352 KB のログを出している。失敗時のデバッグに必要だが、成功時のログ量削減余地がある。

## 数値目標

計測条件を揃えて比較するため、CI は `measure-test.yml`（`uncached=true`）の `go test` wall time と `test.yml` の job wall time、ローカルは `-count=1` の wall time を使う。

| 指標 | ベースライン | SPEED-005 完了時目標 | SPEED-002〜004/006/008 完了時目標（SPEED-011 で確認） |
| --- | ---: | ---: | ---: |
| CI `test.yml` job wall time（通常＋race 直列、要求から cleanup） | 108.05 s | ≤ 70 s | ≤ 45 s |
| CI 計測 workflow 通常 `go test` wall time | 29.776 s（`test.yml` step は 33.211 s） | 検出力を維持し短縮開始 | ≤ 18 s |
| CI 計測 workflow race `go test` wall time | 36.473 s（`test.yml` step は 37.265 s） | 検出力を維持し短縮開始 | ≤ 22 s |
| ローカル通常 `go test` wall time | 12.676 s | — | ≤ 7.0 s |
| ローカル race `go test` wall time | 13.911 s | — | ≤ 8.0 s |
| CI apt install step | 16.364 s（計測 workflow 5.852 s） | 実測のみ記録 | 並列化後も支配的なら SPEED-010 で ≤ 10 s を検討 |

補足:

- SPEED-005 では通常テスト job と race テスト job を並列完全版にし、`-v` を削減する。セットアップ時間が各 job で重複するため、job wall time の目標は保守的に 70 秒とする。
- その後のフィクスチャ／ラッパー共有キャッシュ、固定待ち時間削減で、CI の通常・race `go test` 各 step とローカル wall time を上表まで短縮する。検出力維持のため、すべての目標で `-short` なしの完全版を対象にする。
- 実際の計測値は環境差（Go バージョン、CPU 数、apt ミラー、Go build cache）で変動する。前後比較は同じ環境・同じコマンドで行い、変動幅も併記する。

## 再計測手順

CI:

1. GitHub Actions の `Measuring test baseline` workflow を `uncached=true` で実行する。
2. artifact `plugwith-speed-measurement-<run_id>-<run_attempt>` の `environment.txt`、`*.wall_ms`、`*.exit_code`、`*.json`、`summary.md` を保存する。
3. 通常の `test.yml` job のログから各 step の開始・終了タイムスタンプを取得し、step 時間と job wall time を算出する。

ローカル:

```console
mkdir -p /tmp/speed001-local
start=$(date +%s%N)
CGO_LDFLAGS=-L/lib go test -json ./... -count=1 > /tmp/speed001-local/normal.json 2>&1
rc=$?
end=$(date +%s%N)
echo "normal rc=$rc wall_ms=$(( (end - start) / 1000000 ))"

start=$(date +%s%N)
CGO_LDFLAGS=-L/lib go test -race -json ./... -count=1 > /tmp/speed001-local/race.json 2>&1
rc=$?
end=$(date +%s%N)
echo "race rc=$rc wall_ms=$(( (end - start) / 1000000 ))"
```

JSON の `Action` が `pass` / `fail` / `skip` のイベントから、`Package` ごとの `Elapsed` と `Package::Test` ごとの `Elapsed` を集計する。`output` に `(cached)` が含まれるパッケージがないことも確認する。
