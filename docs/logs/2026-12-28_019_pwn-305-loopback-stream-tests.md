# PWN-305 音声ストリームのループバック結合テスト・異常系

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-305
- スコープ: `network/loopback`、関連テストと `docs/`
- テスト担当: Caster（subagent）

## 目的

`network/loopback` の実プロセスハーネスを拡張し、VST2 / VST3 / CLAP の任意
プラグインフィクスチャを選択して、汎用音声ストリーム API の非対称チャネル・
片方向 0 チャネル・ストリーム別 `framesPerPacket`・連続処理・パラメータ変更・
ゴールデン一致・異常パケット・異常終了と後始末を loopback で検証できるようにした。
既存の疑似入出力・`gain` ゴールデン・PoC 異常系テストは維持した。

## 変更内容

### ハーネスのフィクスチャ選択（`network/loopback/harness.go`）

- `FixtureFormat`（`clap` / `vst2` / `vst3`）、`PluginFixture`、
  `BuildPluginFixture(format, variant)` を追加した。各形式の既存フィクスチャ
  ビルダーを選択し、空 variant は CLAP / VST3 が `gain`、VST2 が `plugin` になる。
  VST2 の `gain` は `format/vst2` の最小検査フィクスチャを返す。
- これにより loopback テストは任意の処理フィクスチャ（非対称・パラメータ・
  ジェネレータ・シンク等）を形式付きで選択し、`-short` では呼び出し前に
  skip できる。

### loopback 結合テスト（`network/loopback/pwn305_test.go`）

- 実デーモン・実エージェント・実プラグインホスト・テスト側 `ctl.Client` を
  使う環境ヘルパーと、プラグインホスト子プロセス・エージェントの子プロセス・
  UDP ポート・TCP 待ち受け・作業ディレクトリの残留確認ヘルパーを追加した。
- `TestPWN305LoopbackFormatAsymmetricAndContinuousStreams`:
  - CLAP / VST3 / VST2 の 2 in / 2 out 連続ストリームとパラメータ設定。
  - CLAP 1 in / 2 out を `framesPerPacket=144`（インスタンス既定 128 との
    分割・結合）、CLAP 2 in / 1 out、CLAP 0 in / 2 out（ジェネレータ）、
    CLAP 2 in / 0 out（シンク）、VST3 1 in / 2 out、VST2 2 in / 1 out。
  - 出力値・方向別チャネル・連続送信統計を確認し、ストリーム途中で
    `connection.remove` して状態クリア・`ErrStreamClosed`・UDP ポート解放・
    プラグインホスト生存・パラメータ継続取得を検証する。
- `TestPWN305LoopbackParameterChangeAffectsOutput`: CLAP / VST3 / VST2 の
  0 in / 2 out ジェネレータでストリーム開始後にパラメータを変更し、出力値が
  新しいゲインへ変化することを確認する。
- `TestPWN305LoopbackGainGoldenThroughGenericStream`: CLAP `gain` を
  `id:1=0.35`（-6 dB）で設定し、`fixture.InputSamples()` を汎用ストリーム API へ
  書き込んで、返送出力に既存ゴールデンと同じ 512 フレーム列が含まれることを
  `fixture.Tolerance` で確認する。
- `TestPWN305LoopbackInvalidDuplicateReorderMissingPackets`: raw 制御接続と
  自前 UDP ソケットで実プラグインホストへ送信し、別送信元の有効パケット、
  不正ペイロード、未知ストリーム、順序入れ替え（2→0→1）、重複、欠落ブロック
  4/5（`FlagSilence|FlagDiscontinuity` とゼロ出力）、先読みブロック 6、
  古いパケットの再送を検証する。出力の `sequence` / `samplePos` / フレーム数と
  ゴールデン一致も確認する。
- `TestPWN305LoopbackClientDisconnectCleansUpActiveStream`: 制御接続と UDP
  ソケットをクリーンアップ要求なしに突然閉じ、デーモン起点でプラグインホストが
  終了し UDP ポートが解放されることを確認する。
- `TestPWN305LoopbackGenericStreamPluginHostCrash`: 汎用ストリーム動作中に
  プラグインホストを `SIGKILL` し、`event.stream_state`（failed）、
  `event.instance_lost`、`Failures()`、`ActiveStreamID` クリア、クリーンアップと
  残留なしを確認する。
- 既存の `TestPoCLoopbackControlTimeoutAndCleanup`（制御タイムアウト・後始末）、
  `TestPoCLoopbackPluginLoadFailureAndCleanup`、不正制御メッセージ、疑似入出力
  ゴールデンは変更せず維持した。

### ドキュメント

- `docs/tasks/plugin-with-network.md` の PWN-305 を完了に更新し、ステータスを
  PWN-305 完了・PWN-306 以降未着手に更新した。
- `docs/network/features.md` と `docs/network/spec.md` に PWN-305 の loopback
  フィクスチャ選択・音声ストリーム検証・異常系と後始末の範囲を追記した。

## Caster によるテスト

### 1 回目: 合格

- `CGO_LDFLAGS=-L/lib go test ./network/... ./runtime/pwnet-... ./cmd/pwnet-... -count=1 -timeout 600s`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1 -timeout 300s`: 成功
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功（出力なし）
- `CGO_LDFLAGS=-L/lib go test ./network/loopback -count=3 -timeout 300s`: 成功
- `CGO_LDFLAGS=-L/lib go test -race ./network/loopback -run 'TestPWN305' -count=1 -timeout 300s`: 成功（race なし）
- `gofmt -l network/loopback` / `git diff --check`: 差分なし
- 追加確認:
  - `TestPWN305*` の `-count=20` とパケット異常系テストの `-count=30` が成功
  - フィクスチャキャッシュを空にした状態で CLAP / VST2 / VST3 の全使用バリアントを
    再ビルドして `TestPWN305*` が成功
  - `-short -v` で新規テスト 6 件が `requireLoopbackEnvironment` により即 SKIP され、
    ネイティブフィクスチャのビルドが走らないことを確認
  - 既存 `TestPoCLoopback*`、`runtime/pwnetctl`、`network/ctl`、`network/daemon`、
    `network/agent`、`network/pluginhost` の成功と退行なしを確認
- コードレビューで PWN-305 の各作業・完了条件の充足を確認した。必須修正点なし。
  判定: 合格。

非ブロッキング観察（必須修正ではない）:

- raw UDP 再順序テストはプラグインホスト既定の 20ms reorder delay と初回ティック
  （128 frames / 48kHz ≈ 2.67ms）の前に再順序パケットを送る実時間前提を持つ。
  反復実行と `-race` では失敗しなかった。
- PWN-305 テスト内で goroutine 数の直接アサーションは行っていないが、
  クライアントの `Close` / 切断とプロセス・ソケット残留確認は実施している。
- クライアント切断テストは防御的な `defer raw.close()` を持たないが、成功経路では
  明示的に閉じている。

## 変更ファイル

- `network/loopback/harness.go`
- `network/loopback/pwn305_test.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/features.md`
- `docs/network/spec.md`
- `docs/logs/2026-12-28_019_pwn-305-loopback-stream-tests.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
test(loopback): complete PWN-305 stream loopback and failure tests

- add loopback fixture selection for VST2, VST3 and CLAP processing variants
- cover asymmetric channels, zero-direction streams, per-stream framesPerPacket and continuous processing
- verify parameter changes affect output across all three formats and preserve the gain golden on the generic stream path
- exercise invalid, wrong-source, duplicate, reordered and missing packets plus mid-stream stop with real processes
- cover generic-stream plugin host crash, abrupt client disconnect and process/UDP/TCP cleanup
- keep -short skipping native fixture builds and preserve existing PoC loopback behavior
- mark PWN-305 complete and document loopback stream coverage
```
