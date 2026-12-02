# plugwith

VST2 プラグインホスト（開発中）。まずは VST2 プラグインの情報を表示できる
スタンドアロン CLI `plugwith` を実装しています。

## 必要なもの

- Go 1.26 以降
- cgo が使える C コンパイラ（`pipelined.dev/audio/vst2` が cgo を使います）

## ビルド

```console
$ go build -o plugwith ./cmd/plugwith
```

## 使い方

```console
$ ./plugwith info /path/to/plugin.so
Path:              /usr/lib/vst/gain.so
Format:            VST 2.4
Name:              Gain
Product:           plugwith test plugin
Vendor:            nyarla
Category:          Effect
Unique ID:         tset (0x74736574)
Version:           1000
Vendor version:    1234
Inputs / outputs:  2 in / 2 out
Parameters:        2
Programs:          2
Current program:   Init
Precision:         float32
Flags:             floatProcessing, programChunks

Capabilities:
  ...
  bypass               no
  supportsDouble       yes

Parameters:
  #  Name  Value  Display  Unit  Kind
  0  Gain  0.5    +0.50    db    int 0..100
  1  Mode  1      +1.00    -     switch

Programs:
  0  Init
  1  Loud
```

サブコマンド:

| コマンド | 説明 |
| --- | --- |
| `plugwith info <plugin>...` | プラグインの情報を表示する（`plugwith <plugin>` も同じ） |
| `plugwith scan [dir]...` | ディレクトリを走査して見つかったプラグインを一覧表示する |
| `plugwith paths` | OS ごとの既定の VST2 ディレクトリを表示する |

オプション（`info` / `scan` 共通）:

| オプション | 説明 |
| --- | --- |
| `-json` | JSON で出力する |
| `-short` | パラメータ・プログラム・ケイパビリティの一覧を省略する |
| `-debug` | プラグインへの dispatch とホストコールバックを表示する |
| `-timeout <duration>` | 1 プラグインあたりの制限時間（既定 30s） |

オプションはプラグインのパスの後ろに書いても構いません
（`plugwith info plugin.so -json`）。

## 構成

```
cmd/plugwith/   スタンドアロン CLI
host/           VST2 ホスト側の実装
host/testdata/  テスト用の最小ネイティブ VST2 プラグイン（C）
```

`host` パッケージ:

- `Host` — プラグインからのコールバック（サンプルレート、バッファサイズ、
  ベンダー名など）に応答する実装。
- `Probe` / `ProbeWith` — プラグインをロードして `Info` を収集する。
- `Scan` / `PluginPaths` — ディレクトリからプラグインを探す。
- `Preflight` — ロード前にプラグインらしいファイルかを検証する。

## 設計メモ

- **AEffect の読み取り**: `pipelined.dev/audio/vst2` はホスト側から
  `AEffect` のフィールド（入出力数、UniqueID、バージョン）を公開していない
  ため、`host/effect.go` で先頭部分だけをミラーした構造体を `unsafe` で
  読んでいます。マジック値（`VstP`）を検証し、一致しなければ読まずに
  諦めます。
- **別プロセスでの走査**: プラグインはネイティブコードで、クラッシュや
  ハングを起こし得ます。`info` / `scan` はプラグインごとに自分自身を
  子プロセスとして起動して情報を集めるため、壊れたプラグインがあっても
  ホスト全体は落ちません（`-timeout` で打ち切り）。
- **ロード前の検証**: 依存ライブラリの
  `dlerror` 文字列を `free` するバグがあり、`dlopen` / `dlsym` が失敗すると
  プロセスが abort します。`Preflight` が ELF と `VSTPluginMain` シンボルを
  事前に確認することで、明らかにプラグインでないファイルでこの経路を
  踏まないようにしています（それでも依存解決に失敗するプラグインは
  子プロセス側で落ちます）。

## 既知の制限

- 音声処理はまだ実装していません（情報表示のみ）。
- プラグイン GUI（エディタ）には未対応です。
- Linux での動作を確認しています。macOS の `.vst` バンドルと Windows の
  読み込みは未検証です。
- パラメータ・プログラムの一覧は 4096 件で打ち切ります。

## 今後の予定

1. プラグインのロードと音声処理（オフラインレンダリング、WAV 入出力）
2. パラメータの設定・プリセット（チャンク）の保存
3. リアルタイム再生と MIDI 入力
4. 複数プラグインのチェイン
