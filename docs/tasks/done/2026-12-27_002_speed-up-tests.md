# plugwith テスト高速化タスク

- 基準リビジョン: `8fb0eee`（2026-12-25 時点）
- 位置づけ: 2026-12-25 のテスト・CI 分析結果を、実施可能な TODO に分解したもの
- 対象: `.github/workflows/test.yml`、各パッケージの `*_test.go`、`internal/clapfixture` などのテスト補助コード
- ステータス: SPEED-001, SPEED-002, SPEED-003, SPEED-004, SPEED-005, SPEED-008, SPEED-009 完了（2026-12-25）、他タスク未着手

## 前提

- 高速化の第一目的は、テストの検出力を落とさずに CI とローカルの待ち時間を減らすこととする。
- 現在の CI は `.github/workflows/test.yml` の 1 job 内で `go test -v ./...` と `go test -race ./...` を直列実行している。
- テストは各所で C / C++ のネイティブフィクスチャと VST2 / VST3 の c-shared ラッパーを `go build -buildmode=c-shared` でビルドしている。
- 以下の数値は 2026-12-25 にこの作業環境で実測した参考値であり、GitHub Actions 上の実測値ではない。CI の実測と目標値の設定は `SPEED-001` で行う。
- `-short` はネイティブフィクスチャと c-shared ビルドを省略するため、`-short` だけを必須ゲートにすると結合テストの検出力が落ちる。完全版を別の必須経路で必ず実行する。

## 現状の基準値（ローカル参考値）

| コマンド | 実測時間 |
| --- | --- |
| `CGO_LDFLAGS=-L/lib go test ./... -count=1` | 12.571 秒 |
| `CGO_LDFLAGS=-L/lib go test -short ./... -count=1` | 4.224 秒 |
| `CGO_LDFLAGS=-L/lib go test -race ./... -count=1` | 14.505 秒 |
| `CGO_LDFLAGS=-L/lib go test -race -short ./... -count=1` | 5.961 秒 |

パッケージ別の主な時間（通常テスト）:

| パッケージ | 時間 |
| --- | --- |
| `runtime/pluginhost` | 10.96 秒 |
| `runtime/vst3plugin` | 9.06 秒 |
| `runtime/vst2plugin` | 7.44 秒 |
| `runtime/jack` | 5.97 秒 |
| `network/loopback` | 4.91 秒 |

## タスク一覧

| ID | 優先度 | 依存 | 内容 |
| --- | --- | --- | --- |
| SPEED-001 | P0 | なし | CI とローカルのベースライン計測・ボトルネックの記録 |
| SPEED-002 | P0 | SPEED-001 | `runtime/pluginhost` のネイティブフィクスチャ再利用 |
| SPEED-003 | P0 | SPEED-001 | VST2 / VST3 ラッパー c-shared ビルドの再利用 |
| SPEED-004 | P1 | SPEED-002, SPEED-003 | パッケージ横断のテストフィクスチャ共有キャッシュ |
| SPEED-005 | P0 | SPEED-001 | CI の通常テストと race テストの並列 job 化・`-v` 削減 |
| SPEED-006 | P1 | SPEED-004, SPEED-005 | CI でのフィクスチャ／ラッパー成果物のキャッシュまたは artifact 共有 |
| SPEED-007 | P2 | SPEED-001〜SPEED-006 | 必要に応じた PR 用 `-short` ゲートと完全版ゲートの分離 |
| SPEED-008 | P2 | SPEED-001 | ネットワーク系テストの固定待ち時間・重複フィクスチャビルドの削減 |
| SPEED-009 | P2 | SPEED-002 | 安全な範囲での `t.Parallel()` 導入 |
| SPEED-010 | P2 | SPEED-005 | CI セットアップ時間（apt 等）の削減（支配的な場合のみ） |
| SPEED-011 | P0 | 全タスク | 検証、前後比較、ドキュメント記録 |

## TODO

### SPEED-001: CI とローカルのベースライン計測・ボトルネックの記録

- [x] **状態**: 完了（2026-12-25）
- [x] **目的**: 改善前の CI 実測値を取得し、短縮効果を比較できる基準と目標を固定する。
- [x] **作業**:
  - [x] GitHub Actions の `test` job で、各 step（checkout、setup-go、apt、通常テスト、race テスト）の所要時間を記録する。
  - [x] ローカルで `go test -json ./... -count=1` と `go test -race -json ./... -count=1` を実行し、パッケージ別・テスト別の elapsed を集計する。
  - [x] CI 上でも `-json` 出力を保存して、遅いパッケージと遅いテストを特定する。
  - [x] 数値目標（例: CI wall time、通常／race 各 job の時間）を CI 実測後に設定する。
  - [x] 結果を `docs/logs/` に記録する。
- [x] **完了条件**:
  - [x] CI とローカルのベースライン値が文書化され、改善前後で同じ条件の比較ができる。
  - [x] 上位ボトルネック（パッケージ、テスト、ビルド、apt などのセットアップ）が特定されている。

記録: `docs/logs/2026-12-25_001_speed-001-test-baseline.md`

### SPEED-002: `runtime/pluginhost` のネイティブフィクスチャ再利用

- [x] **状態**: 完了（2026-12-25）
- [x] **目的**: 同一の VST2 / VST3 / CLAP フィクスチャをテストごとに再コンパイルしている無駄をなくす。
- [x] **対象**:
  - [x] `runtime/pluginhost/vst2_test.go:25` の `buildVST2HostedFixture`（呼び出し 17 箇所）
  - [x] `runtime/pluginhost/mainthread_native_test.go:14,45` の `buildTracedCLAPFixture` / `buildTracedVST3Fixture`
  - [x] `runtime/pluginhost/clap_gui_test.go:21` の `openCLAPGUIFixture`（15 箇所）
  - [x] `runtime/pluginhost/buses_test.go`、`hosted_state_test.go`、`programs_test.go` などのフィクスチャビルダー
- [x] **作業**:
  - [x] `TestMain` またはパッケージスコープの `sync.Once` で、同一ソース・同一 flags のフィクスチャを 1 回だけビルドする。
  - [x] 共有フィクスチャは読み取り専用として扱い、テストが sidecar や設定ファイルを書く場合はテストごとの一時ディレクトリへコピーする。
  - [x] `openCLAPGUIFixture` が内部で `buildTracedCLAPFixture` を呼ぶ重複も、共有キャッシュ経由に統一する。
  - [x] `TestMain` 内の複数フィクスチャのコンパイルを、必要なら goroutine で並列化する。
  - [x] `go test ./runtime/pluginhost -count=1` と `-race -count=1` で全テストが通ることを確認する。
- [x] **完了条件**:
  - [x] 同一フィクスチャのコンパイルがパッケージ実行ごとに 1 回になる。
  - [x] テスト結果・検出力が変わらず、`runtime/pluginhost` の実行時間が短縮される。

記録: `docs/logs/2026-12-25_002_speed-002-pluginhost-fixtures.md`

### SPEED-003: VST2 / VST3 ラッパー c-shared ビルドの再利用

- [x] **状態**: 完了（2026-12-25）
- [x] **目的**: ラッパー結合テストごとに `go build -buildmode=c-shared` を実行しているコストを削減する。
- [x] **対象**:
  - [x] `runtime/vst2plugin/mainthread_integration_test.go:87` の `buildVST2Wrapper`（複数テストから呼ばれる）
  - [x] `runtime/vst3plugin/wrapper_integration_test.go:12` および各 integration テスト内の `go build -buildmode=c-shared`
  - [x] `cmd/plugwith-vst2/main_test.go`、`cmd/plugwith-vst3/main_test.go`（現状は各パッケージ 1 回ずつ）
- [x] **作業**:
  - [x] テストパッケージの `TestMain` / `sync.Once` で、ラッパー `.so` を 1 回だけビルドし、テスト間で共有する。
  - [x] テストが `.conf` sidecar を書く場合は共有 `.so` の隣ではなく、テスト専用ディレクトリへコピーした `.so` に書く。
  - [x] 環境変数で事前ビルド済み `.so` のパスを受け取れるようにする（`SPEED-006` の CI artifact 共有と接続する）。
  - [x] 現在の race テストではテスト内 `go build` に `-race` を渡していないことを確認し、共有しても race 検出の意味が変わらないことを確認する。必要なら race 用ラッパーを別にビルドするかを決める。
  - [x] `runtime/vst2plugin` / `runtime/vst3plugin` の通常テストと `-race` テストが通ることを確認する。
- [x] **完了条件**:
  - [x] 各テストパッケージで c-shared ラッパーのビルドが 1 回になり、パッケージ実行時間が短縮される。
  - [x] sidecar・環境変数・複数インスタンスの分離が維持されている。

記録: `docs/logs/2026-12-25_003_speed-003-wrapper-builds.md`

### SPEED-004: パッケージ横断のテストフィクスチャ共有キャッシュ

- [x] **状態**: 完了（2026-12-25）
- [x] **目的**: 複数パッケージで重複している C / C++ フィクスチャのビルドを、ローカルと CI の両方で再利用する。
- [x] **対象**:
  - [x] `lib/clap/fixture_test.go` と `format/clap/fixture_test.go` の類似フィクスチャ群
  - [x] `format/vst3/fixture_test.go`、`lib/vst3/fixture_test.go`
  - [x] `lib/vst2/fixture_test.go`、`lib/vst3/fixture_test.go`（CLAP 以外も含む）
  - [x] `runtime/jack`、`runtime/standalone`、`network/loopback`、`network/agent`、`network/pluginhost`、`runtime/pwnet-plugin-host` のフィクスチャビルダー
  - [x] `internal/clapfixture` などの共通ヘルパー
- [x] **作業**:
  - [x] `internal/clapfixture` または新設のテスト用ヘルパーに、フィクスチャを共有ディレクトリへビルドする仕組みを追加する。
  - [x] キャッシュキーに、ソースファイル内容、同梱ヘッダ内容、コンパイル flags、コンパイラパスとバージョンを入れる。
  - [x] 複数プロセス／パッケージが同時にビルドしても壊れないよう、一時ファイル + rename やロックで原子的に配置する。
  - [x] 環境変数（例: `PLUGWITH_TEST_FIXTURE_DIR`）でキャッシュディレクトリを指定できるようにし、未指定時は一時ディレクトリへフォールバックする。
  - [x] `lib/clap` と `format/clap` の重複したフィクスチャ定義を共通化できる範囲で整理する。
  - [x] キャッシュが古い ABI や古いコンパイラ設定を使わないことをテストまたは検証手順で確認する。
  - [x] `go test ./... -count=1` と `go test -race ./... -count=1` で、キャッシュヒット時も全テストが通ることを確認する。
- [x] **完了条件**:
  - [x] 同一フィクスチャが異なるパッケージ・通常テスト／race テスト間で再利用される。
  - [x] キャッシュヒット時にビルド時間が減り、キャッシュミス時は従来どおりビルドして成功する。
  - [x] テストの期待値・スキップ条件・エラー条件が変わっていない。

記録: `docs/logs/2026-12-25_004_speed-004-shared-fixture-cache.md`

### SPEED-005: CI の通常テストと race テストの並列 job 化・`-v` 削減

- [x] **状態**: 完了（2026-12-25）
- [x] **目的**: CI の直列実行を解消し、通常テストと race テストの wall time を最大値にする。
- [x] **対象**: `.github/workflows/test.yml`
- [x] **作業**:
  - [x] 通常テスト job と race テスト job を分け、並列に実行する。両 job とも完全版（`-short` なし）を実行する。
  - [x] `go test -v ./...` の `-v` を外す。失敗時の詳細は標準のまま表示し、必要なら `-json` をログファイルへ保存して失敗時だけ表示する。
  - [x] `actions/setup-go` の `cache: true` は維持し、テスト結果キャッシュを妨げる `-count=1` を CI に追加しない。
  - [x] 両 job の `timeout-minutes`、permissions、concurrency 設定を適切に保つ。
  - [x] 失敗時に通常テストと race テストのどちらの失敗かが分かる job 名・step 名にする。
  - [x] 変更前後で CI の wall time と job 別時間を比較する。
- [x] **完了条件**:
  - [x] 通常テストと race テストが並列に実行され、CI 全体の wall time が直列時の合計より短くなる。
  - [x] テスト検出力（実行されるテスト集合）が変わっていない。
  - [x] CI ログが過剰に大きくなっていない。

記録: `docs/logs/2026-12-25_005_speed-005-ci-parallel-jobs.md`

### SPEED-006: CI でのフィクスチャ／ラッパー成果物のキャッシュまたは artifact 共有

- [ ] **状態**: 未着手
- [ ] **目的**: CI の複数 job・複数 run 間で、ネイティブフィクスチャと c-shared ラッパーのビルドを再利用する。
- [ ] **前提**: `SPEED-004` のキャッシュ基盤と `SPEED-005` の job 分割が完了していること。
- [ ] **作業**:
  - [ ] フィクスチャ用キャッシュを `actions/cache` で保存する。キーにはフィクスチャソース、同梱ヘッダ、コンパイル flags、コンパイラ種別を含める。
  - [ ] キャッシュミス時にその場でビルドするフォールバックを維持する。
  - [ ] 可能なら prepare job で VST2 / VST3 の c-shared ラッパーを 1 回だけビルドし、artifact として通常テスト job と race テスト job へ渡す。
  - [ ] artifact を使わない通常のローカル実行・手動テストでも、テストヘルパーが従来どおり自己ビルドできることを確認する。
  - [ ] キャッシュ・artifact が現在のコミットのソースと一致することを保証する（キー設計、または prepare job で常にビルド）。
  - [ ] CI のキャッシュヒット時・ミス時の両方でテストが成功することを確認する。
- [ ] **完了条件**:
  - [ ] 同一 run 内の通常／race job でフィクスチャとラッパーのビルドが重複しない。
  - [ ] フィクスチャキャッシュがソース・ヘッダ・flags 変更時に安全に無効化される。
  - [ ] キャッシュや artifact がなくてもテストが失敗せず、自己ビルドへフォールバックする。

### SPEED-007: 必要に応じた PR 用 `-short` ゲートと完全版ゲートの分離

- [ ] **状態**: 未着手
- [ ] **前提**: `SPEED-001`〜`SPEED-006` の効果を計測し、PR のフィードバックがまだ遅い場合に実施を判断する。
- [ ] **目的**: PR では短時間のテストで早期フィードバックを返しつつ、ネイティブ結合テストを含む完全版を別経路で必ず実行する。
- [ ] **作業**:
  - [ ] PR 用に `go test -short ./...` と `go test -race -short ./...` の高速ゲートを追加する案を評価する。
  - [ ] 完全版（`go test ./...` と `go test -race ./...`）を main、merge queue、nightly のいずれか必須経路で実行する設定にする。
  - [ ] `-short` で省略されるテストの範囲（c-shared ラッパー、ネイティブ VST2 / VST3 / CLAP、loopback 結合など）を文書化する。
  - [ ] ブランチ保護・必須チェックの運用と矛盾しないか確認する。
- [ ] **完了条件**:
  - [ ] 採用する場合、PR の待ち時間が短縮され、かつ完全版がマージ前に必ず実行される。
  - [ ] 採用しない場合も、その判断理由と実測値を記録する。

### SPEED-008: ネットワーク系テストの固定待ち時間・重複フィクスチャビルドの削減

- [x] **状態**: 完了（2026-12-25）
- [x] **目的**: 固定 duration・ポーリング・タイムアウトに依存するテスト時間を短縮し、フィクスチャの重複ビルドもなくす。
- [x] **対象**:
  - [x] `network/loopback/loopback_test.go` の `-duration 500ms` とポーリング待ち
  - [x] `network/loopback/failure_test.go` の異常系タイムアウトテスト
  - [x] `network/agent/supervisor_pluginhost_test.go` のハングタイムアウトテスト
  - [x] `network/daemon` の heartbeat / timeout テスト
  - [x] `network/loopback` と `network/agent` の `nativeGainFixture`（呼び出しごとに `BuildGainCLAP` している箇所）
- [x] **作業**:
  - [x] `network/loopback` の `-duration` をテストから短く設定できるようにし、待機は可能な限りイベントや完了通知ベースにする。
  - [x] `network/agent` / `network/daemon` のハング・heartbeat・timeout 値をテスト用に注入可能にする。実装変更が大きい場合は、タイムアウト値を短縮できる設定境界を優先する。
  - [x] `network/loopback` / `network/agent` で同一の gain フィクスチャを `sync.Once` などで 1 回だけビルドし共有する。
  - [x] 待ち時間短縮後も、異常系テストがタイミング依存で flaky にならないことを複数回実行で確認する。
  - [x] `-race -count=3` などでネットワーク系パッケージの安定性を確認する。
- [x] **完了条件**:
  - [x] 固定待ち時間に依存しない、または注入可能な短い待ち時間でテストが通る。
  - [x] 重複フィクスチャビルドがなくなり、`network/loopback` / `network/agent` の実行時間が短縮される。
  - [x] 複数回実行しても失敗や flaky が発生しない。

記録: `docs/logs/2026-12-25_007_speed-008-network-test-speed.md`

### SPEED-009: 安全な範囲での `t.Parallel()` 導入

- [x] **状態**: 完了（2026-12-25）
- [x] **目的**: パッケージ内で直列実行されている独立テストを並列化し、特に重いパッケージの critical path を短縮する。
- [x] **対象**: `runtime/pluginhost` をはじめとするテスト数の多いパッケージ
- [x] **作業**:
  - [x] `t.Setenv`、グローバルな環境変数、`runtime.LockOSThread`、共有 `.so` の sidecar 書き換えを使うテストを並列化対象から除外する。
  - [x] 読み取り専用の共有フィクスチャを使い、独立した一時ディレクトリで動く純粋なユニットテストから `t.Parallel()` を追加する。
  - [x] 並列化後に対象パッケージを `-race -count=3` で実行し、データ競合やテスト間干渉がないことを確認する。
  - [x] パッケージ単体の実行時間と `go test ./...` 全体の wall time を比較する。
- [x] **完了条件**:
  - [x] 並列化対象のテストが `-race` を含めて安定して通る。
  - [x] パッケージまたは全体の実行時間が短縮され、テスト間の状態共有による flaky が発生しない。

記録: `docs/logs/2026-12-25_006_speed-009-parallel-tests.md`

### SPEED-010: CI セットアップ時間（apt 等）の削減（支配的な場合のみ）

- [ ] **状態**: 未着手
- [ ] **前提**: `SPEED-001` の計測で、apt の `apt-get update` / install や runner 起動が CI wall time の主要因になっている場合に実施する。
- [ ] **目的**: テスト本体以外のセットアップ時間を削減する。
- [ ] **作業**:
  - [ ] apt パッケージのキャッシュアクション、または JACK 開発ファイルを導入済みの共通コンテナイメージの利用を検討する。
  - [ ] job 分割で apt 実行が重複する場合は、job ごとの apt 時間を計測してからキャッシュ／イメージ化の費用対効果を判断する。
  - [ ] 追加する action は既存の workflow lint（actionlint / ghalint / ghasec / zizmor）の要件を満たす形で固定する。
- [ ] **完了条件**:
  - [ ] セットアップ時間が計測上短縮され、テスト実行時間の改善と混同せずに前後比較されている。
  - [ ] workflow lint が通る。

### SPEED-011: 検証、前後比較、ドキュメント記録

- [ ] **状態**: 未着手
- [ ] **目的**: すべての改善を通じてテスト検出力を維持し、結果を再現可能な形で残す。
- [ ] **作業**:
  - [ ] 次のコマンドを実行し、すべて成功することを確認する。
    - [ ] `CGO_LDFLAGS=-L/lib go test ./... -count=1`
    - [ ] `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`
    - [ ] `CGO_LDFLAGS=-L/lib go test -race ./... -count=1`
    - [ ] `CGO_LDFLAGS=-L/lib go test -race ./... -short -count=1`
    - [ ] `CGO_LDFLAGS=-L/lib go vet ./...`
    - [ ] `gofmt -l` で差分がないこと
  - [ ] 変更の影響が大きいパッケージ（`runtime/pluginhost`、`runtime/vst2plugin`、`runtime/vst3plugin`、`runtime/jack`、`network/loopback`）を `-race -count=3` で追加確認する。
  - [ ] `SPEED-001` と同じ条件で CI とローカルの時間を再計測し、改善前後を表にまとめる。
  - [ ] 得られた知見と残課題を `docs/logs/` に記録し、必要なら `docs/tasks/done/2026-12-27_001_current-tasks.md` の該当項目を更新する。
- [ ] **完了条件**:
  - [ ] 通常・short・race・race-short の全テスト、vet、gofmt 確認が通る。
  - [ ] 改善前後の実測値と、採用・不採用にした案の理由が記録されている。
  - [ ] テストのスキップ条件・対象範囲が改善前より減っていない。

## 実施順序の目安

1. `SPEED-001` でベースラインとCIの実測を固定する。
2. `SPEED-005` で CI の直列実行と冗長ログを解消する。
3. `SPEED-002` と `SPEED-003` でテストごとの重複ビルドをなくす。
4. `SPEED-004` でパッケージ横断キャッシュを作り、`SPEED-006` で CI の job 間共有へ広げる。
5. `SPEED-008`、`SPEED-009`、`SPEED-010` を実測結果に応じて実施する。
6. 必要なら `SPEED-007` の段階的ゲートを運用判断で導入する。
7. `SPEED-011` で完全検証と記録を行う。
