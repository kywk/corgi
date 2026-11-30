# Corgi 執行架構

Gateway 位於內網並持久化任務、派工政策、席位、租約和結果引用。每個執行節點以自己的身分主動向 Gateway 報到、領件、續租與提交。Manager 節點與 Worker 節點可以部署在不同主機，各自向 Gateway 領件。領域服務負責保存實際結果，並在使用者讀取時核對權限。

## 公司 Agent 與 Workspace 分配

宿主使用 Project key、可信使用者身分及 Workspace 向 Gateway 查詢獲配的公司 Agent。agent_id 代表業務服務，可由不同節點承接。平台設定能力、模型、計價、工具及 Harness／Skill，再將 Agent 分配給 Workspace。專案管理者僅能在獲授權的分配上調整領域指示與 Skill 子集。

Gateway 接受任務時保存有效設定快照，依能力、路由、模型、工具與資源池政策選擇節點。固定費率以成功任務為計費單位；受管模型呼叫額度繼續由執行路徑逐次記錄。[公司 Agent 規格](../requirements/company-agents/spec.md) · [宿主切換指南](../company-agent-cutover.md)

## 節點模型出口

| 模型路由 | 發出模型請求的位置 | 憑證持有者 | 適用環境 |
| --- | --- | --- | --- |
| gateway | Gateway | Gateway | 內網可連 provider，沿用既有部署 |
| node_direct | 取得任務的受管節點 | 本機或 DMZ 節點 | Gateway 無法連 provider，仍需逐次控管模型額度 |
| external | 操作者的 Agent | Agent 宿主 | 互動領件，Project 接受無法逐次觀測模型用量 |

各模型路由的驗收結果見[實作計畫](../tracking/implementation.md)。內網主機只需能提供 Gateway API 給節點。節點需要連到 Gateway 與配置的結果服務；直連節點另需連到模型端點。有工具的任務還需要節點可達對應的工具服務。lab-masa 的 Gateway URL 包含反向代理子路徑 /corgi。

## 同一件任務的兩個 MCP 方向

外部 Agent 用本機 stdio 呼叫 Worker MCP，轉接器持有節點 token 並代表它處理租約。當任務需要領域操作時，轉接器依任務授權向已綁定的工具服務送出請求。領域工具本身也可由 MCP 伺服器提供。工具連線設定屬於部署配置；任務內容不能自行指定其他服務或取得節點憑證。[Worker MCP 契約](../../contracts/worker-mcp-v1.md) · [領域 MCP 契約](../../contracts/mcp.md)

## 外部 Agent 擔任 Manager 的適用範圍

建議讓 Agent 產生任務拆解與分工草案，由操作者決定是否送件。心跳、租約續期、重送與取消回收交由常駐 runtime；這些操作需要在模型等待、斷線及程序重啟時維持一致。若要授權 Agent 自動建立子任務，需要另外定義可操作的 Project、每次規劃的額度、重複送件處理及父子任務稽核。本版外部接線使用 Worker 身分。[節點契約](../../contracts/agent-nodes-v1.md)
