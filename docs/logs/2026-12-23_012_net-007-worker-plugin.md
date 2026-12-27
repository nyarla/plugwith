# NET-007 ワーカーでの CLAP `gain` ロードと音声処理

- 日付: 2026-12-23
- ブランチ: `network-poc-007`
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-007
- スコープ: `runtime/network-worker`、`network/worker`、`docs/network/spec.md`、`docs/tasks/done/2026-12-24_001_network.md`

## 目的

NET-007 として、ワーカープロセス上で CLAP `gain` フィクスチャの 1 インスタンスを
生成し、float32 planar バッファで音声処理できるようにする。プラグイン読み込みの
実装境界を決め、プラグイン専用の固定メインスレッドで open / activate / close を
行い、オーディオ処理を別スレッドで実行する。存在しないパスや不正なプラグインの
ロード失敗でワーカーが落ちず、構造化エラーを返して制御ループを継続できることを
確認する。

## 実装

### プラグイン読み込み境界と `PluginInstance`

- `runtime/network-worker/plugin.go`（新規）
  - 読み込み境界は `runtime/pluginhost.Hosted` と `pluginhost.Open` に決定した。
    `format/clap` や `lib/clap` をワーカーから直接呼ばず、既存の形式共通抽象へ
    読み込み・パラメータ・activate・処理・Close を委譲する。形式別の実装は
    追加していない。
  - `PluginInstance` を追加し、`NewPluginInstance` で
    `WorkerConfig.PluginPath` を `pluginhost.Open` に渡す。`OpenOptions` には
    `WorkerConfig.Audio.SampleRate` / `FramesPerPacket` をブロックサイズと
    最大ブロックサイズとして渡す。open / describe / activate / close は
    `runtime/pluginhost` の共有固定メインスレッド上で実行され、
    `ProcessFloat` は呼び出し元のオーディオスレッド上で実行される。
  - 入出力チャンネル数が `WorkerConfig.Audio.Channels` と一致することを検証し、
    パラメータ ID `1`（Gain）を探して `-20`〜`+20` dB の正規化値
    `(-6 - (-20)) / (20 - (-20)) = 0.35` を `SetParamValue` で設定してから
    `Resume` で activate する。CLAP ではパラメータ設定がメインスレッドを
    待たず音声安全キューに積まれ、次の `ProcessFloat` 時に
    `CLAP_EVENT_PARAM_VALUE` として適用される。
  - チャンネル不一致・Gain パラメータ欠落・open / activate 失敗時は、途中まで
    開いたプラグインを `Close` してモジュールを解放してからエラーを返す。
    `KeepLoaded` は使わず、`Close` で deactivate・destroy・entry deinit・
    dlclose まで行う。
  - `Info()` はローカル IPC の `instance.create` 成功結果（名前、入力・出力
    チャンネル数、サンプルレート、`framesPerPacket`、状態 `created`）を返す。
  - `ProcessFloat(frames, inputs, outputs)` は float32 planar（チャンネル優先）の
    スライスを検証して `Hosted.ProcessFloat` に渡す。`frames > 0`、入出力とも
    設定チャンネル数ちょうど、各チャンネルの長さが `frames` 以上であることを
    要求し、呼び出し側のバッファを再利用できる。失敗時は
    `ErrInvalidAudioBuffer` や処理エラーを返し、Close 後は
    `ErrInstanceClosed` を返す。
  - `Close` は冪等で、モジュールと関連リソースを解放する。

### ローカル制御 IPC と worker 制御ループ

- `network/worker/protocol.go`
  - ローカル IPC に `instance.create` / `instance.destroy` メッセージ種別を追加し、
    payload 型 `InstanceCreate` / `InstanceDestroy`、成功結果型
    `InstanceInfo` / `InstanceDestroyed` を定義した。
  - `InstanceInfo` は `name`（常に出力）・`inputs` / `outputs`（負数不可）・
    `sampleRate`（正）・`framesPerPacket`（正）・`state: "created"` を検証する。
    `InstanceDestroyed` は `state: "stopped"` を検証する。
  - decode / encode / `Validate` / `NewRequest` / `NewSuccessResponse` を既存の
    メッセージと同様に新種別へ対応させ、未知フィールド無視や構造化エラーの
    振る舞いを維持した。
- `network/worker/process.go`
  - スーパーバイザ側の型付きヘルパー `Process.CreateInstance` /
    `Process.DestroyInstance` を追加した。`CreateInstance` は初回ロードが
    既定タイムアウトを超え得るため、呼び出し側 context で長い期限を指定できる
    旨をコメントした。
- `runtime/network-worker/worker.go`
  - `Run` は `ready` 通知時点ではプラグインをロードせず、制御ループで
    `instance.create` を受けたときに `NewPluginInstance` を呼ぶ。
  - 作成成功時は `InstanceInfo` を返し、既にインスタンスがある場合の重複
    `instance.create` は `invalid_message` を返す。ロード失敗は
    `plugin_load_failed` のエラー応答に変換し、ワーカーは終了せず後続の
    `ping` / `shutdown` を処理できる。
  - `instance.destroy` はアクティブなインスタンスを Close して `stopped` を
    返し、インスタンスが無い場合は `unknown_instance` を返す。`shutdown` は
    成功応答の前にインスタンスを Close し、Close 失敗時はエラー応答を書いて
    終了コード 1 で終了する。stdin EOF でも deferred の Close でインスタンスを
    解放する。

### テスト

- `runtime/network-worker/plugin_test.go`（新規）
  - テスト用にデフォルト `gain`、thread/entry trace 付き `gain`、
    `PWCLAP_BAD_INIT`、`PWCLAP_NO_PARAMS` の各フィクスチャを一度だけビルドし、
    `-short` / 非 Linux / コンパイラ不在時はネイティブテストを skip する。
  - `TestPluginInstanceProcessesGainGolden`: 固定入力 `ramp-pair-v1` を
    128 フレーム × 4 ブロック処理し、`network/fixture` のゴールデンと
    許容誤差 `1e-6` で一致することを検証した。
  - `TestRuntimeStateCreatesAndProcessesGain`: worker 制御ループが使う
    `runtimeState.createInstance` 経由でインスタンスを生成し、同じ
    `PluginInstance.ProcessFloat` でゴールデンと比較、`destroyInstance` で
    破棄できることを検証した。
  - `TestPluginInstanceUsesFixedMainAndSeparateAudioThread`:
    `PWCLAP_THREAD_TRACE` で `init` / `create` / `activate` / `deactivate` /
    `destroy` が同一 TID・`is_main_thread=1`、`process` が別 TID・
    `is_audio_thread=1`、`start_processing` / `stop_processing` がオーディオ
    スレッド側であることを検証した。
  - `TestPluginInstanceCloseReleasesModule` /
    `TestPluginInstanceActivationFailureReleasesModule`: `PWCLAP_ENTRY_TRACE`
    で Close 後に `I`→`ID`、再オープンで `IDID`、activate 失敗でも `ID` と
    なることを検証した。`TestWorkerRunClosesLoadedInstance` は shutdown / EOF
    の両経路で `ID` を検証した。
  - `TestPluginInstanceBufferValidationAndClose`: `frames <= 0`、チャンネル数
    不一致、短い入出力スライス、Close 後・nil レシーバの挙動を検証した。
  - `TestPluginInstanceRejectsUnsupportedPluginLayout`: チャンネル不一致と
    Gain パラメータ欠落で作成エラーになり、モジュールが `ID` として解放される
    ことを検証した。
  - `TestWorkerRunInstanceLifecycle`: IPC の `instance.create` 成功・重複
    `invalid_message`・`ping`・`instance.destroy` 成功・再 destroy
    `unknown_instance`・`shutdown` の順序を検証した。
  - `TestWorkerRunLoadFailureRecovers`: 存在しないパス、非プラグインファイル、
    init 失敗の各ロード失敗で `plugin_load_failed` を返し、続く `ping` /
    `shutdown` が成功することを検証した。
  - `TestWorkerRunDoesNotLoadPluginBeforeCreate`: `instance.create` 前は
    プラグインがロードされないことを entry trace が空であることで検証した。
- `network/worker/protocol_test.go`
  - `instance.create` / `instance.destroy` の要求・成功応答 round-trip、
    payload / result の型不一致、負チャンネル・0 サンプルレート・0 フレーム・
    不正状態などの検証を追加した。
- `network/worker/process_test.go`
  - `TestProcessInstanceCreateFailureKeepsWorkerAlive`: 実ワーカーバイナリで
    ロード失敗時に `plugin_load_failed` を返し、`Ping`・`DestroyInstance` の
    `unknown_instance`・`Shutdown` が成功することを検証した。
  - `TestProcessInstanceLifecycle`: 実ワーカーバイナリと `gain` フィクスチャで
    `CreateInstance` 成功、重複 create、destroy、再 destroy、destroy 後の
    再 create、shutdown を検証した。

### ドキュメント

- `docs/network/spec.md`
  - NET-006 節のメッセージ表に `instance.create` / `instance.destroy` を追加し、
    `ready` 時点ではロードしないことを明記した。
  - 「ワーカーでの CLAP プラグイン読み込みと音声処理（NET-007 で確定）」を追加し、
    読み込み境界（`runtime/pluginhost.Hosted`）、固定メインスレッドと
    オーディオスレッドの分離、SetParamValue の CLAP 音声安全キュー動作、
    初期 Gain `-6` dB、float32 planar 検証、エラーコード、Close とモジュール
    解放、IPC の要求・結果形式を記載した。
  - 未確定事項からプラグイン読み込みの実装境界の行を削除し、NET-007 確定済みを
    追記するとともに `docs/network/0000-poc.md` と共通の未確定事項件数を
    4 件から 3 件へ更新した。
  - 例外表のプラグインのロード失敗の記述を、ワーカーはエラーを返して制御を
    継続し、起動済みワーカーを終了するのは実行ノード（NET-010）である旨へ
    修正した。
- `docs/tasks/done/2026-12-24_001_network.md`
  - ステータスを NET-007 完了まで更新し、NET-007 に完了状態を追記した。

## テスト

テスト実行はすべて Caster に委譲し、手元ではテストを実行しなかった。

- Caster 1 回目: 合格（PASS）。修正必須の指摘なし。
  - `gofmt -l`、`git diff --check`、`CGO_LDFLAGS=-L/lib go vet ./...` 成功。
  - ネイティブフィクスチャ込みの `network/worker` / `runtime/network-worker`
    テスト、`-short` 全体、フル全体、CI 同等の `-race ./...`、5 回反復が
    すべて成功（skip 0）。
  - 読み込み境界が `Hosted` のみで形式別実装を増やしていないこと、trace による
    固定メインスレッドと別オーディオスレッド、ゴールデンが実際に -6 dB 変換を
    検証していること、`/proc/self/maps` で Close 後に `gain.clap` が
    アンロードされること、Process ↔ 実ワーカーの end-to-end ライフサイクルを
    追加確認した。
  - 非ブロッカーとして、例外表と NET-007 節のロード失敗記述の字面上の矛盾、
    SetParamValue のスレッド記述の不正確さ、テスト未カバー分岐（チャンネル
    不一致・Gain 欠落・Process ヘルパー成功経路）、`InstanceInfo.Name` の
    `omitempty`、EOF 時の Close エラー扱い、Close と Process の同時呼び出し
    契約などが挙げられた。
- 対応: 例外表と SetParamValue の仕様記述を修正し、`InstanceInfo.Name` を
  `name` 固定に変更した。チャンネル不一致・Gain パラメータ欠落の失敗とモジュール
  解放、Process.CreateInstance / DestroyInstance の成功経路と再作成の結合テスト
  を追加し、Close と ProcessFloat の同時呼び出し契約・fixture 定数ミラーの意図・
  CreateInstance のタイムアウト注意をコメントへ追記した。
- Caster 2 回目: 合格（PASS）。修正必須の指摘なし。
  - `gofmt -l` 出力なし、`git diff --check` 成功、`go vet ./...` 成功、
    `cmd/plugwith-net-worker` ビルド成功。
  - 対象パッケージのネイティブ込みテスト、`-short`、フル全体、
    `-race ./...`、`runtime/network-worker` の `-count=10` / `-race -count=5`、
    追加した失敗・成功経路テストの反復・シャッフル実行がすべて成功した。
  - 追加したチャンネル不一致・Gain 欠落・実ワーカーの create/重複/destroy/
    再 destroy/再 create/shutdown テストが期待どおり動作し、フレーキーな挙動や
    環境変数の漏れは確認されなかった。
  - 仕様と実装の対応（`InstanceInfo.Name`、SetParamValue の音声安全キュー、
    ロード失敗時の継続と例外表、CreateInstance の context 優先）を確認した。
  - 非ブロッカーの改善余地として、`InstanceInfo` の名前・チャンネル数の
    より厳密な検証、EOF 終了時の Close 失敗の扱いの仕様明確化、`frames >
    framesPerPacket` / 余剰スライス長の明示テスト、Close 失敗経路のテスト、
    `Run` 経由でのチャンネル不一致・Gain 欠落変換テストが挙げられた。

## 動作

- `ready` 通知後、ローカル IPC の `instance.create` を受けると設定済み
  `CLAP gain` フィクスチャを `runtime/pluginhost.Hosted` 経由で読み込み、
  固定メインスレッド上で activate し、Gain を `-6` dB に設定した状態で
  インスタンス情報を返す。
- `PluginInstance.ProcessFloat` は呼び出し元のオーディオスレッド上で
  float32 planar バッファを `gain` フィクスチャへ通し、固定入力の出力が
  ゴールデンと一致する。処理経路はメインスレッドを待たず、入力・出力
  スライスを再利用できる。
- 存在しないパス・非プラグインファイル・init / activate 失敗・チャンネル
  不一致・Gain 欠落は `plugin_load_failed` エラー応答になり、途中の
  モジュールを解放したうえでワーカーは制御ループを継続する。
- `instance.destroy`・`shutdown`・stdin EOF でプラグインを Close し、
  deactivate・destroy・deinit・dlclose まで行ってモジュールとリソースを
  解放する。シャットダウン後はワーカープロセスが残らない。
- 既存のプラグイン読み込み・JACK・ラッパー・制御プレーン挙動には影響しない
  （`network/worker` のローカル IPC 拡張と `runtime/network-worker` の
  プラグイン処理追加で、既存の `format/*` / `lib/*` は変更していない）。

## 残スコープ

- ワーカーの UDP ソケット・音声ストリーム・エンドポイント報告は NET-008。
- 実行ノードの WebSocket 登録とカタログ公開は NET-009。
- 実行ノードのワーカー起動監視とローカル IPC 中継は NET-010。
- 非ブロッカーの改善余地: `InstanceInfo` の名前・チャンネル数の厳密検証、
  EOF 終了時の Close 失敗の仕様化、`frames > framesPerPacket`・余剰スライス長・
  `Run` 経由のレイアウト不一致変換のテスト、Close 失敗経路のテスト。

## 変更ファイル

- `runtime/network-worker/plugin.go`
- `runtime/network-worker/plugin_test.go`
- `runtime/network-worker/worker.go`
- `network/worker/protocol.go`
- `network/worker/protocol_test.go`
- `network/worker/process.go`
- `network/worker/process_test.go`
- `docs/network/spec.md`
- `docs/tasks/done/2026-12-24_001_network.md`
- `docs/logs/2026-12-23_012_net-007-worker-plugin.md`（本ファイル）

## コミット

本ログを含むコミット:

```
feat(network): load and process CLAP gain in worker

- add runtime/network-worker PluginInstance using runtime/pluginhost.Hosted on the fixed main thread with audio processing on the caller thread
- add local IPC instance.create and instance.destroy messages, validation, and supervisor helpers
- load and close the CLAP gain fixture with Gain -6 dB initialization, plugin_load_failed errors that keep the worker alive, and module cleanup
- add golden processing, thread trace, module lifecycle, failure recovery, and real worker process lifecycle tests
- document NET-007 plugin loading boundary and mark task complete
- add NET-007 work log
```
