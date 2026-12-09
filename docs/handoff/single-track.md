# 單軌重建交接

## 現況

- 2026-12-09：需求、介面、實作計畫、分工、開工說明、驗收紀錄與 ticket 01–16 已建立於 [`docs/requirements/single-track/`](../requirements/single-track/spec.md)；AGENTS.md 已寫入 Flyway 與單軌規範。
- 整合分支 `feature/single-track`（基準 `develop` 的 `97832e1`）。尚未派工，程式未修改。

## 進度

| Ticket | 狀態 |
| --- | --- |
| 01–16 | todo |

## 下一步

1. 派 ticket 01（契約凍結）。
2. 01 合併後派 02（Flyway 與基線 schema），同時讓 13 以 fixture 開工。

## 風險

- 範圍改鍵牽動大量查詢；整合分支在 W1–W3 期間會有領域測試失敗，依[驗收紀錄](../requirements/single-track/acceptance.md)追蹤。
- 本地既有資料庫與 `local/` 環境需清空後以 Flyway 重建；實機操作前依 `local/AGENTS.md` 確認環境。
