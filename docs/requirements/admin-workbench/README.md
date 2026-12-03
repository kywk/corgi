# Corgi 管理台改版交付入口

本目錄保留前一期管理台的交付與驗收紀錄。新版 A 的入口為[規格](../project-workbench/SPEC.md)、[實作計畫](../project-workbench/plan.md)及[任務清單](../project-workbench/tasks.md)。

公司概況、Agent 工作台與發布審閱均透過 Gateway 操作。跨 Agent 收件匣、歷史任務快照、責任人與用途、隔離版本試跑的證據見[逐項驗收表](closure.md)。部署身分與資料來源見[部署驗收紀錄](deployment-verification.md)。

| 文件 | 用途 |
| --- | --- |
| [產品規範](../../../ui/admin/PRODUCT.md) | 使用者、成果、優先序與產品限制 |
| [設計規範](../../../ui/admin/DESIGN.md) | 目前工作台的外框、元件與響應式驗收；前一期視覺見本目錄選案對照圖 |
| [功能規格](spec.md) | 功能、權限、資料來源、例外狀態與驗收 |
| [實作與分工](implementation.md) | 工作包、依賴、測試、交付與上線順序 |
| [Agent 生命週期資料契約](lifecycle-contract.md) | 責任人、用途、停用影響與版本試跑的資料和授權 |
| [選案對照圖](direction-board.webp) | AI 生成的概念板。B 提供全站視覺；A、C 分別提供統計與審閱構圖。圖中的數字、日期、標籤與示意欄位由功能規格定義。 |

既有企業管理流程與資安、稽核、成本語意沿用[企業管理台規格](../enterprise-agent-gateway/admin-ux.md)與 [HTTP v1 契約](../../../contracts/http-v1.md)。新版桌機外框、配色、字體與導覽以本次設計規範為準。先前的 [HTML 原型](../../design/admin-proposal.html)供操作流程參考。

接任 PM 請從[功能盤點與結案條件](pm-handoff.md)開始，派工可直接使用[接任 prompt](next-pm-prompt.md)。
