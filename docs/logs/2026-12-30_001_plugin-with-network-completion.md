# 任意プラグイン実行・パラメータ・音声/MIDI ストリーム・`pwnet-jack` 実装完了

- 日付: 2026-12-30
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/done/2026-12-30_001_plugin-with-network.md` PWN-001〜PWN-405
- スコープ: `default.nix`、タスク一覧の完了アーカイブ、ネットワーク関連ドキュメントの参照更新、本ログ

## 目的

PWN-001〜PWN-405 の全タスク完了に伴い、タスク一覧を `docs/tasks/done/` へ
アーカイブして現行ドキュメントからの参照を更新した。あわせて、`default.nix` の
配布対象コマンドを pwnet の全実行ファイルに揃え、一連の実装内容と最終検証を
作業ログとして記録した。

## 変更内容

### タスク一覧のアーカイブ

- `docs/tasks/plugin-with-network.md` を
  `docs/tasks/done/2026-12-30_001_plugin-with-network.md` へ移動した。
  既存の完了タスクと同じ `YYYY-MM-DD_NNN_name.md` 形式に合わせている。
- 現行ドキュメント内のタスク一覧参照を移動先へ更新した。
  - `docs/network/features.md`
  - `docs/network/runbook.md`
  - `docs/network/spec.md`
- 過去の作業ログ内の旧パス参照は、当時の記録として変更していない。

### ビルド定義

- `default.nix` の `subPackages` に、既存の `cmd/pwnet-jack` に加えて次の
  pwnet コマンドを追加した。
  - `cmd/pwnet-agent`
  - `cmd/pwnet-daemon`
  - `cmd/pwnet-plugin-host`
  - `cmd/pwnetctl`
- 既存の `plugwith`、`plugwith-jack-client` と VST2 / VST3 ラッパーの
  `postBuild` は維持している。

### 実装完了内容の総括（PWN-001〜PWN-405）

各タスクの詳細は `docs/logs/2026-12-28_002_pwn-001-network-spec.md` から
`docs/logs/2026-12-29_009_pwn-405-docs-build-final-acceptance.md` までの
個別作業ログに記録している。全体としては次を実装・検証した。

- **仕様・制御プロトコル・ローカル IPC**: 任意プラグイン選択、パラメータ
  `list` / `get` / `set` と変更イベント、非対称チャネル・MIDI ストリーム、
  プラグインホスト設定と IPC を拡張した。
- **任意プラグインの読み込み・実行**: エージェントのカタログ・選択を
  VST2 / VST3 / CLAP に対応させ、プラグイン ID 指定、実チャネル構成、
  latency / tail、MIDI ポート情報をインスタンスメタデータとして返すようにした。
- **パラメータ操作**: プラグインホストの正規化値パラメータ API、制御プレーン経由の
  一覧・取得・設定、プラグイン起点の変更イベント、3 形式でのエラー処理を実装した。
- **連続音声ストリーム**: 非対称チャネルと 0 チャネル方向のネゴシエーション、
  受信バッファ、連続処理ポンプ、ctl のストリーム API、ループバックおよび
  異常系テストを追加した。
- **MIDI ストリーム**: サンプル位置付き MIDI パケットコーデック、制御プレーン・
  エージェント・デーモン・プラグインホスト・ctl の MIDI 対応、音声との並行利用、
  VST2 / VST3 / CLAP の MIDI ループバック検証を実装した。
- **`pwnet-jack`**: CLI と制御シーケンス、JACK 音声/MIDI ブリッジ、パラメータ設定、
  偽 JACK を使った実デーモン/エージェント/プラグインホストとの結合テスト、
  手動 runbook を追加した。
- **ドキュメント・最終受け入れ**: README、ネットワーク仕様・機能・runbook を
  現行実装へ合わせ、ビルド・テスト・静的検査・回帰確認の結果を PWN-405 に記録した。

## 検証

- `git diff --check`: 成功
- `default.nix` の `subPackages` に記載した全 `cmd/pwnet-*` ディレクトリの存在確認: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`: 全パッケージ成功
- 環境に Nix がないため、`default.nix` の実ビルドは未実施（PWN-405 と同様に
  `subPackages` とビルド入力の静的確認のみ）

## 変更ファイル

- `default.nix`
- `docs/tasks/done/2026-12-30_001_plugin-with-network.md`
  （`docs/tasks/plugin-with-network.md` から移動）
- `docs/network/features.md`
- `docs/network/runbook.md`
- `docs/network/spec.md`
- `docs/logs/2026-12-30_001_plugin-with-network-completion.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
chore(pwnet): finalize plugin network task archive and build config

- move completed plugin-with-network task list to docs/tasks/done and update current doc references
- include pwnet-agent, pwnet-daemon, pwnet-jack, pwnet-plugin-host, and pwnetctl in default.nix subPackages
- add final work log summarizing PWN-001..PWN-405 implementation and verification
```
