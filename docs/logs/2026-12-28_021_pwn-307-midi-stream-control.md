# PWN-307 制御プレーン・エージェント・デーモンの MIDI ストリーム対応

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-307
- スコープ: `network/daemon`、`network/agent`、`runtime/pwnet-plugin-host`、関連テストと `docs/`
- テスト担当: Caster（subagent）

## 目的

PWN-301〜PWN-306 までに整えた非対称音声ストリームと MIDI パケットコーデックを
使い、デーモン・エージェント・プラグインホストで 1 インスタンスにつき音声 1 本と
MIDI 1 本のストリームを同時に開閉できるようにした。同一メディアの二重オープン、
MIDI ポートを持たないプラグインへの MIDI 接続、失敗・タイムアウト・クラッシュ時の
ロールバックとクリーンアップを各層で統一した。MIDI イベントをプラグインへ渡して
出力を生成する処理は PWN-308 のスコープとして分離している。

## 変更内容

### プロトコル確認（`network/proto`、`network/pluginhost`）

- PWN-002 / PWN-003 で追加済みの `ConnectionCreate` / `StreamOpen` の `media`、
  MIDI の音声チャネル 0 と `sampleRate` / `framesPerPacket` 必須、`media` 省略時の
  audio 互換、`StreamOpenResult` の共通応答、ローカル IPC の MIDI 検証をそのまま
  利用し、PWN-307 の各層テストで正常系・異常系を確認した。

### デーモン（`network/daemon/connection.go`）

- セッション単位の単一接続制限を、対象インスタンスとメディアを考慮した競合判定へ
  変更した。音声接続と MIDI 接続は同時に 1 本ずつ開け、同じインスタンス・同じ
  メディアの重複は `connection_conflict` とする。インスタンス ID を持たない接続は
  従来どおりメディアごとに 1 本へ制限する。
- `connection.create` の事前チェックと `stream.open` 後の再チェックの両方を
  メディア対応にし、MIDI 接続の作成失敗・開始タイムアウト時のロールバックが既存の
  音声接続を残すようにした。`connection.remove`、インスタンス／セッション終了、
  イベント通知は複数ストリームを個別の `streamId` で扱う既存経路を維持した。

### エージェント（`network/agent/instance.go`）

- `managedInstance.streams` を `streamId -> managedStream{media, state}` に変更し、
  音声と MIDI の同時管理へ移行した。`stream.open` は同じメディアまたは同じ
  `streamId` の重複を `connection_conflict` とし、MIDI ポートを持たないプラグインへの
  MIDI ストリームを `port_not_found` で拒否する。
- `stream.open` の `media` をプラグインホストへ転送し、`stream.start` /
  `stream.close` を両メディアに適用する。プラグインホスト異常終了・要求タイムアウト時は
  開いていた音声・MIDI 両ストリームの `event.stream_state` と
  `event.instance_lost` を通知する。
- `instance.destroy` / `session.close` はプラグインホスト側で全ストリームを閉じた
  うえでインスタンスを破棄する既存経路を維持した。

### プラグインホスト（`runtime/pwnet-plugin-host`）

- `runtimeState` を単一 `stream` から `streams map[uint64]runtimeStream` へ変更し、
  音声 1 本・MIDI 1 本を同時に保持できるようにした。`stream.open` はメディア重複と
  `streamId` 重複を `connection_conflict`、MIDI ポートなしを `port_not_found`、
  サンプルレート不一致を `sample_rate_mismatch` で拒否する。
- 音声と MIDI はインスタンスの共有 UDP エンドポイントを使うため、単一の
  `receiveLoop` ディスパッチャがヘッダの `streamId` を見て各ストリームへ配送する
  構成にした。従来の音声受信処理は `pluginHostStream.handlePacket` へ移し、
  1 ストリームのみの場合は不正パケット統計の互換性を維持する。
- UDP ソケットの所有を `runtimeState` に移し、最後のストリームを
  `stream.close` したときだけソケットを閉じて受信ループを停止する。片方のストリームを
  閉じても他方と共有ソケットは維持され、`instance.destroy` / `shutdown` /
  リソース解放では全ストリームとソケットを停止・解放する。
- `pluginHostMIDIStream` を追加し、MIDI ストリームの open / start / close、
  フレームクロックの `startSamplePos` 取得、共有ディスパッチャからの MIDI パケット
  検証・受信統計記録を実装した。プラグインへの MIDI イベント受け渡しと出力パケット
  生成は PWN-308 のスコープとして未実装のまま残している。
- 既存の音声テストが参照していた内部ストリームは `audioStream(id)` ヘルパー経由に
  更新し、既存ログ出力（受信ループ開始・停止、stream.close 要求）の契約を維持した。

### テストとドキュメント

- `runtime/pwnet-plugin-host/pwn307_test.go` を追加した:
  - 音声と MIDI の同時オープン・同一エンドポイント共有・同一メディア／重複 ID 拒否、
    共有エンドポイントへ MIDI パケットを挟んでも音声処理とゴールデンが壊れないこと、
    MIDI を閉じても音声とソケットが維持され両方閉じるとソケット解放されることを検証。
  - 偽クロックで MIDI クローズ後も音声ポンプが継続することを検証。
  - MIDI 専用プラグインでの MIDI ストリーム開閉・音声ストリーム拒否、VST2 の
    MIDI 非対応プラグインでの `port_not_found`、サンプルレート不一致を検証。
  - 両ストリームを開いたまま `instance.destroy` してソケットが解放されることを検証。
- `network/daemon/pwn307_test.go` を追加した:
  - 音声と MIDI の同時 `connection.create`、ストリーム ID の一意性、同一メディアの
    `connection_conflict`、片方削除時の他方維持、個別 `stream.close` を検証。
  - MIDI の構造化エラーと開始タイムアウト時のロールバックが音声接続を残すことを検証。
  - `session.close` が音声・MIDI 両ストリームを両端で閉じることを検証。
- `network/agent/pwn307_test.go` を追加した:
  - 音声・MIDI 同時オープン／開始／クローズの中継、MIDI の `StreamOpen` ペイロード、
    重複メディア・重複ストリーム ID 拒否を検証。
  - MIDI `stream.open` が応答しない場合のタイムアウト、プラグインホスト強制終了、
    音声ストリーム失敗イベント・`event.instance_lost`、プロセス回収を検証。
  - 音声・MIDI 両ストリームを開いた実プラグインホストを SIGKILL し、両ストリームの
    `event.stream_state` と `event.instance_lost`、UDP ポート解放を検証。
  - 実デーモン・実エージェント・実プラグインホストで音声と MIDI の同時接続、
    個別削除、インスタンス破棄までの結合経路を検証。
- `docs/tasks/plugin-with-network.md` の PWN-307 を完了に更新し、
  `docs/network/spec.md` と `docs/network/features.md` の単一ストリーム・MIDI 未実装の
  記述を PWN-307 の実装状況へ合わせた。

## Caster によるテスト

### 1 回目: 合格

- 指定コマンドはすべて成功:
  - `CGO_LDFLAGS=-L/lib go test ./network/proto ./network/pluginhost ./network/agent ./network/daemon ./runtime/pwnet-plugin-host ./network/audio -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go test -race ./network/agent ./network/daemon ./runtime/pwnet-plugin-host ./network/pluginhost -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go test ./network/loopback -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go test ./... -short -count=1 -timeout 300s`
  - `CGO_LDFLAGS=-L/lib go vet ./...`
  - `gofmt -l network runtime`、`git diff --check`
- 追加確認も成功:
  - `CGO_LDFLAGS=-L/lib go test ./... -count=1 -timeout 600s`
  - PWN-307 の新規テストを `-v` で個別実行し、skip されず全件成功。
  - 一時コピー上の外部プローブで、音声先行 close 後の MIDI 継続、不正 MIDI パケットの
    統計と音声への非影響、全閉後の再接続、音声処理エラー時の MIDI 継続と後始末、
    エージェント経由の片側 close / 両方 destroy 後の UDP ポート解放、デーモンの
    MIDI 方向別ポート検証全ケースを確認。
  - テスト後のプラグインホスト・偽プラグインホスト残留プロセスなし。
- 必須修正点なし。判定: 合格。

非ブロッキング観察（必須修正ではない）:

- 2 ストリーム状態でヘッダ不正パケットを受けると両ストリームの invalid 統計へ
  加算され、1 ストリームのみの状態では別ストリーム宛パケットが残存ストリームの
  invalid に計上される。機能上の問題はない。
- 音声処理エラーで失敗したストリームは明示的な `stream.close` / `instance.destroy` /
  `shutdown` まで `streams` に残る。PWN-308 以降で自動除去を検討する余地がある。
- `openStream` の再チェックは現在の単一ローカル IPC 処理ループ前提では安全だが、
  将来並行化する場合は `streamMu` 下での判定が望ましい。

## 変更ファイル

- `network/daemon/connection.go`
- `network/daemon/pwn307_test.go`
- `network/agent/instance.go`
- `network/agent/pwn307_test.go`
- `runtime/pwnet-plugin-host/pluginhost.go`
- `runtime/pwnet-plugin-host/stream.go`
- `runtime/pwnet-plugin-host/midi_stream.go`
- `runtime/pwnet-plugin-host/frame_clock.go`
- `runtime/pwnet-plugin-host/pwn003_test.go`
- `runtime/pwnet-plugin-host/pwn302_test.go`
- `runtime/pwnet-plugin-host/pwn303_test.go`
- `runtime/pwnet-plugin-host/pwn307_test.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/spec.md`
- `docs/network/features.md`
- `docs/logs/2026-12-28_021_pwn-307-midi-stream-control.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(network): complete PWN-307 MIDI stream control-plane support

- allow one audio and one MIDI connection per instance in the daemon, rejecting duplicate media with connection_conflict
- track audio and MIDI streams together in the agent and relay MIDI stream.open/start/close and crash notifications
- manage multiple plugin host streams over a shared UDP endpoint dispatcher, releasing the socket after the last stream closes
- add MIDI stream lifecycle, validation and receive statistics to the plugin host while deferring plugin MIDI processing to PWN-308
- add daemon, agent and plugin host unit/integration tests for simultaneous streams, rollback, timeouts, crashes and cleanup
- update task status, network spec/features, and PWN-307 work log
```
