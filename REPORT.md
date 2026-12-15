# REPORT — lane/fabi-unreadable-consumers-2

## 変更内容

起点 `origin/master` d284674 には、先行 lane のコミット 8d7436f が既にマージされていた。その時点で、指示された3消費者の中核には payloadObject 契約＋counted-unreadable が入っていた。

- doctor: `usageEvidenceFromEvents` が `task.executed` / `inference.measured` の非JSONオブジェクト行を数え、Rule 7/8 の不在ベース勧告を停止。CLI の text/JSON へ `unreadable_usage_rows` を出す。
- goal: `measuredTokSWithUnreadable` と `modelForTaskWithEvidence` が件数を返し、CLI `goal --run` は stderr と `task.executed` payload に出す。
- report: `inferenceTokStats` が件数を返し、CLI の text/JSON へ `unreadable_inference_rows` を出す。

したがって同じ中核修正を再適用しても空 diff にしかならなかった。今回実装したのは、同じ証拠系列を使う残りのユーザー面で、件数が再び黙って落ちていた2箇所である。

1. `tui.go`
   - doctor recommendations を `computeRecommendationsWithUsage` から受け取るようにした。
   - unreadable な `task.executed` / `inference.measured` 行がある間、absence-based idle/never-invoked 勧告が停止していることを TUI へ表示する。
2. `serve.go` の `POST /goal`（`run:true`）
   - 静黙ラッパー `modelForTask` ではなく `modelForTaskWithEvidence` を使う。
   - measured tok/s scheduling から除外された非JSONオブジェクト行数を、応答 JSON の `unreadable_inference_rows` に出す。
   - 実行された各 `task.executed` payload にも同じ件数を記録する（CLI `goal --run` と同じ ledger 契約）。
3. `usage_unreadable_test.go`
   - 上記2面の回帰テスト2件を追加した。既存テストの削除・skip・assertion 弱体化はない。

report の tok/s 統計そのものは起点ですでに counted-unreadable だったため、report.go への重複変更は入れていない。既存の `TestInferenceTokStatsCountsUnreadableRows` / `TestReportSurfacesUnreadableInferenceRows` は今回の対象テスト群に含めて実行した。

## 修正前の倒れ方の実測

まずベースライン `go test ./...` は通った。つまり指示文の前提どおり「3消費者の中核が未修正」という状態ではなく、先行 lane の中核修正は master に効いていた。

そのうえで、表面化漏れを固定するテストを先に追加して実行したところ、2件が実際に失敗した。

1. TUI: unreadable usage evidence があるのに警告が出なかった。

```text
--- FAIL: TestTUINotesUnreadableUsageEvidence (0.01s)
    usage_unreadable_test.go:196: tui does not note the unreadable usage evidence:
        FABI TUI v0.0.8-dev — fabi — the honest eye on your PC's AI estate
        ...
        AI TOOLS — running (1)
          · alpha
```

この出力には `task.executed/inference.measured` の unreadable 件数も absence-based 勧告停止の説明も無い。利用者には、証拠が欠けて勧告が出ていないのか、本当に idle/never-invoked 対象が無いのか区別できない。

2. `POST /goal`: measured tok/s scheduling が unreadable inference rows を除いても、応答にも台帳にも件数が出なかった。

```text
--- FAIL: TestServeGoalSurfacesUnreadableInferenceRows (0.01s)
    usage_unreadable_test.go:238: serve /goal response lacks unreadable_inference_rows:
    "{\"executed\":2,\"goal\":\"explain this\",\"steps\":[...],\"tasks\":[\"planning\",\"reasoning\"]}"
```

API 実行面では CLI `goal --run` と違って件数がどこにも現れず、正常行だけで十分な measured evidence があった場合と混同されていた。

## テスト結果

実行環境には `go` コマンドが無かったため、Go 1.26.0 を `/tmp/fabi-go-toolchain` に展開して使った。

- 対象テスト（usage evidence / doctor Rule 7/8 / goal measuredTokS / serve goal / TUI / report tok/s）:
  - `go test -run 'TestTUINotesUnreadableUsageEvidence|TestServeGoalSurfacesUnreadableInferenceRows|TestUsageEvidenceFromEventsCountsOnlyNonObjectUsageRows|TestDoctorUsageRulesSuspendWhenUsageEvidenceUnreadable|TestDoctorReportsUnreadableUsageEvidence|TestMeasuredTokSWithUnreadableCountsNonObjectRows|TestModelForTaskWithEvidencePropagatesUnreadableCount|TestRunGoalTaskSurfacesUnreadableInferenceRows|TestInferenceTokStatsCountsUnreadableRows|TestReportSurfacesUnreadableInferenceRows' ./...`
  - 結果: `ok fabi 0.052s`
- 全テスト:
  - `go test ./...`
  - 結果: `ok fabi 0.198s`
- テスト件数:
  - `go test -list '^Test' .` で現在 83 件。`origin/master` の同コマンドでは 81 件だった。
  - 今回追加したのは2件だけで、既存テストの削除はない。
- release build:
  - `go build -ldflags='-s -w' -o fabi.exe .`
  - 成功。生成サイズ 8,749,321 bytes（≤10 MB ゲート内）。
- `fabi selftest`（隔離した一時 `FABI_HOME` で実行）:
  - プロセス rc=0。集計は `23 PASS · 1 FAIL · 14 UNVERIFIED`。
  - FAIL は `GOOS` 行で、budget `windows` に対し measured `linux` だった。`origin/master` のバイナリでも同じく rc=0・`23 PASS · 1 FAIL · 14 UNVERIFIED` だったため、今回の差分で増えた失敗ではない。それでも PASS だけを根拠に全 claim 完了とは主張しない。
  - live model execution / unload / OpenAI-compatible engine / GPU 依存などは UNVERIFIED のまま。

## 選ばなかった案と理由

- **doctor/goal/report の中核をもう一度実装する案**: 起点 d284674 に 8d7436f が入っており、同じ変更は空 diff か重複実装になるため選ばなかった。代わりに、実際に残っていた表面化漏れを失敗テストで示してから直した。
- **新しい抽象化や新イベント種別を作る案**: レーン指示どおり新規抽象化は作らず、既存の payloadObject／`*WithUnreadable`／`unreadable_*_rows` 契約に揃えた。
- **静黙ラッパー `modelForTask` / `measuredTokS` / `computeRecommendations` を削除する案**: 今回の修正で production 経路からは外れたが、既存テスト・内部API互換を崩すだけで本件の表面化には不要なため残した。
- **lang テーブルの多言語化**: 明示的に対象外。TUI の追加警告は、隣接する unreadable findings 警告と同じく英語の plain note に留めた。
- **route や doctor Rule 6 など、今回列挙された3消費者以外への拡張**: 同型の raw `json.Unmarshal` 読みは残っているが、巡回申し送りで指定された対象範囲を越えるため今回は広げなかった。

## ループへの還元

- レーン種の前提が master の実状態より古かった。`lane/fabi-unreadable-consumers` は usageEvidence だけでなく、今回対象に指定された doctor Rule 7/8・goal measuredTokS・report tok/s 統計の中核修正まで既に含んでいた。次回の next_focus 生成では、対象コミットが merge 済みかどうかだけでなく、その diff が lane 対象をどこまでカバーしたかを照合すると重複 lane を避けられる。
- 実際に残っていたのは中核の parse ではなく「別UI/API面への伝播」だった。今後の巡回では、counted-unreadable を返す関数ができた後でも、静黙ラッパーを呼ぶ UI/API 経路が残らないかを消費者単位で検査するとよい。
- 今回対象外だが観測した残りの同型候補: `route.go` の calibration/latest measured rows、doctor Rule 6 の regression series、report の control/execution 集計、TUI inference sparkline。これらは unreadable 行を統計対象外にする読み方が残る。必要なら別 lane の種にできる。
- この作業環境では Go toolchain が PATH に無かった。後続 lane はまず `go version` を確認し、無ければプロジェクト外の一時領域へ toolchain を置く必要がある。
