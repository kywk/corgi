# Corgi Agent 資源 runtime manifest v2

本契約定義已受管 Project 的解析快照、領件、執行及交付。HTTP 路徑維持 v1。外部 Worker 透過 [Worker MCP](worker-mcp-v1.md#資源政策-manifest-v2) 在原工具協商。資源政策的管理與遷移見[政策契約](agent-resource-policy.md)。

## 解析與快照

1. 伺服器依 Project、Workspace、Agent、已授權能力、配置 revision、任務類型與父任務解析。預覽、配置及政策發布預檢、送件都共用解析器。送件於同一交易讀取目前政策、Project 選擇與分配後寫入快照。相同授權與配置由各入口得到相同有效內容。
2. 先判定範圍、緊急封鎖及選擇。拒絕生效的 blocked／範圍外引用。無權看資源時只回 `not_found` 與來源欄位。已授權的顯式引用若與政策固定版不同，回 `409 resource_reference_conflict`、該欄位的 JSON Pointer 及平台固定 `resource_revision`。政策文字與手寫指令的語意衝突只提供人工檢查提示，不影響伺服器閘門。
3. `instruction_layers` 固定依序包含 `platform_required` 及 `standard`，可各自為空。`platform_required` 只放 `required` 規則固定的資源，依規則 `order` 及 `resource_id` 排序。`standard` 維持 B2 合成順序，Project 政策自動加入的資源排在同類的 B2 平台資源之後、Project 自有資源之前。多筆自動加入依 `(order,resource_id)` 排序。依 `(resource_id,revision)` 去重，保留最先出現的項目。同名的不同 ID 可共存。
4. 合併硬限制，任何子任務先重算目標政策，再取父快照工具許可交集，累加父宿主能力、步驟與強制載入要求。父快照的固定內容須在子目標範圍內仍可用且相容，否則阻擋子任務。循父子引用一起檢查緊急封鎖。工具、固定版、步驟或原有 workflow 範圍檢查不相容時拒絕。正文、項目數、套件與附件沿用 B2／B4 位元組上限，超限阻擋整份配置。
5. 任務快照保存 `policy_format_version:2`、Project／Workspace／Agent 與能力、`migration_version`、`policy_snapshot_digest`、`decisions`、`resolution`、適用時的 `parent_policy_snapshot_digest`。每筆 decision 保存資源及政策版號、來源、狀態、選擇及版本、`included`、`hard_controls` 與理由碼，依資源 ID 排序。快照至少索引所有已載入、提供硬限制及繼承的資源。舊快照維持原有格式。

一般政策發布只改變新送件。佇列、普通重試、補件與已接受的冪等重送保留原快照。重試為新 attempt，沿用快照且重做載入與步驟證據。既有憑證授權、即時緊急封鎖、資源撤銷、宿主核准及結果存取檢查在各自操作重驗。

## 表示法與 digest

`resolution` 包含 `manifest_version`、`resolver_version:2`、`agent_revision`、`assignment_revision`、`resolved_text_size_bytes`、`attachments_size_bytes`、`instruction_layers`、`tool_allowlist`、`required_host_capabilities`、`required_steps` 及 `result_mode`。工具與能力 ID 依 ASCII 遞增。必要步驟先依父快照原順序，再依當層規則 `(order,resource_id)` 與規則內陣列順序。以 `(resource_id,policy_revision,step_id)` 去重，重複且定義不一致時阻擋。

每個區段為 `{layer,entries}`。項目沿用 B2 的 `kind,source,trust,ref?,manual_id?,name?,content_format,text_size_bytes,text_sha256,required_tools,package?`。受管平台項目另帶 `policy_revision` 與 `policy_source`。`platform_required` 的項目固定為 `required:true,trust:"platform",source:"platform_resource"`，可為 Harness 或 Skill。`standard` 的項目為 `required:false`，B2 委派規則已於解析時驗證。領件投影才嵌入正文及租約範圍的 `asset_id`。

執行摘要使用以下兩個帶網域前綴的 SHA-256。雜湊輸出皆為 64 個小寫十六進位字元。

- Canonical JSON 只用契約定義的 ASCII 中繼資料。物件的鍵以 ASCII 遞增，陣列保留規範順序。整數用無前導零的十進位 JSON number，布林值用 JSON literal。省略不適用欄位，使用標準 JSON 字串跳脫及 UTF-8，無額外空白或結尾換行。`required_tools` 依資源原陣列順序。
- 摘要投影中，每個項目保留上述執行欄位及資源／政策引用，移除 `name`、`text_body`，以 `package_sha256` 取代 `package` 物件。正文與套件摘要按 B2／B4 重算驗證，租約與下載資產 ID 不進摘要。
- `policy_snapshot_digest` 為 `corgi-agent-resource-policy-snapshot-v2\n` 加上快照的摘要投影之 SHA-256，雜湊時省略 digest 欄位本身。未提交候選時，Workspace 預覽與同一配置的新送件使用相同投影。
- 線上 v2 manifest 為 `resolution` 加上 `policy_snapshot_digest` 與 `manifest_sha256`。 `manifest_sha256` 為 `corgi-agent-resource-policy-manifest-v2\n` 加上線上 manifest 的摘要投影之 SHA-256，雜湊時省略 `manifest_sha256` 本身。每次同一快照的 v2 下發只允許租約信封及 `asset_id` 隨 attempt 變動。

現有 Workspace 預覽接受選用標頭 `X-Corgi-Agent-Resource-Policy: 2`。帶此標頭且受管 Project 預覽成功時，回 `policy_resolution` 作為快照的中繼資料投影。可沿用 v1 下發的任務同時回原 `resolution` 與 `requirements`，既有正文授權仍適用。v2 專用任務以 `policy_resolution` 為執行預覽。未帶標頭沿用 v1 回應形狀，v2 專用配置用既有 blocker `policy_denied` 表達。有 blocker 就不回成功的解析投影。`platform_options` 先依目前 Agent 範圍、Project 選擇、封鎖及固定版過濾。

任務的 `GET /v1/admin/tasks/{id}/agent-configuration` 支援同一標頭。有相應快照時，在 `snapshot`／`current` 的 `agent_resource_policy` 顯示中繼資料，在任務層顯示 `agent_resource_policy_deliveries`。`GET /v1/admin/tasks/{id}/diagnostics` 可用同一標頭取得 `config.policy_snapshot_digest` 及各 attempt 的 `agent_resource_policy_delivery`。

## 節點協商與強制載入

1. Gateway 在 `register` 及 `heartbeat` 成功回應保留 B3 的 `X-Corgi-Agent-Resources: 1`，支援 v2 時另回 `X-Corgi-Agent-Resource-Policy: 2`。升級節點只在確認支援後，使用原 `agent_resource_capabilities` 欄位宣告 `manifest_versions:[2]` 或 `[1,2]`、原文字／套件能力與 `runtime_capabilities`。宣告 v1 專用時仍為原 `[1]` 物件。省略、清除、完整更新及回傳已接受能力沿用 B3。
2. `runtime_capabilities` 使用 `layered_load`、`gateway_tools_only`、`egress_isolation`、`gateway_verified_finish`。部署控制面依已核發 node、Project／Workspace 與模型路由核准能力，保存其可撤銷的核准紀錄。節點自述、任務本文、租約持有者及 MCP 參數無法修改核准。每個必要能力須同時由同一適用部署核准與該節點目前宣告涵蓋，並通過原 B3／B4 的格式、容量、套件與範圍條件。
3. 有強制區段或任一適用的工具限制、宿主能力、必要步驟時使用 manifest v2。每個 v2 任務要求 `layered_load`，有工具限制時再要求 `gateway_tools_only`，有步驟時再要求 `gateway_verified_finish`。後者表示 runtime 可把候選結果交給 Gateway。只有載入要求時，已核准分層載入的外部 MCP 可接件。具外連限制的工作須有部署方驗證的實際隔離，外部宿主自行宣告能力無法取得租約。
4. 其餘工作可用 v1 節點，按 B3 選擇純舊指派或 v1 資源 manifest。無相容節點時任務維持排隊，符合原派工條件但 v2 能力不符的原因為 `resource_policy_host_not_ready`，`claim` 回 204，MCP 回 `empty`。派工前重驗能力、政策、資源與緊急封鎖。活躍 lease 失去必要核准或能力則取消並依原信封回收。
5. HTTP `assignment.agent_resources` 沿用原欄位承載版號對應的 manifest。MCP 將同一 manifest 下發給該工作階段。v2 對帳只向活躍且合格的租約回傳正文。`assignment.tools` 為有效工具交集，v2 不另外下發舊 `harness` 或 `domain_instructions`。既有 `background` 與舊 `skills` ID 留在原處，依低權限上下文處理。
6. runtime 檢查層序、摘要、解碼後正文及資產位元組，完整安裝 `platform_required` 為獨立且具來源的優先區段，其他內容放到下層。只按契約載入文字及部署已核准的 B4 資產。任務帶入的文字、附件與 `SKILL.md` 無法指定執行器、指令、工作流步驟、外連許可或憑證。
7. 完成載入後在既有 `POST /v1/nodes/{node_id}/attempts/{attempt_id}/agent-resources/loaded` 提交 B3 欄位，加上 `policy_snapshot_digest`。v2 必附且須與該 attempt 兩個摘要相符，v1 省略。收據加回相同摘要。沿用 B3 終局、租約及冪等行為。有效 v2 `loaded` 收據前，Gateway 阻擋工具、模型、成功完成與補件回報，回 `409 resource_policy_load_required`。載入失敗可送失敗／取消回收，活躍租約仍可下載必要附件。載入收據只證明宿主按協定回報。

## Gateway 工具與必要步驟

領域執行沿用[受管 Worker 工具流程](mcp.md#探索與呼叫)。每次簽發 `tool-grants` 和每次消費 `POST /v1/tool-grants/{id}/consume`，各自在目前租約、使用者授權、固定工具交集及即時撤權內重驗，包含回傳既有 grant 的重送。綁定範圍、工具 ID 及參數摘要，原子地單次消費，依部署綁定執行實際工具。由工具探索、任務本文與模型宣告取得的內容都無法增加權限。核准的 `gateway_tools_only` 宿主須封住會繞開此流程的工具出口。進行中的外部動作沿既有回收／對帳處理。

P0 唯一必要步驟合約為 `step_type:"redact_literals",contract_revision:1`。規則指定 `{step_id,step_type,contract_revision,profile_id,profile_revision}`。剖析後的步驟另固定 `resource_id,policy_revision,profile_sha256`。Profile 由部署者核准安裝，只能依 Project 授權取得其不可變版。政策只能引用 profile ID 與版號。不存在、不符摘要或核准撤銷時阻擋預檢或執行。P0 沿用部署綁定的信任邊界，由 Gateway 內建執行，無額外領域工具、外部回報 API 或自訂程式碼。

| 項目 | `redact_literals` v1 |
| --- | --- |
| 輸入與輸出 | 原始 UTF-8 `text/plain` 字串，允許空字串，禁止 NUL。輸入、每個中間結果及最終結果各最多 32,768 位元組。 |
| Profile | 1–64 個互異、各長 1–256 個 UTF-8 位元組的非 NUL 字串。摘要為 `corgi-agent-resource-redaction-profile-v1\n` 後接依 UTF-8 位元組遞增的各條目。每條為十進位位元組長度、ASCII TAB、原字串位元組、ASCII LF。 |
| 執行 | 從輸入左至右，於同一位置選最長精確位元組匹配，以 `[REDACTED]` 取代，接續處理未消耗的輸入，保留其他位元組。比對區分大小寫、保留 Unicode 原樣。 |
| 驗證 | Gateway 以同一固定 profile 重算轉換並逐位元組比對，確認實際最終輸出沒有任一適用 profile 列出的原字串。規則只涵蓋指定的精確字串。 |

### 交付與對帳

- `required_steps` 非空時 `result_mode:"gateway_verified"`，其他 v2 任務為 `host_reference`。節點維持既有 `/finish` 路徑。對 `gateway_verified`，`succeeded` 必附 `output` 字串及既有租約欄位，若以 `result_ref` 取代則回 `409 resource_policy_result_mismatch`。Worker 證據為未知欄位，回 400。`waiting_input`、`failed`、`cancelled` 不得帶可交付結果。`host_reference` 與 v1 沿用宿主的結果 callback 和 `result_ref`。
- Gateway 在已驗證的活躍 task、attempt、lease 內執行步驟鏈，結果先存在不可公開的伺服器持有儲存。每步保存證據 `{task_id,attempt_id,lease_version,policy_snapshot_digest,resource_id,policy_revision,step_id,step_type,contract_revision,profile_id,profile_revision,profile_sha256,input_sha256,output_sha256,verified_at}`。摘要計算解碼後實際 UTF-8 位元組。後步輸入須等於前步驗證輸出。證據不可跨任務、attempt、租約、摘要或步驟版重用。
- 驗證全部步驟、授權及封鎖後，原子提交證據、不可變的最終位元組、Gateway 生成的 `result_ref`、完成狀態與成功回執。第一次提交失敗未發布任何可讀結果。以相同 lease 和解碼後的成功請求重送，重驗授權及緊急封鎖後回原結果，禁止重複寫入、交付或計費。相同已接受的 v2 租約改內容回 `409 idempotency_conflict`。步驟失敗回 `409 resource_policy_step_failed`，缺證據、綁定或輸出被換掉回 `409 resource_policy_result_mismatch`，租約已取消／過期／換版回 `409 stale_lease`。
- `GET /v1/tasks/{id}/result` 由原使用者以 v1 消費端憑證讀取已交付的 Gateway 驗證結果，回 `200 {result_ref,output,output_sha256}` 及 `Cache-Control: no-store`。先驗目前 Project／Workspace／原使用者與結果狀態，再重驗緊急撤銷及實際儲存位元組的摘要。查無、越界或尚未發布回 404。已授權且已封鎖回 `409 resource_policy_emergency_disabled`。HTTP、A2A、工作流及其他結果入口只在同一檢查後暴露參照。舊 callback 的讀取也須核對 Gateway 當下是否向該使用者釋出該結果參照。

## 入口與強制檢查位置

| 邊界 | 既有實作入口 | P0 檢查位置 |
| --- | --- | --- |
| HTTP／A2A 新送件及補件 | [tasks.go](../internal/gateway/tasks.go)、[a2a_tasks.go](../internal/gateway/a2a_tasks.go) | `enqueueTask` 儲存共用快照。`resumeTask`、`resumeA2ATask` 沿原快照重驗撤銷。MCP 或內嵌宿主若提供送件工具，走同一任務操作。 |
| 管理預覽與配置發布 | [agent_resources_preview.go](../internal/gateway/agent_resources_preview.go)、[workspace_agents.go](../internal/gateway/workspace_agents.go)、[release_preflight.go](../internal/gateway/release_preflight.go) | 解析前先限域，候選及儲存時驗證固定版、委派、大小與硬限制。 |
| Workflow 開始、子派工、宿主回報 | [workflows.go](../internal/gateway/workflows.go)、[workflow_lifecycle.go](../internal/gateway/workflow_lifecycle.go) | `startWorkflowRun` 與 `insertWorkflowStep` 在保存前重算並套用父硬限制。摘要參照只從已通過交付閘門的結果傳入下一步。`reportWorkflowEffect` 僅對帳既有副作用。 |
| 評估試跑 | [evaluation_plan.go](../internal/gateway/evaluation_plan.go)、[evaluation_worker.go](../internal/gateway/evaluation_worker.go)、[evaluation_results.go](../internal/gateway/evaluation_results.go) | quote／submit 時解析兩個配置，執行與顯示前重驗封鎖。內建 runner 須能施加同等載入、工具及交付閘門，否則回 `resource_policy_runtime_unavailable`。替身工具回覆無法提供必要步驟證據。 |
| 領件、重送、報到、續租 | [nodes.go](../internal/gateway/nodes.go)、[bridge.go](../cmd/worker-mcp/bridge.go) | `claimTask`、`assign`、`registerNode`、`heartbeatNode` 及 MCP 對帳在每次下發／續租前檢查快照、宿主核准與封鎖。共用席位租約不授權任務。 |
| 工具、模型與附件 | [tools.go](../internal/gateway/tools.go)、[agent_resource_attachments.go](../internal/gateway/agent_resource_attachments.go)、[agent-nodes-v1.md](agent-nodes-v1.md) | 工具簽發與消費各自檢查。模型代理、直連預留及開始檢查載入與當前租約，結算只做對帳。附件下載與 MCP 轉接器核對版號、資產與租約。 |
| 結果、重送及取消 | [nodes.go](../internal/gateway/nodes.go)、[finish.go](../cmd/worker-mcp/finish.go)、[runtime 結果 callback](../runtime/README.md) | `finishAttempt` 與消費讀取共用交付閘門。封鎖與上述授權、finish 及讀取序列化。取消確認須匹配原 attempt 與 lease。 |

診斷的 `agent_resource_policy_deliveries` 可顯示 `attempt_id,node_id,lease_version,dispatched_at,loaded_event?,step_evidence`。任務診斷、錯誤、操作日誌與稽核只含經授權的版本、摘要、中繼資料及原因碼。取消信封沿用舊精簡形狀。緊急封鎖的回收及結果撤銷見[政策契約](agent-resource-policy.md#緊急封鎖)。
