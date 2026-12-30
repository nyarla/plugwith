# PWN-204 パラメータ操作の異常系・3 形式検証

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-204
- スコープ: `runtime/pwnet-plugin-host`、`network/agent` の結合テスト、`lib/clap/testdata`、`lib/vst3/testdata`、関連テストのフレーク修正、`docs/`
- テスト担当: Caster（subagent）

## 目的

PWN-201〜PWN-203 で実装したパラメータ API・変更通知について、
VST2 の index ベース ID、VST3 / CLAP の安定 ID、VST3 の program change
パラメータなどの能力差をテストで固定し、有限値・範囲外・読み取り専用・
未知 ID・セレクタ不正・既定値と現在値・表示値・同時 set/get・再接続後の
再取得・rescan / restart 後の古い ID 拒否・処理中パラメータ設定と
`-race` を 3 形式で検証した。必要になったフィクスチャの再スキャン用
テストフックを追加し、検証中に見つかった既存の CLAP thread-check テストの
OS スレッド跨ぎフレークも修正した。

## 変更内容

### フィクスチャ

- `lib/clap/testdata/gain.c`
  - `PWCLAP_PARAM_DROP_AFTER_PROCESS` が設定されている場合、最初の処理
    ブロックで末尾パラメータを隠して `clap_host_params.rescan`
    （`CLAP_PARAM_RESCAN_ALL`）を要求するようにした。既定の 10 パラメータ
    構成は変更しない。
- `lib/vst3/testdata/gain.cpp`
  - `PW_VST3_FIXTURE_DROP_LAST_ON_TRIGGER` が設定されている場合、Trigger
    （ID 2）を 0.5 以上へ設定したときに末尾パラメータを隠して
    `restartComponent` を要求するようにした。
  - `PW_VST3_FIXTURE_PARAM_COUNT` でパラメータ数を上書きできるようにし、
    パラメータ取得・設定・列挙の境界を実行時の件数へ合わせた。`ParamID` は
    符号なしのため `static_cast<ParamID>` で比較し、`-Wall -Wextra` の
    新規警告を出さないようにした。
  - 既定ビルドの 4 / 5 パラメータ構成は変更しない。

### プラグインホストテスト

- `runtime/pwnet-plugin-host/pwn204_test.go` を追加した:
  - `TestPWN204ParameterCapabilitiesAndErrorsAllFormats`: VST2 の
    `index:<n>`、VST3 / CLAP の `id:<n>`、3 形式の一覧・index / ID 指定・
    表示値・既定値と現在値の区別、同じ値の設定、境界値、NaN / Inf / 範囲外・
    読み取り専用・未知 ID・命名空間違い・構文不正・セレクタ不一致・負 index の
    エラーコードと空でないメッセージを検証した。
  - `TestPWN204VST3ProgramChangeCapability`: `gain-programchange` の 5 番目の
    パラメータ（`id:4`、`Program`、stepCount 1、既定表示 `Init`）を一覧・取得・
    設定（`Loud` / `Init`）で検証し、通常の VST3 `gain` には program change
    パラメータがないことを固定した。
  - `TestPWN204ParameterRescanRejectsStaleIDs`: CLAP の処理後 rescan で
    `id:10` が消えること、VST3 の Trigger による restart で `id:3` が消えること、
    それぞれ一覧再取得後に古い ID の get / set が `parameter_not_found` になる
    ことを実フィクスチャで検証した。
  - `TestPWN204ParameterSetDuringProcessingAllFormats`: 音声処理と並行して
    set / get / list を繰り返し、各ブロックの出力が旧値または新値のいずれかの
    一様なゲインであり続けること、最終設定後の出力が設定値と一致することを
    3 形式で検証した。

### 制御プレーン結合テスト

- `network/agent/pwn204_integration_test.go` を追加した:
  - `TestPWN204ControlPlaneParameterErrorsAndReconnectAllFormats`: 実デーモン・
    実エージェント・実プラグインホスト・`ctl.Client` を通した VST2 / VST3 /
    CLAP 3 形式の一覧・取得・設定・表示値・既定値保持、NaN / Inf / 範囲外・
    読み取り専用・未知 ID・命名空間違い・構文不正・セレクタ不一致の区別可能な
    エラーコードとメッセージ、`-race` を含む並行 set/get/list、セッション終了後の
    新しい `ctl` クライアントでの再接続と新しいセッション・インスタンスでの
    既定値再取得を検証した。
  - `TestPWN204ControlPlaneProgramChangeAndRescan`: VST3 `gain-programchange` の
    program change パラメータ操作、VST3 の restart 後の一覧再取得と `id:3` の
    `parameter_not_found`、CLAP の activate 時 rescan で `id:11` が追加され
    `id:12` が存在しないことを制御プレーン経由で検証した。

### 既存テストのフレーク修正

- `lib/clap/instance_test.go` と `format/clap/instance_test.go` の
  `TestEnterAudioThread` に `runtime.LockOSThread()` /
  `defer runtime.UnlockOSThread()` を追加した。`EnterAudioThread` と
  `Process` / `ProcessFloat` が別々の OS スレッドへ移動して CLAP の
  thread-check TLS を観測できない断続失敗を防ぐ。

### ドキュメント

- `docs/tasks/plugin-with-network.md` の PWN-204 を完了に更新し、冒頭ステータスを
  PWN-204 まで完了へ変更した。
- `docs/network/features.md` のパラメータ実装状況を 2.3 の実装済み一覧へ移し、
  PWN-204 の検証内容を追記した。
- `docs/network/spec.md` のフィクスチャ節へ PWN-204 の再スキャン検証用
  環境変数フックを追記した。

## Caster によるテスト

### 1 回目: 不合格

- `network/agent/pwn204_integration_test.go:182` で宣言した `session` が未使用の
  ため、`network/agent` のテストがコンパイルエラーになった。`runtime/pwnet-plugin-host`
  側の PWN-204 テストとフィクスチャは成功し、他 7 パッケージも成功したが、
  必須の `network/agent` と全体テスト・`go vet` がビルド失敗で未完了となった。
- 初回の `go test ./... -count=1` で既存の `lib/clap` `TestEnterAudioThread` が
  1 回失敗した（再実行では再現せず）。

### 修正

- `network/agent/pwn204_integration_test.go` で `CreateSession` の結果の
  `session.SessionID` を検証し、未使用変数を解消した。

### 2 回目: 不合格（必須テスト成功、追加確認で既存フレークと新規警告）

- 必須の再実行テスト、`-race`、8 パッケージ、`-short`、全体テスト、
  `go vet`、`gofmt`、`git diff --check` はすべて成功し、未使用変数の指摘は
  再発しなかった。
- 追加の `go test ./lib/clap -count=10` で `TestEnterAudioThread` が断続失敗
  （`flags = 0x7b`）を再現した。
- `lib/vst3/testdata/gain.cpp` の `ParamID` と `int32` の比較で、
  `-Wall -Wextra` 時のみ `-Wsign-compare` 警告が新規発生していることを確認した。

### 修正（再テスト前）

- `lib/vst3/testdata/gain.cpp` の境界比較を `static_cast<ParamID>` に揃え、
  新規の符号比較警告を解消した。
- `lib/clap/instance_test.go` と `format/clap/instance_test.go` の
  `TestEnterAudioThread` に `runtime.LockOSThread` を追加し、OS スレッド固定を
  保証した。

### 3 回目: 合格

- `CGO_LDFLAGS=-L/lib go test ./network/agent -run 'TestPWN204' -count=1 -v`: 成功
- `CGO_LDFLAGS=-L/lib go test -race ./runtime/pwnet-plugin-host ./network/agent -run 'TestPWN204|TestPluginInstanceParamConcurrentWithProcess' -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./runtime/pluginhost ./runtime/pwnet-plugin-host ./network/agent ./network/daemon ./network/ctl ./network/proto ./network/pluginhost ./network/loopback -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./lib/clap ./format/clap -count=10`: 成功（追加 5 回も成功し、フレーク再発なし）
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功
- `gofmt -l .` 出力なし、`git diff --check` 成功
- CLAP フィクスチャは `-Wall -Wextra -Werror` で警告なしにビルド成功。
  VST3 フィクスチャの `-Wall -Wextra` 警告は HEAD 由来の `-Wclass-memaccess`
  のみで、差分由来の警告なし。
- 必須修正点なし。判定: 合格。

## 変更ファイル

- `lib/clap/testdata/gain.c`
- `lib/vst3/testdata/gain.cpp`
- `lib/clap/instance_test.go`
- `format/clap/instance_test.go`
- `runtime/pwnet-plugin-host/pwn204_test.go`
- `network/agent/pwn204_integration_test.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/features.md`
- `docs/network/spec.md`
- `docs/logs/2026-12-28_013_pwn-204-parameter-errors-three-format.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
test(network): complete PWN-204 parameter error and three-format verification

- add CLAP rescan-after-process and VST3 restart parameter-hide fixture modes
- add plugin-host tests for IDs, errors, program change, stale IDs, and concurrent audio/parameter safety
- add control-plane integration tests for three formats, errors, concurrency, reconnect, and rescan
- keep CLAP thread-check tests on a locked OS thread to remove the TestEnterAudioThread flake
- update task status, fixture spec, feature status, and record Caster test results
```
