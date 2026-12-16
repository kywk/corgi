# SP01 子專案目標契約（AC01）

依 [Q1–Q41](../docs/requirements/subproject/spec.md)、[介面](../docs/requirements/subproject/interfaces.md) 與 [SDK](../docs/requirements/subproject/sdk.md) 定稿。以下為 SP0 定稿時的設計。SP3 已納入同工作區獨立授權、批查、更名、封存及批次配給，SP4 納入跨工作區移轉，以 [HTTP v1](http-v1.md) 為準。SP02 另驗證歷史 FK 與跨工作區解析。

## SP0 歷史差異（ec6b2d6）

| 來源 | 現行約束 | 接入時須改動 |
| --- | --- | --- |
| [HTTP v1](http-v1.md) 與 [Gateway 握手](../internal/gateway/consumer_registration.go) | discover 使用 ref，母案欄為 null，建立權為 false。[身分解析](../internal/gateway/consumer_identity.go) 依 Key 所屬工作區查案 | 增加結構化選案、核准母案建立權與穩定子案映射 |
| [v1](openapi-v1.json) 與 [註冊](openapi-consumer-registration.json) | 均無子案路由。RegistrationProjectRequest／ProjectRequest 必填 ref 且封閉。HandshakeProject／ProjectResult 限 null、false。v1 ConsumerProjectSummary 亦限 null | 同批更新兩份握手 schema、摘要、路由與錯誤。WorkspaceGrant 的 boolean default false 只描述預設，[Gateway](../internal/gateway/key_grants.go) 拒絕啟用列填 true，停用列清為 false |
| [普通建立](../internal/gateway/scopes.go) | POST /v1/admin/workspaces/{workspace_id}/projects 的 CreateProjectRequest 僅收 name、slug、background、limits、policy。[decode](../internal/gateway/http.go) 拒絕未知欄位 | 保持封閉，普通建立不可指定母案、配給或啟用。limits、policy 仍為合法一般欄位 |
| [Go](../sdks/go/registration.go) | 握手驗證拒絕非 nil ParentProjectID 或 true CreateSubproject | 分開檢查母案、子案及選案對應 |
| [Java](../sdks/java/src/main/java/com/whippet/corgi/sdk/RegistrationProtocol.java) | 比對 ref 與 ID／Slug，拒絕 true，轉存 parentProjectId，該檢查未限制其必為 null | 驗證完整母子關係，保留來源身分 |
| [Node.js](../sdks/node/src/registration.ts) | ProjectSummary 可為 string 或 null，ProjectResult 縮為 null、false，握手用 Ajv 驗證 | 同步型別、schema 與執行期比對 |

三語沿用同一 Client，選母案後建立或按外部 ID 取得參照。建立、取得參照、列表及批查均不新增心跳。首次使用或主動開啟才握手，最後一位使用者 close 釋放。管理操作留在 admin。

## 消費端操作與作用域

P 為 `/v1/projects/{parent}/subprojects`，parent 為母案正式 ID 或 Slug。C 為 `P/{childId}`，只收正式內部 ID。下游業務工作區與業務專案各自直接映射到一個子案，兩者皆無權建立下一層。外部 ID 僅經 JSON 或 query 傳送，完整符合 `[A-Za-z0-9_.-]{1,128}`，含純點號，區分大小寫，在母案完整鍵下永久唯一。名稱沿用 Label，可用中文。

| 批次與操作 | 權限與輸入 | 成功回應 |
| --- | --- | --- |
| SP1 POST P | 來源 Access Client × 母案建立權預設關閉，另驗 Key 上限。必填 Idempotency-Key，本文只收 externalProjectId、name | 201 新建，200 可見同案。回摘要，建立者取得衍生存取，起始無配給、停用 |
| SP1 GET P | 母案清單權，逐案驗權。externalProjectId 精確、status，limit 預設 50 上限 100，cursor 綁身分、母案與篩選 | 200 subprojects 依內部 ID 排序，末頁 nextCursor 為 null |
| SP1 GET C | 驗母子關係與子案存取 | 200 摘要加 agents，僅含可見需求及原因 |
| SP2 POST /v1/handshake | projects 每項只選 ref 或 subproject，後者含 parent、externalProjectId，使用 discover，禁止寫入需求 | 200 逐 index 處理 projects／errors。母案才可回建立權 true。子案回正式 ID、母案 ID、來源 accessClient |
| SP2 既有 availability、messages:send／stream、任務路由 | 正式子案 ID，逐次驗動作、目標、需求、當地配給版本與預算。獨立授權可直接走正式路由 | 沿用各入口回應。接受時固定歸屬與費率，歷史結果驗原主體及現權 |
| SP3 POST P/status-query | externalProjectIds 為 1–100 個外部 ID | 200 results 保留重複與順序，零起算 index，逐項含 subproject 或 error |
| SP3 PATCH C | 有更名權的建立者，只收 name、revision | 200 最新摘要 |
| SP3 POST C/archive | 獨立封存權預設關閉，revision、reason | 200 封存摘要，重複不再寫入，保留外部 ID |

摘要欄位見 createWorkspace。configured、available、total 只計可見需求。狀態依序判定 ARCHIVED、SUSPENDED、AVAILABLE、PARTIALLY_AVAILABLE、PENDING_CONFIGURATION、UNAVAILABLE，條件依 SDK 文件。建立者在母案的核准需求決定繼承集合，其他身分僅能使用交集。未配給不傳 bindingId／bindingRevision，有配給時兩者成對。證據使用 UTC。

## 管理端操作與作用域

W 為 `/v1/admin/workspaces/{workspace_id}`，A 為 `W/projects/{project_id}`。具名會話逐動作、逐案驗權。異動帶 revision，依操作回摘要、授權或配給結果，伺服器保留稽核關聯。清單與預覽遮蔽其他團隊明細。

| 操作 | 範圍及條件 |
| --- | --- |
| GET A/subprojects、PATCH A/subproject-policy | 母案管理清單、未封存數上限（預設 100，含已移轉）與各 Access Client 建立權 |
| PATCH W/access-clients/{id}/subproject-policy | 來源管理員調整跨 Key、跨母案新增速率，預設 60 秒 10 筆 |
| SP3 PATCH A/subproject、POST A/subproject/archive | 子案管理員以子案 revision 更名或封存，分別帶 name 或 reason，回建立格式摘要 |
| SP3 GET、POST A/subproject-access、PATCH A/subproject-access/{grantId} | 子案列出授權。新增帶 sourceWorkspaceId、accessClient 及子案 revision，子案修訂加一。修改帶授權 revision，僅授權修訂加一。兩者必填 independent、denied、rename、archive 及 reason，回 Grant，關閉旗標撤權 |
| SP3 GET A/subproject-access/impact?accessClient=… | 母案撤權預覽，逐案回 projectId、derived、independent、denied |
| POST W/subproject-bindings/preview、POST W/subproject-bindings/apply | 保留單案。SP3 批次 items 限 1–100 個不重複子案，各列明示 activate，套用沿用 batchId 和逐列 previewHash。逐案重驗並獨立提交，回 index、projectId 及 result 或 error。只重新預覽失敗列 |
| 既有 Project 啟停、封存、工作查詢 | 母案暫停阻擋所有子案新件。母案須待所有子案封存才可封存 |
| SP4 GET W/transfers、GET A/transfers | 具名 Workspace 管理員驗工作區 project.write。前者列本端紀錄，後者限當期來源管理員預覽目標、兼任範圍、子案版本及影響筆數 |
| SP4 POST A/transfers | 來源帶建立規則的 Idempotency-Key、targetWorkspaceId、reason、epoch、revision、acceptImmediately。兼任立即接受仍須驗兩端 |
| SP4 POST W/transfers/{transferId}/accept、reject、cancel | 目標接受或拒絕，來源取消。帶 revision、epoch、reason。所有移轉 POST 均 200 直接回 Transfer，保留申請時子案版本 |

## 拒絕與重試矩陣

先驗憑證、可見範圍及單案明拒。衍生路徑須現有母案存取與子案關係，獨立路徑須完整單案授權。不得拼接動作與目標。撤建立權保留已建存取，撤母案存取切斷衍生路徑。母授權關閉後，獨立路徑仍受來源原 Key 譜系的消費端動作與目標上限約束。移轉後保留完整來源身分與逐 Key 限制，不得用同名身分取得授權。每次讀寫與送件重驗。

| HTTP | error.code | 判斷及處理 |
| --- | --- | --- |
| 400 | invalid_request | 缺欄、未知欄、無效 ID／名稱／游標、選案互斥或一般建立注入。移轉申請缺鍵、理由空白或超過 500 字亦拒絕。修正請求 |
| 401 | unauthenticated、credential_suspended | 無效、過期、撤銷或暫停憑證。停止使用 |
| 403 | forbidden | 可見但缺操作權，含未開建立權或唯讀者查移轉 |
| 403 | target_disabled、project_suspended | 目標停用或母子案暫停，阻擋新件 |
| 404 | project_inaccessible | 不存在、錯母案、其他身分、單案拒絕、移轉錯端與舊投影均同形。批查放入該列，列表直接過濾 |
| 409 | idempotency_conflict、external_project_id_conflict | 同鍵異內容、新鍵同外部 ID 異現名。先查冪等再查外部 ID，重播回現況，不改名或重扣 |
| 409 | invalid_state、revision_conflict | 封存後重建、孫案或非法轉換遭拒。重複待決屬 invalid_state。移轉 epoch 或修訂過期回 revision_conflict，重讀確認 |
| 409 | subproject_limit_exceeded | 查重後才計額，需調上限或封存 |
| 409 | agent_not_configured | SDK 保留 externalProjectId、需求名、retryable=false。無任務、預留、派工、排隊或回退 |
| 429 | rate_limited | Retry-After 整數秒，等待後沿用原建立鍵 |

錯誤外框沿用 HTTP v1 的 error.code、error.message。握手、心跳與送件另含 retryable、actionRequired、traceId。建立與移轉申請逾時可沿用原鍵及原內容重試。移轉決定同人、同決定、同理由、同版本重送回原結果。送件不自動重播，A2A、MCP、Group、工作流與工具共用拒絕判斷，保留各協定外框。

## 共用向量

[cases.json](../integration/testdata/subproject/cases.json) 的 services 對應母案各身分核准需求。wire 是案例名對交換物件，每筆含 method、path、http、response，按需帶 body、headers、responseHeaders。split、client 只供測試選情境。各案例獨立，省略共通認證與 Content-Type。

- [SP4 向量](../integration/testdata/subproject/sp4.json) 的 accept、reject、cancel 是同一申請的互斥分支，immediate 是兼任者另一次獨立情境。readOnly 為可見但無管理權，wrongSide 為來源嘗試接受。ownership 依序記錄 A1、B2、A3，B2 重配後再移回。receipts 依任務接受時的 epoch 對帳，重複收據僅計一次，預期金額見 charged。
- [SP3 向量](../integration/testdata/subproject/sp3.json) 沿用批查、授權交集、明拒與生命週期案例。grantCreate 以子案修訂 3 新增授權，grantRevoke 使用授權修訂 1。batchPreview 後第二案失權、第三案修訂過期，batchApply 僅第一案成功，applyReplay 驗證成功列不能重送。詳見 [HTTP v1](http-v1.md)。
- [SP2 向量](../integration/testdata/subproject/sp2.json) 以同一子案示範正式 ID 握手、混合可見範圍、單案預覽與套用、部分可用心跳及送件。管理拒絕案例各自假設修訂已變、資源不符、跨範圍或缺權。
- createWorkspace、createProject 示範同母案、同身分的兩種切分。replay 沿用第一筆鍵。衝突案例以第一筆已建立為前提。
- otherClient 尚未授權，independent 已獨立授權。detail 的 writer、reviewer 與第二服務的 reviewer、auditor 只交集 reviewer。denied 假設單案明拒。
- rename、archive 假設管理員已開權，stale 重用舊修訂。送件拒絕案例假設用戶端仍持舊配給參照。錯誤碼命名的案例各自預設對應的拒絕條件。
- `env -u GOROOT go test -count=1 -v ./contracts -run SubprojectAC01` 核對 HTTP discover 樣本與兩份正式契約，另驗目標向量。這些合成資料不證明 Gateway 已開放或交易已落實。

### 子案配給來源

單案配給與批次各列可選填 `accessClient`，省略時選建立者。指定其他母案來源時須有有效獨立授權，僅可配置雙方核准需求的交集。每個來源使用自己的需求版本、當地身分及配給。套用須沿用預覽的來源，授權修訂變動後須重新預覽。

封存後僅允許以 PATCH 收緊既有授權，指定 `denied=true`，並將 `independent`、`rename`、`archive` 全設為 false。這會切斷該來源的歷史讀取，不改寫既有任務或收據。
