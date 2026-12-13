# fabi 機能地図（FEATURE-MAP）

作成日: 2026-12-14。対象コミット: `0d50e22d833aa8a77d49105fd792f7b92eea6b0d`。
この地図の値は、現行コードを読み、Linux/amd64 上で `go1.27.4` によりビルドした `fabi 0.0.8-dev` を使って実測したもの。GPU・Ollama・LM Studio が無い環境でしか確認できていない項目は「未検証」と書く。

## 1. 機能一覧

### CLI

| 機能 | 到達方法 | 識別子 | 備考 |
|---|---|---|---|
| 初回案内 / 通常時の1行状態 | `fabi`（引数なし） | `main`, `runStatus` | 台帳に `scan.started` が0件なら intro、1件以上なら status を表示。 |
| AI資産スキャン | `fabi scan [--json]` | `runScan` | 6 probe を並列実行し、台帳へ書き、資産レポートを出す。全体期限は 2800 ms。 |
| 定期スキャン | `fabi watch [duration]` / `fabi watch -i 1m` / `fabi watch --tray` | `runWatch`, `printScanLine`, `measureLiveInference`, `emitUIState` | 既定5分、下限5秒。`--tray` は Windows では tray、非Windowsでは `startTray` が unsupported を出して headless 継続。 |
| 証拠ベース推奨 | `fabi doctor [--json]` | `runDoctor`, `computeRecommendations` | 8ルール: duplicate models / never-running tools / hidden compute / dead WSL / GPU burn / throughput regression / idle loaded models / never-invoked models。 |
| 月次ステートメント | `fabi report [--json]` | `runReport`, `buildReport` | 台帳期間全体の資産推移、推奨、verified savings。テキストでは `statementCredit` も使う。 |
| 反証エンジン | `fabi selftest [--json]` | `runSelfTest` | プロダクトの claim を PASS/FAIL/UNVERIFIED で出す。環境依存の FAIL を隠さない。 |
| 台帳クエリ | `fabi ledger [stats]` | `runLedgerCmd`, `ledgerStats` | `stats` が既定。イベント総数、kind別、scanのOS別。`--json` 可。 |
| 台帳イベント表示 | `fabi ledger events [-n N] [--kind KIND]` | `runLedgerCmd`, `ledgerTail` | 既定10件。`--json` 可。 |
| 台帳エクスポート | `fabi ledger export` | `ledgerExport`, `exportablePayload` | JSONL。payloadがJSON objectでない行は skip し stderr で報告。 |
| 台帳インポート | `fabi ledger import <file>` | `ledgerImport`, `importJSONL` | `ts\|kind\|payload` で重複除外。`ledger.imported` に provenance を残す。`--json` 可。 |
| 物理ルーティング判定 | `fabi route <task> [--json]` | `runRoute`, `routeData`, `taskProfiles` | task は `ocr`, `translate`, `summarize`, `reasoning`, `code_review`, `search`, `image_gen`, `video`, `planning` の9種。 |
| 目的分解と実行 | `fabi goal "<目的>" [--run] [--json]` | `runGoal`, `goalTaskMap`, `runGoalTask` | keyword で task へ分解。`--run` は実行可能な text task を順に実行。 |
| 自動起動登録 | `fabi install [--tray] [--yes]` | `runInstall`, `startupCmdPath`, `startupContent` | 既定は dry-run。`--yes` または `-y` で Windows Startup folder に `fabi-watch.cmd` を書く設計。非Windowsでの実効は未検証。 |
| 自動起動解除 | `fabi uninstall [--yes]` | `runUninstall`, `hasYesFlag` | 既定は dry-run。`--yes` で launcher だけ削除し台帳は保持。 |
| 削除済み bench 互換表示 | `fabi bench` | `main` | 「削除済み、`fabi run --sweep` を使え」と出すだけ。`help` テキストには残るが `help --json` の23コマンドには無い。 |
| 1行ヘルス | `fabi status [--json]` | `runStatus`, `latestGPUSample`, `latestInference` | 最新scan、GPU、最終推論、loaded model、watch の新旧を1行またはJSONで出す。 |
| 単発推論 | `fabi run [--model M] [--ctx N] <prompt>` | `runRun`, `execPromptCtx`, `inferenceLock` | live model を探し、最小モデルまたは指定モデルで実行。tok/s・TTFTを計測して台帳へ。Ollama/LM Studio が無い環境では成功未検証。 |
| 推論スイープ | `fabi run --sweep` | `runSweep` | live model ごとに warmup + 3 sample の中央値を記録し、最後に unload する。 |
| スケジューラ選択の比較 | `fabi run --compare [prompt]` | `runCompare` | 同一promptを全live modelで実行し、最小モデルを選ぶ scheduler の正誤を測る。 |
| JSON API / dashboard | `fabi serve` | `runServe`, `serveConn` | `127.0.0.1:11435` に bind。Ctrl+C で `serve.stopped` を記録して終了。 |
| terminal dashboard | `fabi tui [interval]` | `runTUI`, `renderTUI` | 既定2秒で再描画。Ctrl+C終了。ANSIのみ。 |
| VRAM解放 | `fabi unload [model|--all]` | `runUnload` | `/api/ps` の loaded model に `keep_alive:0` を送る。engine不在時は失敗を正直に出す。 |
| 安全な自動化 | `fabi auto [--json]` | `runAuto` | 15分超 unused の loaded model だけ unload。削除はしない。実行しない場合も `auto.skipped` を記録。 |
| ユーザーパターン一覧 | `fabi pattern` / `fabi pattern list` | `runPattern`, `readUserPatterns` | `~/.fabi/patterns.json` または `FABI_HOME/patterns.json` のユーザーパターンを表示。`--json` 可。 |
| ユーザーパターン追加 | `fabi pattern add <field> <value>` | `runPattern`, `addPatternField` | field は `exe/cmd/scripthost/dir/modelroot/pkgtool/pkgruntime/port`。`port` は `name:port`。 |
| パターンパック導入 | `fabi pattern install <url>` | `installPatternPack` | `curl -sfL --max-time 15` で JSON pack を取得し merge。外部取得はユーザー起動時のみ。 |
| scan差分 | `fabi diff [N] [--json]` | `runDiff` | 既定は最新2scan。`N` を付けると N scan 前と比較。 |
| 推奨の証拠表示 | `fabi why <target> [--json]` | `runWhy` | `doctor.recommendation` の `evidence_ids` を台帳イベントへ解決。推奨が無ければ生観測を出す。 |
| 更新確認 | `fabi update [--json]` | `runUpdate`, `updateCheck`, `semverLess` | GitHub releases を `curl --max-time 8` で1回だけ読む。auto-download/auto-install はしない。 |
| バージョン | `fabi version` / `--version` / `-v` | `main` | 実測出力: `fabi 0.0.8-dev linux/amd64 lang:en`。`--json` 可。 |
| 言語情報 | `fabi lang [--json]` | `detectLangSource`, `dataDirForDisplay` | 実測10言語: `de en es fr it ja ko pt ru zh`。`FABI_LANG` で上書き。 |
| help | `fabi help` / `-h` / `--help` | `usage` | `help --json` は23コマンド。テキストhelpは削除済み `bench` 行も出す。 |

### API / UI（`fabi serve`）

現行コードでは `/ui` を除く API path は17種。`GET /pattern` と `POST /pattern` を別 operation として数えると18 operation。`/ui` と `/ui/` は同じ dashboard への alias。

| 機能 | 到達方法 | 識別子 | 備考 |
|---|---|---|---|
| 状態サマリ | `GET /status` | `statusJSON` | scan無しでも zero-count shape を返す。実測 200。 |
| live model一覧 | `GET /models` | `modelsJSON` | Ollama `/api/tags` と LM Studio `/v1/models` を見る。実測 200。 |
| 最新scanの findings | `GET /findings` | `findingsJSON` | kind別group。実測 200。 |
| dashboard文言 | `GET /lang` | `uiLabelsJSON` | `tr` の文言をJSON化。実測 200。 |
| 台帳イベントstream | `GET /events` | `serveSSE` | Server-Sent Events。約100秒、2秒間隔で keepalive/poll。実測 200（streamのため curl は timeout 終了）。 |
| prompt実行 | `POST /run` | `serveRun` | body `{"prompt":"...","model":"..."}`。engine不在環境では実測 502。 |
| goal分解/実行 | `POST /goal` | `serveGoal` | body `{"goal":"...","run":false}`。`run:false` の実測 200。 |
| 台帳クエリ | `GET /ledger?kind=K&n=N` | `serveLedger` | 既定 `n=20`、上限200。実測 200。 |
| doctor推奨 | `GET /doctor` | `serveDoctor` | targetごとの最新推奨。実測 200。 |
| scan差分 | `GET /diff` | `serveDiff` | 最新2scanの added/removed。scan不足でも200で error key。実測 200。 |
| 証拠チェーン | `GET /why?target=X` | `serveWhy` | 推奨が無い target では実測 404。 |
| VRAM解放 | `POST /unload` | `serveUnload` | engine不在環境では実測 502。 |
| scan実行 | `POST /scan` | `serveScan` | 6 probe を実行し `statusJSON` を返す。実測 200。 |
| pattern一覧/追加 | `GET /pattern` / `POST /pattern` | `servePattern`, `addPatternField` | POST は `{"field":"exe","value":"x"}` または `{"url":"..."}`。追加は実測 200。 |
| 台帳import | `POST /import` | `serveImport`, `importJSONL` | JSONL body。実測200、1件import。 |
| 更新確認 | `GET /update` | `serveUpdate`, `updateCheck` | GitHub到達性に依存。今回の疎通確認は未実施。 |
| 物理routing | `GET /route?task=T` | `serveRoute`, `routeData` | 実測200。task不明/欠落は400。 |
| web dashboard | `GET /ui` / `/ui/` | `uiHTML`, `writeHTML` | 外部asset無しの1画面。JSから各JSON endpointを読む。実測200。 |

## 2. 核の流れ

### 最初の成功: 資産レポートを見る

「最初の成功」を、空の台帳から `fabi scan` の資産レポートを得ることと定義する。測定環境は Linux/amd64、GPU無し、Ollama/LM Studio無し、`FABI_HOME` を空の一時dirに設定。

| 経路 | 操作 | 操作数 | 実測/設計上の値 | 結果 |
|---|---|---:|---|---|
| 最小経路（配布済みバイナリ前提） | `fabi scan` | 1 | 実測 | 初回 `scan_ms=493`、wall 0.509秒、105 findings。probe内訳は filesystem 23.1ms / gpu 0.2ms / models 405.6ms / package 105.5ms / port 14.3ms / process 16.9ms。 |
| introを読んでから進む経路 | `fabi` → `fabi scan` | 2 | 実測 | 引数なしは `Run fabi scan` / `Run fabi help` の案内だけを出し、scanは実行しない。 |
| source build からの経路 | `go build ...` → `fabi scan` | 2 | 設計上の値 | build時間は今回計測していない。配布バイナリ利用時は build 操作が不要。 |
| 2回目以降のscan | `fabi scan` | 1 | 実測 | 2回目は `scan time: 96 ms`、wall 0.113秒、同じ105 findings。 |

最初のscanだけで台帳・probe・レポートの主経路は成立する。`fabi doctor` の有用な推奨には履歴が要る。今回は2scan後に `fabi doctor --json` で2件の `idle` 推奨（confidence `low`）を実測した。

### 最初の推論成功

設計上は `fabi run "<prompt>"` の1操作。今回の環境には live generative model が無く、API `POST /run` は `502`（Ollama unreachable、LM Studio fallback失敗）だった。CLIでの推論成功・tok/s・TTFTは未検証。

### 最初のAPI成功

`fabi serve` を起動し、別クライアントから `curl http://127.0.0.1:11435/status` を呼ぶ、という2プロセス/2操作が最小。空の `FABI_HOME` でも `GET /status` は200を返すことを実測した。

### 最初の制御成功

設計上は `fabi unload` の1操作。今回は engine が無く、API `POST /unload` は502だった。VRAM解放成功は未検証。

## 3. 上限と定数

### 製品として拘束される値

| 項目 | 値 | 実測/設計 | 根拠 |
|---|---:|---|---|
| release binary 上限 | 10 MiB以下 | 実測 8.8 MiB（9,236,743 bytes） | `runSelfTest` は bytes/1048576 で判定。今回の `go build -ldflags="-s -w"` 産物。 |
| scan時間 | 3秒未満 | 実測 初回493ms、2回目96ms（このLinux環境） | `runSelfTest` の budget。`runScan` の context は2800ms。 |
| RSS上限 | 150 MiB以下 | 実測 14.2 MiB（14,934,016 bytes） | `scan --json` の `fabi_rss`。 |
| probe数 | 6 | 実測6/6 | `allProbes`: `process`, `port`, `filesystem`, `package`, `gpu`, `models`。 |
| CLIコマンド数 | 23 | 実測 | `fabi help --json` の `commands` 要素数。削除済み `bench` は含まれない。 |
| 対応言語 | 10 | 実測 | `fabi lang --json` の `supported`。selftest は `10 langs, 278 keys, 0 gaps` を出した。 |
| API path数 | 17 + `/ui` | 実測 | `serveConn` の分岐を数えた。GET/POST `/pattern` を別operation扱いなら18 operation。README/AGENTS/API.mdの「15 endpoints + /ui」と現行コード数は一致しない。どの数え方を正式とするかは未確認。 |

### scan / detection の定数

| 項目 | 値 | 根拠 |
|---|---:|---|
| scan全体のcontext期限 | 2800 ms | `runScan` |
| GPU probe期限 | 1500 ms | `probeGPU` |
| localhost port接続timeout | 150 ms | `probePorts` |
| service HTTP識別timeout | 350 ms | `httpIdentify` |
| model拡張子 | 5種 | `.gguf`, `.safetensors`, `.exl2`, `.awq`, `.gptq`（`modelExts`） |
| embedded pattern総数 | 204件 | `patterns.json` 実測: exe 33, cmd 40, scripthost 5, ports 12, scanDirs 38, modelRoots 13, pkgAITools 35, pkgRuntimes 28。selftest も `204 entries loaded` と出した。 |
| default監視port | 12件 | `patterns.json`: 1234, 3000, 3001, 5001, 7860, 7865, 8080, 8188, 9997, 11434, 11435, 39281。 |
| user pattern port範囲 | 1–65535 | `addPatternField` / `normalizePatternSet` |
| Linux package inventory | `dpkg-query` のみ | `packages_linux.go`。brew/snap/flatpak はコメント上 deferred。 |

### serve / API の定数

| 項目 | 値 | 根拠 |
|---|---:|---|
| listen address | `127.0.0.1:11435` | `servePort`, `runServe` |
| 1接続のdeadline | 120秒 | `serveConn` |
| 通常request body | 1 MiB未満 | `maxCL := 1 << 20`; `cl >= maxCL` は413。 |
| `/import` body | 16 MiB未満 | `maxCL = 16 << 20`; `cl >= maxCL` は413。 |
| `/ledger` API既定件数 | 20 | `serveLedger` |
| `/ledger` API上限 | 200 | `n > 200` は200へ丸める。 |
| SSE走査間隔 | 2秒 | `serveSSE` |
| SSE継続時間 | 約100秒 | `serveSSE` の deadline。clientは再接続前提。 |
| browser制限 | Host/Originは loopback:11435、cross-site拒否 | `serveRequestAllowed`, `isLoopbackHost` |

### watch / TUI / tray / automation の定数

| 項目 | 値 | 根拠 |
|---|---:|---|
| watch既定間隔 | 5分 | `runWatch` |
| watch最小間隔 | 5秒 | 5秒未満は5秒へ丸める。 |
| TUI既定間隔 | 2秒 | `runTUI` |
| scan stale判定 | 24時間超 | `runStatus`, `renderTUI` |
| watch alive判定 | 10分未満 | `runStatus`, `renderTUI`, `/ui` JS |
| autoのidle判定 | 15分超 | `runAuto` |
| tray tooltip上限 | 120 runes | `trayTipMax`（Windows shell側は127 UTF-16 chars + NUL） |
| VRAM pressure発報 | 90%以上 | `vramPressureRatio` |
| VRAM pressure解除 | 85%未満 | `vramClearRatio` |
| VRAM通知cooldown | 30分 | `vramAlertCooldown` |

### inference / routing の定数

| 項目 | 値 | 根拠 |
|---|---:|---|
| Ollama既定endpoint | `127.0.0.1:11434` | `ollamaBase`。`OLLAMA_HOST` で変更可。 |
| LM Studio endpoint | `127.0.0.1:1234` | `lmstudioBase` 固定。 |
| model discovery timeout | 3秒 | Ollama/LM Studio一覧。`execOpenAI` の fallback discovery は5秒。 |
| generation timeout | 120秒 | `execPromptCtx`, `execOpenAI` |
| unload用 `keep_alive:0` 送信timeout | 10秒 | `runUnload`, `runAuto`, `serveUnload` |
| sweep samples | warmup 1回 + 本測定3回 | `runSweep`。中央値を使う。 |
| route task数 | 9 | `taskProfiles` |
| model class resident bytes | 3b 1.9GB / 8b 4.7GB / 70b 40GB / img 7GB | `modelBytes`（10進GBとして表示される値） |
| GPU bandwidth fallback | default 200GB/s | `bandwidthForGPU`。A2000 288, RTX 4090 1008, RTX 3090 936, A100 1555, H100 3350, RTX3060/3070 448, その他RTX 360 GB/s。 |

### 台帳と権限

| 項目 | 値 | 根拠 |
|---|---:|---|
| 台帳file | `~/.fabi/ledger.db` または `FABI_HOME/ledger.db` | `ledgerDir`, `openLedger` |
| 台帳形式 | SQLite append-only events | `events(id, ts, kind, payload)`。WAL、`synchronous=OFF`。 |
| CLI `ledger events`既定 | 10件 | `runLedgerCmd` |
| import JSONLの1行上限 | 1 MiB | `importJSONL` の scanner buffer |
| install/uninstall | 既定dry-run、`--yes`または`-y`でのみ適用 | `hasYesFlag` |
| 外部network | core scanはloopback/localのみ。`update`と`pattern install`だけ外部 `curl` を使う | `probe*`、`updateCheck`, `installPatternPack` |

## 4. 確かめ方

再測定は repo root から行う。`go` が PATH に無い環境では、今回は `/home/hatch/.cache/yosegi-toolchain/go/bin/go` を使った。

```sh
# ビルドとサイズ
go build -ldflags="-s -w" -o /tmp/fabi.exe .
stat -c '%s bytes' /tmp/fabi.exe

# 空の台帳での最初の成功
export FABI_HOME="$(mktemp -d)"
/tmp/fabi.exe                 # intro（scanしない）
/tmp/fabi.exe scan --json     # scan_ms, probes, findings, fabi_rss
/tmp/fabi.exe scan            # human report

# コマンド数と言語数
/tmp/fabi.exe help --json     # commands が23件か数える
/tmp/fabi.exe lang --json     # supported が10件か数える

# API path数（コード上の分岐）
rg 'method == "(GET|POST)" && path ==' serve.go

# APIの疎通
/tmp/fabi.exe serve &
curl -sS http://127.0.0.1:11435/status
curl -sS http://127.0.0.1:11435/ui >/dev/null

# 反証エンジン
/tmp/fabi.exe selftest

# Goテスト全走
go test ./...
```

今回の `fabi selftest`（上記Linux環境、2scan後の台帳）は `26 PASS · 1 FAIL · 11 UNVERIFIED`。FAILは `GOOS` claimが `windows` を期待するのに対し実行OSが `linux` だったためで、selftestが環境差を隠さない出力である。推論・unload・LM Studio系は live engine が無いため UNVERIFIED だった。

API smoke は 2026-12-14 に loopback で実施した。`GET /status /models /findings /lang /ledger /doctor /diff /pattern /route?task=summarize /ui /events` と `POST /goal /scan /pattern /import` は200、`GET /why?target=x` は該当推奨なしで404、engine不在の `POST /run` と `POST /unload` は502だった。
