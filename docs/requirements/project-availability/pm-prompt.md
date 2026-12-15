# 可直接交給 Codex 或 Claude Code 的派工指令

## B0 初次派工範本（已完成，勿重跑）

```text
在 Corgi 儲存庫執行多專案可用性 B0。讀 AGENTS.md 與
docs/requirements/project-availability/kickoff.md，依同目錄 tasks.md 先做 PA01，再做 PA02。
以現行 Gateway、Flyway、三套 SDK 及前端核對 inventory.md，補齊介面差異及共用測試資料。
驗證成功、單一專案延遲、未授權、同名目標停用與恢復，保留每一案例的預期狀態和請求數。
以 acceptance.md 的 B0 條件回報實測結果、B1 可開工項目、依賴及檔案所有權。
本批不改正式執行行為，不做預算控制或子專案建立。
```

## 單一任務接手

把下列 PA21 換成欲執行的任務編號。

```text
在 Corgi 儲存庫執行 PA21。先讀 AGENTS.md、docs/requirements/project-availability/kickoff.md、
tasks.md 對應列及指定補讀資料。核對前置工作和測試證據，只修改本任務負責的檔案。
先寫失敗測試，再完成可交付增量。跨界修改交給共享檔案主責同步整合。
保留獨立握手、局部停用、同名目標隔離與 Gateway 每次授權，不保留舊介面或轉換舊資料。
依 verification.md 重跑對應案例，回報驗收編號、實際指令、結果、缺口及下一手所需資料。
```
