# ラッパー state からの任意プラグイン・パス再ロードの禁止

- 日付: 2026-12-05
- ブランチ: `fix-safety-issues`
- 対応項目: `docs/tasks/done/2026-12-27_001_current-tasks.md` X-14
- スコープ: `runtime/vst2plugin` / `runtime/vst3plugin` / `runtime/pluginhost` の
  state 復元経路

## 目的

VST2 / VST3 ラッパーの state chunk は DAW のプロジェクトファイルに保存され、
ホストから `effSetChunk` / `setState` で戻ってくる。この中身は信頼できない入力
であり、旧実装はここに記録された `Config.Plugin` / `Config.PluginID` をそのまま
使って内部プラグインを再ロードしていた。

`docs/tasks/done/2026-12-27_001_current-tasks.md` の X-14 は次の 2 点を問題として挙げていた。

1. `runtime/vst2plugin/plugin.go` の `setChunk` が `decodeWrapperState` の
   `Config.Plugin` / `PluginID` を `openHosted` に渡す。
2. `runtime/vst3plugin/bridge.go` の `SetState` が `state.Config.Plugin` を
   そのまま再ロードに使う。

これは state ファイルを介した任意の共有ライブラリの `dlopen`、すなわち任意
コード実行経路になり得る。少なくとも「別のプラグインへ勝手に切り替わる」
「走っているプラグインが別のプラグインへ差し替わる」という予期しない動作に
なる。

今回の目的は、state が「どのプラグインをホストするか」を決められないように
すること。方針は X-14 の対応案のうち「禁止」と「照合の必須化」を両方採用する。

- state からの再ロード経路そのものを削除する。
- 復元時は state に記録された選択を現在の設定と照合し、一致しなければ state
  全体を拒否する。

## 方針

- 内部プラグインを決めるのは、ラッパー読み込み時の設定（環境変数・設定
  ファイル・`-ldflags -X` の既定値）だけとする。読み込み後は変化しない。
- state は「そのプラグインのパラメータと内部 chunk」だけを持ち込める。
  選択（パス・ID）・表示名の解釈は照合に通った場合に限る。
- 不一致の state は部分適用しない。パラメータも内部 chunk も適用せず、
  `Config.Name` / `Vendor` / `Product` のマージもしない。
- 照合は fail-closed。判定できない組み合わせ（設定側にパスがないのに state が
  パスを名指す、解決できないシンボリックリンクなど）は拒否する。
- 失敗は黙って捨てず、stderr（VST2）または `setState` の戻り値 `false`
  （VST3）でホストと利用者に伝える。

## 変更内容

### `runtime/pluginhost/identity.go`（新規）

state の選択と設定の照合を 1 か所に集約した。両ラッパーはこの関数だけを使う。

- `PluginSelection{Path, ID}`: パスとクラス ID の組。
- `NormalizePluginPath`: 前後の空白を削り、`filepath.Clean` で `.` / `..` /
  重複スラッシュを畳み、`filepath.Abs` で絶対化する。`~` は展開しない
  （設定読み込み側の `expandHome` と役割を分ける。state のパスは展開せず、
  不一致なら拒否側に倒す）。
- `SamePluginPath`: 正規化して一致すれば true。一致しない場合のみ
  `resolvePluginPath` でシンボリックリンクを解決して比較する。
  - `EvalSymlinks` はパスが存在しないと失敗するため、失敗時は親ディレクトリを
    解決して basename を付け直す。VST3 バンドルのようにディレクトリが symlink
    でファイルがその先にある場合に対応する。
  - 空パス同士は一致扱いにしない。呼び出し側（`SelectionMatches`）が意味を
    決める。
- `SamePluginID`: trim したうえで `strings.EqualFold`。VST3 の class ID と
  CLAP の plugin ID は ASCII の大小文字非依存文字列である。`EqualFold` は
  非 ASCII の似た文字も畳むが、パスは別途比較するため ID だけでロード対象が
  変わることはない。
- `SelectionMatches(recorded, configured)`: 判定規則は次のとおり。
  - 記録側のパスも ID も空: true。切り替えを要求していない（旧 state や
    未設定ラッパーが書いた state）ので、設定済みプラグインに適用してよい。
  - 記録側にパスがある: 設定側にパスがなければ false。あれば
    `SamePluginPath` で比較し、不一致なら false。
  - 記録側に ID がある: 設定側 ID と `SamePluginID` で比較し、不一致なら
    false。設定側 ID が空（フォーマットにクラス選択を任せている）場合は
    false。逆に記録側 ID が空なら「クラスを指定していない」のでパス一致
    だけで受理する。

### `runtime/vst2plugin/plugin.go`

- `stateSelection()` を追加し、`p.cfg` のパス・ID を `PluginSelection` に
  変換する。
- `acceptStateSelection(stateCfg)` を追加。`SelectionMatches` が false の
  場合は `refusing to restore state for a different inner plugin: state = "<path>"
  ("<id>"), configured = "<path>" ("<id>")` を stderr に出して false を返す。
  記録側と設定側の両方をメッセージに含め、利用者が設定を直せるようにした。
- `setChunk` は decode 直後に `acceptStateSelection` を呼び、不一致なら
  return する。以降のパラメータ復元・内部 chunk 復元・表示名マージには
  到達しない。
- 旧 `setChunk` の再ロードブロックを削除した。削除したのは次の処理。
  - `needReload` 判定と `p.active` 中の切り替え拒否。
  - `openHosted` による新しい内部プラグインの読み込み。
  - 旧ホストの `CloseEditor` / `Close`。
  - `p.cfg` のパス・ID 更新、`refreshIdentity` / `writeEffect`。
  - `audioMaster(hostIOChanged, ...)` によるホストへの I/O 変更通知。
- 表示名（`Name` / `Vendor` / `Product`）のマージは残した。ただし意味を
  コメントで明示した。ホストへ既に返した `p.name` などは変えず、後続の
  `getChunk` が書き出す state にだけ反映される。旧実装では再ロード時に
  `refreshIdentity` が走っていたため差が出るが、同一プラグインの復元経路
  （再ロードなし）では旧実装も同じ挙動だった。

### `runtime/vst3plugin/bridge.go`

- `stateSelection()` / `acceptStateSelection()` を VST2 側と同じ規則で追加。
  拒否時は同じ文言を logger に出して false を返す。
- `SetState` は `b.closed` の確認後、`b.cfg` を書き換える前・
  `ensureHostLocked()` を呼ぶ前に照合する。順序が重要で、旧実装は
  `b.cfg.Plugin` を state の値へ書き換えてから `ensureHostLocked()` を
  呼んでいたため、state だけで `pluginhost.Open` を誘発できた。
- 旧 `SetState` の再ロードブロックを削除した。削除したのは次の処理。
  - `newCfg` へのパス・ID の取り込みと、`b.cfg` との差分判定。
  - エディタ close、`Suspend`、旧ホストの `Close`、`b.host = nil`。
  - `ensureHostLocked()` による再オープンと、必要なら `Resume`。
- `goVST3SetState` は `Bridge.SetState` の戻り値をそのまま返すため、拒否は
  VST3 ホストへ `false` として伝わる。`shim.cpp` の component `setState`、
  controller `setComponentState`、controller `setState` はいずれも同じ
  エクスポートを通るので、入口ごとの抜け道はない。

### ドキュメント

- `README.md`
  - VST2 / VST3 ラッパーの state 節に、state を信頼しないこと、記録された
    パス・ID を設定と照合すること、不一致なら state 全体を拒否すること、
    state からは切り替えられないことを追記した。
  - 相対パスはプロセスの作業ディレクトリ基準で解決するため、CWD が変わると
    一致せず拒否される旨を但し書きとして追加した。
- `docs/tasks/done/2026-12-27_001_current-tasks.md`
  - X-14 のチェックボックス（2.1、2.2.4、2.2.5、2.3.4、2.3.5、2.4.4、2.4.5）を
    完了にした。X-15 / X-16 は未着手のため分離して `[ ]` のまま残した。
  - 1.4 の制約、1.6 の優先順位、3.3 の X-14 詳細、3.4 の完了済み、
    3.5 の実装順序を現状に合わせて更新した。

## 受理・拒否の規則

| 記録側のパス | 記録側の ID | 設定側のパス | 設定側の ID | 結果 |
| --- | --- | --- | --- | --- |
| 空 | 空 | 任意 | 任意 | 受理（切り替え要求なし） |
| 一致 | 空 | 一致 | 任意 | 受理 |
| 一致 | 一致（大小文字無視） | 一致 | 一致 | 受理 |
| 一致 | 一致 | 一致 | 空 | 拒否（設定側でクラスを特定できない） |
| 一致 | 不一致 | 一致 | 任意 | 拒否（同一モジュール内の別クラス） |
| 不一致 | 任意 | 任意 | 任意 | 拒否 |
| 任意 | 任意 | 空 | 任意 | 拒否（照合できない） |

パスの一致判定は次の違いを吸収する。

- 前後の空白、`.` / `..`、重複スラッシュ、末尾スラッシュ
- 相対パスと絶対パス（同じプロセスの作業ディレクトリ基準）
- 設定ファイル / ディレクトリへのシンボリックリンク

吸収しない（＝拒否する）もの。

- 大文字小文字だけ異なるパス（Linux では別ファイル）
- 別ファイルへのシンボリックリンク、存在しないシンボリックリンク
- ハードリンク綴り（inode 比較はしない）

## テスト

追加したテスト:

- `runtime/pluginhost/identity_test.go`
  - `TestNormalizePluginPath`: 空、絶対、空白、重複スラッシュ、`.` / `..`、
    相対、内部空白、`~` を展開しないこと。
  - `TestSamePluginPath`: 同一、空白、冗長セグメント、ファイル / ディレクトリ
    への symlink、別ファイル、空、存在しないパスの同一視と非同一視、相対と
    絶対の一致。
  - `TestSamePluginID`: 同一、大小文字、空白、不一致、空の組み合わせ。
  - `TestSelectionMatches`: 上の規則表の全組み合わせ、symlink、相対パス、
    親ディレクトリ経由の一致と、`..` で別ファイルへ抜けるケース。
- `runtime/vst2plugin/state_selection_test.go`
  - `TestSetChunkRejectsStateForDifferentPlugin`: 別パス、`..` を含む別パス、
    同一パスで別 ID、自動選択ラッパーに ID 付き state、未設定ラッパーの
    5 ケース。拒否時に host インスタンス・close 回数・内部 chunk 適用・全
    パラメータ・`cfg` が不変であること、拒否メッセージに両方のパスが出る
    ことを検証する。
  - `TestSetChunkRejectsRelativePathForAnotherFile`: 作業ディレクトリ基準で
    別ファイルに解決される相対パスの拒否。
  - `TestSetChunkAcceptsStateForConfiguredPlugin`: 同一パス、冗長セグメント、
    symlink、ID の大小文字差、選択なし state、ID なし state、相対パスの
    7 ケース。パラメータ、内部 chunk（`isProgram` フラグ含む）、表示名マージ、
    選択の不変、ログなし、close なしを検証する。
  - `TestSetChunkRejectionKeepsTheRunningPlugin`: active / editor が開いていても
    拒否で状態が変わらないこと。
  - `TestGetChunkRecordsTheConfiguredSelection`: 書き出した state が設定中の
    パス・ID を記録すること。
  - `TestSetChunkRoundTripThroughGetChunk`: `getChunk` → `setChunk` の往復。
  - `TestSetChunkDoesNotLoadAnotherPlugin`: 実 VST2 ローダで、別プラグイン
    （有効な `.so` のコピー）、プラグインでないファイル、存在しないパスの
    3 種を拒否し、host インスタンス・パラメータ・effect が不変であること。
    最後に一致 state でパラメータが復元されること。ロードを試みた場合に
    出る `cannot reopen` / `cannot load` が出ないことも確認する。
- `runtime/vst3plugin/state_selection_test.go`
  - `TestSetStateRejectsStateForDifferentPlugin`: 上と同じ 5 ケースを
    `SetState` の `false` 戻り値とログで検証。
  - `TestSetStateRejectsRelativePathForAnotherFile`
  - `TestSetStateAcceptsStateForConfiguredPlugin`: 7 ケース。`resume` / `close`
    が起きないことも検証する。
  - `TestSetStateRejectionKeepsTheRunningPlugin`
  - `TestSetStateRejectedWhenClosed`: close 済みブリッジは state を受け付けない。
  - `TestSetStateNeverLoadsFromState`: host 未生成のブリッジに不一致 state を
    渡しても `b.host` が nil のまま（＝ロードしない）であること。続く一致
    state では設定プラグイン（ここでは欠損パスなのでパススルー）が開くこと。
  - `TestGetStateRecordsTheConfiguredSelection` /
    `TestGetStateWithoutHostRecordsTheSelection`: state に設定中の選択が載る
    こと。
- `runtime/vst3plugin/state_selection_native_test.go`
  - `TestBridgeSetStateKeepsTheLoadedVST3Plugin`: 実 VST3 フィクスチャを
    `pluginhost.Open` で読み、別パスへコピーした同じプラグインを名指す state を
    拒否させる。旧実装なら reload が成功してしまう状況で、host インスタンス・
    設定・表示名が不変であることを確認する。

テスト用の fake host は `pluginhost.Hosted` を nil 埋め込みし、`setChunk` /
`SetState` が必要とするメソッドだけを実装している。再ロードや suspend が
復活した場合は、アサーション失敗（スタブのないメソッドなら panic）で検出
できる。VST3 側は `CloseEditor` / `Suspend` / `Resume` を no-op にして、
クラッシュではなくクリーンな失敗になるようにした。

## 検証

実行したコマンド:

```console
gofmt -l runtime/ lib/ format/ cmd/ gui/ host/
CGO_LDFLAGS=-L/lib go vet ./...
CGO_LDFLAGS=-L/lib go build ./...
CGO_LDFLAGS=-L/lib go test ./... -short -count=1
CGO_LDFLAGS=-L/lib go test ./runtime/pluginhost ./runtime/vst2plugin ./runtime/vst3plugin -count=1
CGO_LDFLAGS=-L/lib go test ./runtime/pluginhost ./runtime/vst2plugin ./runtime/vst3plugin -short -race -count=1
```

結果:

- `gofmt` 差分なし、`go vet ./...` / `go build ./...` 成功。
- `./... -short` 全パッケージ成功。
- `runtime/pluginhost` / `runtime/vst2plugin` / `runtime/vst3plugin` の
  非 short 実行（ネイティブ VST2 / VST3 フィクスチャと c-shared ビルドを含む）
  が成功。
- `-race` 付きの short 実行も成功。

### Caster による独立検証

subagent Caster に 2 回の独立検証を実施させ、最終判定 **合格** を得た。
Caster は `/app` を変更せず、`/tmp` のコピーで変異テストを行った。

1 回目（初回実装）:

- 必須コマンド（gofmt / vet / build / short / 非 short / 対象テスト -v /
  `-race`）と CI 相当の `go test ./...` がすべて成功。
- state から `openHosted` / `pluginhost.Open` / `ensureHostLocked` に到達する
  経路がないことを、grep とコード読解で列挙して確認。
- VST3 の 3 つの state 入口（component `setState`、controller
  `setComponentState`、controller `setState`）が同じガードを通ることを確認。
- バイパス列挙（空白、`.` / `..`、重複・末尾スラッシュ、相対 / 絶対、
  symlink 連鎖、ディレクトリ symlink、別ファイル symlink、存在しない
  symlink、大小文字差、ID の大小文字と trim、ID の有無の組み合わせ、未設定
  ラッパー、`~`、`/` と `.`）を実装そのままで確認し、すべて期待どおり。
- 変異テスト（ガード削除、旧再ロード復活、`TrimSpace` 削除、symlink 解決の
  無効化、`EqualFold` 削除）で新テストが失敗することを確認。
- 判定は合格。指摘は任意の改善提案のみ:
  - vst2 の表示名マージが `p.name` に反映されない点のコメント精度。
  - fake host の nil 埋め込みにより、変異時に panic して診断しにくい点。
  - `identity_test.go` のケース名と内容のずれ。

1 回目の指摘を受けて、次を修正した。

- 両ラッパーの表示名マージのコメントを実態（後続の chunk 出力にだけ反映、
  ホストに既に返した名前は変えない）に合わせた。
- vst2 の fake host に `CloseEditor` / `Suspend`、vst3 の fake host に
  `CloseEditor` / `Suspend` / `Resume` の no-op を追加し、vst3 の受理系テストで
  `resume == 0` も検証した。
- `identity_test.go` のケースを「親セグメントで設定ファイルへ戻る（受理）」と
  「親ディレクトリの別ファイルを指す（拒否）」に分割した。

2 回目（最終ツリー）:

- 必須 6 コマンドと追加の `go test ./...` がすべて成功。
- ガードが両ラッパーで有効なこと、state からのロード経路がないことを再確認。
- 変異テストで **クリーンな失敗** になることを確認。no-op を外すと panic が
  再現することも確認し、前回指摘の修正が効いていることを裏付けた。
- コメント・ドキュメントと実装の一致を確認。
- 判定は合格。残る指摘は Low / Info のみ:
  - vst2 fake host のコメントが no-op の説明と矛盾する点。
  - vst2 の no-op は現状の拒否経路では到達しない保険である点。
  - `identity_test.go` のケース名（`sub/../..` は親ディレクトリを指す）の精度。
  - README の相対パス解決が CWD 依存である点の但し書き。
  - `SamePluginID` の `EqualFold` が非 ASCII を畳む点。
  - `hostIOChanged` がテストからのみ参照される点（X-11 の範囲）。

2 回目の Low 指摘のうち、vst2 fake host のコメント、`identity_test.go` の
ケース名、README の但し書き、`SamePluginID` のコメントを反映した。
`hostIOChanged` はヘッダの網羅ミラーとして残した。

## 既知の制限と残課題

- **X-15 / X-16 は未対応**。パラメータは依然として index 優先で復元し、
  state 形式の前方互換性・チェックサムも未実装。今回の変更は「state が
  プラグイン選択を変えられない」ことだけを保証する。
- **相対パスの CWD 依存**。`loadConfig` は設定パスを絶対化しないため、設定が
  相対パスだと照合結果が復元時の作業ディレクトリに依存する。不一致時は
  拒否（fail-closed）で、state のパスがロードに使われることはない。恒久対策は
  X-12（パスの絶対化）。
- **記録側 ID が空で設定側 ID が非空の state は受理する**。同一モジュール内の
  別クラスの state を設定クラスへ適用し得るが、ロードは発生せず、パスは一致
  しているため X-14 の「任意パス・ロード」には該当しない。クラス単位の
  整合性は X-15 / V3-12 側で扱う。
- **ハードリンクは同一視しない**。`SamePluginPath` は解決後パスを比較するため、
  設定プラグインへのハードリンク綴りは拒否される（fail-closed、テストなし）。
- **ID 比較は `EqualFold`**。非 ASCII の似た文字（KELVIN SIGN など）も畳むが、
  パスは別途比較するためロード対象は変わらない。
- **VST3 で受理された state は `ensureHostLocked()` を呼ぶ**。設定プラグインの
  遅延ロードを `setState` 内で誘発し得る。ロード対象は設定値なので X-14 の
  範囲外だが、メインスレッド契約は X-17 で扱う。
- **実ホスト（DAW）での `setState` / `effSetChunk` の実機確認は未実施**。
  検証は Go のテスト（実 VST2 / VST3 ローダと fake host）まで。
- `runtime/vst2plugin/vst2defs.go` の `hostIOChanged` は再ロード削除に伴い
  テストからのみ参照される。ヘッダの網羅ミラーとして残した（X-11 の対象）。
- `arion-compose.nix`、`.tmp-arion-docker-compose*.yaml`、`AGENTS.md` は今回の
  作業前から存在した無関係な差分・未追跡ファイルのため、コミット対象外。
