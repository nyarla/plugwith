# 任意プラグイン実行・pwnet-jack・MIDI 送受信の実装タスクリスト作成

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: 任意プラグインの読み込みと実行、パラメータ送受信、音声・MIDI データ送受信、`cmd/pwnet-jack` の実装計画作成
- スコープ: `docs/tasks/plugin-with-network.md`（新規）、本ログ

## 目的

`docs/network/features.md` で整理された現行 pwnet 実装と最終ゴールの差分から、
任意の VST2 / VST3 / CLAP プラグインをネットワーク越しに読み込んで実行するための
実装タスクリストを作成した。

対象範囲は次を含む。

- エージェントのカタログ・プラグイン選択の汎用化による任意プラグインの読み込み
- インスタンスの実チャネル数・MIDI ポート・latency / tail などのメタデータ返却
- パラメータの一覧取得・値設定・変更イベント伝送
- 非対称チャネルと 0 チャネル方向を含む連続音声ストリーム
- `media = midi` の MIDI イベント送受信と音声サンプル位置軸での同期
- 実プラグインでの動作確認用 `cmd/pwnet-jack` の CLI、制御シーケンス、
  JACK 音声・MIDI ブリッジ、テスト、runbook

## 変更内容

### `docs/tasks/plugin-with-network.md`（新規）

- 目的・スコープ・今回は非スコープとする項目を明記した。
- 現行コードの差分を整理し、変更が入るパッケージとファイルを列挙した。
- 実装前に確定する設計前提を記載した。
  - プラグイン選択（形式・パス・任意のプラグイン ID）
  - インスタンスメタデータと実ポート
  - 正規化パラメータ値と安定した `parameterId`
  - 非対称チャネル・ストリームごとの `framesPerPacket`・連続処理ポンプ
  - MIDI パケットのペイロード形式（`frameOffset` / `length` / `data` の
    イベント列）、音声との `samplePos` 同期、SysEx と MTU の上限
  - スレッド規律と JACK callback のリアルタイム安全要件
- フェーズと ID 付きのタスク一覧（優先度・依存関係・作業・完了条件を含む）を作成した。
  - Phase 0: 仕様と共通プロトコル（`PWN-001`〜`PWN-003`）
  - Phase 1: 任意プラグインの読み込み・実行基盤（`PWN-101`〜`PWN-105`）
  - Phase 2: パラメータの送受信（`PWN-201`〜`PWN-204`）
  - Phase 3: 任意プラグインの音声ストリーム（`PWN-301`〜`PWN-305`）
  - Phase 4: MIDI の送受信（`PWN-306`〜`PWN-310`）
  - Phase 5: `cmd/pwnet-jack` の実装プラン（`PWN-401`〜`PWN-405`）
- 実装完了時の検証コマンドと作業順序の目安を記載した。

### MIDI 送受信のスコープ追加

初版作成後に、実装プランへ MIDI の送受信を含める指示に合わせて更新した。
非スコープから MIDI 送信受信を外し、MIDI 2.0 と CLAP の note dialect 変換のみを
対象外として明記した。

- 設計前提へ MIDI ストリームの節を追加した。
  - 音声と MIDI を別メディアのストリームとし、1 インスタンスにつき音声 1 本・
    MIDI 1 本まで同時使用できるようにする。
  - `docs/network/draft.md` の `media = midi` ペイロード形式を採用する。
  - 形式ごとの変換は既存の `runtime/pluginhost` / `runtime/jack` の範囲を再利用する。
- MIDI 関連タスクを追加した。
  - `PWN-306`: `network/audio` の MIDI パケットコーデック
  - `PWN-307`: 制御プレーン・エージェント・デーモンの MIDI ストリーム対応
  - `PWN-308`: プラグインホストの MIDI 入力処理・出力イベント生成
  - `PWN-309`: ctl の MIDI ストリーム API
  - `PWN-310`: MIDI ストリームのフィクスチャ・ループバック結合テスト・異常系
- `PWN-105` に VST2 / VST3 / CLAP の MIDI フィクスチャ整備を追加した。
- `PWN-401` / `PWN-402` / `PWN-404` / `PWN-405` に `pwnet-jack` の
  `midi_in` / `midi_out` ポート、MIDI ブリッジ、MIDI を含むテストと手動確認、
  最終受け入れ条件を追加した。
- タスク一覧の依存関係と作業順序を MIDI を含む内容へ更新した。

## 検証

- `git diff --check` で空白エラーがないことを確認した。
- 課された範囲はドキュメントのみの変更のため、Go のテスト・ビルドは実行していない。
- `docs/tasks/plugin-with-network.md` 内のタスク ID、依存関係、フェーズ見出しの
  整合性を確認した。

## 変更ファイル

- `docs/tasks/plugin-with-network.md`（新規）
- `docs/logs/2026-12-28_001_plugin-with-network-tasks.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
docs(tasks): add plugin network execution task list

- add phased implementation tasks for arbitrary VST2/VST3/CLAP loading and execution
- plan parameter list/get/set and change-event propagation over the control plane
- plan asymmetric audio streams, continuous processing, and JACK verification client
- include MIDI stream codec, routing, plugin host integration, and JACK MIDI bridge tasks
- add work log for the task list and MIDI scope update
```
