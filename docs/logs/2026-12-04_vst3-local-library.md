# `lib/vst3` のホスト側 VST3 ライブラリ実装

- 日付: 2026-12-04
- ブランチ: 作業ブランチ（`lib/vst3` は未追跡）
- スコープ: ホスト側 VST3 ライブラリの新規実装

## 目的

VST3 SDK の C++ インターフェースを扱うコードを `lib/vst3` に集約し、
このプロジェクト専用の独立したホスト側 VST3 ライブラリを作る。

既存の `format/vst3` と `runtime/vst3plugin` からの移行は今回の対象外。
どちらのパッケージも変更せず、`lib/vst3` 単体でビルド・テストできる状態に
する。

## 構成

```
lib/vst3/
  doc.go                 パッケージ方針、スレッド、ライフタイム、cgo 要件
  vst3.go                Format、SampleFormat、MediaType、BusDirection、cgo 補助
  errors.go              Err*、Error、withPath
  class.go               FactoryInfo、ClassInfo、Kind、フラグ名
  preflight.go           ModulePath、LooksLikeVST3、Preflight
  module.go              Module、Open、Probe、クラス選択
  info.go                Info、Bus、FileNameOf
  instance.go            ライフサイクル、Activate、Process、バス、RefreshInfo
  events.go              MIDIEvent、ParameterChange、ProcessContext、上限定数
  params.go              パラメータ、read-only、plain 変換、restart フラグ
  programs.go            ProgramList、ProgramName(s)
  state.go               component/controller state、State まとめ
  view.go                IPlugView（X11）ライフサイクル
  runloop.go             Linux IRunLoop の fd / timer
  shim.h / shim.cpp      C++ ブリッジ（`pwvst3_` prefix）
  include/               同梱 VST3 インターフェースヘッダ（MIT）
  testdata/              ネイティブ VST3 フィクスチャ
  *_test.go              単体・結合テスト
```

## 実装内容

### 独立した SDK ブリッジ

`include/vst3` に純粋な VST3 インターフェースヘッダを同梱し、`shim.cpp`
だけで SDK オブジェクトを扱う。Go 側は C 構造体と固定長文字列だけを受け
取り、C++ の型や例外を境界の外へ出さない。

すべての C シンボルに `pwvst3_` prefix を付けた。将来 `format/vst3`
（`pw_vst3_` prefix）と同じプロセスにリンクしても衝突しない。

### モジュールとクラス

- `ModulePath` は `.vst3` バンドルの `Contents/<machine>-linux/*.so` を
  解決する。`os.ReadDir` を使い、ファイル名の glob メタ文字に影響されない。
- `Preflight` は Linux で ELF の `ET_DYN` と `GetPluginFactory` の
  dynamic symbol を確認してから `dlopen` する。
- `Module` は `IPluginFactory2` のクラス情報をスナップショットし、
  ファクトリ情報と全クラスを返す。
- `Open` は音声モジュールクラスだけを対象にし、クラス ID 未指定で複数
  ある場合は `ErrMultipleClasses`、存在しない場合は `ErrClassNotFound` を
  返す。
- `Probe` は各音声クラスを一時インスタンスで開き、`Describe` で
  パラメータとプログラム一覧まで含む `Info` を返す。一部クラスが失敗した
  場合は成功分を返し、全滅した場合だけエラーにする。

### インスタンス

- `IComponent`、`IAudioProcessor`、`IEditController`、
  `IConnectionPoint`、`IUnitInfo`、`IMidiMapping` を初期化時に解決する。
- 音声・イベントバスの一覧と合計チャンネル数を公開する。複数バス、
  0 チャンネルバスを含む。
- `Activate` は `setupProcessing`、バス activate、`setActive`、
  `setProcessing` を行う。`setProcessing` の `kNotImplemented` は許容する
  （Surge など実プラグインの挙動に合わせる）。
- `ProcessFloat` / `ProcessDouble` はプラグインのバス順にフラットな
  チャンネル配列を渡す。ブロックサイズ、チャンネル数、各チャンネル長を
  Go と shim の両方で検証する。
- in-place 処理、最大ブロック境界、閉じたインスタンス、未 activate の
  呼び出しをテストで固定する。
- 出力イベントは最大 `MaxOutputEvents`、エディタ由来のパラメータ変更は
  最大 `MaxPendingParameterChanges` を保持する。上限は公開定数にした。
- MIDI はノート、ポリプレッシャー、SysEx、CC を VST3 イベントへ変換する。
  CC は `IMidiMapping` がある場合だけパラメータへ変換する。出力イベントは
  ノート、ポリプレッシャー、DataEvent、LegacyMIDICCOutEvent を MIDI 1.0
  へ戻す。フレームは `[0, frames-1]` にクランプする。
- `ProcessContext` はホストが設定でき、明示設定時はブロックごとに
  project/continuous time を進める。未設定時は 120 BPM、4/4、playing の
  既定値を使う。

### パラメータ・state・エディタ

- パラメータは ID の存在確認を行い、read-only は `SetParameterValue` で
  拒否する。NaN/Inf も拒否する。
- `ParameterToPlain` / `ParameterFromPlain` / `ParameterString` を提供する。
- `IComponent` と `IEditController` の state を `IBStream` 経由で
  読み書きする。state は 64 MiB に制限し、`MemoryStream` は
  `unique_ptr` で所有する。
- `IPlugView` は X11 埋め込みのみ対応する。サイズ、リサイズ可否、
  `checkSizeConstraint`、attach/detach、focus、`resizeView` 要求を公開する。
- `IPlugFrame` が Linux `IRunLoop` を実装し、fd 登録・解除・dispatch と
  タイマー登録・pump を提供する。`RunLoopFDs` はスナップショット取得の
  成否を bool で返す。
- `RefreshInfo` は `kIoChanged` / `kLatencyChanged` 後のバス・レイテンシ
  再取得を提供する。活性中は no-op であることを doc に明記する。

### エラーとライフサイクル

- `ErrUnsupported`、`ErrNotVST3`、`ErrClosed`、`ErrMultipleClasses`、
  `ErrClassNotFound`、`ErrNotActivated` を定義した。
- `Error{Path, Op, Message, Kind}` は `errors.Is` で sentinel に一致する。
- `Module.Close`、`Instance.Close` は冪等。C++ のモジュールキャッシュが
  参照カウントを持つため、`Module.Close` 後もインスタンスは動作する。
- `KeepModuleLoaded` を指定したモジュールはプロセス終了までアンロード
  しない。
- `Activate` が失敗した場合は shim が既存のセットアップを解除している
  ため、Go 側も `active=false` にして `IsActive` と `Process` の
  `ErrNotActivated` を一致させる。

## テスト

ネイティブフィクスチャをテスト時に `g++` でビルドする。`testing.Short()`
または Linux 以外ではフィクスチャ系テストを skip する。

- `gain`: 4 パラメータ（automation、list、trigger、read-only）、
  プログラム 2 件、state、エディタ、fd 2 件、タイマー、ゲイン処理、
  MIDI echo、出力パラメータ変更。
- `gain-multi`: 音声クラス 2 件。
- `gain-multi-fail`: 2 クラス目が失敗する Probe 部分失敗用。
- `gain-longname`: 255 バイト目が UTF-8 継続バイトになる長い名前と
  サロゲートペア。
- `gain-floatonly`: float64 非対応。
- `gain-nocontroller`: コントローラ無し。
- `gain-multibus`: 音声入力 2 バス（2ch + 1ch）、イベント入力 2 バス。
- `badfactory` / `badentry` / `noentry` / `controlleronly`: エラー経路。

テストはモジュール解決、クラス列挙、Probe、インスタンス生成、音声
（float/double、in-place、境界、複数バス）、MIDI、パラメータ、state、
エディタ、IRunLoop、RefreshInfo、nil/closed、並行 Process、エラー型を
カバーする。

`Caster` によるレビューとテストで PASS。指定コマンドは
`go test ./lib/vst3 -count=1`、`go test ./lib/vst3 -race -count=1`、
`go vet ./lib/vst3`、`g++ -std=c++17 -fsyntax-only -Wall -Wextra -Werror
-Ilib/vst3/include lib/vst3/shim.cpp`、`gofmt -l lib/vst3`（差分なし）。

## 非スコープ

- `format/vst3`、`runtime/jack`、`runtime/pluginhost`、
  `runtime/vst3plugin` の `lib/vst3` への移行
- プラグイン側 VST3 ABI（`GetPluginFactory` / `IComponent` 実装）
- macOS / Windows のバンドル解決とローダ
- 実 X11 サーバー上での描画検証
- VST3 SDK のヘルパークラス（`vstgui`、`public.sdk`）の同梱
- MIDI 2.0 / note expression / chord / scale イベント
