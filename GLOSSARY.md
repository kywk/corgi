# Corgi 企業級 Agent Gateway

Corgi 是純地端高可用的企業級 Agent Gateway。以精簡的 **Control Plane** 管理多租戶授權、發布與受管節點，以標準 **A2A** 與 **MCP** 作為 **Data Plane** 供微服務與外部 Agent 調度工作。

## 架構分層

**Data Plane**（資料面／執行面）:
負責消費端任務調度與工具執行的標準介面層，全面採 **A2A v1.0**（含少數 **A2A Extension**）與 **MCP**，不承載管理狀態。
_Avoid_: 私有任務 API、原生訊息介面

**Control Plane**（控制面／管理面）:
負責組織、**Project**、**Subproject**、**Published Target**、權限、預算、審核與消費端唯讀探索目錄的獨立 REST API 層。

**A2A Extension**:
遵循 A2A v1.0 規格、以 URI 命名空間附掛於 Task 或 Artifact `metadata` 的企業擴充資料（目前僅限 **Execution Receipt** 與資源版本快照）。
_Avoid_: 私有端點擴充

## 組織與授權

**Workspace**（工作區）:
團隊取得上游資源授權並管理所屬 **Project** 的頂層範圍。

**Project**（專案）:
隸屬單一 **Workspace**，是 **Consumer** 取得授權與存取 **Published Target** 的隔離邊界。

**Project Slug**（專案別名）:
**Project** 在所屬 **Workspace** 內唯一的選填可變識別名稱，供 **Consumer** 探索時指定專案。

**Parent Project**（母專案）:
決定 **Subproject** 所沿用的 **Published Target**、Skill 政策與共用的預算上限的 **Project**。

**Subproject**（子專案）:
沿用 **Parent Project** 的目標與政策、獨立管理帳務與配額的 **Project**，透過 **External Project ID** 與外部業務租戶對應。建立用 API Key 自動納入子案範圍，執行沿用發布來源的節點資格。**Subproject** 不能再成為 **Parent Project**。

**External Project ID**（外部專案識別碼）:
由 **Consumer** 指定、在同一 **Parent Project** 下唯一的永久業務識別碼，與系統產生的專案 ID 及可變的 **Project Slug** 分開。

**Consumer**（消費端）:
獲 **Project** 授權、透過 **Control Plane** 探索目錄並以 **A2A** 或 **MCP** 委派任務的下游微服務或 AI Agent。

**Access Client**（消費端身分）:
**Consumer** 在單一 **Workspace** 內的持久身分，可跨多個 **Project** 取得授權，供同一服務的多個實例共用。
_Avoid_: 消費端帳號、服務客戶端

**Consumer API Key**:
代表 **Access Client** 存取 Corgi 的憑證。同一 **Access Client** 可同時持有多把金鑰以支援無縫輪替。

**Project Access Grant**（專案存取授權）:
**Access Client** 在指定 **Project** 內的權限範圍，包含存取開關、允許動作、可用 **Published Target**，以及是否允許建立 **Subproject**。

**Dual Review**（雙人覆核）:
由兩位不同具名管理者分別提交與核准的發布管控流程，用於核可 **Published Target** 上架與關鍵政策變更。

## 發布與執行目標

**Published Target**（發布目標）:
**Project** 對外發布、可透過 **A2A** 或 **MCP** 接受任務的 **Managed Agent**、**Remote Agent** 或 **Agent Group**。

**Published Alias**（發布別名）:
**Published Target** 在所屬 **Project** 內穩定且唯一的邏輯名稱。切換底層實作或群組成員時，**Consumer** 端無須變更呼叫位址。

**Managed Agent**（受管 Agent）:
由 Corgi 透過地端 **Node** 與 **Worker** 池排程執行，並經 **Provider** 出口呼叫模型的 Agent。

**Remote Agent**（遠端 Agent）:
由外部服務自行運行、透過標準 **A2A** 介面接受 Corgi 代理轉發的 Agent。

**Agent Group**（代理群組）:
由同一 **Project** 內具備相同業務契約的多個 Agent 組成，依路由策略選派執行者，對外呈現為單一 **Published Target**。

**Provider**（模型供應商）:
受管執行環境所使用的上游 LLM 服務與憑證設定，支援預算預留、對帳與核准備援。

**Node**（執行節點）:
部署於地端或 DMZ、透過主動發出的 HTTP 請求向 Corgi 領取 **Managed Agent** 任務的運算實例。

**Worker**:
運行於 **Node** 上實際執行單次 **Attempt**、載入核准 Skill／Harness 並呼叫 **MCP** 工具的執行單元。

## 任務與稽核

**Context**（對話）:
同一授權範圍內串聯多筆 **Task** 的互動脈絡，對應 A2A `contextId`。

**Task**（任務）:
一次具獨立 A2A 生命週期的委派工作。`input-required` 補件沿用原 **Task**，終態後的追問另建新 **Task**。

**Artifact**（交付成果）:
**Task** 產出的文字、結構化資料或存放於共享物件儲存的大檔，透過授權下載連結交付給 **Consumer**。

**Attempt**（執行嘗試）:
Corgi 排程器將 **Task** 指派給特定 **Node** 處理的單次執行紀錄與租約（Lease）。執行租約預設 180 秒，與節點心跳分開計算。改派會產生新的 **Attempt**，仍歸屬原 **Task**。

**Execution Receipt**（執行回條）:
透過 **A2A Extension** 附掛於已完成 **Task** 的 JWS 簽章證明，連結 **Task**、執行 **Node**、**Attempt** 與 canonical JSON 成果的 SHA-256 摘要，供 **Consumer** [離線驗簽](contracts/a2a.md#離線驗證執行回條)。
