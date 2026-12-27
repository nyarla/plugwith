# AGENTS

## プロジェクト概要

`plugwith` は VST2 / VST3 / CLAP プラグインホスト。次の 4 つの実行形態を持つ。

| 実行形態               | エントリポイント           | 役割                                                  |
| ---------------------- | -------------------------- | ----------------------------------------------------- |
| `plugwith`             | `cmd/plugwith`             | プラグイン情報の表示・走査を行う CLI                  |
| `plugwith-jack-client` | `cmd/plugwith-jack-client` | プラグインを JACK クライアントとして動作させる        |
| `plugwith-vst2`        | `cmd/plugwith-vst2`        | VST2 ホストから読み込むラッパープラグイン（c-shared） |
| `plugwith-vst3`        | `cmd/plugwith-vst3`        | VST3 ホストから読み込むラッパープラグイン（c-shared） |

主なパッケージ:

| パス                                          | 役割                                                   |
| --------------------------------------------- | ------------------------------------------------------ |
| `runtime/standalone`                          | CLI の実装。プラグインごとに子プロセスで調査する       |
| `runtime/jack`                                | JACK オーディオ処理、ポート構成、X11 エディタ          |
| `runtime/pluginhost`                          | ラッパーが内部プラグインを扱う共通抽象 `Hosted`        |
| `runtime/vst2plugin` / `runtime/vst3plugin`   | ラッパー側の ABI、設定、state（VST3 は C++ shim）      |
| `format`                                      | 全実行形態共通の形式判定 `Detect` と `DiscoverPlugins` |
| `format/vst2` / `format/vst3` / `format/clap` | 各形式の CLI / JACK / ラッパー向けアダプタ             |
| `lib/vst2` / `lib/vst3` / `lib/clap`          | 低レベルホスト実装、C / C++ shim、同梱ヘッダ           |
| `gui/x11`                                     | X11 ウィンドウ、XEmbed、VST2 / VST3 / CLAP エディタ    |
| `host`                                        | 形式非依存の語彙（`Kind`）                             |

詳細は `README.md`（使い方・構成・設計メモ・既知の制限）、現行タスクは
`docs/tasks/done/2026-12-27_001_current-tasks.md`、過去の作業記録は `docs/logs/` を参照する。

## 利用技術

| 分野   | 内容                                                             |
| ------ | ---------------------------------------------------------------- |
| 言語   | Go 1.26（cgo）、C、C++                                           |
| 対象   | VST2 / VST3 / CLAP（Linux 向け）                                 |
| 音声   | JACK 2（`libjack`）、float32 / float64                           |
| GUI    | X11（`github.com/jezek/xgb`）、XEmbed                            |
| ビルド | Go modules、Nix（`flake.nix` / `default.nix`）、arion            |
| CI     | GitHub Actions（`go test`、actionlint、ghalint、ghasec、zizmor） |

## 開発コマンド

ビルド:

```console
go build -o plugwith ./cmd/plugwith
go build -o plugwith-jack-client ./cmd/plugwith-jack-client
go build -buildmode=c-shared -o plugwith-vst2.so ./cmd/plugwith-vst2
go build -buildmode=c-shared -o plugwith-vst3.so ./cmd/plugwith-vst3
```

テストと静的検査:

```console
CGO_LDFLAGS=-L/lib go test ./... -count=1
CGO_LDFLAGS=-L/lib go test ./... -short -count=1
CGO_LDFLAGS=-L/lib go vet ./...
```

- この開発環境では JACK のリンクに `CGO_LDFLAGS=-L/lib` が必要。
- `-short` はネイティブフィクスチャのビルドと c-shared ビルドのテストを省略する。
- cgo を有効にする必要があり、C / C++ コンパイラと `libjack-jackd2-dev` 相当が必要。
- VST3 / CLAP のヘッダは `lib/vst3/include` / `lib/clap/include` に同梱済みで、外部 SDK は不要。
- テスト用プラグインは `format/*/testdata` と `lib/*/testdata` にある。
  実 JACK サーバや実 X11 サーバはテストに必須ではない（`DISPLAY` がない GUI テストは skip）。
- Nix の `checkPhase` は `"true"` なので `nix-build` では Go テストが走らない。
- `.gitignore` 対象のビルド成果物（`*.so`、`.tmp-arion-*`、`plugwith` など）はコミットしない。

実行例:

```console
go run ./cmd/plugwith info path/to/plugin.so
go run ./cmd/plugwith scan path/to/plugins
go run ./cmd/plugwith paths
go run ./cmd/plugwith-jack-client -gui path/to/plugin.so
```

`plugwith` のサブコマンドは `info` / `scan` / `paths` / `version`（引数なしの
`plugwith <plugin>` は `info` と同じ）。`plugwith-jack-client` は `-state` /
`-save-state` / `-gui` / `-plugin-id` / `-double` などに対応する。
全オプションと出力例は `README.md` を参照する。

## 実装上の注意

- プラグイン形式の判定は `format.Detect`、`scan` の探索は `format.DiscoverPlugins` に集約する。
- プラグインはネイティブコードでクラッシュ・ハングし得るため、`plugwith info` / `scan` は
  子プロセス（`__probe`）で調査する。CLI 本体で直接ロードしない。
- 形式固有の処理は `lib/*`、共通語彙への変換は `format/*` が担当する。
  `format/*` は `lib/*` の一部機能しか公開しないため、runtime から使う API は
  必要に応じて `format/*` に追加する。
- VST2 / VST3 ラッパーの内部プラグインは環境変数（`PLUGWITH_VST2_*` / `PLUGWITH_VST3_*`）か
  sidecar の `.conf` で選ぶ。書式は `README.md` を参照する。
- VST3 / CLAP の非オーディオ呼び出しは `runtime/pluginhost` のメインスレッド機構で処理し、
  オーディオ処理はオーディオスレッドで行う。オーディオ経路でメインスレッドを待ったり
  不要な割り当てを増やしたりしない。
- ラッパーの state はホストから渡される信頼できない入力として扱い、記録された内部プラグインの
  パス・ID を現在の設定と照合する。
- cgo の境界は `lib/*/shim.*`、`runtime/vst2plugin`、`runtime/vst3plugin` に分離されている。
  X11 は Go の `xgb` を使うため `libX11` の開発ファイルは不要。

## ファイル検索

ファイル検索は下記のパスに対してのみ許可される。それ以外は禁止。

- `/app`
- `/bin`
- `/etc`
- `/go`
- `/include`
- `/lib`
- `/libexec`
- `/share`

特に `/nix/store` はファイルが大量にあり検索も時間が掛かるので検索などのスキャンは禁止。

## Git

- コミット時のユーザー名は `pi`、メールアドレスは `pi@nyarla.jp` を使う。
- コミットメッセージにはConventional Commitsを使う。

## Go

- ライブラリについて調べる時は `/go` を参照する
