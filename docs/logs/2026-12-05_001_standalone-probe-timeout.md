# standalone probe のタイムアウトとプロセス隔離の修正

- 日付: 2026-12-05
- ブランチ: `fix-safety-issues`
- 対応項目: `docs/tasks/done/2026-12-27_001_current-tasks.md` X-02
- スコープ: `plugwith info` / `plugwith scan` の probe 子プロセス管理

## 目的

外部プラグインの probe がハングしたり、プラグインが起動した補助プロセスが
標準出力・標準エラー・結果用 fd を握ったままになったりしても、
`plugwith` 全体が待ち続けないようにする。

`docs/tasks/done/2026-12-27_001_current-tasks.md` の X-02 は次の 4 点を問題として挙げていた。

1. `exec.CommandContext` は直接の子プロセスしか kill しないため、孫プロセスが
   残り得る。
2. `Cmd.WaitDelay` が未設定のため、孫プロセスが stdout / stderr を継承すると
   `cmd.Wait` が戻らない。
3. 結果用 fd 3 を `io.Copy` で読んでいるが、読み取りに期限がなく、孫プロセスが
   fd 3 を握ると `<-readDone` が戻らない。
4. `__probe` は fd 3 が使えない場合に stdout へフォールバックするため、
   直接実行時はプラグイン出力が JSON を壊し得る。

## 変更内容

### `runtime/standalone/sandbox.go`

- probe 用のタイムアウト値を整理した。
  - `probeWaitDelay = 2s`: `cmd.Wait` が stdout / stderr のパイプを待つ上限。
  - `probeDrainTimeout = 500ms`: fd 3 の読み取りを打ち切る上限。
  - `probeTimeouts` と `withDefaults()` を追加し、テストでは短い値を使える
    ようにした。
- `probePlugin` から probe の実行部分を `probeWithExecutable` として分離した。
  - 本番は `os.Executable()` を渡す。
  - テストはシェルスクリプトを probe 子プロセスとして渡せる。
- probe 子プロセスを専用プロセスグループに入れ、
  `cmd.Cancel` でプロセスグループ全体へ `SIGKILL` を送るようにした。
- `cmd.WaitDelay` を設定し、孫プロセスが stdout / stderr を握っていても
  `cmd.Wait` が有界時間で戻るようにした。
- `cmd.Start()` の直後に親側の fd 3 書き込み端を閉じるようにした。
  - 子プロセスとその孫が fd 3 を閉じた時点で EOF を観測できる。
- `cmd.Wait()` の後に probe のプロセスグループを kill する。
  - 子プロセスが正常終了していても、残った補助プロセスを回収する。
  - setsid / setpgid でグループを脱出した孫は対象外だが、後述のパイプ期限で
    probe 自体はハングしない。
- fd 3 の読み取りを `readProbeResult` に集約し、`SetReadDeadline` で期限を
  付けた。
  - 期限までに読めたデータは保持する。
  - 期限をサポートしない環境では Read 側を Close して goroutine を
    アンブロックするフォールバックを持つ。
- 結果が空の場合と JSON が不正な場合を分けてエラーにした。
  - 子プロセスの終了エラーがある場合は `%w` で保持する。
  - タイムアウトは `context.DeadlineExceeded` を wrap し、`errors.Is` で
    判定できるようにした。
- `os.Executable()` に失敗した場合は in-process probe へ戻さず、エラーにした。
  - in-process probe は kill できないため、隔離できない状況では fail-closed
    とする。
- `__probe` は `PLUGWITH_PROBE_CHILD=1` が設定されている場合だけ結果を
  書けるようにした。
  - 親は `probeChildEnvironment()` で既存の同名環境変数を除去してから
    `=1` を設定する。
  - 直接実行時は fd 3 の内容ではなく「plugwith の子プロセスではない」ことを
    エラーとして返す。
- stdout へのフォールバックを削除した。
  - 結果は fd 3 のみ。
  - プラグインの stdout / stderr は従来どおり `limitWriter` で破棄し、
    `-debug` 時だけ stderr に流す。

### `runtime/standalone/probe_process_unix.go`

- `configureProbeProcess` で `SysProcAttr{Setpgid: true}` を設定する。
- `killProbeProcess` で `syscall.Kill(-pid, SIGKILL)` を実行する。
  - グループがまだ存在しない、または既に消えている `ESRCH` では、
    直接プロセスへの kill にフォールバックする。
  - 既に終了済みの場合は `os.ErrProcessDone` を返し、`Cmd.Cancel` の契約に
    合わせる。

### `runtime/standalone/probe_process_other.go`

- 非 unix 向けのフォールバック。
  - プロセスグループは使わず、直接の子プロセスだけを kill する。
  - fd 3 と stdout / stderr の期限は unix と同じく `sandbox.go` 側で有効。

### `runtime/standalone/run.go`

- `-timeout 0` がタイムアウト無効であることを usage に明記した。

## テスト

追加したテスト:

- `runtime/standalone/sandbox_test.go`
  - `TestMain` で probe 子プロセスモードを処理し、probe 子プロセスの
    ネイティブフィクスチャをビルドする。
  - `TestProbeTimeoutsDefaults`: 本番の上限値と `withDefaults()`。
  - `TestProbePluginValidVST2`: 正常な VST2 fixture の probe。
  - `TestProbePluginMissingPluginIsReported`: 存在しないプラグインの
    エラー伝播。
  - `TestProbePluginTimeoutKillsHangingPlugin`: `VSTPluginMain` が戻らない
    プラグインを 250ms で打ち切り、`context.DeadlineExceeded` を wrap する
    ことを確認。
  - `TestRunProbeChildRejectsDirectExecution`: `__probe` を直接実行しても
    stdout に何も出さず、plugwith の子プロセスではない旨のエラーになること。
  - `TestRunProbeChildWritesResultToFD3`: fd 3 に渡した一時ファイルへ JSON を
    書き、Wire 形式と stdout が空であることを確認。
  - `TestProbeChildEnvironmentHasSingleMarker`: 子プロセス用環境変数が重複
    しないこと。
- `runtime/standalone/sandbox_script_test.go`（`//go:build unix`）
  - `TestProbeWithExecutableDecodesScriptedResult`: fd 3 の JSON をデコード。
  - `TestProbeWithExecutableIgnoresPluginOutput`: stdout / stderr のノイズが
    結果を壊さないこと。
  - `TestProbeWithExecutableWithoutTimeout`: タイムアウト無効時の正常終了。
  - `TestProbeWithExecutableVeryShortTimeout`: 期限切れ直前の Start でも
    `context.DeadlineExceeded` を返すこと。
  - `TestProbeWithExecutableReportsChildExitFailure`: 子プロセスの終了コードと
    `*exec.ExitError` の保持。
  - `TestProbeWithExecutableRejectsInvalidJSON`: 不正 JSON の拒否。
  - `TestProbeWithExecutableRejectsEmptyOutput`: 空出力の拒否。
  - `TestProbeWithExecutableTimesOutAndKillsProcessGroup`: 孫プロセスが
    定期書き込みを続けるケースで、タイムアウト後に孫が停止していること。
  - `TestProbeWithExecutableChildExitWithInheritedPipesDoesNotHang`: 直接の子が
    終了しても孫が stdout / stderr / fd 3 を握るケースで、`exec.ErrWaitDelay`
    を wrap して有界時間で戻り、孫も停止すること。
  - `TestReadProbeResultHonorsDeadline`: fd 3 の読み取り期限と、期限までに
    読めたデータの保持。
  - `TestReadProbeResultReturnsBufferedDataAtEOF`: EOF 時は期限を待たずに
    バッファ済みデータを返すこと。
- `runtime/standalone/probe_process_unix_test.go`
  - `TestConfigureProbeProcessSetsOwnProcessGroup`: `Setpgid` の設定。
  - `TestKillProbeProcessNilProcess`: nil プロセスの扱い。
  - `TestKillProbeProcessAlreadyExited`: 終了済みプロセスの扱い。
- `runtime/standalone/testdata/hang.c`
  - `VSTPluginMain` が永久に戻らない VST2 fixture。probe のタイムアウトを
    ネイティブプラグインで検証する。

## 検証

実行したコマンド:

```console
CGO_LDFLAGS=-L/lib go test ./runtime/standalone/ -count=1 -v
CGO_LDFLAGS=-L/lib go test ./runtime/standalone/ -short -count=1
CGO_LDFLAGS=-L/lib go test ./runtime/standalone/ -count=1 -race
CGO_LDFLAGS=-L/lib go test ./... -short -count=1
CGO_LDFLAGS=-L/lib go test ./... -count=1
CGO_LDFLAGS=-L/lib go vet ./...
gofmt -l runtime/standalone
```

結果:

- `runtime/standalone` の全テスト、`-short`、`-race` がすべて成功。
- `./...` の `-short` と通常実行がすべて成功。
- `go vet ./...` 成功、`gofmt` 差分なし。
- 反復実行（`-count=5`、`-race -count=2`）でも flaky なし。

実バイナリでの確認:

- `hang.c` を `.so` にビルドし、`plugwith info -timeout 500ms hang.so` を実行。
  - 約 0.544 秒で exit 1。
  - `timed out after 500ms, the plugin may be hanging: context deadline exceeded`
    を表示。
  - `__probe` を含む残留プロセスなし。
- 正常な `gain.c` fixture は約 0.059 秒で成功し、通常経路に追加遅延なし。
- 孫プロセスが fd 1 / 2 / 3 を握るケース:
  - 親がハング: 約 0.54 秒でタイムアウトし、孫も kill。
  - 親は正常終了: 約 2.05 秒（`WaitDelay`）で JSON を返し、孫も kill。
- 孫が setsid して fd 3 のみ握るケース: 約 0.56 秒（ドレイン期限）で復帰。
- 孫が setsid して stdout / stderr を握るケース: 約 2.57 秒で復帰。

### Caster による独立検証

subagent Caster に 2 回の独立検証を実施させ、最終判定 **合格** を得た。

1 回目:

- `-v` / `-short` / `-race` / `./... -short` / `./...` / vet / gofmt がすべて成功。
- 実バイナリでハング、孫プロセス、fd 3、setsid 脱出、直接実行、stdout ノイズ、
  `scan` を確認。
- 判定は合格。残課題は Low のみ:
  - 親への SIGINT / SIGTERM 時の probe 子プロセスの孤児化。
  - setsid / setpgid で脱出した孫はグループ kill の対象外。
  - `-timeout 0` の境界。
  - テストの許容時間が 10 秒と広い箇所がある。
  - `sandbox_script_test.go` に unix build tag がない。

1 回目の指摘を受けて、次を追加修正した。

- `sandbox_script_test.go` に `//go:build unix` を付与し、
  `fastProbeTimeouts` を同ファイルへ移動。
- グループ kill のコメントを正確化（setsid 脱出は対象外、パイプ期限で probe は
  有界）。
- テストの許容時間を 5 秒へ短縮。
- `-timeout 0` の無効を README と usage に明記。
- `docs/tasks/done/2026-12-27_001_current-tasks.md` の優先順位・完了済み・実装順序を更新。

2 回目:

- 追加修正 1〜5 の反映を確認。
- 全テスト、`-race`、`go vet`、`gofmt`、実バイナリのハング確認を再実行。
- `probe_process_other.go` は一時モジュールで Windows 向け build / vet を確認。
- 判定は合格。新規のブロッキング欠陥なし。

## 既知の制限と残課題

- 親プロセスが SIGINT / SIGTERM で終了した場合、probe 子プロセスが孤児として
  残り得る。`cmd.Cancel` は context 経由のみで、シグナル転送は未実装。
- setsid / setpgid でプロセスグループを脱出した孫はグループ kill の対象外。
  probe 自体は fd 3 / stdout / stderr の期限で有界。
- `-timeout 0` はタイムアウト無効。負値も同じ判定で無効になるが、負値専用の
  文言はない。
- 子プロセスが stdout / stderr を握る場合は最大 2 秒、fd 3 だけを握る場合は
  最大 0.5 秒の追加待ちが発生する。
- `probe_process_other.go` の実機動作は未検証。既存の `lib/vst2` 依存により、
  非 Linux 向けの in-tree クロスビルドはできない。
- `readProbeResult` の「期限非対応プラットフォーム」フォールバックは Linux では
  到達しないため未実行。
- `killProbeProcess(-pid)` は PID / PGID 再利用の理論的競合を持つ。実運用上の
  確率は無視できる。
- `arion-compose.nix`、`.tmp-arion-docker-compose*.yaml`、`AGENTS.md` は今回の
  作業前から存在した無関係な差分・未追跡ファイルのため、コミット対象外。
