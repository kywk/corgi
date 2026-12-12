# PM 與執行 Agent 接手指令

以下文字可直接交給 Codex 或 Claude Code。

```text
在 Corgi 儲存庫依 AGENTS.md 與 docs/requirements/agent-gateway/kickoff.md 開工。
依 plan.md 的實作與落差、tasks.md 的所有權及 acceptance.md 的條件定位本次變更。
對照 integration/agent-gateway/README.md 選擇可重跑案例，分清合成環境與真實服務。
僅讀本次必要文件，先檢查既有程式與證據。

以產品前端 → 自家 Web 後端 → Corgi 的 A2A HTTP+JSON 為主要路徑。
一般 Web 後端須能只用標準 HTTP 函式庫。另保留已授權 AI Agent 的 A2A 與 MCP 入口。
不依賴專屬 SDK、自填使用者標頭或私有結果 API，不保留舊版相容、轉檔或回填。
不可刪掉仍共用的任務核心、治理、節點領件與業務流程。
由唯一整合者管理共享入口、Flyway 版號、OpenAPI 與驗測入口。
依任務表的相依及寫入權限分派，跨界改動先交契約與樣本。

本批程式、DDL、測試、範例、部署範本與操作文件一起交付。
逐一執行本批及受影響案例，失敗先修復。報告實際指令、案例 ID、通過、失敗、
略過、待環境驗證與下一批相依。不得把設計、模擬或測試未命中列為實際通過。
```
