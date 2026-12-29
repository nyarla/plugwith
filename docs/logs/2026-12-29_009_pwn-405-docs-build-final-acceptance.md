# PWN-405 ドキュメント・ビルド・最終受け入れ確認

- 日付: 2026-12-29
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-405
- スコープ: `README.md`、`docs/network/features.md`、`docs/network/spec.md`、`docs/network/runbook.md`、`default.nix`、タスク一覧
- テスト担当: Caster（subagent）

## 目的

PWN-001〜PWN-404 までで実装した任意プラグイン実行、パラメータ操作、連続音声
ストリーム、MIDI ストリーム、`pwnet-jack` に合わせてドキュメントを最終更新し、
`cmd/pwnet-jack` をビルド定義へ追加し、指定のビルド・テスト・静的検査と既存機能の
回帰確認を Caster に委譲して最終受け入れを確認した。

## 変更内容

### ドキュメント

- `README.md`:
  - ネットワーク実行形態（pwnet）の節を、任意プラグイン読み込み・パラメータ
    操作・非対称連続音声ストリーム・MIDI ストリーム・`pwnetctl` / `pwnet-jack`・
    非スコープの現行実装に合わせて更新した。
  - pwnet のビルド例と構成一覧へ `cmd/pwnet-*`、`network/`、`runtime/pwnet-*` を追加した。
  - `pwnet-jack` のログ設定（`PWNET_JACK_LOG_*`、`-debug`）と、`plugwith-jack-client` /
    `pwnet-jack` が `libjack` を使うことを明記した。
- `docs/network/features.md`:
  - PWN-001〜PWN-405 の完了と `pwnet-jack` を全体像へ反映した。
  - 任意プラグイン実行、連続音声ストリーム、順序・損失処理、MIDI ストリーム、
    `pwnet-jack` を実装済み機能（2.3）へ移動し、実装内容とテスト範囲を明記した。
  - 未実装機能（2.4）を、クロックドリフト補正、MIDI 2.0 / CLAP note dialect 変換、
    詳細カタログ、Wine / Windows / macOS、state、JACK transport / state、
    複数インスタンス・グラフ・フェデレーション・IPC 共有など実際の残課題だけに整理した。
- `docs/network/spec.md`:
  - ステータスを PWN-001〜PWN-405 完了へ更新した。
  - NET-018 のビルド手順と既知の制限を、`pwnet-jack`・任意プラグイン・パラメータ・
    MIDI・順序/欠落処理の実装状況に合わせて更新した。
  - PWN-405 のドキュメント・ビルド・最終受け入れ確認の内容と、非スコープを混入して
    いないことを追記した。
  - 互換性メモの「PWN-405 で最終更新する」を更新済みに変更した。
- `docs/network/runbook.md`:
  - 対応項目に PWN-405 を追加し、pwnet の機能概要とプロセス構成（`pwnet-jack` を含む）を
    更新した。
  - ビルド手順と既知の制限を現行実装に合わせて更新した。
  - 疑似入出力の `-output` 期待値を PWN-303 の連続処理ポンプに合わせ、`packets` /
    `frames` / `samples` が `-duration` に応じて 512 フレーム以上になること、ゴールデン
    一致が各チャンネル先頭 512 フレームであることを明記した。
  - `pwnet-jack` のログ環境変数と `-debug` の説明を追加した。

### ビルド定義・タスク

- `default.nix` の `subPackages` に `cmd/pwnet-jack` を追加した。`flake.nix` は
  `default.nix` を参照し、CI は `go test ./...` で全パッケージをコンパイルする。
- `docs/tasks/plugin-with-network.md` のステータスを全タスク完了へ更新し、PWN-405 の
  作業・完了条件を完了にした。
- PWN-405 の作業ログとして本ファイルを追加した。

## Caster によるテスト

### 1 回目: 不合格（ドキュメント整合性）

指定されたビルド・テスト・静的検査・回帰確認・loopback / fixture テストはすべて成功した。

- `git diff --check`: 成功
- `CGO_LDFLAGS=-L/lib go build -o /tmp/pwnet-jack-pwn405 ./cmd/pwnet-jack`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 全パッケージ成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`: 全パッケージ成功
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功
- 既存ビルド回帰: `plugwith`、`plugwith-jack-client`、`plugwith-vst2.so`、
  `plugwith-vst3.so`、`pwnetctl`、`pwnet-daemon`、`pwnet-agent`、
  `pwnet-plugin-host` がすべて `/tmp` へビルド成功
- `go test ./network/loopback -count=1 -v`: 成功（既存 PoC 5 テスト、PWN-305、
  PWN-310、`TestPWN404PwnetJackIntegrationWithRealDaemonAgentPluginHost` の
  CLAP / VST3 / VST2 サブテストを含む）
- `go test ./network/fixture -count=1 -v`: 成功
- runbook の CLAP / VST3 / VST2 フィクスチャおよび非対称・無入力・MIDI 専用マクロの
  ビルド例: 成功
- `pwnet-daemon` / `pwnet-agent` / `pwnetctl -list-params -param id:1=0.35` の
  runbook 手順を `/tmp` 上で再現: 成功

不合格の指摘:

1. runbook の疑似入出力期待値が実装と不一致。連続処理ポンプにより `packets` /
   `frames` / `samples` は `-duration` に依存して増えるため、固定値 `4` / `512` /
   `1024` と「全 `samples` がゴールデン一致」は誤り。
2. PWN-405 の作業ログが存在しない。
3. タスク一覧の PWN-405 が未着手・未チェックのまま。
4. 軽微な記載漏れとして `README.md` の `libjack` 利用コマンドに `pwnet-jack` が未記載。

検証不能・環境制約:

- 実 JACK サーバ（`jackd` / `jack_lsp` / `jack_connect`）がないため、実 JACK 上での
  手動確認は未実施。偽 JACK と実デーモン/エージェント/プラグインホストによる
  PWN-404 結合テストの成功で代替確認した。
- Nix コマンドがないため、`default.nix` は `subPackages` と `buildInputs` の静的確認のみ。
- PWN-405 の指定検証コマンドに `-race` は含まれないため未実行。

上記 1〜4 を修正し、`README.md` の `libjack` の記載、runbook の疑似入出力期待値、
タスク一覧の完了状態と本作業ログを追加した。

### 2 回目: 合格

修正後のドキュメント・ビルド定義・指定検証コマンド・回帰確認を Caster が再検証し、
すべて成功した。

- 前回の指摘 1〜4（runbook の疑似入出力期待値、PWN-405 作業ログ、タスク一覧の
  完了状態、`README.md` の `libjack` 記載）はすべて解消。
- `git diff --check`: 成功
- `CGO_LDFLAGS=-L/lib go build -o /tmp/pwnet-jack-pwn405-r2 ./cmd/pwnet-jack`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -count=1`: 全パッケージ成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`: 全パッケージ成功
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功
- 既存ビルド回帰: `plugwith`、`plugwith-jack-client`、`plugwith-vst2.so`、
  `plugwith-vst3.so`、`pwnet-daemon`、`pwnet-agent`、`pwnet-plugin-host`、
  `pwnetctl` がすべて成功
- `go test ./network/loopback -count=1 -v`: 成功、SKIP 0 件（PoC 5 テスト、
  PWN-305、PWN-310、PWN-404 の CLAP / VST3 / VST2 結合テストすべて PASS）
- runbook の `pwnetctl -list-params -param id:1=0.35 -duration 500ms -output`
  手順を再現: 終了コード 0、stderr 0 バイト、`packets=180`、`frames=23040`、
  `sent=4`、`samples=46080`。runbook の新しい期待値条件と、各チャンネル先頭
  512 フレームのゴールデン一致を確認
- README / features / spec / runbook の実装済み・未実装・非スコープ区分に矛盾なし
- `default.nix` の `subPackages` に `cmd/pwnet-jack`、`buildInputs` に `libjack2` を
  静的確認

環境制約により、Nix による `default.nix` の実ビルド、実 JACK サーバ上での
`pwnet-jack` 手動確認、PWN-405 の指定外である `-race` テストは未実施。Caster の
判定は合格。
