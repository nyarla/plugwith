# VST2 実装の `lib/vst2` 移行

- 日付: 2026-12-04
- ブランチ: `migrate-vst2-library`
- コミット: `refactor(vst2): migrate VST2 integration to lib/vst2`

## 目的

`format/vst2`、`runtime/*`、`gui/x11` の VST2 実装を
`pipelined.dev/audio/vst2` の直接利用から、プロジェクト内の
`github.com/nyarla/plugwith/lib/vst2` へ移行する。

`lib/vst2` は上流の型・定数・イベント・バッファを alias として再利用しつつ、
安全なローダ、AEffect アクセス、ホストコールバック管理を独自実装している。
今回の移行では、VST2 を利用する各パッケージが上流 API を直接参照しない状態に
することを境界とする。

## スコープ

- `format/vst2` のロード、Probe、Instance、ホストコールバック
- `runtime/pluginhost` の VST2 inner plugin アダプタ
- `runtime/jack` の VST2 クライアントと MIDI 変換
- `runtime/standalone` の VST2 情報表示とパス探索
- `runtime/vst2plugin` の VST2 プラグイン側 ABI
- `gui/x11` の VST2 エディタ
- `lib/vst2` の AEffect ヘッダ検証
- 上記の移行を固定する単体・結合テスト

非スコープ:

- `lib/vst2` 内の上流 alias 自体の削除
- 実在する第三者 VST2 プラグインでの検証
- 実 JACK サーバでの音声処理
- macOS / Windows 用 VST2 ローダ

## 移行内容

### import 境界

`lib/vst2` を除くすべての Go パッケージで、
`pipelined.dev/audio/vst2` の import を
`github.com/nyarla/plugwith/lib/vst2` に置き換えた。

`format/vst2/imports_test.go` を追加し、`lib/vst2` 以外の Go ファイルが
上流パッケージを直接 import した場合にテストが失敗するようにした。
上流 alias を所有する `lib/vst2` だけが例外である。

### `format/vst2`

- `format/vst2/effect.go` の unsafe AEffect ミラーを削除した。
- `lib/vst2.Plugin.EffectHeader()` と `Effect()`、`NumInputs()`、
  `NumOutputs()`、`UniqueID()`、`Version()` を使う形に変更した。
- `EffectHeader()` は AEffect の Go/C レイアウト検証済みのコピーを返すため、
  `format/vst2` がプラグイン所有メモリを独自に読む必要がなくなった。
- `Preflight` のコメントを移行後のローダに合わせ、Linux ではディレクトリを
  VST2 として許可しないようにした。
- `uniqueIDString` は削除した `effect.go` から `names.go` へ移動した。
- `hostNeedIdle` は数値リテラルではなく `lib/vst2.HostNeedIdle` を使う。

### `runtime/pluginhost`

- VST2 の chunk 取得・復元を、生 dispatch ではなく
  `GetBankData` / `GetProgramData` / `SetBankData` / `SetProgramData` へ移行した。
- `EditorRect`、`OpenEditor`、`CloseEditor`、`EditorIdle` を
  `lib/vst2` の API と定数で実装した。
- 未使用になった `freeCPointer` / `goBytes` を `cgo.go` から削除した。
- chunk はプラグイン所有ポインタをコピーし、ホスト側で free しない契約に
  コメントを追加した。

### `runtime/vst2plugin`

`runtime/vst2plugin/vst2defs.go` の plugin / host opcode 数値リテラルを、
すべて `lib/vst2` の定数から導出する形へ変更した。

- `opMainsChanged` → `PlugStateChanged`
- `opGetEffectName` → `PlugGetPluginName`
- `hostGetBlockSize` → `HostGetBufferSize`
- `hostNeedIdle` → `HostNeedIdle`

`runtime/vst2plugin/vst2defs_test.go` で plugin opcode / host opcode の
全件を `lib/vst2` の値と照合する。

### `runtime/jack` / `runtime/standalone` / `gui/x11`

- `runtime/jack` のイベント・バッファ・プラグイン型を `lib/vst2` に移行した。
- `runtime/standalone` の VST2 パス探索を `lib/vst2.ScanPaths` に移行した。
- `gui/x11` の `PlugEditTop` 数値依存を `lib/vst2.PlugEditTop` に置換した。

### `lib/vst2`

`EffectHeader()` の Magic 検証を追加した。`effectLocked()` で
`EffectMagic` を確認するため、`Effect()`、`EffectHeader()`、
`NumInputs()`、`NumOutputs()`、`UniqueID()`、`Version()` のすべてが
不正な AEffect を拒否する。

移行前の `format/vst2/effect.go` は Magic を検証してからヘッダを読んでいた。
この挙動を `lib/vst2` 側へ移すことで、クラッシュせず
`HeaderAvailable=false` として扱える。

### VST3 shim の Nix ビルド修正

`nix build` で `runtime/vst3plugin/shim.cpp` が
`-Werror=format-security` に失敗していた。

原因は可変長引数の `debugLog(const char* format, Args... args)` が、
引数なしの呼び出しでも非リテラルの `format` を `fprintf` に渡していたこと。
呼び出し側はすべて固定メッセージだったため、可変長テンプレートを廃止し、
`%s` を使う固定メッセージ関数へ変更した。

```cpp
void debugLog(const char* message)
{
	if (!debugEnabled())
		return;
	std::fprintf(stderr, "plugwith-vst3: %s\n", message);
}
```

## テスト

追加した主なテスト:

- `format/vst2/fixture_test.go`
  - ネイティブ VST2 フィクスチャ生成の共通化
- `format/vst2/preflight_test.go`
  - 正常な VST2、不存在、ディレクトリ、非 ELF、エントリポイント欠落
- `format/vst2/instance_test.go`
  - `EffectHeader` の値と Close 後の無効化
  - ディレクトリ、エントリポイント欠落、NULL `VSTPluginMain`
- `format/vst2/imports_test.go`
  - `lib/vst2` 以外からの上流 import 禁止
- `format/vst2/testdata/noentry.c`
  - `VSTPluginMain` を持たない共有ライブラリ
- `format/vst2/testdata/nullmain.c`
  - NULL を返す `VSTPluginMain`
- `lib/vst2/testdata/badmagic.c`
  - `VstP` 以外の Magic を返す不正な AEffect
- `runtime/pluginhost/vst2_test.go`
  - メタデータ、パラメータ、プログラム、chunk、float/double 処理、
    MIDI イベント、エディタ、ピン
- `runtime/jack/vst2_midi_test.go`
  - MIDI / SysEx 変換、delta クランプ、不正メッセージ
- `runtime/jack/vst2_mode_test.go`
  - float / double 処理モードの選択
- `runtime/standalone/vst2_test.go`
  - VST2 情報表示の通常・short・ヘッダ不可時
- `runtime/vst2plugin/vst2defs_test.go`
  - plugin / host opcode の全件照合

## 検証

移行前のビルド確認では、この環境のリンカが `/lib` を探索しないため
`go build ./...` が `-ljack` で失敗した。`CGO_LDFLAGS=-L/lib` を付けると
全パッケージがビルドでき、既存テストも通ることを確認してから作業した。

移行後の検証:

```console
CGO_LDFLAGS='-L/lib' go build ./...
CGO_LDFLAGS='-L/lib' go vet ./...
CGO_LDFLAGS='-L/lib' go test -count=1 ./...
CGO_LDFLAGS='-L/lib' go test -count=1 -race ./...
CGO_LDFLAGS='-L/lib' go test -count=1 -short ./...
CGO_LDFLAGS='-L/lib' go build -buildmode=c-shared -o /tmp/plugwith-vst2.so ./cmd/plugwith-vst2
CGO_LDFLAGS='-L/lib' go build -buildmode=c-shared -o /tmp/plugwith-vst3.so ./cmd/plugwith-vst3
```

`format/vst2/testdata/gain.c` をビルドし、`plugwith info` で
`Gain`、`VST 2.4`、`2 in / 2 out`、`tset (0x74736574)` が表示されることも
確認した。

VST3 shim の修正は、Nix と同じ次の警告条件で確認した。

```console
g++ -std=c++17 -I./include/vst3 \
  -Wformat -Wformat-security -Werror=format-security \
  -fPIC -c runtime/vst3plugin/shim.cpp
```

さらに `CGO_CXXFLAGS` に同じ警告条件を追加して、
`go build ./...`、VST3 の c-shared ビルド、`go test ./...` が成功することを
確認した。この環境には `nix` コマンドが無いため、`nix build` 自体は未実行。

### Caster による検証

subagent Caster に移行後の独立検証を実施させ、最終判定 **PASS** を得た。

確認項目:

- import 境界
- unsafe AEffect ミラー撤去
- opcode 値
- chunk / editor 経路
- ローダ異常系
- Magic 不正な AEffect の拒否
- build / vet / test / race / short
- VST2 / VST3 の c-shared ビルド
- CLI `info` のスモークテスト

Caster の初回検証後に Magic ガードと chunk 所有権コメントを追加したため、
最終ツリーでも再検証し、再度 PASS を確認した。

## 既知の制限と残課題

- `lib/vst2` 内では上流 `pipelined.dev/audio/vst2` を alias のために
  import している。今回の移行は、`lib/vst2` を唯一の境界にするもの。
- 実在する第三者 VST2 プラグインでの確認は未実施。テストは C フィクスチャのみ。
- 実 JACK サーバでの音声処理は未検証。
- 非 Linux の VST2 ローダは未実装で、`lib/vst2.Open` は `ErrUnsupported` 相当の
  エラーを返す。
- この環境では Go コマンドに `CGO_LDFLAGS=-L/lib` が必要。
- `docs/logs/2026-12-04_vst2-local-library.md` の「次の作業」は履歴であり、
  今回の移行で 1 と 2 は完了した。
