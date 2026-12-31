# Corgi 企業級 Agent Gateway

[English](docs/en/GLOSSARY.md) | 繁體中文

Corgi 是純地端高可用的企業級 Agent Gateway。以精簡的 **Control Plane** 管理多租戶授權、發布與受管節點，以標準 **A2A** 與 **MCP** 作為 **Data Plane** 供微服務與外部 Agent 調度工作。

## 架構分層

**Data Plane**（資料面／執行面）:
負責消費端任務調度與工具執行的標準介面層，全面採 **A2A v1.0**（含少數 **A2A Extension**）與 **MCP**，不承載管理狀態。
_Avoid_: 私有任務 API、原生訊息介面

**Control Plane**（控制面／管理面）:
負責組織、**Project**、**Subproject**、**Published Target**、權限、預算、審核與消費端唯讀探索目錄的獨立 REST API 層。

**A2A Extension**:
遵循 A2A v1.0 規格、以 URI 命名空間附掛於 AgentCard、Task 或 Artifact `metadata` 的企業擴充資料；下游涵蓋 **Execution Receipt**、資源快照與 **Reported Usage**，上游涵蓋執行期能力（`agent-runtime/v1`）、工頭調度（`manager-dispatch/v1`）與選填用量回報（`usage/v1`）。
_Avoid_: 私有端點擴充

**Reported Usage**（回報用量）:
Agent 對單次完成的執行自行回報的模型、Token 數與估計費用。Gateway 記入帳本並交付消費端，但不驗證，也不在 **Execution Receipt** 的簽章範圍內。
_Avoid_: 帳單、實際費用

## 組織與授權

**Workspace**（工作區）:
團隊取得上游資源授權並管理所屬 **Project** 的頂層範圍。

**Project**（專案）:
隸屬單一 **Workspace**，是 **Consumer** 取得授權與存取 **Published Target** 的隔離邊界。

**Project Slug**（專案別名）:
**Project** 在所屬 **Workspace** 內唯一的選填可變識別名稱，供 **Consumer** 探索時指定專案。

**Parent Project**（母專案）:
決定 **Subproject** 所沿用的 **Published Target** 與共用預算上限的 **Project**。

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
**Project** 對外發布、可透過 **A2A** 或 **MCP** 接受任務的 **Upstream Agent** 或 **Agent Group**。

**Published Alias**（發布別名）:
**Published Target** 在所屬 **Project** 內穩定且唯一的邏輯名稱。切換底層實作或群組成員時，**Consumer** 端無須變更呼叫位址。

**Upstream Agent**（上游 Agent）:
在 Corgi 外部運行、透過標準 **A2A v1.0** 接受 Corgi 調度並自行連線至外部 LLM Gateway 的執行個體，依連線方向分為 **Direct Agent** 與 **Outbound Agent**。
_Avoid_: Provider、模型供應商、託管節點

**Direct Agent**（直連型 Agent）:
暴露可由 Corgi 主動連入之標準 **A2A v1.0** 端點的 **Upstream Agent**。
_Avoid_: Remote Agent

**Agent Card Drift**（Card 漂移）:
**Direct Agent** 目前公布的 Agent Card 與通過 **Dual Review** 的版本不同。只提醒管理者重新覆核，不影響派工。

**Outbound Agent**（外連型 Agent）:
位於內網或本機環境、持 Corgi 核發之憑證主動建立反向連線並透過標準 **A2A v1.0**（或 **Corgi Bridge** 的 MCP／Skill）接受調度的 **Upstream Agent**，可擔任 **AI Manager** 或 **Worker Agent**。
_Avoid_: Managed Agent、Node、mcp_manager

**AI Manager**（工頭 Agent）:
負責接收高階任務、透過 `manager-dispatch/v1` **A2A Extension** 查詢同 **Project** 下即時可用的 **Worker Agent**（含 Skill、模型與槽位）並依條件委派子任務的 **Upstream Agent**。

**Worker Agent**（工班 Agent）:
專注執行特定領域任務、透過 `agent-runtime/v1` **A2A Extension** 宣告自身 Skill、外部 LLM 模型配置與並發槽位的 **Upstream Agent**。

**Corgi Bridge**（外連橋接器）:
供開源 Agent 框架（如 OpenCode、Pi、Hermes、Freehand）或防火牆後原生 A2A 服務使用的輕量橋接工具，負責維護 Token 反向連線並將標準 **A2A v1.0** 轉換為標準 MCP Tools／Skill。

**Skill**（技能）:
由 **Project** 管理、有固定版本的純文字能力說明，掛載後隨任務交給 **Upstream Agent** 使用。
_Avoid_: 用同一個詞指 Agent 自行宣告的能力標籤，該標籤稱為「宣告技能」

**Harness**（執行規範）:
由 **Project** 管理、有固定版本的純文字規則與流程，掛載後約束 **Upstream Agent** 的執行方式。

**Resource Mount**（掛載）:
將 **Skill** 或 **Harness** 的某個版本指派給 **Upstream Agent** 的設定，隨 Agent 版本經 **Dual Review** 後生效。
_Avoid_: 綁定、注入

**Resource Revocation**（資源撤銷）:
永久停用 **Skill** 或 **Harness** 的某個版本。使用該版本的 **Published Target** 暫停服務，直到改用其他版本。與只阻止新增使用的封存不同。

**Agent Group**（代理群組）:
由同一 **Project** 內具備相同業務契約的多個 **Upstream Agent** 組成，依路由策略選派執行者，對外呈現為單一 **Published Target**（並預留未來擴充為 Agent Team／Workflow）。

## 任務與稽核

**Context**（對話）:
同一授權範圍內串聯多筆 **Task** 的互動脈絡，對應 A2A `contextId`。

**Task**（任務）:
一次具獨立 A2A 生命週期的委派工作。`input-required` 補件沿用原 **Task**，終態後的追問另建新 **Task**。

**Artifact**（交付成果）:
**Task** 產出的文字、結構化資料或存放於共享物件儲存的大檔，透過授權下載連結交付給 **Consumer**。

**Attempt**（執行嘗試）:
Corgi 排程器將 **Task** 指派給特定 **Upstream Agent** 處理的單次執行紀錄與租約（Lease）。改派會產生新的 **Attempt**，仍歸屬原 **Task**。

**External Invocation**（外部呼叫）:
**Project** 透過 **Published Target** 受理 **Consumer** 委派的一筆根 **Task**。補件、重試、改派及內部委派都不增加外部呼叫次數。

**Internal Delegation**（內部委派）:
**AI Manager** 為執行既有 **Task** 而建立一筆子任務。每筆子任務有獨立的生命週期與 **Attempt**，並可沿父任務追溯至根任務。

**Service Success Rate**（服務成功率）:
從 **Consumer** 的角度衡量 **Published Target** 完成外部呼叫的比例。改派後成功仍算一次成功。

**Agent Success Rate**（Agent 執行成功率）:
**Upstream Agent** 成功的 **Attempt** 占成功與可歸因於該 Agent 的失敗嘗試總數的比例。

**Task Response Time**（任務總響應時間）:
從受理 **Task** 到進入終態的經過時間，包含排隊、執行、等待補件及重試。

**Attempt Duration**（執行嘗試耗時）:
從派工給 **Upstream Agent** 到該次 **Attempt** 結束的時間，包含交付工作的時間。若能確認執行端實際開始工作的時間，可另計實際執行耗時。

**Load Confirmation**（載入確認）:
執行端聲明已取得該次 **Attempt** 的 **Skill** 與 **Harness** 全文，且摘要與派工紀錄相符。不代表模型遵守了內容。
_Avoid_: 已生效、已套用

**Project Policy Wait**（專案政策等待時間）:
**Task** 因 **Project** 明訂的執行限制而無法開始或繼續的時間。限制解除後至實際派工的間隔歸入系統開銷。

**Model Context**（模型輸入脈絡）:
單次推論所需的指示、業務知識、對話片段與當前成果。多次推論可屬於同一個 **Context**，每次所需的內容可能不同。

**Execution Receipt**（執行回條）:
透過 **A2A Extension** 附掛於已完成 **Task** 的 JWS 簽章證明，連結 **Task**、執行 **Upstream Agent**、**Attempt** 與 canonical JSON 成果的 SHA-256 摘要，供 **Consumer** [離線驗簽](contracts/a2a.md#離線驗證執行回條)。
