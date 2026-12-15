# LANE-CHECKPOINT

状態: 完了（コミット・push 直前）

済んだこと:
- master d284674 から lane/fabi-unreadable-consumers-2 を作成した。
- 先行 lane/fabi-unreadable-consumers のコミット 8d7436f が、指定された doctor Rule 7/8, goal measuredTokS, report tok/s 統計の中核へ counted-unreadable 対応を既に入れていることを確認した。
- ベースライン `go test ./...` が通ることを確認した（Go 1.26.0 を /tmp に入れて実行）。
- 残っていた表面化漏れを失敗テストで実測した:
  - TUI は unreadable usage evidence によって absence-based 勧告が止まっていても警告を出さなかった。
  - `POST /goal {"run":true}` は measured tok/s scheduling から unreadable inference rows を除いても応答にも台帳にも件数を出さなかった。
- TUI と serve /goal に既存の payloadObject counted-unreadable 契約を通した。
- 対象テスト、全テスト、release build、binary size、隔離 FABI_HOME での selftest を実行し、結果を REPORT.md に記録した。

次:
- 残作業はコミットと lane/fabi-unreadable-consumers-2 の push のみ。
