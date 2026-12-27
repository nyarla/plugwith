# V3-05 VST3 ラッパーのロード失敗を隠さない

- 日付: 2026-12-12
- ブランチ: `tasks-p0`
- 対応項目: `docs/tasks/done/2026-12-27_001_current-tasks.md` V3-05
- スコープ: `runtime/vst3plugin`、`docs/tasks/done/2026-12-27_001_current-tasks.md`

## 目的

V3-05 は、VST3 ラッパーが内部プラグインのロード失敗を `NewNull` の
パススルーで隠し、`Initialize` / `SetState` が成功を返す問題。外側の
VST3 ホストには初期化・state 復元が成功したように見えるため、実際には
2 in / 2 out の無加工パススルーが動き、音が変わらない原因が分からなかった。

調査時点の実装は次のとおり。

- `ensureHostLocked` は `pluginhost.Open` の失敗時に
  `pluginhost.NewNull("plugwith-vst3 (load failed)")` を設定するだけで、
  エラーを保持しなかった。
- `Initialize` は `b.host != nil` だけで true を返していた。
- `SetState` は `NewNull.SetChunk` が nil を返すため true を返していた。
- ファクトリ照会用の `templateState` も、`globalDescription` で発生した
  ロード失敗を捨てていた。

## 実装

### `runtime/vst3plugin/bridge.go`

- `Bridge.hostErr` を追加した。ロード失敗時も `b.host` にはパススルーの
  `NewNull` を残し、全 export が nil 参照にならない従来の安全性は維持する。
  ただし `hostErr` に失敗理由を保持し、外側ホストへは成功として返さない。
- `templateState.err` を追加した。`globalDescription` が
  `pluginhost.Open` に失敗したときのエラーを保持し、`takeTemplateHost` が
  host と一緒に返す。ファクトリ照会用に作られた失敗済みインスタンスを
  最初の component / controller が採用しても、`Initialize` は false を返す。
  この経路のログは従来どおり `globalDescription` の
  `cannot inspect <path>: <err>` が担う。
- `ensureHostLocked` は、直接 `pluginhost.Open` した場合の失敗を
  `fmt.Errorf("cannot load %s: %w", ...)` として `b.hostErr` に保存する。
  既存の `cannot load <path>: <err>` ログは維持した。
- `Initialize` は `b.host != nil && b.hostErr == nil` を返すようにした。
  未設定（`cfg.Plugin == ""`）の意図的なパススルーと、正常にロードできた
  プラグインは従来どおり true。ロード失敗だけを false にする。
- `SetState` は state 選択の検証（X-14）の後、表示名のマージ・パラメータ
  フォールバック・内部 chunk の適用より前に `hostErr` を確認するように
  した。拒否時は `cannot restore wrapper state: <load error>` をログし、
  表示名・パラメータ・chunk・automation / control キュー・
  `lastParamChanges` を一切変更しない。
- `takeTemplateHost` の戻り値を `(pluginhost.Hosted, error)` へ変更した。
  採用時に `templateState.err` を読み出してクリアする。

### テスト

- `runtime/vst3plugin/load_failure_test.go`（新規）
  - `TestInitializeRejectsInnerLoadFailure`: 直接ロード失敗で `Initialize`
    が false、パススルーは残る、`hostErr` とログに失敗が残る、2 回目も
    false を確認する。
  - `TestInitializeKeepsUnconfiguredWrapperUsable`: 未設定のパススルーは
    `hostErr == nil` で `Initialize` が true。
  - `TestInitializeKeepsLoadedWrapperUsable`: ロード済み host は true。
  - `TestSetStateRejectsInnerLoadFailure`: ロード失敗時の state 復元が
    false になり、表示名を変更しないことを確認する。
  - `TestSetStateLoadFailureKeepsTheBridgeUntouched`: ロード済みスタブに
    `hostErr` を立て、state がパラメータ 0.9・chunk・表示名を適用せず、
    automation / control キューと `lastParamChanges` を保持することを
    確認する。ロード失敗の確認が適用処理より前にあることを固定する。
- `runtime/vst3plugin/load_failure_integration_test.go`（新規）
  - c-shared の `plugwith-vst3.so` をビルドし、`PLUGWITH_VST3_PLUGIN` に
    存在しないパスを設定して `vst3host.Open` を呼ぶ。ファクトリ照会用の
    template host を採用する経路で `failed to initialize component` に
    なることを確認する。
- `runtime/vst3plugin/state_selection_test.go`
  - `TestSetStateNeverLoadsFromState` の後半を、旧来の「パススルーへの
    state 復元成功」から「設定パスと一致していてもロード失敗なら false」へ
    更新した。foreign パスがログにも開かれないことは引き続き確認する。

### ドキュメント

- `docs/tasks/done/2026-12-27_001_current-tasks.md`
  - V3-05 を解決済み節へ移し、`hostErr` / `templateState.err` の保持と
    `Initialize` / `SetState` の拒否条件を記録した。
  - 3.3.1 / 3.3.5 の V3-05 を `[x]` にした。
  - P0 の複合項目を `X-11 + X-33` に更新し、V3-05 が解決済みであることを
    明記した。
  - X-24 のラッパーテストギャップから V3-05 を外し、ユニットテストと
    c-shared 結合テストで検証済みに更新した。

## 検証

- `CGO_LDFLAGS=-L/lib go test ./runtime/vst3plugin -count=1`: 成功。
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`: 全パッケージ成功。
- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 全パッケージ成功
  （ネイティブフィクスチャ・c-shared 結合テストを含む。Caster 実行）。
- `CGO_LDFLAGS=-L/lib go test ./runtime/vst3plugin -count=1 -race`: 成功。
- `CGO_LDFLAGS=-L/lib go test ./runtime/vst3plugin -count=1 -shuffle=on`
  （3 回）: 成功。`templateState` がプロセス全体で共有されるため、
  テスト順序への依存がないことも確認した。
- `CGO_LDFLAGS=-L/lib go vet ./runtime/vst3plugin`: 成功。
- `gofmt -l runtime/vst3plugin`: 出力なし。
- Caster による独立検証:
  - 1 回目: `RESULT: PASS`。直接 / template 両経路の失敗保持、
    `Initialize` / `SetState` の false、未設定・ロード済みの true、
    state 拒否時の無変更、X-14 の維持、Close / template 採用の回帰、
    `-race` / `-shuffle` を確認。5 つの一時変異（復元済み）で新テストが
    修正前に失敗することを確認した。
  - 指摘された非ブロッカー: control キューと `lastParamChanges` の
    未アサート、直接ロード成功時に `hostErr` を明示的にクリアしない
    防御性、`initialized` の意味、未追跡テストのコミット漏れ注意、
    c-shared ビルドテストの CI コスト、空白のみの設定パスの重複判定。
  - 2 回目（デルタ再テスト）: `RESULT: PASS`。control キューと
    `lastParamChanges` のアサーションを追加し、`hostErr` チェックより前に
    キューをクリアする変異を単独で検出できることを確認。本番コードは
    1 回目 PASS 時と同一（SHA-256 一致）で、テストと docs 1 行だけの差分。

## 残スコープ

- X-11（`Bridge.Close` が `closed` を立てない）と X-33
  （`lib/vst3.SetState` の失敗時 pending automation）は未対応。P0 の
  複合項目は `X-11 + X-33` として残した。
- 直接ロード成功時に `b.hostErr` を明示的に nil クリアする防御は未実施。
  現状は `ensureHostLocked` が `b.host != nil` で早期 return し、
  `b.host = nil` にするのは `Close` だけ、その `Close` は `releaseBridge`
  がレジストリから削除した後にしか呼ばないため、stale な `hostErr` で
  正常なプラグインを拒否する経路はない。X-11 で Close 後の再初期化を
  許す場合は同じ箇所で整理が必要。
- `initialized` は依然として書き込み専用で、ロード失敗時も true になる。
  V3-05 の戻り値には影響しない。X-11 の `Close` 状態整理と合わせて
  見直す。
- 実 DAW（VST3 ホスト）での「内部プラグインが見つからないプロジェクト」
  の読み込みは未検証。c-shared ラッパーを `format/vst3` で開く結合テストで
  初期化失敗までは確認した。
