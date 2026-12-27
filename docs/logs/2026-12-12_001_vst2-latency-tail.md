# V2-13 VST2 の latency / tail を Info・ラッパー・JACK へ公開

- 日付: 2026-12-12
- ブランチ: `task-v2-13`
- 対応項目: `docs/tasks/done/2026-12-27_001_current-tasks.md` V2-13
- スコープ: `format/vst2`、`lib/vst2` のテストフィクスチャ、
  `runtime/pluginhost`、`runtime/vst2plugin`、`runtime/jack`、
  `runtime/standalone`、`README.md`、`docs/tasks/done/2026-12-27_001_current-tasks.md`

## 目的

V2-13 は、VST2 の `AEffect.InitialDelay` と `effGetTailSize` を
`format/vst2.Info`、VST2 / VST3 ラッパー、JACK クライアントへ一貫した形で
公開する項目。X-27 の時点で API と一部の配線は入っていたが、次の点が
残っていた。

- 正規化が `format/vst2`、`runtime/pluginhost`、`runtime/jack` に分散して
  おり、負値・未知テール・`uint32` 超過の解釈が揃っていない。
- `format/vst2.Host` が `audioMasterGetInputLatency` /
  `audioMasterGetOutputLatency` に答えない。
- 境界値（負値、0、1、`UINT32_MAX`、ヘッダ不可）の回帰テストが不足。
- `docs/tasks/done/2026-12-27_001_current-tasks.md` の V2-13 が一部対応のまま残っている。

## 実装

### `format/vst2`

- `latency.go` を追加し、`normalizeLatencySamples` /
  `normalizeTailSamples` を実装した。
  - 負の latency / tail は 0（遅延・テールなし）とする。
  - `effGetTailSize == 1` は VST2 の unknown/unbounded tail として
    `^uint32(0)` に正規化する。VST3 の `kInfiniteTail`、CLAP の
    `UINT32_MAX` と同じ表現。
  - `uint32` に収まらない tail は truncate せず sentinel に clamp する。
    `UINT32_MAX` 自体は sentinel と同じビットになるため区別できない旨を
    コメントに残した。
  - 32-bit ホストでは `lib/vst2.TailSize()` の `int` 変換で
    `UINT32_MAX` が -1 になり「テールなし」に落ちる制約を明記した。
- `Instance.inspect` は `EffectHeader` のスナップショットから latency を
  取得するようにした。tail は dispatch だけで取得できるため、
  `EffectHeader` のブロック外へ移し、AEffect ヘッダが読めない場合でも
  `Info.TailSamples` を埋めるようにした。
- `Host` に `InputLatency` / `OutputLatency` を追加し、
  `HostGetInputLatency` / `HostGetOutputLatency` に返すようにした。
  これらはホスト自身の入出力遅延であり、プラグインの
  `AEffect.InitialDelay` とは別物。JACK / standalone では既定の 0 が正しく、
  VST2 ラッパーは既存の `ForwardHost` で外側ホストへ転送する。
- `Info` のコメントを更新し、latency はヘッダ不可時に nil、tail は
  dispatch 結果から常に埋まることを明記した。

### `runtime/pluginhost`

- `vst2Hosted.Latency()` / `Tail()` は、開いた時点の `format/vst2.Info` の
  正規化済みの値を使うようにした。tail の `^uint32(0)` は
  `InfiniteTail` に変換する。close 後は `ok=false` を返す。
- `samplesToInt` を追加し、VST2 / VST3 / CLAP の `Hosted.Latency()` /
  `Tail()` で `uint32` を `int` へ変換するときに MaxInt へ clamp する。
  32-bit で `MaxInt32` 超が負値へラップするのを防ぐ。

### `runtime/vst2plugin`

- `AEffect.initialDelay` の設定を `clampInitialDelay` に集約した。
  `Hosted.Latency()` が未知・負値なら 0、`MaxInt32` 超なら `MaxInt32` に
  clamp する。内部 VST3 / CLAP の `uint32` latency が int32 へ
  ラップアラウンドしない。
- `effGetTailSize` は従来どおり `Hosted.Tail()` を使い、有限値はその値、
  無限・不明は VST2 の unknown 規約 `1`、テールなしは `0` を返す。

### `runtime/jack`

- VST2 ランタイムに `latency *uint32` を保持し、起動メッセージと
  `applyLatency` の両方で `Info.LatencySamples` を使うようにした。
- 重複していた `instLatency` を削除し、正規化の情報源を
  `format/vst2.Info` に一本化した。

### テストフィクスチャ

- `format/vst2/testdata/gain.c` と `lib/vst2/testdata/plugin.c` に、
  `PW_TEST_OVERRIDE=1` のときだけ有効になるテスト用の上書きを追加した。
  - `PW_TEST_INITIAL_DELAY`
  - `PW_TEST_TAIL_SIZE`
  - `PW_TEST_BAD_MAGIC`
- 外部シェルで `PW_TEST_*` が export されていても、既存テストの既定値
  （latency 42 / tail 321）が変わらないようにした。既定値を期待する
  テストは `PW_TEST_OVERRIDE=""` を明示し、境界値テストは
  `PW_TEST_OVERRIDE=1` と必要な値を明示する。

### ドキュメント

- `README.md` の VST2 `info` 出力例に `Latency:` / `Tail:` を追加した。
- `docs/tasks/done/2026-12-27_001_current-tasks.md` の V2-13 を全箇所 `[x]` にし、詳細節を
  対応済みとして書き直した。負値・未知テール・`uint32` 超過・
  int32 / 32-bit clamp・ヘッダ不可時の tail を明記した。

## テスト

追加・更新した回帰テスト:

- `format/vst2/latency_test.go`
  - `normalizeLatencySamples`: 負値、0、1、有限値。
  - `normalizeTailSamples`: 負値、0、1（無限）、有限値、`UINT32_MAX`、
    `UINT32_MAX + 1`。
- `format/vst2/inspect_test.go`
  - フィクスチャの `initialDelay` / `effGetTailSize` を境界値へ差し替え、
    `Info` の正規化を確認。
  - bad magic で `HeaderAvailable=false`、`LatencySamples=nil`、
    `TailSamples=321` になることを確認。
- `format/vst2/host_test.go`
  - `InputLatency` / `OutputLatency` の既定 0、設定値、負値 clamp。
- `runtime/pluginhost/hosted_state_test.go`
  - VST2 `Hosted.Latency()` / `Tail()` の負値・0・無限テール・有限値。
- `runtime/pluginhost/samples_test.go`
  - `samplesToInt` の通常値と `UINT32_MAX` clamp。
- `runtime/vst2plugin/plugin_test.go`
  - `clampInitialDelay` の未知・負値・0・有限値・MaxInt32・MaxInt32+1。
  - 32-bit でコンパイルできない定数変換を避けるため、
    `MaxInt32+1` ケースは `int64` 変数を経由して `IntSize == 64` の
    ときだけ追加する。
- `runtime/standalone/vst2_test.go`
  - 有限 latency / tail、無限テール、不明値の表示。
- `lib/vst2/plugin_test.go`
  - 既定値テストで `PW_TEST_OVERRIDE=""` を明示し、外部環境の
    テスト上書きから隔離。

## 検証

- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 全パッケージ成功。
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功。
- `gofmt -l .`: 出力なし。
- `CGO_LDFLAGS=-L/lib go test -race ./format/vst2 ./runtime/pluginhost ./runtime/jack ./runtime/vst2plugin ./runtime/standalone -count=1`: 成功。
- `PW_TEST_BAD_MAGIC=1`、`PW_TEST_TAIL_SIZE=1 PW_TEST_INITIAL_DELAY=-5`、
  `PW_TEST_OVERRIDE=1` を export した状態でも全パッケージ成功。
- `CGO_LDFLAGS=-L/lib go build -buildmode=c-shared` で
  `plugwith-vst2.so` / `plugwith-vst3.so` のビルド成功。
- Caster による独立検証:
  - 1 回目: 合格。env 衛生、負値 latency テスト、bad magic 自動テスト、
    `UINT32_MAX` の扱いなどの改善提案。
  - 2 回目: 合格。`PW_TEST_BAD_MAGIC` 併用時の env 漏れと 32-bit の
    定数オーバーフローを指摘。
  - 3 回目: 不合格。`int(int64(1) << 31)` が 32-bit で定数オーバーフロー
    になることを最小再現で確認。
  - 修正後 4 回目: 合格。`GOARCH=386` の最小再現で旧式のコンパイルエラーと
    新式のビルド成功を確認。全必須コマンド、境界値ハーネス、CLI E2E が成功。
- 32-bit 実ビルドは環境に 32-bit libc ヘッダがなく、また上流
  `pipelined.dev/audio/vst2` 自体が 386 で型検査できないため未実行。
  定数オーバーフローと `samplesToInt` は `GOARCH=386` の最小再現で確認した。
- JACK 実サーバ上の `jack_port_set_latency` は環境に JACK デーモンが
  ないため未検証。文字列化と `applyLatency` の分岐は単体テストで確認した。

## 残スコープ

- `audioMasterGetInputLatency` / `OutputLatency` はホスト自身の遅延を返す
  API として実装した。プラグインの `InitialDelay` を返す API ではない。
  JACK / standalone は 0、VST2 ラッパーは外側ホストへフォワードする。
- VST2 の `effGetTailSize == 1` は unknown/unbounded として無限テールに
  正規化する。1 サンプルの有限テールと区別できない VST2 の規約上の
  曖昧さが残る。
- `Hosted.Latency()` / `Tail()` は Open 時の `Info` スナップショットを返す。
  VST2 の `InitialDelay` / `effGetTailSize` が `effOpen` 後に変わる
  プラグインでは追従しない。VST2 では通常不変であり、VST3 の
  `restartComponent` 対応は V3-11 の範囲。
- 32-bit ホストでは `lib/vst2.TailSize()` の `int` 変換により
  `UINT32_MAX` が -1 として届き「テールなし」になる。完全な対応には
  `lib/vst2` の tail API を `uint32` / `int64` へ変更する必要がある。
- `PW_TEST_OVERRIDE=1` を外部環境で export したまま他の `PW_TEST_*` も
  併用すると、フィクスチャを使う一部パッケージのテストが影響を受ける。
  通常の CI と本検証のシナリオでは問題ない。恒久的には各パッケージの
  `TestMain` でテスト用 env を初期化するのが望ましい。
