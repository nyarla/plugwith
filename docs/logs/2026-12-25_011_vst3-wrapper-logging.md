# plugwith-vst3 のログ統合

- 日付: 2026-12-25
- ブランチ: `add-logger-support`
- 対応項目: `plugwith-vst3` での共通 `logging` パッケージ利用とログレベル分け
- スコープ: `runtime/vst3plugin/`、`README.md`、本ログ
- テスト担当: Caster（subagent）

## 目的

`plugwith-vst3` の標準 `log` パッケージ出力と C++ shim の直接 stderr 出力を
共通 `logging` パッケージへ移行し、ログを次の 4 レベルへ分類する。

- `debug`: 代表的な VST3 ホスト呼び出し、C++ shim の editor timer / idle
  診断、内部プラグインホストの診断に加え、サンプルレート、バッファサイズ、
  チャンネル数、パラメータ / プログラム数、MIDI イベント数、処理ブロック数、
  処理精度、レイテンシ / tail、transport、エディタサイズ、state・editor
  状態、編集キューを含む詳細なストリーム状態
- `info`: プラグインの読み込み、サンプルレート・バッファサイズ変更、
  activate / deactivate、state 復元、エディタ開閉・リサイズ、終了などの
  イベント
- `warn`: 設定読み込み失敗、state 復元拒否・失敗、state 保存失敗・サイズ超過、
  エディタ開始・リサイズ失敗、編集キュー溢れ、無音処理へのフォールバック、
  process 失敗、内部プラグインの close 失敗など継続可能な問題
- `error`: 内部プラグインの検査・読み込み失敗、activate 失敗、内部プラグイン
  の停止、パニック回収など処理の継続が難しいエラー

VST3 プラグインはコマンドライン引数を受け取れないため、ログ設定は環境変数で
行う。VST2 ラッパーの既存実装（`docs/logs/2026-12-25_010_vst2-wrapper-logging.md`）
と同じ流れに揃えた。

## 実装

### 設定とロガー（`runtime/vst3plugin/config.go` / `logging.go`）

- `PLUGWITH_VST3_LOG_LEVEL` / `PLUGWITH_VST3_LOG_FILE` を追加し、共通の
  `PLUGWITH_LOG_LEVEL` / `PLUGWITH_LOG_FILE` をフォールバックにした。
  VST3 固有の変数が優先される。
- 既存の `PLUGWITH_VST3_DEBUG` を debug レベルの別名として維持した。
  明示的な `PLUGWITH_VST3_LOG_LEVEL` がある場合はそちらを優先し、
  `PLUGWITH_VST3_DEBUG` は共通の `PLUGWITH_LOG_LEVEL` より優先される。
- 不正なレベルや出力ファイルを開けない場合は、既定のロガーへフォールバック
  して `[WARN] cannot configure logging: ...` を stderr へ出力する。
- 既定の出力先は stderr、レベルは `info`。ログファイルは追記し、
  ブリッジの `close` で閉じる。
- `Bridge.logger` は leveled logger と旧テスト用の `*log.Logger` の両方を
  受け付けるようにし、既存の内部テスト・フォールバック経路を維持した。
- ファクトリ照会用のテンプレートロガーは `Bridge.templateLogger` に
  引き継ぎ、ブリッジの `Close` で確実に閉じるようにした。`Bridge.logger`
  自体は構築後に変更しない。

### ストリーム状態ログ（`runtime/vst3plugin/streamlog.go`）

- `streamSnapshot` と `streamLogState` を追加した。debug レベルでは起動時、
  state / サンプルレート / バッファサイズ / activate / editor の変更時、
  および 1 秒間隔で詳細なストリーム状態を 1 行で出力する。
- 形式、プラグイン、名前、active / editor / closed、処理精度、サンプルレート、
  バッファサイズ、入出力チャンネル数、パラメータ / プログラム数、
  latency / tail、MIDI 可否、time info、debug、エディタサイズ、処理ブロック数、
  直前フレーム数、MIDI 入出力イベント数、保留イベント・パラメータ変更、
  automation / control 編集キューの件数・破棄数、保留リサイズ、process 失敗数
  を出力する。
- スナップショットはホスト採用時にキャッシュしたメタデータとカウンタだけを
  読み、オーディオ経路でメインスレッドを待たない。
- `pendingResize` は `resizeMu` 保護下で読み取る。

### ライフサイクルとエラー分類（`runtime/vst3plugin/bridge.go`）

- 読み込み成功、サンプルレート / バッファサイズ変更、activate / deactivate、
  state 復元、エディタ開閉・リサイズ、終了を `info` にした。
- state の復元拒否・失敗、state 保存失敗・サイズ超過、エディタ開始・
  リサイズ失敗、編集キュー溢れ、inactive 時の無音フォールバック、process
  失敗、内部プラグインの close 失敗を `warn` にした。
- 内部プラグインの検査・読み込み失敗、activate 失敗、パニック回収を `error`
  にした。内部プラグインの停止やメインスレッド panic は既存の
  `runtime/pluginhost` の leveled logging 経由で `error` になる。
- 同一メッセージの連続警告（無音フォールバックや process 失敗）は重複を抑止し、
  debug 時のみ 1000 回ごとに再出力する。
- パニック回収は `b.mu` を取らずに記録し、ロガー未設定時は stderr の
  一時ロガーへフォールバックする。
- 代表的な VST3 ホスト呼び出し（サンプルレート / バッファサイズ / active /
  processing / パラメータ / プログラム / state / エディタ）を debug にした。

### C++ shim の debug ログ（`runtime/vst3plugin/shim.cpp`）

- editor timer / idle の診断出力を `goVST3DebugLog` 経由で Go の leveled
  logger へ渡すようにした。旧 `PLUGWITH_VST3_DEBUG` の直接 stderr 出力は
  廃止し、ログファイルやレベルフィルタが一貫して効くようにした。
- cgo export の追加に合わせて `export_guard_test.go` の期待数を 48 に更新した。

### テストとドキュメント

- `runtime/vst3plugin/logging_test.go` を追加し、環境変数の優先順位・不正
  レベル・旧 DEBUG 別名・ファイル出力・レベルフィルタ・shim debug 経路・
  ストリーム状態の全フィールド・重複抑止・実 VST3 フィクスチャでの環境変数
  経由ログ・並行 Initialize / SetState の回帰テストを検証した。
- `README.md` に VST3 のログ環境変数、レベル分類、共通変数との優先順位、
  不正設定時のフォールバックを追記し、関連する「stderr に出力」の記述を
  ログ出力へ更新した。

## テスト

- Caster 1 回目: 不合格。
  - `gofmt -l`、`git diff --check`、`go vet ./...`、full / short / race
    テスト、c-shared ビルド、環境変数と実フィクスチャの独立確認はすべて成功。
  - 修正必須: テンプレートロガー採用時に `Bridge.logger` を実行時再代入して
    いたため、並行 `Initialize` + `SetState` で data race が発生した。
  - 対応: `Bridge.logger` を構築後不変にし、テンプレートロガーを
    `Bridge.templateLogger` に `b.mu` 保護下で保持して `Close` で閉じるよう
    変更した。`streamSnapshotLocked` の `pendingResize` 読み取りを
    `resizeMu` で保護し、`report()` にレベル無効時の早期 return を追加した。
    README の debug 記述と環境変数優先順位を補足し、重複抑止・Close 時の
    ロガー解放・並行 `Initialize` / `SetState` の回帰テストを追加した。
- Caster 2 回目: 合格。修正必須の指摘なし。
  - `gofmt -l runtime/vst3plugin` 出力なし
  - `git diff --check` 成功
  - `CGO_LDFLAGS=-L/lib go vet ./...` 成功
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` 全パッケージ成功
  - `CGO_LDFLAGS=-L/lib go test ./runtime/vst3plugin ./runtime/pluginhost ./logging -count=1`
    全成功
  - `CGO_LDFLAGS=-L/lib go test -race ./runtime/vst3plugin ./runtime/pluginhost ./logging -count=1`
    成功、race なし
  - `CGO_LDFLAGS=-L/lib go test ./... -count=1` 非 short 全パッケージ成功
  - `CGO_LDFLAGS=-L/lib go build -buildmode=c-shared -o /tmp/plugwith-vst3-test.so ./cmd/plugwith-vst3`
    成功、`goVST3` 系エクスポート 48 件を確認
  - 独立 overlay テストで、環境変数の優先順位、旧 DEBUG 別名、不正設定・
    ファイルオープン失敗時の stderr フォールバック、実 VST3 フィクスチャの
    debug / info / warn / error 出力、shim → Go 経路、重複抑止、複数ブリッジの
    ライフサイクルを確認した。
  - 前回の race プローブおよび追加の並行プローブが `-race` で PASS すること、
    追加した回帰テストが旧実装では `-race` で FAIL することを確認した。

## 残スコープ

- 実 DAW / 実 VST3 ホストでの view attach 経由の `startTimer()` ログ出力と、
  実 X11 サーバでのエディタ開閉ログは環境制約により未確認。C++ shim から
  `goVST3DebugLog` を直接呼び出す独立確認とコードレビューで代替した。
- ファクトリ照会後にブリッジが 1 度も生成されない場合、テンプレートロガーの
  ファイル記述子がプロセス終了まで残る（改善提案）。live restart 後の
  debug スナップショットの programs / latency / tail / channels は次の
  ホスト採用時まで古い値になる（改善提案）。
- 作業ツリーの未追跡の SPEED-001 テストベースライン計測のための一時ファイルは既存の成果物のためコミット対象外。

## 変更ファイル

- `README.md`
- `runtime/vst3plugin/bridge.go`
- `runtime/vst3plugin/config.go`
- `runtime/vst3plugin/export_guard_test.go`
- `runtime/vst3plugin/logging.go`（新規）
- `runtime/vst3plugin/logging_test.go`（新規）
- `runtime/vst3plugin/shim.cpp`
- `runtime/vst3plugin/streamlog.go`（新規）
- `docs/logs/2026-12-25_011_vst3-wrapper-logging.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(vst3): add leveled logging to plugwith-vst3

- route VST3 wrapper, inner pluginhost, and C++ shim logs through logging levels
- add debug stream snapshots and representative VST3 host call diagnostics
- log lifecycle events as info and recoverable problems as warn
- log load, activation, inner plugin stop, and panic failures as errors
- support PLUGWITH_VST3_LOG_* with common PLUGWITH_LOG_* fallback
- keep PLUGWITH_VST3_DEBUG as a debug level alias
- add logging regression tests and document the VST3 logging behavior
```
