# plugwith ネットワーク PoC 実行手順

- 対象仕様: `docs/network/PoC.md`、`docs/network/spec.md`
- 関連文書: `docs/network/features.md`（機能一覧・実装状況）
- 対象環境: Linux ネイティブ環境（x86_64 など）
- 最終更新: 2026-12-29
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-018、`docs/tasks/done/2026-12-30_001_plugin-with-network.md` PWN-001（互換性メモ）、PWN-401〜PWN-405（任意プラグイン・`pwnet-jack`・最終受け入れ）

この文書は、Linux 上でデーモン、エージェント、プラグインホスト、コントロール
クライアント（および検証用の JACK クライアント）からなる pwnet をビルド・実行し、
loopback の自動テストと任意の LAN 手動確認を再現するための手順をまとめる。
現行実装は VST2 / VST3 / CLAP の任意プラグイン 1 つ、正規化パラメータの
一覧・取得・設定と変更通知、非対称チャネルを含む連続音声ストリーム、MIDI 1.0 /
SysEx の MIDI ストリーム、`pwnet-jack` による JACK 音声/MIDI ブリッジに対応する。
実 LAN の 2 マシン間確認は任意の手動確認であり、PoC の合否条件には含めない。
現行コードベースの機能全体と PoC 後の最終ゴールは `docs/network/features.md` を参照する。

後半の「任意プラグインと `pwnet-jack` の手動確認（PWN-404）」では、任意の
VST2 / VST3 / CLAP プラグインを `pwnet-jack` から JACK の音声・MIDI ポートへ
ブリッジし、パラメータ設定を確認する手順を記載する。既存の `pwnetctl`
疑似入出力（固定波形 `ramp-pair-v1` とゴールデン）との違いは同節の冒頭で説明する。

## 必要なもの

- Linux ネイティブ環境
- Go 1.26 以降
- C コンパイラ（`cc`、または `CC` 環境変数で指定したコンパイラ）
- `CGO_LDFLAGS=-L/lib` は、このリポジトリの開発環境で `libjack` をリンクする
  テストを実行するために必要（JACK の開発ファイルが標準の検索パスにある環境では
  不要な場合がある）
- ネットワーク PoC のビルドと自動テストに、実 JACK サーバ・X11 サーバ・実音声
  デバイスは不要

## ビルド

リポジトリのルートで、pwnet の実行ファイル（デーモン・エージェント・
プラグインホスト・コントロールクライアント・JACK ブリッジクライアント）と
CLAP `gain` フィクスチャを作業用ディレクトリへビルドする。`POC` は作業用
ディレクトリの例であり、任意の書き込み可能なパスに置き換えてよい。

```console
$ cd /path/to/plugwith
$ POC=/tmp/plugwith-poc
$ mkdir -p "$POC"
$ go build -o "$POC/pwnet-daemon" ./cmd/pwnet-daemon
$ go build -o "$POC/pwnet-agent" ./cmd/pwnet-agent
$ go build -o "$POC/pwnet-plugin-host" ./cmd/pwnet-plugin-host
$ go build -o "$POC/pwnetctl" ./cmd/pwnetctl
$ CGO_LDFLAGS=-L/lib go build -o "$POC/pwnet-jack" ./cmd/pwnet-jack
$ cc -std=c11 -shared -fPIC -O0 -Wall -Wextra -Werror \
    -I lib/clap/include \
    -o "$POC/gain.clap" lib/clap/testdata/gain.c -lm
```

`CGO_LDFLAGS=-L/lib` は JACK をリンクする `pwnet-jack` のビルドで必要になる
環境向けの指定である（`libjack` が標準検索パスにある環境では不要）。

`CC` を指定する場合は `cc` をその値に置き換える。フィクスチャのビルド方法と
固定パラメータは `docs/network/spec.md` の「CLAP `gain` フィクスチャと期待出力」
を参照する。

## プロセス構成と CLI 操作例

pwnet の役割と起動方法は次のとおり。

| プロセス | 実行ファイル | 起動方法 | 役割 |
| --- | --- | --- | --- |
| デーモン | `pwnet-daemon` | 手動で起動する | WebSocket を待ち受け、ノード登録・セッション・接続を管理する。音声/MIDI は中継しない |
| エージェント | `pwnet-agent` | 手動で起動する | デーモンへ登録し、許可プラグインのカタログを公開する。`instance.create` を受けてプラグインホストを起動する |
| プラグインホスト | `pwnet-plugin-host` | エージェントが `-plugin-host` の設定に従って子プロセスとして起動する | stdin/stdout のローカル IPC で制御を受け、任意プラグインを読み込んで UDP 音声/MIDI ストリームを処理する |
| コントロールクライアント | `pwnetctl` | 手動で起動する | デーモンへ制御要求を送り、疑似入出力または汎用音声/MIDI ストリームでプラグインを操作し、パラメータ一覧・設定・変更通知を扱う |
| JACK ブリッジクライアント | `pwnet-jack` | 手動で起動する（任意確認） | JACK の音声/MIDI ポートと pwnet の音声/MIDI ストリームをブリッジし、起動時パラメータ設定と変更通知ログを扱う |

通常の PoC 実行ではプラグインホストを手動で起動しない。エージェントの `-plugin-host` に
プラグインホスト実行ファイルのパスを渡す。プラグインホスト単体の CLI フラグ
（`-plugin` / `-max-frame-bytes` / `-log-level` / `-log-file` / UDP / 音声フラグ）は
ローカル IPC のテストや直接起動の確認に使う。プラグインホストのログは既定で
`info` レベル・標準エラー出力へ出る（標準出力はローカル IPC 専用）。詳細な動作
ログは `-log-level debug`、ファイルへ追記する場合は `-log-file <path>` を指定する
（環境変数 `PWNET_PLUGIN_HOST_LOG_LEVEL` / `PWNET_PLUGIN_HOST_LOG_FILE`、
フォールバックとして `PWNET_LOG_LEVEL` / `PWNET_LOG_FILE` と
`PLUGWITH_LOG_LEVEL` / `PLUGWITH_LOG_FILE` でも設定できる）。`debug` は
起動設定・要求受信・応答書き込み・プラグイン読み込み・ストリーム操作・音声パケット
処理、`info` は UDP バインド・`ready` 通知・インスタンス / ストリームの作成 / 開始 /
停止・`shutdown` と停止、`warn` は不正なローカル IPC・インスタンス / ストリーム操作や
プラグイン読み込み / 終了の失敗・音声パケットや受信ループ・後始末の失敗、`error` は
設定 / 起動失敗・ローカル IPC の読み書き失敗・`shutdown` の致命的な終了失敗を表す。

### 1. デーモンを起動する（端末 1）

```console
$ /tmp/plugwith-poc/pwnet-daemon -listen 127.0.0.1:7070
```

既定の待ち受けアドレスは `127.0.0.1:7070`、制御 WebSocket のパスは
`/v1/control` 固定である。停止は `Ctrl-C`（SIGINT）または SIGTERM で行う。
ログは既定で `info` レベル・標準出力へ出る。詳細な動作ログは
`-log-level debug`、ファイルへ追記する場合は `-log-file <path>` を指定する
（環境変数 `PWNET_DAEMON_LOG_LEVEL` / `PWNET_DAEMON_LOG_FILE`、フォールバックとして
`PWNET_LOG_LEVEL` / `PWNET_LOG_FILE` と `PLUGWITH_LOG_LEVEL` / `PLUGWITH_LOG_FILE`
でも設定できる）。`debug` はリクエスト・ハートビート・イベント転送、`info` は待ち受け・停止・
接続・ノード登録・セッション / インスタンス / 接続のイベント、`warn` は
タイムアウト・不正要求・ロールバックなどの警告、`error` は待ち受け失敗や
サーバ異常終了を表す。

### 2. エージェントを起動する（端末 2）

デーモンが待ち受けを開始してから起動する。

```console
$ /tmp/plugwith-poc/pwnet-agent \
    -daemon-url ws://127.0.0.1:7070/v1/control \
    -node-id agent-1 \
    -plugin-host /tmp/plugwith-poc/pwnet-plugin-host \
    -plugin /tmp/plugwith-poc/gain.clap \
    -udp-host 127.0.0.1 \
    -udp-port-min 20000 \
    -udp-port-max 20099
```

`-plugin` はエージェントが許可するプラグインのカタログであり、複数回指定できる。
PoC では CLAP `gain` フィクスチャのパスを指定する。プラグインホストは
`instance.create` を受けたときに初めて起動され、`instance.destroy` または
セッション終了で終了する。停止は `Ctrl-C`（SIGINT）または SIGTERM で行う。
ログは既定で `info` レベル・標準出力へ出る。`-log-level` / `-log-file` と
`PWNET_AGENT_LOG_LEVEL` / `PWNET_AGENT_LOG_FILE`（フォールバックとして
`PWNET_LOG_LEVEL` / `PWNET_LOG_FILE` と `PLUGWITH_LOG_LEVEL` / `PLUGWITH_LOG_FILE`）
で制御でき、`debug` はカタログ構築・
接続・hello・ハートビート・イベント受信・プラグインホスト操作・要求処理、
`info` は接続・登録・停止・インスタンス / ストリーム / セッションのイベント、
`warn` は不正要求・プラグインホストの起動失敗や異常終了・要求失敗・通知失敗、
`error` は設定・接続 / 登録失敗・接続断やハートビート失敗による停止を表す。

### 3. コントロールクライアントを実行する（端末 3）

エージェントの登録完了を待ってから起動する（目安として 1 秒程度待つ。登録前に
実行すると `node_unavailable` になることがあるため、その場合は再実行する）。

```console
$ /tmp/plugwith-poc/pwnetctl \
    -daemon-url ws://127.0.0.1:7070/v1/control \
    -node-id ctl-1 \
    -plugin /tmp/plugwith-poc/gain.clap \
    -format clap \
    -param id:1=0.35 \
    -target-node-id agent-1 \
    -duration 500ms \
    -output /tmp/plugwith-poc/pseudo-output.json \
    -udp-host 127.0.0.1 \
    -udp-port-min 20100 \
    -udp-port-max 20199
```

コントロールクライアントは `hello`、`session.create`、`instance.create`、
`-list-params` 指定時の `param.list`、`-param` 指定時の `param.set`、
`connection.create`、`-duration` の維持、`connection.remove`、`session.close` を
順に実行する。成功時は終了コード 0 で終了し、stderr には何も出力しない
（`-log-param-changes` を指定した場合を除く）。
PWN-102 でプラグインホストの Gain ID `1` の暗黙設定が削除されたため、
ゴールデン出力を得る `-param id:1=0.35`（-6 dB 相当）を上記の例では明示している。
`-plugin` の値はエージェントのカタログに登録されたパス文字列と完全一致させる
必要がある（コントロールクライアント側でプラグインファイルを開くわけではない）。
PoC のエージェントカタログはプラグイン ID を空で公開するため、`gain.clap` は
`-plugin` のパス指定で選ぶ（`-plugin-id` はカタログの ID と一致しない）。

`-duration` を `0` にすると開始直後に停止する。疑似入出力は固定波形
`ramp-pair-v1` の 4 パケット（48000 Hz、2 チャンネル、128 フレーム、合計 512 フレーム）を
1 回送信し、返送された `gain` 処理結果を `-output` の JSON に保存する。
PWN-303 の連続処理ポンプにより、プラグインホストは `-duration` の間も
`framesPerPacket` 単位で出力を返し続けるため、`packets` / `frames` / `samples` は
`-duration` と実時間に応じて 512 フレーム以上に増える。

正常終了後、`/tmp/plugwith-poc/pseudo-output.json` は次の値を持つ。

| フィールド | 期待値 |
| --- | --- |
| `streamId` | 0 以外 |
| `sampleRate` | `48000` |
| `channels` | `2` |
| `framesPerPacket` | `128` |
| `packets` | 4 以上（`-duration` に依存） |
| `frames` | 512 以上で `packets * 128` |
| `sent` | `4`（疑似入力で送信したパケット数） |
| `sendErrors` | `0` |
| `dropped` | `0` |
| `samples` | `channels * frames` 要素（チャンネル優先 planar、`gain` の -6 dB 適用結果） |

返送 `samples` の各チャンネル先頭 512 フレームが固定波形 `ramp-pair-v1` に対する
ゴールデン出力と一致することは、自動テストと
`go test ./network/fixture -count=1` で確認できる。

### 4. 終了と後始末

コントロールクライアント終了後にプラグインホストはエージェントによって終了され、UDP ポートも
解放される。続けて端末 1・2 で `Ctrl-C`（SIGINT）または SIGTERM を送り、
デーモンとエージェントを終了する。終了後は次で残留プロセスがないことを確認できる。

```console
$ pgrep -a 'pwnet' || true
```

## 任意プラグインと `pwnet-jack` の手動確認（PWN-404）

### `pwnetctl` 疑似入出力と `pwnet-jack` の使い分け

- `pwnetctl -output`: 固定波形 `ramp-pair-v1` を UDP で送信し、返送結果を疑似出力
  JSON に保存する PoC / ゴールデン検証の経路である。実 JACK サーバや実音声デバイスは
  不要。`-list-params` / `-param <parameterId|index:n>=<value>` / `-format` /
  `-plugin-id` により任意プラグインの一覧取得・起動前パラメータ設定も行える。
- `pwnet-jack`: 実 JACK クライアントとして `audio_in_N` / `audio_out_N` / `midi_in` /
  `midi_out` を登録し、JACK の process callback と pwnet の音声・MIDI ストリームを
  ブリッジする。プラグインは常にエージェント配下のプラグインホストだけが読み込み、
  `pwnet-jack` 自身はプラグインファイルを開かない。JACK サーバへ接続できる環境で、
  音声・MIDI の往復とパラメータ設定の反映を確認する経路である。
- 1 エージェントは同時に 1 インスタンスだけ持つため、同じ `-target-node-id` に対して
  `pwnetctl` と `pwnet-jack` を同時に起動しない。パラメータはどちらも
  `-param` をストリーム開始前に適用する。

### `pwnet-jack` とフィクスチャのビルド

作業用ディレクトリを `POC=/tmp/plugwith-poc` とする（前節のビルドを実行済みなら
`pwnet-jack` だけ追加すればよい）。

```console
$ CGO_LDFLAGS=-L/lib go build -o "$POC/pwnet-jack" ./cmd/pwnet-jack
```

CLAP / VST3 / VST2 の `gain` フィクスチャは次のようにビルドする。

```console
$ # CLAP (2 in / 2 out, MIDI パススルー, パラメータ id:1=Gain (-20..+20 dB))
$ cc -std=c11 -shared -fPIC -O0 -Wall -Wextra -Werror \
    -I lib/clap/include \
    -o "$POC/gain.clap" lib/clap/testdata/gain.c -lm
$ # VST3 (2 in / 2 out, MIDI パススルー。CC7 も試す場合は -DPW_VST3_FIXTURE_MIDI_CC=1 を追加)
$ c++ -std=c++17 -shared -fPIC -O0 \
    -I lib/vst3/include \
    -o "$POC/gain-vst3.so" lib/vst3/testdata/gain.cpp
$ # VST2 (2 in / 2 out, MIDI / SysEx パススルー, パラメータ index:0=Gain)
$ cc -std=c11 -shared -fPIC -O0 \
    -DPW_VST2_FIXTURE_MIDI_ECHO=1 \
    -I lib/vst2/include \
    -o "$POC/gain-vst2.so" lib/vst2/testdata/plugin.c
```

`cc` / `c++` は環境に応じて `CC` / `CXX` の値へ置き換える。

### CLAP での起動例（デーモン・エージェント・`pwnet-jack`）

デーモン（端末 1）を起動する（既定のサンプルレートは 48000 Hz）。

```console
$ "$POC/pwnet-daemon" -listen 127.0.0.1:7070
```

エージェント（端末 2）で使用するプラグインをカタログへ登録する。

```console
$ "$POC/pwnet-agent" \
    -daemon-url ws://127.0.0.1:7070/v1/control \
    -node-id agent-1 \
    -plugin-host "$POC/pwnet-plugin-host" \
    -plugin "$POC/gain.clap" \
    -udp-host 127.0.0.1 \
    -udp-port-min 20000 \
    -udp-port-max 20099
```

エージェントの登録完了を待ってから `pwnet-jack`（端末 3）を起動する。
`-plugin` の値はエージェントの `-plugin` に登録したパス文字列と完全一致させる
（同じシェル変数 `$POC` を使って絶対パスで揃える）。

```console
$ "$POC/pwnet-jack" \
    -daemon-url ws://127.0.0.1:7070/v1/control \
    -node-id jack-1 \
    -target-node-id agent-1 \
    -plugin "$POC/gain.clap" \
    -format clap \
    -name pwnet-gain \
    -frames-per-packet 128 \
    -param id:1=0.35 \
    -udp-host 127.0.0.1 \
    -udp-port-min 20200 \
    -udp-port-max 20299 \
    -log-level info
```

- `-format` は `vst2` / `vst3` / `clap`。省略時はローカル検出、できなければ
  エージェントのカタログから解決する。
- 複数プラグインを含む VST3 / CLAP ファイルや ID で選ぶ場合は `-plugin-id <id>` を
  併用する。VST2 では `-plugin-id` を指定できない（設定エラーになる）。
- `-frames-per-packet` は音声・MIDI ストリームのパケットフレーム数で、既定は 128。
  実ポートのチャネル数に対する MTU 上限（既定 1200 バイト）を超える値は
  `connection.create` 前の検証で起動エラーになる。
- `-param` はストリーム開始前に `param.set` として適用する。値域外（0..1 外）や
  構文不正は CLI 引数検証（`config.ParseJack`）でセッション作成前にエラー終了し、
  未知 ID や読み取り専用パラメータなど `param.set` 自体の失敗は起動エラーとなって
  インスタンス・セッション・JACK ポートをロールバックして終了する。
- `-log-level debug`（または `-debug`）を指定すると `parameter: ...` の詳細一覧も
  ログへ出る。`-log-level info` では件数と設定結果、変更イベントを確認できる。
  ログは `PWNET_JACK_LOG_LEVEL` / `PWNET_JACK_LOG_FILE`（フォールバックは
  `PWNET_LOG_*`、`PLUGWITH_LOG_*`）と `-log-level` / `-log-file` で設定でき、
  コマンドライン引数が環境変数より優先される。

正常起動時は次のようなログが出る。

```text
JACK client ready: name=pwnet-gain sample-rate=48000 buffer-size=128
instance created: id=... name=Gain format=clap ports=audio:2/2 midi:1/1 latency=64 tail=128
parameters: count=10
parameter set: index=0 id=id:1 value=0.35 display="-6.00 dB"
connection created: id=conn-1 stream=1 media=audio sample-rate=48000 frames=128 start-sample-pos=0
connection created: id=conn-2 stream=2 media=midi sample-rate=48000 frames=128 start-sample-pos=...
```

### JACK ポートの確認と接続

`pwnet-jack` は **自動接続しない**。`-name` で指定したクライアント名のポートを
`jack_lsp -p` で確認し、`jack_connect` で明示的に接続する。

```console
$ jack_lsp -p pwnet-gain | grep '^pwnet-gain:'
$ jack_connect system:capture_1 pwnet-gain:audio_in_1
$ jack_connect system:capture_2 pwnet-gain:audio_in_2
$ jack_connect pwnet-gain:audio_out_1 system:playback_1
$ jack_connect pwnet-gain:audio_out_2 system:playback_2
$ jack_lsp -c pwnet-gain
```

MIDI は JACK の MIDI クライアント（例として利用環境にある MIDI ソース / モニタ）を
`midi_in` と `midi_out` へ接続する。自動接続はしない。

```console
$ jack_connect <midi-source>:<port> pwnet-gain:midi_in
$ jack_connect pwnet-gain:midi_out <midi-destination>:<port>
```

例えば CLAP `gain` フィクスチャへ note on/off、CC、SysEx を送ると、フィクスチャの
実装範囲で同じ MIDI メッセージが `midi_out` へ返る。音声は `-param id:1=0.35`
（-6 dB 相当、線形約 0.501）に応じた振幅で出力され、`gain` の入力波形や
ジェネレータ出力が確認できる。`jack_lsp -c <client>` で接続状態を確認できる。

### VST3 / VST2 の実行例

VST3 フィクスチャでは、エージェントと `pwnet-jack` の両方で同じ
`gain-vst3.so` を指定する。

```console
$ "$POC/pwnet-agent" \
    -daemon-url ws://127.0.0.1:7070/v1/control \
    -node-id agent-1 \
    -plugin-host "$POC/pwnet-plugin-host" \
    -plugin "$POC/gain-vst3.so"
$ "$POC/pwnet-jack" \
    -daemon-url ws://127.0.0.1:7070/v1/control \
    -node-id jack-vst3 \
    -target-node-id agent-1 \
    -plugin "$POC/gain-vst3.so" \
    -format vst3 \
    -name pwnet-vst3 \
    -param id:0=0.25 \
    -log-level info
```

VST2 フィクスチャでは、VST2 のパラメータ識別子は `index:<n>` であり、
`-plugin-id` は使用できない。

```console
$ "$POC/pwnet-agent" \
    -daemon-url ws://127.0.0.1:7070/v1/control \
    -node-id agent-1 \
    -plugin-host "$POC/pwnet-plugin-host" \
    -plugin "$POC/gain-vst2.so"
$ "$POC/pwnet-jack" \
    -daemon-url ws://127.0.0.1:7070/v1/control \
    -node-id jack-vst2 \
    -target-node-id agent-1 \
    -plugin "$POC/gain-vst2.so" \
    -format vst2 \
    -name pwnet-vst2 \
    -param index:0=0.25 \
    -log-level info
```

### 非対称チャネル・無入力ジェネレータ・MIDI 専用の例

フィクスチャはコンパイル時のマクロで入出力チャネル数や MIDI 専用構成を切り替えられる。

```console
$ # CLAP: 1 in / 2 out
$ cc -std=c11 -shared -fPIC -O0 -I lib/clap/include \
    -DPWCLAP_AUDIO_IN_CHANNELS=1 -DPWCLAP_AUDIO_OUT_CHANNELS=2 \
    -o "$POC/gain-1in2out.clap" lib/clap/testdata/gain.c -lm
$ # CLAP: 0 in / 2 out (無入力ジェネレータ)
$ cc -std=c11 -shared -fPIC -O0 -I lib/clap/include \
    -DPWCLAP_AUDIO_IN_CHANNELS=0 -DPWCLAP_AUDIO_OUT_CHANNELS=2 \
    -o "$POC/gain-gen.clap" lib/clap/testdata/gain.c -lm
$ # CLAP: MIDI 専用 (音声 0 in / 0 out)
$ cc -std=c11 -shared -fPIC -O0 -I lib/clap/include \
    -DPWCLAP_NO_AUDIO=1 \
    -o "$POC/gain-midi.clap" lib/clap/testdata/gain.c -lm
```

対応するビルドマクロは次のとおり。

| 構成 | CLAP | VST3 | VST2 |
| --- | --- | --- | --- |
| 1 in / 2 out | `-DPWCLAP_AUDIO_IN_CHANNELS=1 -DPWCLAP_AUDIO_OUT_CHANNELS=2` | `-DPW_VST3_FIXTURE_AUDIO_IN=1 -DPW_VST3_FIXTURE_AUDIO_OUT=2` | `-DPW_VST2_FIXTURE_INPUTS=1 -DPW_VST2_FIXTURE_OUTPUTS=2` |
| 0 in / 2 out | `-DPWCLAP_AUDIO_IN_CHANNELS=0 -DPWCLAP_AUDIO_OUT_CHANNELS=2` | `-DPW_VST3_FIXTURE_AUDIO_IN=0 -DPW_VST3_FIXTURE_AUDIO_OUT=2` | `-DPW_VST2_FIXTURE_INPUTS=0 -DPW_VST2_FIXTURE_OUTPUTS=2` |
| 2 in / 0 out | `-DPWCLAP_AUDIO_IN_CHANNELS=2 -DPWCLAP_AUDIO_OUT_CHANNELS=0` | `-DPW_VST3_FIXTURE_AUDIO_IN=2 -DPW_VST3_FIXTURE_AUDIO_OUT=0` | `-DPW_VST2_FIXTURE_INPUTS=2 -DPW_VST2_FIXTURE_OUTPUTS=0` |
| MIDI 専用 | `-DPWCLAP_NO_AUDIO=1` | `-DPW_VST3_FIXTURE_AUDIO_IN=0 -DPW_VST3_FIXTURE_AUDIO_OUT=0` | `-DPW_VST2_FIXTURE_INPUTS=0 -DPW_VST2_FIXTURE_OUTPUTS=0` |

VST2 フィクスチャで MIDI パススルーを確認する場合は、上表の構成に加えて
`-DPW_VST2_FIXTURE_MIDI_ECHO=1` を併用する。

`pwnet-agent` に該当フィクスチャのパスを `-plugin` で登録し、`pwnet-jack` を
同じパスと `-format` で起動する。登録される JACK ポートと確認のポイントは次により。

- **1 in / 2 out**（例: `gain-1in2out.clap`）: `audio_in_1`、`audio_out_1`、
  `audio_out_2`。入力 1 本と出力 2 本をそれぞれ `jack_connect` する。
- **0 in / 2 out（無入力ジェネレータ）**: `audio_in_*` は登録されず、
  `audio_out_1` / `audio_out_2` だけが登録される。出力だけを再生先へ接続する。
  フィクスチャは各チャンネルに `0.25 * gain` の定数を生成する（`id:1=0.35` なら
  約 `0.1253`）。
- **2 in / 0 out（無出力エフェクト）**: `audio_out_*` は登録されず、`audio_in_1` /
  `audio_in_2` だけが登録される。音声入力はプラグインへ渡されるが再生出力はない。
- **MIDI 専用**: 音声ポートは一切登録されず、`midi_in` / `midi_out` だけが登録される。
  音声ストリームは開かれないが、JACK の process callback がフレームクロックを進めるため
  MIDI ストリームは動作する。MIDI ポートだけを接続して確認する。
- 音声・MIDI のどちらのポートも持たないプラグインは `plugin has no audio or MIDI ports`
  で起動エラーになる。音声専用プラグインに MIDI 接続を要求すると
  `port_not_found` で拒否され、MIDI ポートのない方向には JACK ポートも登録されない。

### MIDI 1.0・SysEx の制限

- UDP の `media = midi` は MIDI 1.0 の生メッセージ列を `u16 frameOffset`、
  `u16 length`、`u8 data[length]` のイベント列として運ぶ。`frameOffset` は
  パケットの `frames` 未満で、音声と同じ `samplePos` 軸上のサンプル位置に対応する。
- 既定の MTU は 1200 バイト、固定ヘッダは 32 バイトなので 1 パケットのペイロード上限は
  1168 バイト、1 イベントのヘッダは 4 バイトなので単一 MIDI イベント（SysEx を含む）の
  データ上限は 1164 バイト。v1 は SysEx をフラグメント化しないため、これを超える
  イベントは送信不可（`ErrMIDIPacketTooLarge`、ブリッジでは警告・統計）として扱う。
- VST2 は MIDI 1.0 / SysEx を MIDI イベントとして扱う。VST3 は MIDI 1.0 へ変換可能な
  イベント（note / poly pressure / CC / SysEx など）のみ扱い、CC は `IMidiMapping` で
  パラメータへ割り当てられたものだけ通す（フィクスチャの `gain-midi-cc` は CC7 ch0 を
  パラメータ ID 1 へマップする）。note expression / chord / scale など変換できない
  イベントは破棄される。CLAP は raw MIDI（`clap_event_midi`）と SysEx
  （`clap_event_midi_sysex`）を扱い、CLAP note dialect との相互変換は行わない。
- 音声ストリームと MIDI ストリームは独立して 1 インスタンスへ同時に 1 本ずつ開ける。
  片方だけを開くプラグイン構成でも動作する。

### サンプルレート不一致と終了後の残留確認

JACK のサンプルレートとデーモンの設定サンプルレートが異なる場合、`pwnet-jack` は
`session.create` で失敗して終了する。例えば JACK が 48000 Hz で、デーモンを
`-sample-rate 44100` で起動した場合:

```console
$ "$POC/pwnet-daemon" -listen 127.0.0.1:7070 -sample-rate 44100
$ "$POC/pwnet-jack" \
    -daemon-url ws://127.0.0.1:7070/v1/control \
    -node-id jack-1 \
    -target-node-id agent-1 \
    -plugin "$POC/gain.clap" \
    -format clap \
    -name pwnet-gain
# => 終了コード 1、stderr に session.create と sample_rate_mismatch が表示される
```

同様に、プラグインインスタンスが報告するサンプルレートが JACK と異なる場合は
`instance.create` の検証エラーで終了する。実行中に JACK のサンプルレート変更が通知された
場合は再サンプリングせずエラー終了する。

`pwnet-jack` を `Ctrl-C`（SIGINT）または SIGTERM、JACK shutdown、制御接続断、
`event.instance_lost` / `event.stream_state failed` で終了させた後は、接続削除・
インスタンス破棄・セッション終了・JACK deactivate / ポート解除 / close が行われる。
次で残留が無いことを確認する。

```console
$ jack_lsp | grep '^pwnet-gain:' || true
$ pgrep -a 'pwnet-plugin-host' || true
$ ss -lunp | grep -E ':(200[0-9]{2}|202[0-9]{2})\b' || true
# デーモンとエージェントも Ctrl-C / SIGTERM で停止した後に確認する
$ pgrep -af 'pwnet-(daemon|agent|plugin-host|jack)' || true
$ ss -ltnp | grep ':7070\b' || true
```

`pwnet-jack` 終了後はプラグインホストの子プロセスと UDP ポートが解放され、
クライアント名に対応する JACK ポートが `jack_lsp` から消える。デーモン・エージェントを
停止した後は TCP 7070 の待ち受けと UDP ポートも残らない。

## PWN-001 仕様確定との互換性メモ

現行コードの PoC 手順は変更しない。`docs/network/spec.md` の「任意プラグイン実行・
パラメータ・音声/MIDI ストリーム仕様（PWN-001 で確定）」では、既存の CLAP
`gain` フィクスチャ手順と次の後方互換を維持する。

- 既存の `pwnetctl` フラグ（`-plugin` / `-plugin-id` / `-target-node-id` /
  `-duration` / `-output` と疑似入出力）は継続して使える。`media` 省略は音声扱い、
  対称 `channels` 2、`sampleRate` 48000、`framesPerPacket` 128 の既定経路も有効。
- CLAP `gain` の `ramp-pair-v1` 入力、`gain_golden.json` の期待値、疑似入出力
  4 パケットの手順は変更しない。
- PWN-102 でプラグインホストの Gain ID `1` を暗黙に `-6 dB` へ設定する処理を
  除去した。この runbook の `gain` 手順で同じゴールデン出力を得るには、
  ストリーム開始前に `pwnetctl -param id:1=0.35` を指定する（PWN-404 で既存の
  コマンド例へ追記済み。PWN-405 で実装との一致を再確認済み）。
- PWN-403 で `pwnetctl` に `-format vst2|vst3|clap` と `-list-params`
  （一覧を JSON で標準出力へ表示）、`-param <id>=<value>`（ストリーム開始前に
  正規化値を適用）、`-log-param-changes`（実行中の `event.param_changed` を
  stderr へ表示）を追加した。`-format` 省略時はローカル検出またはエージェント
  カタログから解決する。既存フラグ・疑似入出力手順は変更しない。
- 任意の VST2 / VST3 / CLAP プラグイン、非対称音声ストリーム、MIDI ストリーム、
  `pwnet-jack` の手順は後半の「任意プラグインと `pwnet-jack` の手動確認
  （PWN-404）」に記載する。

## 自動テストの実行方法

loopback の自動テストは、Linux かつ `-short` でなく C コンパイラが利用可能な
環境で実行される。4 プロセスの実行ファイルをテスト用の一時ディレクトリへ
ビルドし、loopback の空き TCP / UDP ポートと `network/fixture` のネイティブ
CLAP `gain` フィクスチャ・ゴールデン出力を使って検証する。

```console
$ CGO_LDFLAGS=-L/lib go test ./network/loopback -count=1 -v
```

PoC の基本テストには次の 5 ケースが含まれる。

- `TestPoCLoopbackAudioRoundTripAndCleanup`: 4 プロセス起動、PID・親子関係・
  ソケットの確認、既知波形の UDP 音声往復とゴールデン出力一致、終了後の
  プロセス・UDP ポート・TCP 待ち受け解放
- `TestPoCLoopbackPluginLoadFailureAndCleanup`: プラグインのロード失敗と後始末
- `TestPoCLoopbackInvalidControlMessagesAndSurvival`: 不正な制御メッセージと
  プロセスの生存
- `TestPoCLoopbackPluginHostCrashNotifiesCtlAndCleansUp`: プラグインホストクラッシュの
  通知・失敗状態・後始末
- `TestPoCLoopbackControlTimeoutAndCleanup`: 制御タイムアウトと遅延作成された
  インスタンスの後始末

同じパッケージには PWN-305 / PWN-310 / PWN-404 の任意プラグイン結合テストも含まれる。
特に `TestPWN404PwnetJackIntegrationWithRealDaemonAgentPluginHost` は、実 JACK サーバなしで
偽 JACK と実 `pwnet-daemon` / `pwnet-agent` / `pwnet-plugin-host` を組み合わせ、
VST2 / VST3 / CLAP の各フィクスチャで process callback を定期実行して音声と MIDI の
往復、`-param` 設定の音声結果への反映、終了後の JACK ポート・プラグインホスト・UDP
ポートの解放を検証する。

全パッケージのテストと静的検査は次のとおり。

```console
$ CGO_LDFLAGS=-L/lib go test ./... -count=1
$ CGO_LDFLAGS=-L/lib go test ./... -short -count=1
$ CGO_LDFLAGS=-L/lib go vet ./...
```

`-short` を付けると、ネイティブ CLAP フィクスチャのビルドと c-shared ビルドを
含むテスト、および loopback の結合テストは skip される。loopback のテストは
外部の JACK サーバ・X11 サーバ・実 LAN を必要とせず、自動テストの合否は
loopback の結果で判定する。

## 任意の LAN 手動確認手順

この手順は、2 台の Linux マシン間で loopback 以外の UDP 通信を確認するための
任意の手動確認である。実施しなくても PoC の合否には影響しない。NAT 越えや
認証・暗号化は対象外なので、信頼できる LAN 上で同じセグメントに接続した
2 台を使う。

### 構成と準備

- マシン A: デーモン、エージェント、プラグインホスト（`pwnet-agent` が起動）を動かす。
- マシン B: コントロールクライアントを動かす。
- 両方のマシンで同じリポジトリのビルド成果物を使う。少なくともマシン A に
  `pwnet-daemon` / `pwnet-agent` / `pwnet-plugin-host` と
  `gain.clap`、マシン B に `pwnetctl` を用意する。
- マシン A の `gain.clap` のパスは、後述するコントロールクライアントの `-plugin` に指定する
  文字列と完全に同じにする（マシン B にプラグインファイル自体は不要）。
- 到達可能な LAN の IP アドレスをマシン A は `A_IP`、マシン B は `B_IP` とする
  （例: `192.0.2.10` / `192.0.2.11` は実際の値に置き換える）。
  `-udp-host` に指定した値がそのまま相手へ広告されるため、`127.0.0.1` や
  `0.0.0.0` ではなく、相手から到達できる個別の LAN IP を指定する。
- ファイアウォールでは、マシン A への TCP 7070 と UDP 20000–20099 の受信、
  マシン B への UDP 20100–20199 の受信を許可する。

### マシン A でデーモンとエージェントを起動する

マシン A で、リポジトリのビルド手順に従って `POC=/tmp/plugwith-poc` に
実行ファイルと `gain.clap` を用意する。まずデーモンを起動する。

```console
$ /tmp/plugwith-poc/pwnet-daemon -listen 0.0.0.0:7070
```

別の端末でエージェントを起動する。ここでは `A_IP=192.0.2.10` の例を示す。

```console
$ /tmp/plugwith-poc/pwnet-agent \
    -daemon-url ws://127.0.0.1:7070/v1/control \
    -node-id agent-lan \
    -plugin-host /tmp/plugwith-poc/pwnet-plugin-host \
    -plugin /tmp/plugwith-poc/gain.clap \
    -udp-host 192.0.2.10 \
    -udp-port-min 20000 \
    -udp-port-max 20099
```

### マシン B でコントロールクライアントを実行する

マシン A のエージェントが登録されたことを確認してから、マシン B でコントロールクライアントを
起動する。`B_IP=192.0.2.11`、`A_IP=192.0.2.10` の例を示す。

```console
$ /tmp/plugwith-poc/pwnetctl \
    -daemon-url ws://192.0.2.10:7070/v1/control \
    -node-id ctl-lan \
    -plugin /tmp/plugwith-poc/gain.clap \
    -format clap \
    -param id:1=0.35 \
    -target-node-id agent-lan \
    -duration 500ms \
    -output /tmp/plugwith-poc/pseudo-output.json \
    -udp-host 192.0.2.11 \
    -udp-port-min 20100 \
    -udp-port-max 20199
```

成功時は loopback の実行例と同じ終了コード 0、空の stderr、同じメタデータの
`/tmp/plugwith-poc/pseudo-output.json` が得られる。マシン A とマシン B の
ファイアウォールや IP 設定が正しいことを確認する。終了後はマシン B の
コントロールクライアントが終了し、マシン A のエージェントがプラグインホストを終了させる。最後に
マシン A のエージェントとデーモンへ `Ctrl-C`（SIGINT）または SIGTERM を送る。

## 実施結果

### loopback 自動テスト

- 実施日: 2026-12-24
- 実施環境: Linux x86_64、Go 1.27.4、gcc 16.2.0
- 実施コマンド: `CGO_LDFLAGS=-L/lib go test ./network/loopback -count=1 -v`
- 結果: 成功。5 テスト（サブテストを含む）がすべて PASS。

### PWN-405 最終受け入れ確認

- 実施日: 2026-12-29
- 実施内容: Caster により、`cmd/pwnet-jack` ビルド、全テスト、`-short` テスト、
  `go vet`、既存コマンド・ラッパーのビルド回帰、loopback / ゴールデン / 異常系 /
  PWN-404 結合テスト、runbook のフィクスチャビルド例と `pwnetctl` 手順を確認。
- 結果の詳細: `docs/logs/2026-12-29_009_pwn-405-docs-build-final-acceptance.md` を参照。
- 環境制約: 実 JACK サーバがないため、`pwnet-jack` の実 JACK 上での手動確認は未実施。
  PWN-404 の偽 JACK + 実デーモン/エージェント/プラグインホスト結合テストと
  runbook の手順・コマンド一致確認で検証した。

### 実 LAN の 2 マシン間手動確認

- 実施状況: 未実施（2026-12-24 時点）
- 理由: PoC の検証環境が単一の Linux マシンのみで、2 台目の Linux マシンと
  LAN 区間を用意していないため。この確認は任意であり、PoC の合否条件には
  含めない。
- 実施時に記録する項目: 実施日、両マシンの OS・カーネル・Go / C コンパイラ、
  `A_IP` / `B_IP`、ファイアウォール設定、実行したコマンドとフラグ、
  `pseudo-output.json` のメタデータ、成功・失敗とエラーメッセージ、後始末の
  確認結果。実施した場合はこの節に追記する。

## 既知の制限

pwnet では次を対象外とする（詳細は `docs/network/PoC.md` と
`docs/network/spec.md` の非目標・制限を参照）。

- Linux ネイティブ環境のみ。Wine、Windows / macOS プラグインホスト、ネイティブ
  Windows / macOS コントロールクライアントの音声バックエンドは対象外。
- 複数デーモンのフェデレーション、IPC 共有グループは対象外。
- 1 エージェントにつき 1 プラグインインスタンス、1 インスタンスにつき音声 1 ストリームと
  MIDI 1 ストリームまで。VST2 / VST3 / CLAP の任意プラグインを 1 つ選択できる
  （PWN-101〜105・PWN-301〜310）。複数インスタンス・fan-out・循環グラフ・複数デーモン
  のフェデレーションは対象外。PoC 当時は形式が CLAP 固定だったが、PWN-102 / PWN-403 /
  PWN-404 で形式指定・カタログ解決・`-param` による明示設定と JACK ブリッジへ一般化した。
  コントロールクライアントは 1 セッション・1 インスタンス・メディアごとに 1 接続を扱う。
- 制御は WebSocket 上の JSON、音声と MIDI は UDP。認証・暗号化・NAT 越え・永続化・
  自動再起動は対象外であり、信頼できる LAN 前提。
- MIDI 1.0 と SysEx は扱うが、MIDI 2.0、CLAP note dialect 変換、SysEx の
  パケット分割（フラグメント化）、VST3 の note expression / chord / scale 変換は対象外。
- state の保存・復元、プリセット管理、GUI / エディタ表示、リモート GUI、transport 変換は
  対象外。`pwnet-jack` の JACK ポート自動接続も行わない。
- ジッタバッファの動的調整、クロックドリフト補正、再送は対象外。受信側の固定容量
  バッファによる重複・古いパケットの破棄、順序入れ替えの並べ替え、欠落補完、
  統計保持は PWN-302 / PWN-308 / PWN-310 で実装・検証済み。連続 60 秒再生や
  実時間レイテンシのしきい値は合否条件に含めない。
- 実 LAN の 2 マシン間確認は任意の手動確認であり、自動テストの合否には含めない。
- コントロールクライアントの `-plugin` はエージェントのカタログ登録パスと完全一致する文字列
  が必要で、コントロールクライアント側にプラグインファイルが存在しなくてもよい。LAN では
  `-udp-host` に広告する到達可能な IP アドレスを明示する必要がある。
- プラグインホストとコントロールクライアントの UDP ポート範囲は固定の既定値を持ち、複数の同時
  セッションや既存のポート使用と衝突しない範囲を設定する必要がある。
