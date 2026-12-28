# PWN-302 プラグインホスト受信バッファ（順序・重複・欠落・統計）

- 日付: 2026-12-28
- ブランチ: `network-plugin-support`
- 対応項目: `docs/tasks/plugin-with-network.md` PWN-302
- スコープ: `runtime/pwnet-plugin-host`、関連テストと `docs/`
- テスト担当: Caster（subagent）

## 目的

プラグインホストの音声ストリームを「受信パケットごとに即処理」から、
受信ループと処理ポンプに分離し、固定容量の入力順序バッファで順序入れ替え・
重複・古いパケット・欠落を扱えるようにした。欠落ブロックは無音入力で補完し、
受信・破棄・欠落・順序入れ替え・キュー溢れなどの統計を保持して終了ログから
確認できるようにした。

## 変更内容

### 受信バッファと統計（`runtime/pwnet-plugin-host/stream_buffer.go`）

- 固定容量（既定 32 スロット、事前確保）の `streamReceiveBuffer` を追加した。
  `streamId` / `media` / `flags` / `payloadLen` / MTU は既存の `network/audio`
  デコーダで検証し、ストリーム側で `samplePos` の `framesPerPacket` 整合性、
  `sequence` の連続性、送信元エンドポイントを検証する。
- 処理済み位置以前の古いパケットと、バッファ中または直前処理ブロックと
  同じ `samplePos` / `sequence` の重複パケットを破棄する。未来パケットは
  `samplePos` 順に保持し、上限超過時は最も古い未処理要素を落として
  新規パケットを受理する。処理位置から容量の 4 倍以上先の未来パケットは
  破棄して無制限な欠落補完を防ぐ。
- 最初のパケットが 0 以外の場合は短いアンカー待ちの間に、より小さい
  `samplePos` のパケットが来れば基準位置を再設定して初期順序入れ替えを吸収する。
  0 から始まる通常ストリームは待たずに処理を開始する。
- 期待ブロックが到着せず、より未来のパケットだけがバッファにある場合は
  並べ替え猶予（既定 20ms）後に欠落ブロックを `FlagSilence` /
  `FlagDiscontinuity` の無音入力として合成し、`Lost` とフラグ統計を更新する。
- `StreamStats` に受信数、受理数、破棄数、不正、送信元不一致、古い、重複、
  順序入れ替え、欠落、キュー溢れ、処理数、出力数、送信エラー、
  discontinuity / silence を保持し、`Stats()` スナップショットで取得できる。

### 受信ループと処理ポンプの分離（`runtime/pwnet-plugin-host/stream.go`）

- `pluginHostStream` を `receiveLoop` と `processLoop` の 2 goroutine に分離した。
  受信ループは UDP デコード・検証・バッファ投入と非ブロッキング通知だけを行い、
  プラグインの `ProcessFloat` を待たない。処理ポンプはバッファから
  順序どおり取り出し、プラグイン処理・出力パケット化・UDP 返送を行う。
- `stream.open` の `sendEndpoint` を解決し、設定時は送信元フィルタと返送先に
  使う。未設定時は最初の受理パケットの送信元を学習して以後の別送信元を破棄する。
- 入力チャネル数 0 のストリームは受信を待たず、ストリームごとの周期で
  無音入力ブロックを生成してプラグインを呼び出す。出力チャネル数 0 の
  ストリームは受信データを処理するがパケットを送信しない。
- プラグイン処理エラー・エンコード失敗・送信失敗は既存方針に合わせて
  統計と警告ログへ反映し、受信ループを止めない。停止時は `stopCh` と
  UDP ソケットクローズで受信・処理 goroutine を終了させ、ソケットと
  バッファを解放する。
- ストリーム終了時に既存の受信ループログを維持しつつ、`stream stats:` の
  詳細統計ログを出力する。

### テストとドキュメント

- `runtime/pwnet-plugin-host/pwn302_test.go` を追加した:
  - テスト用時刻で順序入れ替え、重複、古いパケット、欠落補完、
    バッファ溢れ、未来上限、送信元フィルタ、統計を検証するバッファ単体テスト。
  - 実プラグインホストで初期順序入れ替え・重複・古いパケット・欠落補完・
    統計ログを検証する結合テスト。
  - 設定送信元以外のパケット破棄、入力 0ch の自走生成とソケット解放、
    出力 0ch の処理のみ、プラグイン処理ブロック中も受信ループがパケットを
    受理し続けることを検証するテスト。
- `runtime/pwnet-plugin-host/stream_test.go` の要求ヘルパーは、応答間に
  割り込む `event.param_changed` を読み飛ばして応答を待つようにした。
- `docs/tasks/plugin-with-network.md` の PWN-302 を完了に更新し、
  `docs/network/features.md` の音声処理・ジッタバッファの現状を更新した。

## Caster によるテスト

### 1 回目: 合格

- `CGO_LDFLAGS=-L/lib go test ./runtime/pwnet-plugin-host -count=1 -v`: 成功
- `CGO_LDFLAGS=-L/lib go test -race ./runtime/pwnet-plugin-host -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./network/audio ./network/daemon ./network/agent ./network/ctl ./network/pluginhost -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go test ./network/loopback -count=1 -timeout 180s`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -count=1 -timeout 300s`: 成功
- `CGO_LDFLAGS=-L/lib go test ./... -short -count=1`: 成功
- `CGO_LDFLAGS=-L/lib go vet ./...`: 成功（出力なし）
- `gofmt -l runtime/pwnet-plugin-host` / `git diff --check`: 出力なし
- `CGO_LDFLAGS=-L/lib go test -race ./runtime/pwnet-plugin-host -run 'TestPWN302' -count=5`: 成功
- `/tmp` の一時プローブ（`-overlay`、リポジトリ未変更）で、sequence の uint32
  ラップ、未来パケット上限の境界、処理中スロットの重複、ギャップ補完後の
  遅延パケット分類、送信元 IP 不一致/nil、flags 統計を確認: 全件成功

非ブロッキング観察:

- 重複分類は「バッファ中」または「直前処理ブロックと一致」の場合のみ
  Duplicate で、それ以前の再送は Stale に計上する。どちらも破棄される。
- 未来パケットの受理限界は `capacity * 4` の固定実装値。
- キュー溢れ時は新規を受理して最古の未処理要素を落とすため、
  `Received` と `Accepted + Dropped` は一致しない。
- `Stats()` は内部テスト用で、外部からの取得は終了ログ経由（要件は
  「ログまたはローカル IPC」のため充足）。
- 入力 0ch の生成は固定周期タイマーで `samplePos=0` から開始する。
  共通フレームクロックや連続処理ポンプ全体は PWN-303 の範囲。

必須修正点なし。判定: 合格。

## 変更ファイル

- `runtime/pwnet-plugin-host/stream.go`
- `runtime/pwnet-plugin-host/stream_buffer.go`
- `runtime/pwnet-plugin-host/stream_test.go`
- `runtime/pwnet-plugin-host/pwn302_test.go`
- `docs/tasks/plugin-with-network.md`
- `docs/network/features.md`
- `docs/logs/2026-12-28_015_pwn-302-receive-buffer.md`（本ファイル）

## コミット

本ログを含むコミットのメッセージ:

```
feat(pluginhost): complete PWN-302 receive buffer

- split plugin host audio receive loop and processing pump
- add fixed-capacity receive ordering buffer with duplicate, stale, gap and overflow handling
- synthesize missing audio blocks with silence and flags while updating statistics
- log stream receive statistics and expose internal Stats snapshot
- support input-less generation and output-less processing lifecycles
- add buffer unit and plugin host UDP integration tests with Caster verification
- document PWN-302 completion and update network feature status
```
