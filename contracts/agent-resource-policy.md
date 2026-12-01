# Corgi 平台 Agent 資源政策

本契約擴充 [Agent 資源 v1](agent-resources-v1.md)。政策固定資源的已發布版號，每個平台資源獨立保存政策 revision。Project 自有資源沿用原資源庫與委派。路由及 wire schema 見 [OpenAPI](openapi-v1.json)，下發與結果閘門見 [runtime v2](agent-resource-runtime-v2.md)。

## HTTP 介面

以下 `P` 為 `/v1/admin/agent-resources/{resource_id}/policy`，`E` 為 `/v1/admin/projects/{project_id}/effective-agent-resources`，`M` 為 `/v1/admin/projects/{project_id}/agent-resource-policy-migration`。

| 方法與路徑 | JSON 請求／參數 | 成功回應 |
| --- | --- | --- |
| `GET P` | | `200 AgentResourcePolicyRevision` |
| `GET P/draft` | | `200 AgentResourcePolicyDraft`，無草稿回 404 |
| `PUT P/draft` | `{base_revision,expected_draft_version,settings,reason}` | `200 AgentResourcePolicyDraft` |
| `POST P/draft/preflight` | `{expected_draft_version}` | `200 AgentResourcePolicyPreflight` |
| `GET P/draft/preflight/{preflight_id}/impacts` | `limit?`、`cursor?` | `200 AgentResourcePolicyImpactPage` |
| `POST P/draft/approve`、`POST P/draft/reject` | `{expected_draft_version,preflight_id,preflight_digest,reason}` | `200 AgentResourcePolicyReview` |
| `POST P/publish` | `{expected_draft_version,preflight_id,preflight_digest,idempotency_key}` | `200 AgentResourcePolicyRevision` |
| `GET P/revisions`、`GET P/revisions/{revision}` | 集合接受 `limit?`、`before_revision?` | `200 AgentResourcePolicyRevisionPage` 或單筆 revision |
| `POST P/emergency-disable` | `{scope,confirm:true,reason,idempotency_key}` | `202 AgentResourcePolicyDisable` |
| `GET P/emergency-disables/{disable_id}` | `limit?`、`cursor?` | `200 AgentResourcePolicyDisableProgress` |
| `GET E` | `kind?`、`q?`、`limit?`、`cursor?` | `200 EffectiveAgentResourcesPage` |
| `PUT E/{resource_id}/selection` | `{selection,expected_policy_revision,expected_selection_version,reason}` | `200 EffectiveAgentResource` |
| `POST M/preview` | `{expected_migration_version}` | `200 AgentResourcePolicyMigrationPreview` |
| `GET M/preview/{preview_id}` | `limit?`、`cursor?` | `200 AgentResourcePolicyMigrationPreview` |
| `POST M/activate` | `{preview_id,preview_digest,expected_migration_version,reason,idempotency_key}` | `200 AgentResourcePolicyMigrationActivation` |

JSON 沿用 v1 格式，拒絕未知、重複欄位及未宣告的 `null`。原因 `reason` 與操作鍵為 v1 `Identifier`，原因只接受代碼。時間為 UTC RFC 3339。清單 `limit` 預設 50，範圍 1–200。游標綁定原目標、篩選與授權，先依目前 grant 過濾再分頁，省略空的下一頁游標。歷史依 revision 遞減，`before_revision` 是排除邊界。Project 資源以 `(kind,resource_id)` 遞增，`q` 沿用 B1 的修剪、長度與比對規則搜尋可見名稱。

### 身分與投影

| 操作 | 所需授權 |
| --- | --- |
| 平台政策現況、歷史、封鎖進度 | 全域 `platform_admin` 或全域 `auditor`。 |
| 平台草稿、預檢、審查、發布與緊急封鎖 | 具名 `human` 和有效全域 `platform_admin` grant。所有政策發布均走 E2 雙人覆核。 |
| Project 生效清單與選擇 | 涵蓋整個該 Project 的 `project_admin` 或 `platform_admin` grant。 |
| Project 遷移預覽與讀取 | 涵蓋整個該 Project 的具名 `project_admin` 或 `platform_admin`。 |
| Project 遷移啟用 | 涵蓋整個該 Project、與預覽作者不同的具名 `platform_admin`。 |

具名操作按 E2 的身分 ID 比對，涵蓋同一人使用不同 session 的情形。只有 Workspace grant 時，仍可在既有 Workspace 預覽查看獲配目標。先驗身分，再驗可見範圍與資源，再檢查有目標讀權後的操作權。無效憑證回 `401 unauthenticated`，跨域、查無或不可見回 `404 not_found`，可見但角色／具名／覆核權不足回 `403 forbidden`。全域平台政策路徑排除 Project 自有資源。沒有作用範圍的無效角色可在資源查找前回 403。

新增的管理、歷史、稽核、預覽差異、取消進度與錯誤投影只含中繼資料。資源名稱與用途沿用固定版本的 `name` 與 `description`。已授權 B1 正文與附件端點維持原用途。Project 投影逐次授權，只帶路徑內該 Project 及其可見 Agent 的資料。裁切在搜尋、計數及游標之前執行，跨域引用的錯誤與查無相同。回應、稽核與日誌禁止帶正文、附件內容、資產下載 ID、憑證、工具參數、任務輸入及結果內容。活躍租約的下發與原使用者的結果讀取走各自的執行授權。

### 草稿、預檢及發布

- `revision` 為每個平台資源獨立遞增的非負整數。`GET P` 對尚無發布的資源回 `revision:0,previous_revision:0,settings:{baseline:{state:"blocked"},project_overrides:[],clear_emergency_disable_ids:[]}`。此初始值不進歷史。每次發布配置正整數版號，保存設定、前一版、草稿版、作者、覆核者、發布者、理由及時間。
- `draft_version` 為同一資源跨草稿遞增的正整數。建立草稿用 `expected_draft_version:0`，更新比對當前草稿版，兩者皆須比對目前政策 `base_revision`。`settings` 整份取代，更新使舊預檢與決定失效。草稿回 `resource_id,base_revision,draft_version,settings,reason,state,author,updated_at,etag,preflight?,review?`。狀態為 `draft`、`approved` 或 `rejected`，發布後關閉。被駁回須先更新草稿。
- 版本、草稿與 Project 選擇寫入的回應提供強 `ETag` 標頭及同值的 `etag` 欄位，包括引號。清單列的 `etag` 沿用單筆選擇的實體標記。實體或其投影有變即換標記。用戶端使用預期版號欄位做比較與交換，失配回 `409 version_conflict`。
- 預檢綁定 `base_revision`、`draft_version`、政策候選、受影響設定與 Project 選擇、固定資源版號、其他疊加政策、緊急代次與部署核准依賴。預檢重送且依賴相同時回原結果。依賴變更後重跑預檢遞增草稿版，配置新 `preflight_id` 與 `preflight_digest` 並清除舊覆核。digest 為伺服器保存的 64 位元小寫十六進位 SHA-256，呼叫端原樣帶回。只作觀察的心跳與席位數不影響預檢有效性。
- 預檢回 `impact`，計數欄位為 `added`、`removed`、`required`、`conflicts`、`stale_configurations`。以每個受影響的 `(project_id,workspace_id?,agent_id?,kind,field?)` 為一個明細對象，同一對象的不同類別可各計一次。明細依該 tuple 遞增。`blockers` 包含阻擋原因，非空即無法核准。例如固定版本已撤銷、現有適用配置引用衝突版本、要求的工具不在交集內、已知路由無法滿足硬性需求。暫時無空位或無健康節點在執行階段排隊。
- 覆核綁定當版草稿、基準及預檢 ID／摘要，記錄 `actor`、實際 grant 的 `scope`、`decision`、`reason`、`at`。作者及該份開啟草稿的全部編輯者均無法覆核。每版預檢僅可決定一次，同人同內容重送回原回執。發布者可為作者或審查者，發布交易重驗作者、作決定的 grant、發布權、預檢依賴、基準及固定資源可用性。依賴已變回 409，無有效核准回 `409 invalid_state`。
- 發布、遷移啟用及緊急封鎖的冪等鍵沿用 B1 的身分、操作及完整路徑綁定。相同鍵且解碼後相同本文先重驗當下授權，再回原狀態與收據。不同本文回 `409 idempotency_conflict`。成功回執與變更同一交易保存。時間、伺服器計數及生成 ID 取自首次接受。

## 規則與 Project 選擇

`settings` 固定包含 `baseline`、`project_overrides:[{project_id,rule}]` 與 `clear_emergency_disable_ids`。組合時使用一條完整 Project 例外，無例外才使用基準。例外最多 256 個互異 Project，`clear_emergency_disable_ids` 最多 64 個互異 ID。相同 Project 或列表成員重複均回 400。

| 規則 `state` | `inherit` | `on` | `off` |
| --- | --- | --- | --- |
| `blocked` | 拒絕直接、繼承及舊配置的生效引用，從 Project 搜尋與取用移除 | 隱藏 | 隱藏 |
| `optional` | 依 B2 原委派檢查，符合且實際引用才加入 | 在適用分配整案加入 | 排除，拒絕下層新增引用 |
| `default_on` | 在適用分配加入 | 在適用分配整案加入 | 排除，拒絕下層新增引用 |
| `required` | 將固定版加入最優先指令區段，強制載入 | 鎖定 | 鎖定 |

`blocked` 規則只有 `state`。其他規則必帶 `resource_revision`、`agent_ids`、`capabilities`，可帶 `order`（非負整數，預設 0）、`tool_allowlist`、`required_host_capabilities`、`required_steps`。發布政策時固定版須已發布、未封存且未撤銷，後續資源封存與撤銷沿 B1。新增 Project 或分配的引用仍檢查固定版可用性。每個選擇器最多 64 個互異識別碼，適用條件為 `(agent_ids 為空或包含 agent_id) AND (capabilities 為空或包含 capability)`。使用 Agent 配置的能力。範圍外跟 `blocked` 一樣處理，Project 選擇不參與範圍判定。

每個適用的開放規則都可縮限工具、要求宿主能力或指定必要步驟。選擇只影響內容是否載入。工具有效清單取任務原授權、Project 當前政策、所有適用 `tool_allowlist` 及父任務限制的交集。`tool_allowlist` 省略表示無此限制，`[]` 禁用全部工具。宿主能力及步驟取聯集，欄位省略視為空陣列。單條規則最多 64 個工具及 16 個具互異 `step_id` 的步驟，解析後最多 64 步。已載入資源的 B1 `required_tools` 仍須在最終交集內。只能縮限既有授權。

選擇以 `(project_id,resource_id)` 為鍵。初值為 `inherit`、`selection_version:0`，每次成功寫入遞增版本。Project 規則變為 `blocked` 或 `required` 時原選擇失效，已保存的選擇重設並遞增版本，稽核保留原值。重新開放延續計數，從 `inherit` 開始。選擇寫入在交易中比對目前 policy revision、selection version、遷移模式及鎖定條件。不可見回 404，當版可見但強制、封鎖或仍在遷移時回 409。已被整案停用的舊下層引用不生效，變更配置新加該引用時拒絕並回欄位。

受管清單回 `{project_id,mode,migration_version,resources,next_cursor?}`。可見列帶 `mode:"enforced"` 及 `resource_id,kind,name,purpose,state,resource_revision,policy_revision,policy_source,selection,selection_version,etag,agent_ids,capabilities,conditional,effective_state,reason_code,allowed_actions`。來源為 `baseline` 或 `project_override`。尚無可見適用分配的條件列省略，`agent_ids` 只投影該 Project 可見的 Agent。規則有任一選擇器時 `conditional:true`。未鎖定的 `optional`／`default_on` 列回 `allowed_actions:["inherit","on","off"]`，鎖定回空陣列。生效值依序判斷緊急封鎖（`blocked`）、Project 停用（`disabled`）、條件式規則或 `optional/inherit`（`conditional`）、其餘（`enabled`）。必用或已整案啟用的條件列仍在各適用任務生效。

`reason_code` 依序取 `resource_policy_emergency_disabled`、`required`、`project_on`、`project_off`、`default_on` 或 `delegated_optional`。最後兩碼適用 `inherit`。條件式篩選與生效理由各自保留。

`legacy` 清單列只取實際 B2 可見的版號，回 `eligible_revisions`、`reason_code:"legacy_delegation"` 及空的 `allowed_actions`，與受管列以 `mode` 區分。Project 自有資源透過既有 `/v1/admin/projects/{project_id}/agent-resources` 查詢。

## 遷移與向前相容

首次引入時，既有 Project 為 `legacy`（`migration_version:0`），既有平台資源標記為可沿用 B2 委派。不因某資源尚無政策而向其他 Project 開放。新平台資源以 `blocked` 開始，舊模式不繼承新資源。具備 v2 執行閘門的部署所建新 Project 使用 `enforced`（`migration_version:1`），自動繼承可適用政策基準。先靠影子解析比較，送件與派工仍用 legacy 結果。

遷移預覽對已授權的單一 Project，以同一時間點比較實際 B2 配置及已發布政策。包含 `preview_id,preview_digest,project_id,migration_version,author,author_scope,created_at,expires_at,eligible_node_count,changes,blockers,next_cursor?`。`changes` 依 `(resource_id,kind)` 排序，列出 `retained`、`added`、`removed`、`delegated_option` 或 `conflict`、原固定版本及適用的目標版。節點計數為預覽時能承接至少一個受影響分配的互異已核准節點。任一生效資源的不同固定版無法同時遷移到一個固定版，需先以現行配置發布調整或分段處理，再重跑預覽。已停用或未獲委派的項目不可由遷移自動擴權，只有經平台政策明確授權的規則得納入新範圍，差異須列出。

預覽保存 15 分鐘，作者與覆核者依 Project 授權可讀同一份預覽。`preview_digest` 綁定 Project、模式版、有效政策、配置、選擇、緊急狀態、部署能力依賴與差異，符合條件的節點計數為觀察值。首次 `activate` 由另一具名平台管理者覆核該預覽並在同一交易重驗摘要依賴、作者與批准權、期效和全部 blocker。交易中記錄雙方身分、grant 及原因，原子切至 `enforced`。舊任務保留原快照。同內容重送仍可取得已接受回執。過期回 `409 invalid_state`，依賴已變回 `409 version_conflict`，已受管的 Project 無反向切換入口。

啟用要求部署方已核准 v2 派工、工具、附件、結果及相容讀取閘門，各服務入口均具備該檢查。回退作者功能可停寫，執行端回退須先停止適用 Project 的派工與交付、排空或取消，保留已發布政策與緊急封鎖。無法理解受管快照的服務不得接收該範圍流量。

## 緊急封鎖

`scope` 為 `{kind:"all"}` 或 `{kind:"projects",project_ids:[…]}`，後者為 1–256 個互異且存在的 Project。`confirm:true` 與理由必填。封鎖針對資源在該範圍的所有政策 revision、固定資源版及既有 B2 使用。操作與派工、續租、工具簽發及消費、附件下載授權、完成及結果讀取使用同一交易序列化邊界，交易提交後封鎖即生效。以資源、Project、任務與受影響 lease 的反向索引留下停用代次及逐目標處置紀錄。

- 新送件停止使用，顯式引用拒絕。若生效或已凍結的適用規則屬 `required` 或提供硬性限制，同範圍任務先阻擋，保留封鎖當下的適用條件。一般發布不得藉移除規則或縮小適用條件自動解除此阻擋。
- 已入列受影響任務停止領件及重試。租約、後續工具許可及附件存取撤銷，結果參照與內容均停止交付，包含已接受 finish 的重送。已發布的終態作為歷史保留。外部動作和已離開平台的位元組須依既有回收協定處置。
- 取消採可靠、可重送事件，每個 `(disable_id,attempt_id,lease_version)` 一次邏輯請求。`cancel_requested` 代表 Gateway 已記錄取消命令，`cancel_confirmed` 只在節點回報原租約已確實回收後成立，斷線與到期仍維持 `cancel_requested`。封鎖進度依 `(project_id,task_id,attempt_id?)` 分頁，顯示 `claim_blocked`、`cancel_requested`、`cancel_confirmed` 或 `result_revoked`。
- 恢復須由具名雙人發布新政策，於 `settings.clear_emergency_disable_ids` 明列要解除的封鎖。預檢與發布檢查同資源及原封鎖範圍，且原被阻擋的強制或硬限制範圍須有可用的替代規則。強制內容仍由可用的 `required` 規則覆蓋。以封鎖時保存的每個適用條件驗證涵蓋，新的選擇器必須為空或涵蓋原集合，原選擇器為空時新欄也須為空。全域封鎖同時驗證原基準適用範圍及受影響的 Project 例外。每筆封鎖整範圍解除，重疊且未解除的封鎖仍生效。舊任務、租約及結果的撤銷紀錄繼續生效，由新送件使用新政策。

## 錯誤及稽核

沿用 v1 `{error:{code,message,field?}}` 及 B1 的大小診斷。預檢、遷移、執行預覽的 `blockers` 使用相同 `code` 及 JSON Pointer 欄位。指標只由已知欄位名稱及陣列索引組成。固定版衝突附授權可見的 `resource_revision`，`field` 指向衝突來源。跨域只回 `not_found` 及允許的欄位位置。

| HTTP 狀態 | `code` 及用途 |
| --- | --- |
| 400 | `invalid_request`，欄位、清單、游標或確認值無效 |
| 403／404 | `forbidden`、`policy_denied`、`not_found`，依身分、政策或可見性拒絕 |
| 409 | `version_conflict`、`invalid_state`、`idempotency_conflict`，依 v1 樂觀鎖及回執語意 |
| 409 | `resource_policy_selection_locked`，目前規則、緊急封鎖或遷移模式鎖定選擇 |
| 409 | `resource_reference_conflict`、`resource_policy_requirements_conflict`，版號或硬性要求無法並存 |
| 409 | `resource_policy_emergency_disabled`，新送件、重試或可見交付受封鎖 |
| 409 | `resource_policy_runtime_unavailable`，執行路徑缺少必要閘門，例如未核准開啟遷移 |
| 409 | `resource_archived`、`resource_revoked`、`resource_attachment_missing`，依 B1／B4 |
| 413 | `resource_content_too_large`，正文、附件或受管結果大小超出 |

稽核動作採 `agent_resource_policy.draft.update`、`agent_resource_policy.draft.approve`、`agent_resource_policy.draft.reject`、`agent_resource_policy.publish`、`agent_resource_policy.emergency_disable`、`agent_resource_policy.selection.put`、`agent_resource_policy.migration.preview`、`agent_resource_policy.migration.activate`。事件帶 v1 actor、實際 scope、目標 ID、適用版號、理由與結果。歷史授權、清理及保留沿用 v1。合成情境與預期回應見[共用 fixture](fixtures/agent-resource-policy/README.md)。
