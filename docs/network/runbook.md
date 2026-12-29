# plugwith ネットワーク PoC 実行手順

- 対象仕様: `docs/network/PoC.md`、`docs/network/spec.md`
- 関連文書: `docs/network/features.md`（機能一覧・実装状況）
- 対象環境: Linux ネイティブ環境（x86_64 など）
- 最終更新: 2026-12-28
- 対応項目: `docs/tasks/done/2026-12-24_001_network.md` NET-018、`docs/tasks/plugin-with-network.md` PWN-001（互換性メモ）

この文書は、Linux 上で 4 プロセス（デーモン、エージェント、
プラグインホスト、コントロールクライアント）からなる PoC をビルド・実行し、loopback の自動テストと
任意の LAN 手動確認を再現するための手順をまとめる。実 LAN の 2 マシン間確認は
任意の手動確認であり、PoC の合否条件には含めない。現行コードベースの機能全体と
PoC 後の最終ゴールは `docs/network/features.md` を参照する。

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

リポジトリのルートで、4 プロセスの実行ファイルと CLAP `gain` フィクスチャを
作業用ディレクトリへビルドする。`POC` は作業用ディレクトリの例であり、
任意の書き込み可能なパスに置き換えてよい。

```console
$ cd /path/to/plugwith
$ POC=/tmp/plugwith-poc
$ mkdir -p "$POC"
$ go build -o "$POC/pwnet-daemon" ./cmd/pwnet-daemon
$ go build -o "$POC/pwnet-agent" ./cmd/pwnet-agent
$ go build -o "$POC/pwnet-plugin-host" ./cmd/pwnet-plugin-host
$ go build -o "$POC/pwnetctl" ./cmd/pwnetctl
$ cc -std=c11 -shared -fPIC -O0 -Wall -Wextra -Werror \
    -I lib/clap/include \
    -o "$POC/gain.clap" lib/clap/testdata/gain.c -lm
```

`CC` を指定する場合は `cc` をその値に置き換える。フィクスチャのビルド方法と
固定パラメータは `docs/network/spec.md` の「CLAP `gain` フィクスチャと期待出力」
を参照する。

## 4 プロセスの起動と CLI 操作例

4 プロセスの役割と起動方法は次のとおり。

| プロセス | 実行ファイル | 起動方法 | 役割 |
| --- | --- | --- | --- |
| デーモン | `pwnet-daemon` | 手動で起動する | WebSocket を待ち受け、ノード登録・セッション・接続を管理する。音声は中継しない |
| エージェント | `pwnet-agent` | 手動で起動する | デーモンへ登録し、許可プラグインのカタログを公開する。`instance.create` を受けてプラグインホストを起動する |
| プラグインホスト | `pwnet-plugin-host` | エージェントが `-plugin-host` の設定に従って子プロセスとして起動する | stdin/stdout のローカル IPC で制御を受け、プラグインを読み込んで UDP 音声を処理する |
| コントロールクライアント | `pwnetctl` | 手動で起動する | デーモンへ制御要求を送り、固定波形を UDP で送受信して疑似出力を保存する |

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
    -target-node-id agent-1 \
    -duration 500ms \
    -output /tmp/plugwith-poc/pseudo-output.json \
    -udp-host 127.0.0.1 \
    -udp-port-min 20100 \
    -udp-port-max 20199
```

コントロールクライアントは `hello`、`session.create`、`instance.create`、
`connection.create`、`-duration` の維持、`connection.remove`、`session.close` を
順に実行する。成功時は終了コード 0 で終了し、stderr には何も出力しない。
`-plugin` の値はエージェントのカタログに登録されたパス文字列と完全一致させる
必要がある（コントロールクライアント側でプラグインファイルを開くわけではない）。
PoC のエージェントカタログはプラグイン ID を空で公開するため、`gain.clap` は
`-plugin` のパス指定で選ぶ（`-plugin-id` はカタログの ID と一致しない）。

`-duration` を `0` にすると開始直後に停止する。疑似入出力は 4 パケット
（48000 Hz、2 チャンネル、128 フレーム、合計 512 フレーム）を 1 回送信し、
返送された `gain` 処理結果を `-output` の JSON に保存する。

正常終了後、`/tmp/plugwith-poc/pseudo-output.json` は次の値を持つ。

| フィールド | 期待値 |
| --- | --- |
| `streamId` | 0 以外 |
| `sampleRate` | `48000` |
| `channels` | `2` |
| `framesPerPacket` | `128` |
| `packets` | `4` |
| `frames` | `512` |
| `sent` | `4` |
| `sendErrors` | `0` |
| `dropped` | `0` |
| `samples` | 1024 要素（チャンネル優先 planar、`gain` の -6 dB 適用結果） |

`samples` が固定波形 `ramp-pair-v1` に対するゴールデン出力と一致することは、
自動テストと `go test ./network/fixture -count=1` で確認できる。

### 4. 終了と後始末

コントロールクライアント終了後にプラグインホストはエージェントによって終了され、UDP ポートも
解放される。続けて端末 1・2 で `Ctrl-C`（SIGINT）または SIGTERM を送り、
デーモンとエージェントを終了する。終了後は次で残留プロセスがないことを確認できる。

```console
$ pgrep -a 'pwnet' || true
```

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
  ストリーム開始前に `pwnetctl -param id:1=0.35` を指定する（PWN-405 で
  コマンド例と期待値を最終更新する）。
- PWN-403 で `pwnetctl` に `-format vst2|vst3|clap` と `-list-params`
  （一覧を JSON で標準出力へ表示）、`-param <id>=<value>`（ストリーム開始前に
  正規化値を適用）を追加した。`-format` 省略時はローカル検出またはエージェント
  カタログから解決する。既存フラグ・疑似入出力手順は変更しない。
- 任意の VST2 / VST3 / CLAP プラグイン、非対称音声ストリーム、MIDI ストリーム、
  `pwnet-jack` の追加手順は PWN-401〜405 で追記する。

## 自動テストの実行方法

loopback の自動テストは、Linux かつ `-short` でなく C コンパイラが利用可能な
環境で実行される。4 プロセスの実行ファイルをテスト用の一時ディレクトリへ
ビルドし、loopback の空き TCP / UDP ポートと `network/fixture` のネイティブ
CLAP `gain` フィクスチャ・ゴールデン出力を使って検証する。

```console
$ CGO_LDFLAGS=-L/lib go test ./network/loopback -count=1 -v
```

このテストには次の 5 ケースが含まれる。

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

PoC では次を対象外とする（詳細は `docs/network/PoC.md` と
`docs/network/spec.md` の非目標・制限を参照）。

- Linux ネイティブ環境のみ。Wine、Windows / macOS プラグインホスト、ネイティブ
  Windows / macOS コントロールクライアントの音声バックエンドは対象外。
- 複数デーモンのフェデレーション、IPC 共有グループは対象外。
- 1 プラグインインスタンス、1 音声ストリーム、CLAP `gain` フィクスチャ 1 つ
  のみ。複数インスタンス・複数ストリーム・fan-out・循環グラフは対象外。
  PoC 当時はコントロールクライアントのプラグイン形式が CLAP 固定で、プラグインホストが
  Gain パラメータ ID `1` を `-6 dB` 相当に設定していた（PWN-102 / PWN-403 で形式指定・
  カタログ解決・`-param` による明示設定へ一般化済み）。コントロールクライアントは
  1 セッション・1 インスタンス・1 接続のみ扱う。
- 制御は WebSocket 上の JSON、音声は UDP。認証・暗号化・NAT 越え・永続化・
  自動再起動は対象外であり、信頼できる LAN 前提。
- MIDI、パラメータ、state、GUI、JACK ブリッジは対象外。
- ジッタバッファ調整、クロックドリフト補正、再送、パケット損失・順序入れ替え
  時の補正は対象外。loopback の自動テストでは損失・順序入れ替えを意図的に
  発生させない。連続 60 秒再生や実時間レイテンシのしきい値も合否条件に含めない。
- 実 LAN の 2 マシン間確認は任意の手動確認であり、自動テストの合否には含めない。
- コントロールクライアントの `-plugin` はエージェントのカタログ登録パスと完全一致する文字列
  が必要で、コントロールクライアント側にプラグインファイルが存在しなくてもよい。LAN では
  `-udp-host` に広告する到達可能な IP アドレスを明示する必要がある。
- プラグインホストとコントロールクライアントの UDP ポート範囲は固定の既定値を持ち、複数の同時
  セッションや既存のポート使用と衝突しない範囲を設定する必要がある。
