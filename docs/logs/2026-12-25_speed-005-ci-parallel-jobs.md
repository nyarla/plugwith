# SPEED-005 CI の通常テストと race テストの並列 job 化・`-v` 削減

- 日付: 2026-12-25
- ブランチ: `speed-up-tests`
- 対応項目: SPEED-005（CI の通常テストと race テストの並列 job 化・`-v` 削減）
- スコープ: `.github/workflows/test.yml`
- テスト担当: Caster（subagent）

## 目的

CI の 1 job 内で直列実行していた通常テストと race テストを並列 job に分け、通常テストの `-v` による過剰なログ出力を抑えつつ、テスト検出力（実行されるテスト集合）を維持する。

## 変更内容

### `.github/workflows/test.yml`

- 1 job（`test`）を通常テスト job（`test`）と race テスト job（`test-race`）へ分割し、両 job を並列実行する構成にした。
- 両 job とも `-short` を付けない完全版を実行する。
  - 通常テスト: `go test ./...`
  - race テスト: `go test -race ./...`
- 通常テストの `go test -v ./...` から `-v` を外した。失敗時は Go の標準の失敗出力がそのまま表示されるため、`-json` のログファイル保存は追加していない。
- `actions/setup-go` の `cache: true` を両 job で維持し、テスト結果キャッシュを妨げる `-count=1` は CI に追加していない。
- job 名と step 名を分け、失敗時に通常テストか race テストかを判別できるようにした。
  - 通常: job / step 名 `Running go test`
  - race: job / step 名 `Running go test with the race detector`
- 次の設定を維持した。
  - workflow トップの `permissions: {}` と job ごとの `permissions: contents: read`
  - workflow トップの `concurrency`（workflow 全体で run をキャンセルし、同一 run 内の 2 job は互いにキャンセルしない）
  - 各 job の `timeout-minutes: 10`
  - `actions/checkout` / `actions/setup-go` の固定 SHA と `persist-credentials: "false"`
  - `pull_request.paths` / `push` / `workflow_dispatch` のトリガー

## 検証結果

Caster が最終作業ツリーに対して次を実行し、すべて合格した。

| 検証 | 結果 |
| --- | --- |
| workflow 内容検査（2 job 並列、完全版、`-v`/`-short`/`-count=1` なし、cache・権限・timeout・concurrency・job/step 名） | PASS |
| `/tmp/actionlint/actionlint .github/workflows/*.yml` | PASS（rc=0） |
| `/tmp/ghalint/ghalint run` | PASS（rc=0） |
| `/tmp/ghasec/ghasec .github/workflows/*.yml --format=github-actions` | PASS（rc=0、shellcheck 未導入の警告のみ） |
| `CGO_LDFLAGS=-L/lib go test ./... -count=1` | PASS（rc=0、wall 約 5.85 s） |
| `CGO_LDFLAGS=-L/lib go test ./... -short -count=1` | PASS（rc=0、wall 約 4.24 s） |
| `CGO_LDFLAGS=-L/lib go test -race ./... -count=1` | PASS（rc=0、wall 約 8.55 s） |
| `CGO_LDFLAGS=-L/lib go test -race ./... -short -count=1` | PASS（rc=0、wall 約 5.96 s） |
| `CGO_LDFLAGS=-L/lib go vet ./...` | PASS（rc=0） |
| `gofmt -l`（追跡 Go ファイル） / `git diff --check` | 差分なし（rc=0） |

- workflow lint のうち zizmor のみ、この作業容器に `/lib64/ld-linux-x86-64.so.2` が無くバイナリを実行できなかった（rc=127）。workflow 内容に起因する失敗ではない。actionlint / ghalint / ghasec はすべて成功している。
- ローカル参考計測（ウォームキャッシュ）: 通常テスト単体 5.85 s と race テスト単体 8.55 s の直列合計 14.40 s に対し、両コマンドの同時実行は両方 rc=0 で wall 約 10.03 s だった。

## CI の前後比較

この作業環境からは GitHub Actions を起動できないため、変更後の CI 実測値は未取得である。ここでは SPEED-001 の `test.yml` ベースライン実測（1 job 直列、2026-12-25）の step 時間から、同じ step 時間が分割後の各 job で発生すると仮定して分割後の wall time を算出した。

### 直列実行（変更前・SPEED-001 実測）

- job wall time（runner 要求から cleanup）: **108.05 s**
- 通常テスト step: **33.211 s**（`-v` あり、ログ約 352 KB）
- race テスト step: **37.265 s**
- テスト step 合計: **70.476 s**
- セットアップ系 step 合計（checkout 0.982 s + setup-go 11.319 s + apt 16.364 s + set up job 0.891 s）: **29.556 s**

### 並列分割後（SPEED-001 の step 利用率による推定）

各 job が自分の runner で checkout / setup-go / apt を実行するため、セットアップ系は job ごとに重複する。テスト step 自体は従来と同じ完全版で、通常テストのみ `-v` 削減によりログ量が減る。

| 指標 | 変更前（実測） | 変更後（推定） |
| --- | ---: | ---: |
| job 構成 | 1 job 直列 | 2 job 並列 |
| テスト部分の critical path | 70.476 s（33.211 + 37.265） | 37.265 s（`max(33.211, 37.265)`） |
| 通常テスト job wall time | — | 約 70.8 s（apt 16.364 s 時）/ 約 60.3 s（apt 5.852 s 時） |
| race テスト job wall time | — | 約 74.8 s（apt 16.364 s 時）/ 約 64.3 s（apt 5.852 s 時） |
| workflow 全体 wall time | 108.05 s | 約 74.8 s（apt 16.364 s 時）/ 約 64.3 s（apt 5.852 s 時） |

- 算出方法: 変更前の runner 待ち約 6.68 s とテスト以外の固定 overhead 30.894 s を各 job に加算し、2 job の最大値を全体 wall time とした。apt の別参考値は SPEED-001 計測 workflow の 5.852 s を使った。
- 変更前のテスト step 合計 70.476 s に対し、変更後のテスト部分は最大 37.265 s となり、約 33.2 s 短縮される。workflow 全体でも直列時の 108.05 s から約 33〜44 s 短縮される見込みで、「並列化により直列時の合計より短くなる」条件を満たす。
- apt が baseline と同じ 16.364 s かかると想定した場合は job あたりのセットアップ重複で約 74.8 s となり、SPEED-005 の目標 70 s をわずかに超える可能性がある。apt が計測 workflow と同程度の 5.852 s なら約 64.3 s で目標内。実際の CI 値と apt の支配度は SPEED-006 / SPEED-010 の判断材料とする。
- 成功時の通常テストログは `-v` 削減によりパッケージ結果中心になる。失敗時は Go 標準の失敗テスト詳細が表示され、ログが必要以上に増えない。

## 補足・残課題

- 実際の GitHub Actions 上での変更後 wall time・job 別時間の再計測は、この容器から CI を起動できないため未実施。CI 実行後に SPEED-001 と同じ条件で再計測し、上記推定を更新する。
- 両 job で apt install が重複するため、CI 実測で apt が支配的なら SPEED-010 で apt キャッシュ／共通イメージを検討する。
- フィクスチャ／ラッパー成果物の job 間共有は SPEED-006 の範囲とする。
