# X-01 形式判定を `format.Detect` へ集約

- 日付: 2026-12-13
- ブランチ: `tasks-p1`
- 対応項目: `docs/tasks/done/2026-12-27_001_current-tasks.md` X-01
- スコープ: `format`、`format/vst3`、`runtime/standalone`、`runtime/jack`、
  `runtime/pluginhost`、`README.md`、`docs/tasks/done/2026-12-27_001_current-tasks.md`

## 目的

X-01 は、VST2 / VST3 / CLAP の形式判定が standalone / JACK / pluginhost の
3 箇所に重複し、同じパスでも runtime によって結果が変わる問題。

調査時点では次の状態だった。

- `runtime/standalone/sandbox.go` の `probeInProcess` は
  `isCLAPPath` → `isVST3Path` → それ以外 VST2 の順。`isVST3Path` は
  `LooksLikeVST3` なので、拡張子のない `.so` に `GetPluginFactory` があると
  VST3 を選んだ。
- `runtime/jack/run.go` と `runtime/pluginhost/pluginhost.go` の
  `detectFormat` は `.clap` / `.vst3` 拡張子を優先し、それ以外は
  VST2 → CLAP → VST3 の `Preflight` 順。
- 拡張子のない `.so` が VST2 と VST3 の両方の入口を持つ場合、standalone は
  VST3、JACK / pluginhost は VST2 と判定した。CLAP の入口を持つ `.so` も
  standalone では CLAP にならなかった。

## 実装

### `format/detect.go`（新規）

- 全 runtime 共通の `Detect(path) (Result, error)` を追加した。
- 公開型:
  - `Format`: `Unknown` / `VST2` / `VST3` / `CLAP`。`String()` は
    report / JSON と同じ `VST2` / `VST3` / `CLAP` を返す。
  - `Evidence`: `EvidenceExtension` / `EvidenceBundle` /
    `EvidenceEntryPoint`。
  - `Result{Format, Evidence, Detail}`: 判定結果と根拠を持つ。`Detail` は
    小文字化した拡張子、VST3 バンドルパス、またはエントリポイント名。
  - `ErrNotPlugin`: 判定失敗をラップする sentinel error。
- 判定規則:
  - `.clap` / `.vst3` 拡張子（大小文字無視）を優先する。拡張子で決まった
    場合は preflight せず、存在確認・ELF 検証は各形式の `Open` / `Probe` に
    任せる。これにより `info` の probe も、欠損や不正なファイルをその形式の
    ローダのエラーとして報告できる。
  - それ以外は VST2 → CLAP → VST3 の順に既存の `Preflight` を呼ぶ。VST2 は
    `VSTPluginMain`、CLAP は `clap_entry`、VST3 は `GetPluginFactory` を見る。
  - VST2 を最初にするのは、拡張子のない Linux の `.so` が最も VST2 らしい
    ため。VST3 は通常 `.vst3` バンドル経由で拡張子規則に拾われる。
  - VST3 の `Preflight` がディレクトリを受け入れた場合は
    `EvidenceBundle` として扱う。
  - 拡張子の導出前に `filepath.Clean` を適用し、シェル補完で付きやすい
    末尾セパレータ（`x.vst3/`, `x.clap//`）でも拡張子規則を効かせる。
  - 判定失敗は `ErrNotPlugin` をラップし、VST2 / CLAP / VST3 の各
    `Preflight` が失敗した理由を 1 行に並べる。

### `runtime/standalone`

- `probeInProcess` は `format.Detect` の `Format` で CLAP / VST3 / VST2 の
  probe を選ぶ。検出失敗時は format を `unknown` としたエラー応答を返す。
- `isCLAPPath` / `isVST3Path` / `formatOf` を削除した。
- `runScan` は `infos[0].CLAP != nil` で「CLAP scanning is not implemented
  yet」を判定する。これにより拡張子なしの CLAP `.so` でも同じエラーが
  出る（旧実装は黙って捨てた）。
- usage の形式判定説明を、拡張子優先と VST2 → CLAP → VST3 の順に更新した。

### `runtime/jack` / `runtime/pluginhost`

- ローカルの `detectFormat`、`pluginFormat` / `hostedFormat` enum を削除し、
  `format.Detect` の `Format` で分岐するようにした。
- 不要になった `format/clap`、`format/vst2`、`format/vst3` の import を
  整理した。

### ドキュメント

- `README.md`: JACK の形式判定説明、構成ツリー、`format` パッケージ節、
  JACK / pluginhost の `format.Detect` 利用を追記した。
- `docs/tasks/done/2026-12-27_001_current-tasks.md`:
  - X-01 をチェックリストと推奨タスクで完了にした。
  - §4 に実装・検証・残スコープを追加し、§5.1 の未解決詳細から削除した。
  - X-10 / X-12 / T-02 から「形式判定が 3 箇所」「`detectFormat`」という
    古い記述を除いた。
  - X-29 は X-01 完了後も `Preflight` のプラットフォーム判定が未統一である
    ことを明記した。

## テスト

`format/detect_test.go`（新規）:

- C コンパイラで、`VSTPluginMain` / `clap_entry` / `GetPluginFactory` の
  組み合わせだけをエクスポートする ELF 共有ライブラリを生成する。
  preflight は動的シンボルだけを見るため、エントリポイントを呼ばない
  スタブで判定を検証できる。
- 拡張子が優先されること、大文字拡張子、`.vst3.clap` の優先、拡張子で
  決まった場合は内容を見ないこと、末尾セパレータを検証する。
- エントリポイントの優先順位（VST2 → CLAP → VST3）を、単一シンボルと
  複数シンボルの組み合わせで検証する。
- 拡張子なし VST3 バンドルが `EvidenceBundle` になることを検証する。
- 空パス、存在しないファイル、テキスト、通常ディレクトリが
  `ErrNotPlugin` になり、ゼロ値の `Result` を返すことを検証する。
- 判定失敗のエラーが VST2 / CLAP / VST3 の各理由とパスを含むことを検証する。
- `Format.String()` と `Evidence.String()` の値を検証する。

既存テスト:

- `runtime/standalone` の VST2 probe、タイムアウト、fd 3 のテストが
  `format.Detect` 経由でも成功することを確認した。
- `runtime/jack` / `runtime/pluginhost` の既存テストで回帰がないことを
  確認した。

## 検証

- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 全パッケージ成功。
- `CGO_LDFLAGS=-L/lib go test -race ./format ./runtime/standalone ./runtime/jack ./runtime/pluginhost -count=1`:
  成功。
- `CGO_LDFLAGS=-L/lib go test -short ./... -count=1`: 成功。
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功。
- `gofmt -l .`: 出力なし。
- `CGO_LDFLAGS=-L/lib go build -buildmode=c-shared -o /tmp/plugwith-vst2.so ./cmd/plugwith-vst2` /
  `.../plugwith-vst3.so ./cmd/plugwith-vst3`: 成功。
- `detectFormat` / `isCLAPPath` / `isVST3Path` / `formatOf` / 旧形式 enum が
  残っていないこと、`format.Detect` の呼び出しが 3 runtime だけであることを
  `grep` で確認した。
- Caster による独立検証:
  - 1 回目: 合格。`go test ./...`、`-race`、`-short`、`go vet`、
    `gofmt -l`、c-shared ビルド 2 種が成功。CLAP フィクスチャの `.so` を
    standalone / JACK で同じ CLAP と判定すること、3 形式の失敗理由の列挙、
    X-03 の scan 挙動維持を実バイナリでも確認。非ブロッカーとして
    `format/vst3.LooksLikeVST3` の stale コメント、末尾セパレータ、
    `-short` のネイティブフィクスチャ SKIP、standalone の probe 分岐テスト
    不足を指摘。
  - 対応: 末尾セパレータを `filepath.Clean` で修正して回帰テストを追加し、
    `LooksLikeVST3` のコメントを更新した。`-short` の SKIP と standalone
    probe 分岐のテストは X-01 のスコープ外（T-01 / T-03）として残した。
  - 2 回目: 合格。`filepath.Clean` を外すと追加テストが失敗すること、
    CLI / pluginhost でも `x.vst3/` / `x.clap/` が拡張子で確定すること、
    コメント変更がコード差分を含まないこと、回帰がないことを確認。
    `format.Detect` のステートメントカバレッジは 100%。
  - 2 回目の非ブロッカー: 拡張子なし **ファイル** + 末尾 `/` は
    `ErrNotPlugin` のまま（OS の `stat` も失敗するため対応不要と判断）、
    `runScan` の CLAP 分岐のテストが未追加（T-01）。

## 残スコープ

- 拡張子で決めたパスは `Detect` では preflight しない。存在確認と ELF 検証は
  各形式の `Open` / `Probe` が行う。
- 非 Linux の `Preflight` と `Open` のプラットフォーム判定は X-29 のまま。
- `-short` ではネイティブ ELF フィクスチャを使うエントリポイント / バンドル
  のテストが SKIP する。既存のネイティブフィクスチャテストと同じ扱い。
- `runtime/standalone` の CLAP / VST3 probe 分岐と `runScan` の CLAP 分岐の
  ランタイムテストは X-03 / T-01 の範囲。
- `format/vst3.LooksLikeVST3` と `lib/clap.LooksLikeCLAP` は非テストコード
  からの呼び出し元がなくなった。API としては残している。
- 実サードパーティプラグイン、実 JACK サーバ、実 DAW、非 Linux では未検証。
