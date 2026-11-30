# 給 whippet 接手 Agent

> **歷史交接紀錄。** 現行整合、切換與驗收請依同層 Whippet repo 的[整合指南](../../../whippet/docs/guides/agent-gateway-integration.md)。
>
> 2026-11-30 盤點時，lab-masa 已部署 Whippet `9732e8f`。此次盤點僅確認部署與接線設定，未對線上 Workspace 送件。

在宿主 repo 盤點既有 Corgi 送件與結果讀取入口。由平台管理者配置 Project、Workspace 與所需公司 Agent，再以 Workspace 的授權查詢可用 agent_id，送出業務輸入與冪等鍵。保留原使用者授權、結果回呼與領域工具契約。需要調整 Harness 或 Skill 時只使用該分配獲准的欄位。模型、計價與節點由 Corgi 維護。以獲配與未獲配身分各驗一次，並驗證更換模型後宿主請求保持相同。依公司 Agent 規格的正式版本切換。

先讀 docs/guides/agent-gateway-integration.md，從 services/server/internal/server/gateway_dispatch.go、gateway_routing.go、gateway_callbacks.go、gateway_external.go 辨識消費端與領域執行責任。將 Workspace 的撰稿、瀏覽器驗證等需求對應到獲配的業務 Agent；宿主保存穩定的 Agent ID、任務及報告關聯。保留 Whippet 的取消、核准與報告生命週期。依新契約更新 scripts/test/gateway-whippet-smoke.py 的隔離 fixture；平台設定僅供測試環境初始化。交付修改、重跑指令與回切說明。
