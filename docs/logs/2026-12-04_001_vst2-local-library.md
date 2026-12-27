# `lib/vst2` のホスト側 VST2 ライブラリ実装

- 日付: 2026-12-04
- ブランチ: `lib-vst2`
- コミット: `feat(vst2): add local VST2 host library` /
  `docs(vst2): document callback ordering, buffer and lifetime contracts` /
  `test(vst2): cover in-place double processing`（HEAD `cc020f1`）

## 目的

このプロジェクト専用の VST2 ホストライブラリを `lib/vst2` に追加する。

`pipelined.dev/audio/vst2` v0.11.0 の型・定数・関数は、変更せずに使える
ものをそのまま import / alias し、上流のままでは安全に使えないローダ、
プラグインインスタンス管理、AEffect アクセス、C ブリッジだけを
`lib/vst2` に新規実装する。

制約:

- `pipelined.dev/audio/vst2` から import する変数・関数・構造体のうち、
  変更不要なものは上流の import を維持する。
- 変更が必要なものだけ `lib/vst2` に実装する。
- VST2 shim の命名規則は `pipelined.dev/audio/vst2` を踏襲する。
- 記憶にある公式 VST2 SDK には頼らない。C ヘッダも上流同梱の
  `include/vst.h` を使う。
- テストを可能な限り詳細に実装する。

スコープ:

- Linux の VST2 共有ライブラリの安全な `dlopen` / `dlsym` / `dlclose`
- `VSTPluginMain` の呼び出しとホストコールバックの登録・解除
- `AEffect` の dispatch / process / parameter 呼び出し
- AEffect ヘッダの読み取りとレイアウト検証
- 上流で未 export の plugin / host opcode の補完
- `FloatBuffer` / `DoubleBuffer` / `EventsPtr` / `Host` などの上流型再利用
- `VST` / `Plugin` のライフサイクル契約（Close の順序、二重 Close、Close 後
  の呼び出し）をコメントとテストで固定する
- in-place を含む float / double の音声処理と、フレーム数・チャンネル数の
  境界条件を固定する
- ネイティブ VST2 フィクスチャを使った単体・結合テスト

非スコープ:

- `format/vst2` の `Probe` / `Info` / `Scan` の移行
- `runtime/jack`、`runtime/pluginhost`、`runtime/vst2plugin` の移行
- プラグイン側 VST2 API (`-tags plugin`) の再実装
- `pipelined.dev/pipe` 連携の `Processor` 再実装
- macOS / Windows のローダ
- 実在する第三者 VST2 プラグインでの検証

## 成果物

```
lib/vst2/
  doc.go                 パッケージ方針、上流再利用と再実装の境界、契約
  aliases.go             上流型・定数・関数の alias / forwarding
  opcodes.go             PluginOpcode。未 export 分を明示値で補完
  host_opcodes.go        HostOpcode。未 export 分を明示値で補完
  ascii.go               ascii8/24/32/64、copyASCII、NUL 終端処理
  errors.go              LoadError、ErrUnsupported、ErrPluginsOpen
  vst.go                 VST 型、Plugin 生成、ライブインスタンス追跡、Close
  vst_linux.go           dlerror を free しない Linux ローダ
  vst_unsupported.go     非 Linux 用のコンパイル可能なスタブ
  plugin.go              Plugin、dispatch、audio、parameter、chunk、event
  effect.go              AEffect の Go ミラーと起動時レイアウト検証
  host_export.go         cgo export の host callback、panic recover、登録表
  shim.h                 CPlugin / HostCallback の C ブリッジ宣言
  shim.c                 NULL チェック付き C ブリッジ、レイアウト問い合わせ
  include/vst.h          上流同梱ヘッダ（無変更）
  LICENSE.pipelined      上流ヘッダの MIT ライセンス
  fixture_test.go        ネイティブフィクスチャのビルドと TestMain
  loader_test.go         ローダの成功・失敗・Close・並行性
  plugin_test.go         dispatch / audio / param / event / state / lifecycle
  effect_test.go         AEffect レイアウトとヘッダアクセス
  host_export_test.go    callback 登録・解除・複数インスタンス・リーク
  aliases_test.go        上流型との alias 互換性
  ascii_test.go          ASCII バッファと文字列変換
  errors_test.go         LoadError、nil receiver、NoopHostCallback
  opcodes_test.go        opcode 値と上流定数の一致
  testdata/plugin.c      テスト用 VST2 プラグイン
  testdata/noentry.c     VSTPluginMain を持たない共有ライブラリ
  testdata/nullmain.c    NULL を返す VSTPluginMain
```

## 実装内容

### 上流パッケージからの再利用

`lib/vst2/aliases.go` は `pipelined.dev/audio/vst2` を `upstream` として
import し、変更せず使える名前を alias / forwarding する。

- 型は `type X = upstream.X` の alias。新しい型にしていないため、
  上流の `FloatBuffer` や `EventsPtr` をそのまま `lib/vst2` の API に渡せる。
- `NewFloatBuffer`、`NewDoubleBuffer`、`Events`、`SysExData`、
  `NoopHostCallback`、`ScanPaths` は上流実装へ forwarding。
- `Host`、`HostCallbackFunc`、`TimeInfo`、`ParameterProperties`、
  `SpeakerArrangement`、`MIDIEvent`、`SysExMIDIEvent`、`PinProperties`、
  `EditorRectangle` なども alias。
- `FileExtension`、`EffectMagic`、プラグインのフラグ・カテゴリ、
  ProcessLevel、CanDo、TimeInfo、SMPTE、VirtualKey、ModifierKey などの
  定数を alias。
- `aliases_test.go` で、ローカル型と上流型の相互代入がコンパイルできること、
  上流定数と一致することを確認している。

上流で export 済みの `PluginOpcode` は alias し、未 export のものだけ
`opcodes.go` に明示値で定義した。`HostOpcode` も同様に
`host_opcodes.go` で未 export 分を補完し、export 済み分は alias した。

重要な点として、Go の const block で alias と iota / 省略値を混ぜると、
省略した定数が「次の値」ではなく「直前の式の再評価」になる。今回、
一度これで opcode 値がずれたため、未 export 分は全値に明示的な数値を
書く形にし、export 済み分は alias のままにした。`opcodes_test.go` で
未 export 分の値と、export 済み分の上流一致を検証している。

`plugin.go` が使う `plugOpen`、`plugClose`、`plugGetChunk` などの内部名も、
`opcodes.go` で export 名への alias として定義した。値を持つ別定数ではない。

### Linux ローダ

`lib/vst2/vst_linux.go` の `Open` は上流ローダを置き換える。

- `filepath.Abs` で絶対パス化し、`os.Stat` で存在確認する。
- ディレクトリは Linux では VST2 として扱わず、`dlopen` エラーにする。
- `dlopen` / `dlsym` 失敗時の `dlerror(3)` は `C.GoString` でコピーするだけで
  `free` しない。上流 v0.11.0 はここで `dlerror` の戻り値を free するため、
  ロード失敗時にヒープを壊して abort し得る。
- `dlsym` の前に `dlerror()` をクリアし、失敗時はエラーメッセージを取得して
  からロード済みハンドルを `dlclose` する。
- 成功時は `VST.main`、`VST.handle`、`VST.path`、`VST.Name` を設定する。
  `Name` は拡張子を除いたファイル名。
- `VST.Close` は `sync.Mutex` と `closed` で冪等化した。
  `dlclose` 失敗は `LoadError{Op: "dlclose"}` として返す。
- 非 Linux は `vst_unsupported.go` で同じシグネチャの `Open` を提供し、
  `*LoadError` の `Message` に `ErrUnsupported` の文言を入れて返す。
  パッケージ自体は他プラットフォームでもコンパイルできる。

エラーは `LoadError{Path, Op, Message}` に統一した。`Op` は
`stat` / `dlopen` / `dlsym` / `dlclose`。`errors.As` で取り出せる。

`VST.Close` はこの `VST` から生成した `Plugin` を追跡する。ライブ
インスタンスが 1 つ以上ある場合はライブラリをアンロードせず、
`ErrPluginsOpen` をラップしたエラーを返す。呼び出し側はすべての
`Plugin.Close` 後に `VST.Close` を呼ぶ。正常に Close した後の二重
`Close` は nil を返し、Close 後の `Plugin` は nil を返す。

### C ブリッジと命名

`lib/vst2/include/vst.h` は
`pipelined.dev/audio/vst2@v0.11.0/include/vst.h` を無変更でコピーした。
公式 SDK の記憶には依存していない。SHA-256 が上流と一致することも確認した。
MIT ライセンスは `LICENSE.pipelined` に同梱した。

C シムは上流の命名規則を踏襲している。

- `CPlugin`、`HostCallback`、`EntryPoint`
- `loadPluginHostBridge`
- `dispatchHostBridge`
- `processFloatHostBridge` / `processDoubleHostBridge`
- `getParameterHostBridge` / `setParameterHostBridge`
- `hostCallbackBridge`

ただし、このパッケージは `pipelined.dev/audio/vst2` を import しており、
上流の C オブジェクトも同じプロセスにリンクされる。上流の `host.c` が
同名の `loadPluginHostBridge` などを定義しているため、無 prefix の名前では
リンカで多重定義になる。

そのため C 側のシンボルだけ `plugwith` prefix を付けた。

- `plugwithLoadPluginHostBridge`
- `plugwithDispatchHostBridge`
- `plugwithProcessFloatHostBridge`
- `plugwithProcessDoubleHostBridge`
- `plugwithGetParameterHostBridge`
- `plugwithSetParameterHostBridge`
- `plugwithHostCallbackBridge`
- `plugwithEffectSizeHostBridge`
- `plugwithEffectOffsetsHostBridge`

命名の語順・`HostBridge` suffix は上流のまま。prefix を外すには、
上流 import をやめるか、C シムを別パッケージ / 別共有オブジェクトへ分離する
必要がある。

`plugwithHostCallbackBridge` は cgo の `//export` で生成する。C 側の
プロトタイプは `long long` 戻り値にしている。glibc の `int64_t` は
`long` だが、cgo の Go `int64` は `long long` で、`int64_t` のまま宣言すると
`_cgo_export.c` と型が衝突するため。

C 側の各関数は plugin / dispatcher / process / parameter ポインタの NULL を
確認してから呼ぶ。上流の C ブリッジは NULL チェックをしないため、
不完全なプラグインで Go 側から呼ぶとクラッシュし得る。

`plugwithEffectSizeHostBridge` と `plugwithEffectOffsetsHostBridge` は
AEffect のレイアウト検証用で、`sizeof(CPlugin)` と各フィールドの
`offsetof` を返す。

### VST とプラグインインスタンスのライフサイクル

`lib/vst2/vst.go` の `VST.Plugin(callback)` は `VSTPluginMain` を呼び、
AEffect が NULL なら nil を返す。

- callback は `unsafe.Pointer(*CPlugin)` をキーに登録する。
- `Close` / `Dispatch(PlugClose)` は同じキーで callback を削除する。
  上流は登録キーと削除キーが異なり、ロードごとに map エントリが漏れる。
- `VST.Plugin` は `v.mu` を entry point の呼び出し中も保持し、並行する
  `VST.Close` がライブラリをアンロードしないようにする。
- callback の登録は entry point が返った後に行う。`VSTPluginMain` 中の
  host callback はユーザ callback を見つけられないため、`VST.Plugin` や
  `VST.Close` を再入しない。この順序はコメントで固定した。
- `HostVersion` は callback 未登録時だけ 2400 を返す。`VSTPluginMain` 中の
  プラグインは AEffect ポインタがまだ登録されていないため、HostVersion
  以外の callback は 0 になる。この挙動はテストで固定した。
- `VST.Plugin` は `live` を増やし、`Plugin` の終了時に
  `VST.releaseInstance` で減らす。
- `VST.Close` は `live > 0` なら `ErrPluginsOpen` をラップしたエラーを返し、
  ライブラリを保持する。Close 後に `Plugin` を呼ぶと nil。
- `VST.Close` は冪等。`dlclose` 失敗時は `LoadError` を返す。

`lib/vst2/plugin.go` の `Plugin` は上流 `Plugin` のメソッド互換を持つ。

- callback 内の panic は cgo 境界で recover し、0 を返す。
- `Plugin` の呼び出しは `sync.Mutex` で直列化する。host callback は
  plugin 呼び出しの同期中に実行されるため、同じ `Plugin` のメソッドを
  呼ぶとデッドロックする。
- `Close` は `sync.Once` で冪等。`Dispatch(PlugClose)` を直接呼んだ場合も
  Go 側のインスタンスを閉じ、`VST` のライブ数から外す。
- Close 後の `Dispatch`、Num*、Param*、chunk、audio、Effect などは
  0 / 空 / nil を返し、解放済み AEffect を触らない。
- `Plugin.Start` は `PlugOpen` を送る。`VST.Plugin` 自体は `PlugOpen` を
  送らない。上流の実装も実際には `Start` まで open しないため、その挙動に
  合わせた。
- `Resume` / `Suspend` は `PlugStateChanged` の value 1 / 0。
- `SetSampleRate` は `opt`、`SetBufferSize` は `value`、`SetSpeakerArrangement`
  は入力ポインタを `value`、出力ポインタを `ptr` で渡す。

### 音声処理

- `ProcessFloat` / `ProcessDouble` は上流の `FloatBuffer` / `DoubleBuffer` を
  そのまま受け取る。
- ブロックサイズは `min(in.Frames, out.Frames)`。0 以下は no-op。
  出力が入力より小さい場合は出力に合わせ、出力が大きい場合は入力の
  フレーム数だけ処理する。
- チャンネルポインタは buffer の `Channel(i)` から作り、プラグインの
  AEffect `numInputs` / `numOutputs` 分だけ渡す。
- プラグインが宣言したチャンネルを buffer が持たない場合、または
  `Channel(i)` の長さが処理フレーム数に足りない場合は、プラグインを
  呼ばずに処理全体をスキップする。上流の `Channel` は範囲外で panic する
  ため、`recover` で検出する。
- 入力・出力のチャンネル数が 0 の場合は NULL のチャンネル配列を渡す。
- in-place (`ProcessFloat(buf, buf)` / `ProcessDouble(buf, buf)`) を
  float / double の両方でテストしている。
- `Frames` は上流 buffer の public field で、確保した長さと一致しているか
  をこのメソッドからは検証できない。呼び出し側は `NewFloatBuffer` /
  `NewDoubleBuffer` に渡したフレーム数と `Frames` を一致させ続ける責任がある。
  確保時より大きい `Frames` を設定した場合はオーバーランになる。
- MIDI / SysEx は自動では送らない。呼び出し側が
  `Dispatch(PlugProcessEvents, ...)` で `Events` を渡す。
- `runtime.KeepAlive` でチャンネルポインタ配列が C 呼び出し中に回収されない
  ようにしている。

### パラメータ・プログラム・state

- `ParamValue` / `SetParamValue` は index を範囲チェックする。値は
  クランプせず、そのままプラグインへ渡す。
- `ParamName` / `ParamValueName` / `ParamUnitName` は 8 バイト ASCII。
- `ParamProperties` は上流の `ParameterProperties` をそのまま使う。
- `InputProperties` / `OutputProperties` は上流の `PinProperties` を返す。
  プラグインが opcode を実装していない場合は `false`。
- `CurrentProgramName` / `ProgramName` / `SetCurrentProgramName` は
  24 バイト ASCII。`Program` / `SetProgram` は現在のプログラム番号を
  取得・設定する。
- `GetBankData` / `GetProgramData` は `PlugGetChunk` index 0 / 1。
  長さは最大 64 MiB。プラグインが返したメモリはホストから free しない。
- `SetBankData` / `SetProgramData` は `C.CBytes` で一時コピーして
  `PlugSetChunk` に渡し、呼び出し後に free する。空データにも対応。
- `CanDo`、`SetBypass`、`EditorRect`、`PluginName`、`VendorString`、
  `ProductString`、`VendorVersion`、`VSTVersion`、`Category`、`TailSize`、
  `MIDIInputChannels`、`MIDIOutputChannels` も追加した。
- MIDI チャンネル数は 0..16 の範囲外を 0 にする。17 以上を 16 に丸める
  のではない。テストで -1 / 0 / 1 / 16 / 17 を固定している。

ASCII 処理は `ascii.go` に閉じ込めた。上流の `trimNull` は
`strings.Trim(s, "\x00")` で、途中の NUL 以降を切らない。ここでは
最初の NUL で切り、末尾の半角スペースを除く実装に変更した。テストで
`Gain\0garbage` なども検証している。

`copyASCII` は上流と同じく 127 超のバイトを無視し、`len(dst)-1` バイトまで
コピーして必ず NUL 終端する。`len(dst) == 0` も安全に扱う。

### AEffect アクセス

`lib/vst2/effect.go` には AEffect 先頭の Go ミラー `Effect` を置いた。
フィールドは上流の `include/vst.h` の `CPlugin` に合わせ、`Future [56]byte`
まで含む。

- `EffectAvailable()` は Go ミラーと C レイアウトが一致するか返す。
- パッケージ init で C の `sizeof(CPlugin)` と、各フィールドの
  `offsetof` を Go の `unsafe.Sizeof` / `unsafe.Offsetof` と比較する。
- 一致しない環境では `Effect()` は nil、`EffectHeader()` は false を返す。
- `Effect()` はプラグイン所有の AEffect への live pointer を返す。
  Close 後は無効。音声・エディタスレッドとの同期は呼び出し側の責任。
- `EffectHeader()` は値をコピーして返す。Close 後は `false` を返すが、
  取得済みのコピーは呼び出し側で保持できる。
- `NumInputs` / `NumOutputs` / `UniqueID` / `Version` はヘッダから読む。
  `NumInputs` / `NumOutputs` は負値なら 0。
- `Effect` のミラーは 64 ビット専用ではない。32 ビットでも C レイアウトが
  一致すれば `EffectAvailable()` が true になる。

これにより、`format/vst2/effect.go` にあった 64 ビット専用の
`unsafe` ミラーを将来置き換えられる。一致しなければ安全に無効化される。

### 上流で未 export の opcode

`opcodes.go` で補完した主な plugin opcode:

- `PlugOpen` / `PlugClose`
- `PlugSetProgram` / `PlugGetProgram`
- `PlugSetProgramName` / `PlugGetProgramName`
- `PlugGetParamLabel` / `PlugGetParamDisplay` / `PlugGetParamName`
- `PlugSetSampleRate` / `PlugSetBufferSize` / `PlugStateChanged`
- `PlugEditTop`
- `PlugGetChunk` / `PlugSetChunk`
- `PlugSetSpeakerArrangement`
- `PlugGetParameterProperties`
- `PlugIdle`

`host_opcodes.go` で補完した主な host opcode:

- `HostPinConnected` / `HostWantMidi`
- `HostSetTime` / `HostTempoAt`
- `HostGetNumAutomatableParameters` / `HostGetParameterQuantization`
- `HostNeedIdle`
- `HostGetPreviousPlug` / `HostGetNextPlug`
- `HostWillReplaceOrAccumulate`
- `HostSetOutputSampleRate` / `HostGetOutputSpeakerArrangement`
- `HostSetIcon`
- `HostOpenWindow` / `HostCloseWindow`
- `HostEditFile` / `HostGetChunkFile` / `HostGetInputSpeakerArrangement`

これで `format/vst2/host.go` の `hostNeedIdle = 14` のような数値直書きを
将来 `HostNeedIdle` に置き換えられる。

### テスト用ネイティブフィクスチャ

`testdata/plugin.c` は上流同梱の `vst.h` を include してビルドする。
公式 SDK の定義を記憶から書かず、ライブラリと同じヘッダで ABI を固定する
ため。

フィクスチャの機能:

- 入出力 2ch、パラメータ 2、プログラム 2、float / double 対応
- gain パラメータを audio に適用
- callback 結果、event、chunk、editor、speaker arrangement を
  private opcode (`0x7000` 台) でテストから読める
- MIDI event と SysEx event を記録
- `VSTPluginMain` 中に HostVersion / HostGetSampleRate を呼び、
  ロード中の callback fallback を検証
- `effClose` で自分と state を free する
- 1 インスタンスごとに AEffect と state を calloc するため、
  複数インスタンスの callback 分離テストが可能

`testdata/noentry.c` は `VSTPluginMain` を持たない共有ライブラリ、
`testdata/nullmain.c` は NULL を返すエントリポイント。

`fixture_test.go` の注意点:

- `TestMain` は `testing.Short()` を呼べない。`testing.Short` は
  `m.Run()` の flag parse 前に panic するため、`os.Args` を見る
  `shortRequested()` を自前で用意した。
- `-short`、Linux 以外、C コンパイラなしの場合はビルドをスキップする。
- `CC` 環境変数を尊重し、未設定なら `cc` を使う。
- ビルドは `cc -shared -fPIC -I include ...`。`go test` の作業ディレクトリは
  パッケージディレクトリなので相対パスで動く。
- ビルドディレクトリは `TestMain` の最後に削除する。
- ビルドエラーは fixture を使うテストで `t.Fatal`。コンパイラなしは
  `t.Skip`。

## テスト

追加した主なテスト:

- `loader_test.go`
  - 正常ロード、`Path()` の絶対パス化、`Name`
  - relative path の絶対パス化
  - 存在しないファイル、ディレクトリ、非共有ライブラリ
  - `VSTPluginMain` 欠落、NULL を返すエントリポイント
  - `VST.Close` の冪等性、Close 後の `Plugin` 拒否
  - ライブ `Plugin` がある間の `VST.Close` が `ErrPluginsOpen` を返し、
    ライブラリを保持すること
  - `VST.Plugin` と `VST.Close` の並行実行
  - `ScanPaths` が内部 slice を露出しないこと
- `plugin_test.go`
  - メタデータ、flags、カテゴリ、MIDI チャンネル、CanDo
  - `VSTPluginMain` 中の HostVersion / sample rate fallback
  - Start / Resume / Suspend、sample rate / buffer size
  - parameter / program / parameter properties
  - bank / program chunk、空 chunk
  - float / double audio、in-place、0 frames、負の frames
  - 出力が小さい / 大きい場合のフレーム数クランプ
  - チャンネル不足・チャンネルなし buffer のスキップ
  - MIDI / SysEx event
  - input / output pin properties
  - editor rect、editor open
  - speaker arrangement
  - bypass
  - callback panic recover
  - Close 後の呼び出し、`Effect()` / `EffectHeader()` の無効化
  - `Dispatch(PlugClose)` による終了と callback 解除
  - 並行 dispatch
  - MIDI チャンネル数の範囲外処理
- `host_export_test.go`
  - callback 登録・解除・未知キー
  - 複数プラグインインスタンスの callback 分離
  - 20 回の Open / Plugin / Close で callback が漏れないこと
  - nil callback / nil VST
- `effect_test.go`
  - Go / C のサイズ・オフセット一致
  - AEffect ヘッダの値
  - live pointer への書き込みが `EffectHeader` に反映されること
  - Close 後 / nil receiver
  - 負の input / output / param / program 数の 0 扱い
- `aliases_test.go`
  - 上流型との alias 互換性
  - 上流定数との一致
  - Events / SysEx / Host callback の再利用
  - `ScanPaths` の上流一致
  - `Plugin` / `EventsPtr` / `TimeInfo` の pointer 型
- `ascii_test.go`
  - 8 / 24 / 32 / 64 バイト ASCII、NUL、非 ASCII、切り詰め
  - NUL 終端のない C 文字列の上限
  - 固定長バッファのサイズ
- `opcodes_test.go`
  - 未 export plugin / host opcode の数値
  - export 済み opcode と上流定数の一致
- `errors_test.go`
  - `LoadError` の文字列
  - nil `Plugin` のメソッド
  - `NoopHostCallback`

## 検証

検証コマンド:

```console
$ go test -count=1 ./lib/vst2
ok  	github.com/nyarla/plugwith/lib/vst2

$ go test -count=1 -race ./lib/vst2
ok  	github.com/nyarla/plugwith/lib/vst2

$ go vet ./lib/vst2
（エラーなし）

$ go test -count=1 -cover ./lib/vst2
ok  	github.com/nyarla/plugwith/lib/vst2	coverage: 93.8% of statements

$ go test -count=1 -short ./lib/vst2
ok  	github.com/nyarla/plugwith/lib/vst2
```

`go test ./...` はこの環境では完走しなかった。今回の変更とは無関係に、
JACK のリンク用ライブラリがないため `runtime/jack` のテストバイナリだけ
リンクに失敗する。`lib/vst2`、`cmd/plugwith-vst2`、`cmd/plugwith-vst3`、
`format/*`、`runtime/vst2plugin`、`runtime/vst3plugin` などは通る。

```text
# github.com/nyarla/plugwith/runtime/jack.test
ld.bfd: cannot find -ljack: No such file or directory
FAIL	github.com/nyarla/plugwith/runtime/jack [build failed]
```

実在する第三者 VST2 プラグインでの確認は未実施。テストは同梱の
C フィクスチャのみ。

## 設計判断と根拠

### 上流型は alias し、ロードと AEffect だけ再実装する

上流の `FloatBuffer`、`DoubleBuffer`、`EventsPtr`、`Host`、
`ParameterProperties` などはレイアウトと API がそのまま使える。再定義すると
変換が必要になり、上流のバグ修正も取り込めなくなるため alias にした。

一方、ローダと callback map、AEffect アクセスは上流のままでは
クラッシュ・リーク・情報不足があるため、C ブリッジごと置き換えた。

### `dlerror` の戻り値を free しない

上流 v0.11.0 の Linux ローダは `dlerror()` の戻り値を `free` する。
`dlerror` はスレッドローカルの静的領域を返すことがあり、`free` すると
ヒープ破壊・abort の原因になる。このライブラリでは文字列をコピーするだけに
した。ロード失敗テストで実際に `dlopen` を失敗させ、abort しないことを
確認している。

### callback の登録キーと削除キーを同じにする

上流は `*C.CPlugin` をキーに登録し、`*vst2.Plugin` をキーに削除する。
そのため `Close` 後も map にエントリが残る。ここでは
`unsafe.Pointer(p)`（`*C.CPlugin`）を登録・削除の両方で使う。
20 回の Open / Close テストでリークしないことを固定した。

### callback は entry point の後に登録する

`VSTPluginMain` の実行中は、返ってくる AEffect ポインタがまだ分からない。
そのため callback map に登録できない。さらに `VST.Plugin` は entry point の
呼び出し中に `v.mu` を保持しているので、ロード中にユーザ callback から
`VST.Plugin` / `VST.Close` を呼ぶとデッドロックする。登録を entry point の
後に限定することで、この再入を防いでいる。

`HostVersion` は上流と同じく 2400 を返す。上流は HostVersion 以外の
callback が未登録だと panic するが、cgo export から panic すると
プロセスが落ちるため、ここでは 0 を返す。
`testdata/plugin.c` の `VSTPluginMain` でこの挙動を検証している。

ロード中に HostVersion 以外の callback を必須とするプラグインは、
この方式では正しく動かない可能性がある。必要になった場合は、
プラグインごとの callback context を C 側で持つなど、別のブリッジ設計が
必要になる。

### callback の panic を cgo 境界で止める

cgo export された Go 関数から panic が返るとプロセスが異常終了する。
プラグインがホストコールバックを呼んだときの panic を recover し、0 を返す。
プラグインの dispatch / process 自体が Go で実装されている場合の panic は
別問題なので、この recover では扱わない。

### `VST.Close` はライブ `Plugin` がある間アンロードしない

VST2 の AEffect はプラグインのコードとデータへのポインタを含む。
`Plugin` が生きている間に `dlclose` すると、次の dispatch / process が
アンロード済みのコードを呼び、未定義動作になる。ここでは `VST` が
`live` を数え、0 になるまで `dlclose` を拒否する。
`ErrPluginsOpen` を返すので、呼び出し側は順序を修正できる。

`Plugin.Close` と `VST.Close` が並行しても、`VST.mu` と `Plugin.mu` の
ロック順序を保ってライブ数を更新する。`VST.Plugin` と `VST.Close` の
並行テストも追加した。

### AEffect は起動時にレイアウト検証する

Go の struct を `unsafe` で AEffect に重ねるだけでは、コンパイラや
アーキテクチャの変更で壊れても気付きにくい。C 側に `sizeof` と `offsetof`
を返す関数を置き、パッケージ init で Go の値と比較する。
一致しなければ `EffectAvailable()` が false になり、`Effect()` は nil を返す。
これにより 64 ビット専用の暗黙の前提を避けられる。

### opcode は明示値で定義する

Go の const block で `A = upstream.A` の後に名前だけを書くと、
その名前は `A` の再評価になり、`iota` のように 1 ずつ増えない。
実際にこの問題で `PlugGetProgramNameIndexed` などがずれた。
そのため未 export opcode はすべて `PluginOpcode = n` の明示値にし、
テストで数値を固定した。

### 音声処理は小さい方のバッファと宣言チャンネルに合わせる

上流は `in.Frames` をそのままプラグインへ渡すため、出力が小さいと
オーバーランする。ここでは `min(in.Frames, out.Frames)` に合わせる。
また、プラグインが宣言したチャンネルを buffer が持たない場合は、
プラグインを呼ばずにスキップする。Go 側で範囲外アクセスを起こすより、
処理を行わない方が安全だから。

`Frames` と実際の確保長の一致までは検証できない。上流の buffer 型が
`Frames` を public field として持つため、ここだけは呼び出し側の契約に
残した。コメントで明示し、テストでは `NewFloatBuffer` /
`NewDoubleBuffer` の通常の使い方と境界条件を固定している。

### `Processor` は再実装しない

上流の `Processor` は上流 `Plugin` を直接生成する pipe 連携で、
今回の `lib/vst2.Plugin` とは型が異なる。alias すると上流のローダを
使ってしまい、再実装すると `pipelined.dev/pipe` 連携のテストが必要になる。
今回のスコープはホスト側 VST2 の低レベル部分なので、`Processor` は
提供していない。必要なら `lib/vst2.Plugin` を使う `Processor` を追加する。

### 既存パッケージを今回は移行しない

`format/vst2`、`runtime/jack`、`runtime/pluginhost`、
`runtime/vst2plugin` はまだ `pipelined.dev/audio/vst2` を直接使っている。
今回の依頼は `lib/vst2` の作成であり、既存パッケージの移行まで含めると
`Probe` / `Info` / state / GUI の回帰範囲が広がるため、移行は次の作業に
分離した。

## 既知の制限

- Linux のみローダを実装。macOS / Windows は `Open` が
  `*LoadError` を返し、`Message` に `ErrUnsupported` の文言を入れる。
  `ErrUnsupported` 自体をラップしないため、`errors.Is(err, ErrUnsupported)`
  は現状 false。パッケージ自体はコンパイルできる。
- 既存の `format/vst2` はまだ上流ローダを使っている。`V2-01`
  (`dlerror` abort) と `V2-03` (64 ビット専用 AEffect ミラー) は
  `lib/vst2` へ移行するまで残る。
- `VST.Close` はライブ `Plugin` がある間 `ErrPluginsOpen` を返す。
  呼び出し側はすべての `Plugin.Close` 後に `VST.Close` する必要がある。
  閉じ忘れた `Plugin` はライブラリを保持し続ける。
- `VST.Close` は `dlclose` に失敗すると `LoadError` を返すが、その時点で
  `VST` は closed 扱いになり、同じ `VST` で再試行できない。
- `VSTPluginMain` 中の callback は `HostVersion` 以外 0。ロード中に
  sample rate や vendor string を要求するプラグインは正しく応答できない。
- 同じ AEffect ポインタを複数インスタンスで返すプラグインでは、
  callback map のキーが衝突する。通常のプラグインはインスタンスごとに
  別の AEffect を返す前提。
- callback map はプロセス全体で 1 つ。同じ AEffect を共有する
  プラグインや、複数の `lib/vst2` 利用者が同じポインタを登録する構成は
  サポートしない。
- `Plugin` は mutex で全呼び出しを直列化する。ホスト callback から同じ
  `Plugin` のメソッドを呼ぶとデッドロックする。
- `Effect()` の live pointer は Close 後無効。読み書きの同期は呼び出し側の
  責任。
- `Effect()` / `EffectHeader()` は起動時のレイアウト検証が失敗した環境では、
  `Effect()` が nil、`EffectHeader()` が false を返す。32 ビット環境でも
  レイアウトが一致すれば使えるが、実機確認は 64 ビット Linux のみ。
- `ProcessFloat` / `ProcessDouble` は `Frames` と実際の確保長の一致を
  検証しない。`NewFloatBuffer` / `NewDoubleBuffer` で作った buffer の
  `Frames` を確保時より大きくした場合はオーバーランする。
- `ProcessFloat` / `ProcessDouble` はプラグインが宣言したチャンネルを
  buffer が持たない場合に処理をスキップする。入力だけ足りない場合も
  出力は変更されない。
- `ProcessFloat` / `ProcessDouble` は MIDI / SysEx を自動送信しない。
  `PlugProcessEvents` は呼び出し側が dispatch する。
- `GetChunk` のメモリ所有権は上流実装に合わせ、プラグイン側とみなして
  free しない。
- `SetChunk` は 64 MiB 超を無視する。
- `Processor`、`Probe`、`Info`、`Scan`、`Preflight`、プラグイン側 API は
  提供しない。
- C ヘッダは上流 `vst.h` のコピー。上流の構造体レイアウトが変わった場合は
  `Effect` と shim の追従が必要。
- 実在プラグインでの検証は未実施。テストは C フィクスチャのみ。

## 次の作業

1. `format/vst2` を `lib/vst2` に移行し、`Preflight` と `effect.go` の
   unsafe ミラーを削除する。`Info` / `Probe` / `Scan` は `lib/vst2` の
   `Plugin` / `Effect` を使う形に置き換える。
2. `runtime/jack/vst2.go`、`runtime/pluginhost/inner_vst2.go`、
   `runtime/vst2plugin` の host 側ロードを `lib/vst2` に移行する。
   プラグイン側シム (`runtime/vst2plugin/shim.[ch]`) は別物なので、
   そのまま残すか、上流 plugin API の拡張後に再検討する。
3. 非 Linux の `Open` を `ErrUnsupported` でラップし、macOS の `.vst`
   バンドルと Windows の `.dll` ローダを実装する。
4. `VST.Close` の `dlclose` 失敗時に closed 状態を戻すか、エラーを
   再試行可能にするかを決める。
5. 必要なら `lib/vst2.Plugin` を使う `Processor` を実装し、
   `pipelined.dev/pipe` 連携を復旧する。
6. `Probe` / `Scan` / `Preflight` を `lib/vst2` に追加するか、
   `format/vst2` 側に残すかを決める。
7. 実在する VST2 プラグイン（TAL-NoiseMaker など）と、c-shared の
   `plugwith-vst2` を `lib/vst2` でロードする結合テストを追加する。
8. 上流 `pipelined.dev/audio/vst2` の `dlerror` free と `Plugin.Close` の
   キー誤りを upstream へ報告できる形に整理する。
9. `docs/tasks/done/2026-12-27_001_current-tasks.md` の `V2-01`、`V2-02`、`V2-03`、`V2-04` の
   状態を、`lib/vst2` の実装状況に合わせて更新する。
