# 消費端治理｜PM 交接

給接手的 PM agent。本文件只記錄目前狀態與下一步；需求、介面與驗收以 `docs/requirements/consumer-governance/` 為準，不在此重複。

## 一句話現況

01–17 全部完成；範圍已改為 Workspace ⊃ Project，GA1～GA19 以新範圍通過（結果見[驗收紀錄](../requirements/consumer-governance/acceptance.md)與[單軌驗收紀錄](../requirements/single-track/acceptance.md)）。剩下的是實機驗證（見「實機驗證」）。

## 已定案（不要重新討論）

完整內容見[規格的決策表](../requirements/consumer-governance/spec.md#決策)。最容易誤解的兩項：

- **D10：** [現行身分契約](../../contracts/agent-consumers.md)以 Workspace、Project、別名、消費端與主體限制任務。Key 譜系代表服務，宿主另驗登入者歸屬。
- **D9：** 治理自動化（交接、複核、閒置）一律先暫停；只有外洩直接撤銷。

## 文件地圖

| 要做的事 | 讀 |
| --- | --- |
| 了解需求與決策 | [規格](../requirements/consumer-governance/spec.md) |
| 確認介面與錯誤碼 | [介面設計](../requirements/consumer-governance/interfaces.md)、[HTTP v1](../../contracts/http-v1.md)、[事件契約](../../contracts/consumer-events-v1.md) |
| 部署設定與驗收環境 | [實作計畫](../requirements/consumer-governance/implementation.md) |
| 操作 | [Key 治理操作指南](../guides/consumer-key-governance.md) |

## 部署設定

1. 依實際 Gateway 實例數設定 `GATEWAY_INSTANCE_COUNT`。
2. 閒置／到期排程預設關閉；先以 `go run ./cmd/consumer-key-idle-report` dry-run 簽認，再設定 `GATEWAY_KEY_LIFECYCLE_SWEEP=true`。報表與環境資料放在 Git 忽略的 `local/`。
3. 啟用事件訂閱前，所有 Gateway 須為能寫 outbox 的版本；正式收端使用 HTTPS。

## 實機驗證

企業會話、正式 webhook／TLS、實際流量下的 429 與監控查詢，列為尚待環境驗證。

## 風險與注意事項

| 風險 | 處理 |
| --- | --- |
| 02→03→05→06 會改相同的檔案。 | 以 Blocked by 串成鏈，不要拆開並行。 |
| 輪替歷史無法可靠回推譜系。 | 每支 Key 視為獨立譜系，輪替後繼者繼承。 |
| 高負載（多個全套並行）下，成本帳本與 ManagedMCPTool 測試偶發逾時。 | 整合驗收以單一全套、低並行（`-p 1`）執行。 |
| GA12、GA13 以 SQL 調整 API 核發 Key 的建立時間，Gateway 沒有跨元件時間注入入口。 | 已知測試限制，不新增產品時間注入。 |

## 交付紀律

- 每張 ticket 都要包含管理台、examples 與 integration 的對應變更（AGENTS.md 的範例維護規則）。
- 回報時分開列出通過、略過與尚待環境驗證的項目。
- 不得把 token、`Authorization` 標頭、webhook secret 或實際環境資料寫進 git、回報或驗收紀錄。
