# PWN-105 3 形式のテストフィクスチャ整備

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-105
- スコープ: `lib/clap/testdata`、`lib/vst3/testdata`、`lib/vst2/testdata`、`internal/*fixture`、`runtime/pluginhost` のテストと `docs/`
- テスト担当: Caster（subagent）

## 目的

任意プラグイン検証に必要な非対称チャネル、パラメータ属性・処理中の
output parameter change、MIDI パススルー（ノート・CC・SysEx）と MIDI 専用
モードを VST2 / VST3 / CLAP の既存フィクスチャへコンパイル時モードとして追加し、
共通ビルダーから名前付きバリアントとして再利用できるようにした。既存の
`network/fixture` の `ramp-pair-v1` ゴールデンと `-short` の扱いは維持した。

## 変更内容

### CLAP フィクスチャ

- `lib/clap/testdata/gain.c` に `PWCLAP_AUDIO_IN_CHANNELS` /
  `PWCLAP_AUDIO_OUT_CHANNELS`（既定 2/2）と `PWCLAP_PARAM_STEP` を追加した。
  - 0 チャネルの方向はポートを公開せず、0 in / N out では出力を既知の定数
    `0.25 * gain` として生成し、入力より出力が多い場合は余りのチャンネルを
    無音、入力より出力が少ない場合は先頭チャンネルのみを使う。
  - `PWCLAP_PARAM_STEP=1` は処理ごとに Mode パラメータを 0 → 1 → 2 → 0 と
    進め、output parameter change を発生させる。
- `internal/clapfixture` に `gain-asym-1in-2out`、`gain-asym-2in-1out`、
  `gain-asym-0in-2out`、`gain-asym-2in-0out`、`gain-param-step` と、
  `gain-noaudio` の明示別名 `gain-midi-only` を追加した。`BuildVariant` と
  `Names` も追加した。

### VST3 フィクスチャ

- `lib/vst3/testdata/gain.cpp` に `PW_VST3_FIXTURE_AUDIO_IN` /
  `PW_VST3_FIXTURE_AUDIO_OUT`（既定 2/2）、`PW_VST3_FIXTURE_PARAM_STEP`、
  `PW_VST3_FIXTURE_MIDI_CC` を追加した。
  - 非対称チャネルは directions ごとのバス数・チャネル数へ反映し、0 in / N out
    は `0.25 * gain` のジェネレータ、N in / 1 out は先頭入力チャンネルを使用、
    余りの出力チャンネルは無音とした。既存の `PW_VST3_FIXTURE_IO_CHANNELS`
    環境変数による上書きも維持した。
  - `PW_VST3_FIXTURE_PARAM_STEP=1` は処理ごとに Gain を 0.75 → 0.25 → 0.75 と
    変化させ、output parameter change を出力する。
  - `PW_VST3_FIXTURE_MIDI_CC=1` は Controller に `IMidiMapping` を公開し、
    channel 0 の CC 7（ボリューム）をパラメータ ID 1 へ割り当て、Component が
    入力パラメータ変更を同じ値の CC 7 出力イベントへ変換する。
  - 音声 0 in / 0 out でもイベントバスを残せるため、MIDI 専用モードとして
    利用できる。
- `internal/vst3fixture` に `gain-asym-1in-2out`、`gain-asym-2in-1out`、
  `gain-asym-0in-2out`、`gain-asym-2in-0out`、`gain-param-step`、
  `gain-midi-only`、`gain-midi-cc` を追加した。

### VST2 フィクスチャ

- `lib/vst2/testdata/plugin.c` に `PW_VST2_FIXTURE_INPUTS` /
  `PW_VST2_FIXTURE_OUTPUTS`（既定 2/2）、`PW_VST2_FIXTURE_PARAM_STEP`、
  `PW_VST2_FIXTURE_MIDI_ECHO`（ソース単体の既定は 0）を追加した。
  - 非対称チャネルと 0 in / N out のジェネレータ、余りチャンネルの無音化を
    float32 / float64 の両経路へ実装した。
  - `PW_VST2_FIXTURE_PARAM_STEP=1` は Mode パラメータを 0/1 にトグルし、
    `audioMasterAutomate` で通知する。
  - `PW_VST2_FIXTURE_MIDI_ECHO=1` は `effProcessEvents` で受けた MIDI / SysEx を
    `audioMasterProcessEvents` で同じフレーム位置のまま返す。イベント記録領域は
    16 イベント・SysEx 512 バイトまで保持するよう拡張した。
- `internal/vst2fixture` に `BuildVariant` / `Names` と共有バリアント
  `plugin-asym-1in-2out`、`plugin-asym-2in-1out`、`plugin-asym-0in-2out`、
  `plugin-asym-2in-0out`、`plugin-param-step`、`plugin-midi-only` を追加した。
  共有バリアントはすべて MIDI エコーを有効にし、ソース単体のデフォルト
  ビルドは従来どおり記録のみとした。

### テストとドキュメント

- `runtime/pluginhost/pwn105_test.go` を追加し、3 形式の実フィクスチャを
  `Hosted` 経由で検証した:
  - 非対称 4 構成（1 in / 2 out、2 in / 1 out、0 in / 2 out、2 in / 0 out）の
    メタデータと float32 / float64 処理結果。
  - パラメータの ID・index・正規化値・表示値・読み取り専用・ステップ数と、
    CLAP / VST3 / VST2 の処理中 output parameter change。
  - ノート・CC・SysEx のパススルー、VST3 の `gain-midi-cc` による CC 7 往復、
    3 形式の MIDI 専用モード（0 in / 0 out、MIDI 入出力あり）。
- `docs/tasks/plugin-with-network.md` の PWN-105 を完了に更新し、
  `docs/network/spec.md` にフィクスチャのバリアント一覧と動作規則を追記した。
- 既存の `network/fixture/testdata/gain_golden.json` は変更していない。

## Caster によるテスト

### 1 回目: 不合格

- `CGO_LDFLAGS=-L/lib go test ./runtime/pluginhost -run TestPWN105 -count=1 -v`
  がコンパイルエラー: `runtime/pluginhost/pwn105_test.go:120` で
  `pwn105Channels` の引数 `float32` に `math.NaN()`（`float64`）を渡していた。
- このため `go test ./...`、`-short`、`go vet ./...` も同テストのビルド失敗で
  停止した。フィクスチャ本体と他パッケージのテストは成功しており、Caster が
  `/tmp` の複製で 1 行修正版を検証して 21 サブテスト・`-race`・`-short` が
  成功することを確認した。
- 非ブロッカー指摘:
  - VST2 ソースの `PW_VST2_FIXTURE_MIDI_ECHO` 既定が 1 になり、仕様の
    「デフォルトビルドを変更しない」と不一致。
  - `gain-midi-only` が `gain-noaudio` と同一ビルドの別名で二重コンパイルされる。
  - `ProcessDouble` 経路、VST2 パラメータの Set/Get/Display 往復、CLAP
    `param-step` の 3 ブロック目（0 への復帰）が未検証。

### 修正

- `pwn105_test.go:120` を `float32(math.NaN())` に修正した。
- 非対称テストへ `ProcessDouble` の検証、VST2 パラメータの Set/Get/Display
  往復、CLAP `param-step` の 3 ブロック目検証を追加した。
- `lib/vst2/testdata/plugin.c` の MIDI エコー既定を 0 に戻し、
  `internal/vst2fixture.pluginVariant` が共有バリアントへ
  `-DPW_VST2_FIXTURE_MIDI_ECHO=1` を付与するよう修正した。
- `docs/network/spec.md` の記述を上記に合わせ、`gain-midi-only` の別名コメントを
  追加した。

### 2 回目: 合格

- `CGO_LDFLAGS=-L/lib go test ./runtime/pluginhost -run TestPWN105 -count=1 -v`: 成功
  （トップレベル 5 テスト・サブテスト 25 件すべて PASS）
- `CGO_LDFLAGS=-L/lib go test ./network/fixture ./format/clap ./format/vst2 ./format/vst3 ./lib/clap ./lib/vst2 ./lib/vst3 -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 成功（失敗 0）
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`: 成功（新規フィクスチャはスキップ）
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功
- `gofmt -l .` 出力なし、`git diff --check` 成功
- 空の `PLUGWITH_TEST_FIXTURE_DIR` でのフレッシュビルドでも
  `TestPWN105` と `network/fixture` が成功し、`-Werror` を含む 3 形式の
  フィクスチャビルドと `ramp-pair-v1` ゴールデン非破壊を確認した。
- 判定: 合格（必須の修正要求なし）。

## 変更ファイル

- `lib/clap/testdata/gain.c`
- `lib/vst3/testdata/gain.cpp`
- `lib/vst2/testdata/plugin.c`
- `internal/clapfixture/fixture.go`
- `internal/vst3fixture/fixture.go`
- `internal/vst2fixture/fixture.go`
- `runtime/pluginhost/pwn105_test.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/spec.md`
- `docs/logs/2026-12-28_009_pwn-105-test-fixtures.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(fixtures): add PWN-105 asymmetric, parameter, and MIDI fixtures

- add compile-time asymmetric channel, MIDI-only, parameter-step, and MIDI passthrough/CC modes to the CLAP, VST3, and VST2 fixtures
- expose named shared fixture variants through the internal fixture builders
- add PWN-105 Hosted tests covering float/double asymmetric processing, parameter metadata and output changes, MIDI passthrough, and MIDI-only modes
- update the PWN-105 task status, fixture specification, and Caster test work log
```
