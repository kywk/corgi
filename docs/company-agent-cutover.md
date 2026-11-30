# 公司 Agent 切換指南

本次切換變更消費端 HTTP v1 的送件及清單格式。原本依 capability、model_id 送件的產品需要協調版本。先在隔離環境演練，正式切換前暫停新送件，等候既有執行完成或取消回收；保存資料庫備份、加密金鑰、部署映像與宿主版本。

1. 平台管理者盤點每個 Project／Workspace 使用的業務能力、模型路由、工具、模型額度與節點。為可替換的執行節點選擇穩定的公司 Agent ID。在各 Project 核對允許的能力、工具、模型與資源池。
2. 部署新版 Gateway 與管理台。由平台建立 Agent、設定 Harness、核准的 Skill 與計價，再把 Agent 分配給指定 Workspace。僅在宿主確實需要自訂時，開放該分配的領域指示及 Skill 子集。節點部署者準備對應的模型和執行資源。
3. 使用 Workspace 的消費端憑證查詢 GET /v1/agents?workspace_id=…，取回 agents 陣列中對應業務的 id。再送 POST /v1/tasks，提供 workspace_id、agent_id、input、idempotency_key。保留原使用者身分與結果讀取授權。同一業務請求重送時沿用相同的冪等鍵。
4. 在相鄰但未獲配的 Workspace 重送同一 agent_id，確認拒絕。用已分配身分確認模型覆寫遭拒、成功任務可讀回結果。確認配額與計費紀錄後再恢復送件。
5. 回切時先停止新送件、保存切換後的任務與計費紀錄，再協調 Gateway、資料庫與宿主版本。還原切換前備份會丟失切換後寫入；由管理者確認保留與對帳方式後才還原。

[功能規格](requirements/company-agents/spec.md) · [Whippet 接手任務](handoff/whippet-corgi.md) · [Recruitment 接手任務](handoff/recruitment-corgi.md)
