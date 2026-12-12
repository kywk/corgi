# PM 與執行 Agent 接手指令

以下文字可直接交給 Codex 或 Claude Code。

```text
在 Corgi 儲存庫依 AGENTS.md 與 docs/requirements/agent-gateway/kickoff.md 開工。
依 plan.md、tasks.md、acceptance.md 和實際證據找出最早未完成批次。
文件包完成後第一批工程為 B1，先做 EG02、EG03，再做 EG04、EG05。
已有成果要先驗證並接續。只讀本次任務必要文件，不預載整個歷史目錄。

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
