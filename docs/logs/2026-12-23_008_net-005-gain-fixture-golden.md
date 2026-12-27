# NET-005 CLAP `gain` フィクスチャのビルドと期待出力の固定

- 日付: 2026-12-23
- ブランチ: `network-poc-005`
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-005
- スコープ: `internal/clapfixture`、`format/clap`・`lib/clap` のテストビルダー、`network/fixture`、`docs/network/spec.md`、`docs/tasks/done/2026-12-24_001_network.md`

## 目的

NET-005 として、PoC の受け入れ条件で比較する CLAP `gain` フィクスチャの
ビルド手順を共通化し、テスト用の入力波形、初期パラメータ、処理ブロック
サイズ、チャンネル数、期待出力（ゴールデンデータ）、比較方法（許容誤差を
含む）を固定する。テスト環境で `gain` フィクスチャをビルドでき、固定入力に
対する期待出力を再現可能に取得・比較できる状態にする。

## 実装

### 共通フィクスチャビルダー `internal/clapfixture`

- `fixture.go`（新規）
  - `Spec{Name, Source, Flags}` と `Compiler()` / `Build(dir, spec)` /
    `BuildAll(dir, specs)` を追加し、`lib/clap/testdata/*.c` を
    `lib/clap/include` の同梱ヘッダで `.clap` 共有ライブラリへビルドする
    処理を共通化した。
  - リポジトリルートを `runtime.Caller` とカレントディレクトリの親探索から
    解決し、テストの実行ディレクトリに依存せず `lib/clap/include` と
    `lib/clap/testdata` を見つける。
  - コンパイラは `CC` 環境変数、未設定なら `cc` を使う。コンパイル引数は
    既存 `format/clap` テストと同じ
    `-std=c11 -shared -fPIC -O0 -Wall -Wextra -Werror -I <include>` に
    フィクスチャ固有フラグ、ソース、`-lm` を付ける。
  - 出力名・ソース名のパス区切りや空値を拒否し、非 Linux や空の出力先、
    コンパイラ不在、ビルド失敗をエラーとして返す。

### 既存 CLAP テストの共通化

- `format/clap/fixture_test.go`
  - `TestMain` のフィクスチャビルドを `clapfixture.Compiler()` と
    `clapfixture.BuildAll` に置き換え、`-short` / 非 Linux / コンパイラ不在時
    の skip 挙動と全フィクスチャ仕様を維持した。
- `lib/clap/fixture_test.go`
  - 同様に `TestMain` のインラインコンパイルを `clapfixture.Build` に置き換え、
    既存のバリアント・ソース対応・skip 挙動を維持した。

### `network/fixture`

- `fixture.go`（新規）
  - 固定値としてプラグイン形式 `clap`、プラグイン ID
    `jp.nyarla.plugwith.gain`、48000 Hz、2 チャンネル、
    `framesPerPacket` / 処理ブロックサイズ 128、4 ブロック、合計 512 フレーム、
    Gain パラメータ ID `1` の初期値 `-6` dB、絶対許容誤差 `1e-6`、
    波形名 `ramp-pair-v1` を定義した。
  - `BuildGainCLAP(dir)` で共通ビルダーからデフォルト `gain.c` をビルドする。
  - `InputSamples()` はチャンネル優先 planar（`Samples[ch*Frames+frame]`）で
    次の固定ランプ波形を生成する。
    - `ramp(frame) = float32(frame - 256) / float32(256)`
    - channel 0 = `ramp(frame)`
    - channel 1 = `ramp((frame + 128) mod 512)`
  - `InputBlock(block)` と `BlockSamples(samples, block)` が 1 パケット分の
    planar サンプルを返し、負ブロック・範囲外・長さ不一致を拒否する。
  - `CompareSamples(actual, want)` はサンプル数の完全一致、全サンプルの有限性、
    各サンプルの `|actual - want| <= 1e-6` を検証する。NaN / Inf は実測値・
    期待値の両方で拒否し、全長・ブロック長の planar 配置に応じた
    channel / frame 位置をエラーメッセージへ含める。
- `golden.go`（新規）
  - `Golden` 型と `//go:embed testdata/gain_golden.json`、`LoadGolden()`、
    `Golden.Validate()`、`Golden.Block(block)` を追加した。
  - `Validate()` は形式・プラグイン ID・波形名・音声パラメータ・ブロック数・
    合計フレーム数・Gain ID / 値・許容誤差・サンプル数・全サンプルの有限性を
    固定契約と照合する。
- `testdata/gain_golden.json`（新規）
  - 固定メタデータと 512 フレーム × 2 チャンネル = 1024 サンプルの期待出力を
    チャンネル優先 planar の float32 として保存した。実フィクスチャの
    `-6` dB 出力と一致し、解析値 `in * float32(10^(-6/20))` とも一致する。
- `fixture_test.go`（新規）
  - `TestMain` で `network/fixture` 用の `gain.clap` を一時ディレクトリへ
    1 回ビルドし、`-short` / 非 Linux / コンパイラ不在時はスキップする。
  - 固定値、入力波形の決定性と代表サンプル、ブロック抽出と範囲外エラー、
    ゴールデンのメタデータ・解析期待値・ブロック一致、`Golden.Validate` の
    改ざん検出、`CompareSamples` の許容誤差境界・長さ・NaN / Inf、
    実フィクスチャを 128 フレーム × 4 ブロック処理した出力とゴールデンの
    比較（全長・ブロック単位）を検証する。
  - `TestGainFixtureMatchesGolden` にテスト用の `-update` フラグを追加し、
    `go test ./network/fixture -run TestGainFixtureMatchesGolden -update` で
    `testdata/gain_golden.json` を再生成できるようにした。

### ドキュメント

- `docs/network/spec.md`
  - 「CLAP `gain` フィクスチャと期待出力（NET-005 で確定）」を追加し、
    フィクスチャのビルド手順、固定パラメータ、入力波形式と planar 配置、
    ゴールデン JSON の内容、再生成コマンド、`CompareSamples` の比較規則
    （長さ完全一致・有限性・絶対誤差 `1e-6`）を記載した。
  - 未確定事項の前置きに NET-005 確定済みを追記し、CLAP `gain` フィクスチャの
    期待出力固定の行を削除した。`docs/network/0000-poc.md` と共通の未確定事項
    件数を 5 件から 4 件へ更新した。
- `docs/tasks/done/2026-12-24_001_network.md`
  - ステータスを NET-001〜NET-005 完了に更新し、NET-005 に完了状態を追記した。

## テスト

テスト実行はすべて Caster に委譲し、手元ではテストを実行しなかった。
フィクスチャ出力のゴールデンは解析式から生成し、Caster が実フィクスチャとの
一致を独立検証した。

- Caster 1 回目: 不合格（FAIL）。
  - `network/fixture/fixture_test.go` の 77 / 80 / 83 行にある
    `fixture.SampleRate != 48000 || fixture.SampleRate != audio.SampleRate`
    などの 3 条件を `go vet` の `bool` アナライザが `suspect or` として
    報告し、`go vet ./...` とテストパッケージのビルドが失敗した。
  - 非ブロッカーとして、spec の activate 記述（1–128）と実装（128–128）の
    ずれ、ゴールデン再生成手順の未文書化、ブロック比較時の
    `CompareSamples` エラーラベルの不正確さ、`Golden.Validate` 異常系テストの
    不足などが挙げられた。
  - 対応: 数値固定チェックと `network/audio` 既定値一致チェックを別々の `if`
    に分割し、`Golden.Validate` の改ざんテーブルテストと `Golden.Block` の
    範囲外テストを追加した。spec の activate 記述を min/max 128 に合わせ、
    `-update` 再生成手順を追記してテスト側にも実装した。`CompareSamples` の
    位置ラベルを全長・ブロック長の planar 配置に対応させた。
- Caster 2 回目: 合格（PASS）。修正必須の指摘なし。
  - `gofmt -l` 出力なし、`git diff --check` 成功、
    `CGO_LDFLAGS=-L/lib go vet ./...` 成功、`go build ./...` 成功。
  - ネイティブフィクスチャ込みの
    `CGO_LDFLAGS=-L/lib go test ./network/fixture ./format/clap ./lib/clap -v`
    が 260 PASS / 0 FAIL / 0 SKIP。`./network/fixture` の
    `-race -count=5`、`-count=10`、`./format/clap ./lib/clap` の
    `-race -count=3` が成功。
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`、全件 `-count=1`、
    CI と同じ `-race ./... -count=1` が全パッケージ成功。
  - 一時コピーで `TestGainFixtureMatchesGolden -update` を実行した結果が
    チェックイン済みゴールデンとバイト一致（md5 同一）し、再現性を確認した。
  - 実フィクスチャ出力とゴールデンの最大絶対誤差は 0（bit-identical）、
    解析期待値 `in * float32(10^(-6/20))` との差も 0 だった。
  - `CompareSamples` の全長・ブロック長ラベル、許容誤差ちょうどと 1 ULP 超過、
    長さ不一致、NaN / ±Inf、`Golden.Block` / `BlockSamples` / `InputBlock` の
    範囲外エラーを確認した。
  - spec と実装のコンパイル引数、固定パラメータ、波形式、activate 範囲、
    `-update` 手順、未確定事項 4 件の整合を確認した。
  - 非ブロッカーの改善余地として、`internal/clapfixture` 単体テストの追加、
    `dir` 引数検証順序の整理、`-trimpath` 時の `-update` パス、相対誤差の
    併用検討、spec の解析式 `out = in * 10^(gainDb/20)` の明記が挙げられた。

## 動作

- `lib/clap`、`format/clap`、`network/fixture` のテストが同じ
  `internal/clapfixture` で `lib/clap/testdata/gain.c` をビルドでき、
  フィクスチャビルド手順が一か所に集約される。
- 固定入力 `ramp-pair-v1`（48000 Hz / 2 ch / 128 frames × 4 blocks）を
  `gain` フィクスチャへ Gain `-6` dB で通すと、チャンネル優先 planar の
  1024 サンプルがチェックイン済みゴールデンと一致する。
- `network/fixture.LoadGolden()` / `CompareSamples()` とブロック抽出 API が
  受け入れテストから利用でき、フレーム数・チャンネル数・順序の不一致や
  NaN / Inf を拒否し、許容絶対誤差 `1e-6` で比較できる。
- 既存のプラグイン読み込み・JACK・ラッパー挙動には影響しない
  （既存テストの変更はフィクスチャビルド処理の共通化のみ）。

## 残スコープ

- ワーカーでの `gain` 読み込み・固定メインスレッド・音声処理は NET-007。
- クライアントの疑似入力生成と UDP 音声送受信は NET-015。
- 4 プロセス loopback 結合テストでの期待値比較は NET-016。
- 非ブロッカーの改善余地: `internal/clapfixture` の異常系単体テスト追加、
  `dir` 引数検証の早期化、`-update` の `-trimpath` 対応、相対誤差併用の検討、
  spec への解析式 `out = in * 10^(gainDb/20)` の追記。

## 変更ファイル

- `internal/clapfixture/fixture.go`
- `format/clap/fixture_test.go`
- `lib/clap/fixture_test.go`
- `network/fixture/fixture.go`
- `network/fixture/golden.go`
- `network/fixture/fixture_test.go`
- `network/fixture/testdata/gain_golden.json`
- `docs/network/spec.md`
- `docs/tasks/done/2026-12-24_001_network.md`
- `docs/logs/2026-12-23_008_net-005-gain-fixture-golden.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(network): add CLAP gain fixture and golden output

- extract shared native CLAP fixture builder for lib/clap, format/clap, and network tests
- add network/fixture fixed waveform, Gain -6 dB initial parameter, golden JSON, and tolerant comparison
- add fixture build, golden validation, waveform, comparison, and repeat-run tests
- document NET-005 fixture contract and mark task complete
- add NET-005 work log
```
