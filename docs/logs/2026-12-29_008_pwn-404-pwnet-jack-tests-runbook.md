# PWN-404 `pwnet-jack` の自動テストと手動 runbook

- 日付: 2026-12-29
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-404
- スコープ: `network/loopback`、`docs/network/runbook.md`、関連ドキュメント
- テスト担当: Caster（subagent）

## 目的

実 JACK サーバ・実 X11 サーバなしで、偽 JACK と実デーモン / エージェント /
プラグインホストを組み合わせた `pwnet-jack` の結合テストを追加し、
VST2 / VST3 / CLAP の音声・MIDI 往復、`-param` 設定の音声結果への反映、
終了後の JACK ポート・プラグインホスト・UDP ポート解放を検証できるようにした。
あわせて `docs/network/runbook.md` に実 JACK での手動確認手順と、既存の
`pwnetctl` 疑似入出力経路との使い分けを追記した。

## 変更内容

### 結合テスト（`network/loopback/pwn404_test.go`）

- `TestPWN404PwnetJackIntegrationWithRealDaemonAgentPluginHost` を追加した。
  loopback ハーネスで実 `pwnet-daemon` / `pwnet-agent` / `pwnet-plugin-host` を起動し、
  `pwnetjack.Run` へ偽 JACK を注入して process callback を JACK のフレーム周期で
  定期実行する。
- CLAP `gain`、VST3 `gain-midi-cc`、VST2 `plugin` の 3 形式で、
  `-param` によるゲイン設定（`id:1=0.35`、`id:0=0.25`、`index:0=0.25`）が
  音声出力へ反映されることを入力波形と期待値の比較で確認する。
- JACK `midi_in` へ入れた note on/off、CC、SysEx が `midi_out` へ往復することを
  確認する。新規参加 MIDI ストリームのポンプ保留・再配置遅延により遅延イベントとして
  フレーム 0 に出力される場合はその挙動を許容し、それ以外は元のフレーム位置を検証する。
- 正常終了後、JACK クライアントが deactivate / 全ポート解除 / close され、
  プラグインホスト子プロセス・UDP ポート・作業ファイルが残らず、デーモン /
  エージェントが生存していることを確認する。
- 実 JACK・実 X11 を必要とせず、既存の `-short` 方針に従ってスキップされる。

### 手動 runbook（`docs/network/runbook.md`）

- `pwnet-jack` のビルドコマンド（`CGO_LDFLAGS=-L/lib go build -o ... ./cmd/pwnet-jack`）と
  CLAP / VST3 / VST2 フィクスチャのビルド例を追加した。
- `pwnet-daemon` / `pwnet-agent -plugin ...` / `pwnet-jack ...` の起動例、
  起動ログ、`jack_lsp` / `jack_connect` で非自動接続する音声ポートと
  `midi_in` / `midi_out` の確認手順を追加した。
- VST3 / VST2 の例、非対称チャネル（1 in / 2 out、2 in / 0 out）、
  無入力ジェネレータ（0 in / 2 out）、MIDI 専用プラグインのビルドマクロと
  ポート構成、MIDI 1.0 / SysEx の形式別制限と 1200 バイト MTU における
  単一イベント上限（1164 バイト）を記載した。
- サンプルレート不一致時の `session.create` / `sample_rate_mismatch` エラーと、
  `jack_lsp`・`pgrep`・`ss` による終了後の残留確認手順を追加した。
- `pwnetctl` の疑似入出力（固定波形 `ramp-pair-v1` と `-output` ゴールデン）と
  `pwnet-jack` の任意プラグイン JACK ブリッジ経路の使い分けを記載し、
  既存の `pwnetctl` 例にも `-format clap` と `-param id:1=0.35` を追記した。
- 既知の制限を現行の任意プラグイン・音声/MIDI ストリーム・JACK ブリッジ実装に
  合わせて更新した。

### タスク・仕様書

- `docs/tasks/plugin-with-network.md` の PWN-404 を完了へ更新し、
  ステータスを PWN-404 完了・PWN-405 以降未着手へ変更した。
- `docs/network/spec.md` と `docs/network/features.md` に PWN-404 の結合テストと
  runbook 追記内容を反映した。

## Caster によるテスト

### 1 回目: 合格

指定したビルド・テスト・静的検査・runbook 照合はすべて成功:

- `gofmt -l network/loopback/pwn404_test.go`
- `git diff --check`
- `CGO_LDFLAGS=-L/lib go build -o /tmp/pwnet-jack-caster404 ./cmd/pwnet-jack`
- `CGO_LDFLAGS=-L/lib go test ./network/loopback -run TestPWN404 -count=5 -timeout 300s`
- `CGO_LDFLAGS=-L/lib go test ./runtime/pwnet-jack ./network/config ./network/loopback -count=1 -timeout 300s`
- `CGO_LDFLAGS=-L/lib go test -race ./runtime/pwnet-jack ./network/loopback -run 'TestPWN40[1234]' -count=1 -timeout 300s`
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1 -timeout 300s`
- `CGO_LDFLAGS=-L/lib go vet ./...`
- runbook の CLAP / VST3 / VST2 フィクスチャビルド例を実際にコンパイルして成功を確認。

非ブロッキングの改善提案として、残留確認の `ss` 正規表現が各レンジ先頭ポートのみを
対象としている点、VST2 の MIDI パススルーに `-DPW_VST2_FIXTURE_MIDI_ECHO=1` の
併用を明記する点、`-param` の値域外・構文不正が CLI 引数検証エラーである点の
記載を挙げられた。

### 2 回目: 合格

上記 3 点を `docs/network/runbook.md` へ反映し、コードとテストは変更せずに
Caster が runbook の修正箇所、実装との整合、`git diff --check`、`gofmt`、
`TestPWN404` を再確認した。すべて成功し、必須修正点なしの合格判定。
実 JACK サーバを用いた手動確認は環境に JACK サーバがないため未実施だが、
PWN-404 の要件は手順書と実装の一致確認であり、コード照合と結合テストで検証済み。

## 変更ファイル

- `network/loopback/pwn404_test.go`
- `docs/network/runbook.md`
- `docs/network/spec.md`
- `docs/network/features.md`
- `docs/tasks/plugin-with-network.md`
- `docs/logs/2026-12-29_008_pwn-404-pwnet-jack-tests-runbook.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
test(pwnet-jack): implement PWN-404 integration tests and runbook

- add fake JACK integration test with real daemon/agent/plugin-host for VST2/VST3/CLAP
- verify audio/MIDI roundtrip, -param gain effect, logs, and cleanup residue
- document pwnet-jack build, startup, JACK port connection, format examples, asymmetric and MIDI-only fixtures, MIDI limits, rate mismatch, and pwnetctl usage
- update PWN-404 task status, network spec/features, and record Caster verification
```
