# B0 營運工作台逐入口盤點

[T00](tasks.md) · [UX-00](spec.md) · [介面與提案 I1–I5](interfaces.md) · [AC00](acceptance.md) · [原始矩陣](../project-workbench/integration.md)

本表保留 `6b1fedf` 的入口編號以追溯 AC00，金鑰與工作流路徑已依[現行契約](../../../contracts/http-v1.md)更新。資料庫以 [Flyway](../../../db/README.md) 為準。營運台與角色測資回歸見[整合紀錄](../project-availability/tasks.md#wave-4-回歸與整合)。

- 已提交增量包含 `cad6d7e` 登入響應式畫面，以及 `6b1fedf` 的登入、導覽、概況服務、治理差異與還原、Provider、Project、Rudy 側欄及相關測試。先回歸 01、02、03、10、20、30、40，再決定改動。該版的 Gateway 變更為瀏覽器測試腳本，不能據此推定新增交易能力。
- 正式入口由 [routes.ts](../../../ui/admin/src/routes.ts)、[workbench-console.tsx](../../../ui/admin/src/workbench/workbench-console.tsx) 與 [workbench-access.ts](../../../ui/admin/src/workbench/workbench-access.ts) 投影。下表 client 相對於 `ui/admin/src/`，A 為 `api.ts`，B 為 `workbench-api.ts`，E 為 `enterprise/scoped-client.ts`。handler 位於 [internal/gateway](../../../internal/gateway/)，資料表省略 `gateway_`。測試簡名 X 代表同目錄 `X_postgres_test.go`，其他檔名寫全。
- API 省略 `/v1/admin`，W＝`/workspaces/{workspace_id}`，P＝`W/projects/{project_id}`，D＝`/providers/{provider_id}`，L＝`P/publication`。平台表示未選團隊，須分清全域動作與依指派過濾的彙總。#projects/p 的 p 取自路徑，另帶 workspace_id，其他範圍化網址帶 workspace_id、project_id。所有物件用完整範圍與 ID，比對模型再帶 provider_id。
- 角色依 [workbenchRoleActions](../../../internal/gateway/workbench_authorization.go) 簡記。S＝superadmin，I＝ai manager，WA＝workspace admin，M＝workspace manager，BM＝business manager，U＝audit。表列預設角色，S 具表內所有管理動作，仍受範圍、具名、指定核准人與領域條件限制。依 [validAssignment](../../../internal/gateway/admin_authorization.go)，角色只能指派至全域或 W，S 限全域，WA 與 M 限 W，U 可另授 audit.export、key.leak.report。P 可個別撤銷動作。直接與群組指派及撤權以當次 Gateway 決策為準。session 指有有效指派的管理身分。
- 共通重播規則：401 清除失效會話，缺動作 403，超出指派通常 404，清單只計可見資料。409 先分辨版本、狀態與重送衝突。GET 可依原條件重查，未列冪等保證的寫入逾時先查現況，無法辨識結果就停止。提案均不得顯示可執行。

## UX-01　身分、導覽與治理

| 列／頁面 | 使用者動作與範圍 | 路由與 client | handler、儲存與權限 | 版本、重送與錯誤 | 測試與待驗情境 | 已有、缺口與主責 |
| --- | --- | --- | --- | --- | --- | --- |
| 01 登入／登出 | 六角色登入後返回原頁 | admin-login.tsx、A，POST /session/ldap，POST、GET、DELETE /session | loginLDAP、finishLDAP、login、session、logout → sessions、role_assignments | 同源 JSON 登入，前台保留可識別的站內路由 | enterprise_ldap_test.go、single-track.test.tsx，未知頁、撤權返回 | 已有企業與緊急入口。T02 核對部署、合法落地與登出清除 |
| 02 #scope、#access | 六角色切換 W/P、查自身動作，S 管指派 | A.session、B，GET /effective-permissions、/role-assignments | getEffectivePermission 查 session 的 action × scope，listRoleAssignments 需 roles.assign → role_assignments、admin_grant_revocations | 指派 revision，換域重算，不沿用舊回應 | workbench_authorization_test.go、scope_revocation，兩分頁撤權 | 現有概況加四組、搜尋。T02 補六組、收藏、離頁防護，T03 共用狀態及焦點 |
| 03 #governance-settings | 全域讀 settings.read，S 寫 governance.settings.write | A.governanceSettings、saveGovernanceSettings，GET、PUT /governance-settings | getGovernanceSettings、putGovernanceSettings → governance_settings 單列，W 指派不能讀全域 | 正整數及重疊期關係檢核，直接 UPDATE，無版本比對。UI 用 PUT 回應替換 | key_metadata、key_handover，雙頁覆寫、上限、取消後重讀 | 已有差異與還原。T03/T04 補確認與 GET 讀回，整合者依 T04 需求協調版本契約，現況不能偵測並發覆寫 |

## UX-02　總覽與各來源

| 列／頁面 | 使用者動作與範圍 | 路由與 client | handler、儲存與權限 | 版本、重送與錯誤 | 測試與待驗情境 | 已有、缺口與主責 |
| --- | --- | --- | --- | --- | --- | --- |
| 10 #overview | WA、BM 按可見範圍及期間看趨勢 | E.overview GET /statistics，enterprise/overview-services.tsx 另讀 20、44 | getAdminStatistics → tasks、model_ledger 等，statistics.read，服務分別驗權 | observed_at、UTC 半開區間。服務讀取已設 15 秒，錯誤不可當零 | admin_statistics，時區、來源缺權及過期 | 有趨勢及服務卡。T06 補前景刷新、偏好、最後成功時間及異常導覽 |
| 11 #tasks、#tasks/id | WA、BM 回查失敗工作與證據 | A.tasks、E.diagnostics，GET /tasks、/tasks/{id}/diagnostics | listTasks 一般 settings.read，view=statistics 用 statistics.read。getTaskDiagnostics 需 settings.read → tasks、attempts、audit | cursor 跟原篩選，歷史失敗保留 | admin_statistics、enterprise_diagnostics，換 P 查原 ID | T05/T06 保留來源條件，T11 引用證據。頁面可見不保證診斷可讀 |
| 12 #costs、#projects/p/costs | WA、BM 讀費用及預算警示 | E.costs GET /costs | listCosts → model_ledger、task_charges、cost_budgets，cost.read | 依幣別、期間、計價版本分列，未知費用不可歸零 | enterprise_costs，跨月及多幣別 | T05/T06 補告警解除及回查，寫入見 43 |
| 13 #nodes | S 管平台，WA、BM 查 P 容量 | A.nodes、nodes.tsx，GET /nodes、/nodes/availability | listNodes 需 platform.policy.write，listOperationsNodes 需 settings.read → nodes、node_projects、node_sessions | 容量缺 P 拒絕，連線過期重讀 | nodes_pools、nodes_projects，僅 W 查容量 | T02/T06 對齊頁面允許的 agent.write 與實際讀權，節點接單獨立顯示 |
| 14 #release-inbox | WA、M 看可處理的審查 | E.releaseInbox GET /release-inbox | getReleaseInbox → release_drafts、release_reviews，release.publish，平台項另驗 platform.policy.write | 快照讀取，已決後重查 | release_inbox，撤回及越域計數 | T05/T06 依可處理狀態投影，不能直接採頁面較寬的守衛 |
| 15 #api-keys | 依 Workspace 載入後按 P 篩選 | GET /workspaces/{workspace_id}/api-keys | listKeys，key.issue 或 settings.read 遮罩清單 | 到期依狀態及治理天數重算，輪替後按新 ID | key_rotation、key_metadata，同名 P 隔離 | T05/T06 只投影提示，不枚舉全平台 P 或回傳秘密 |
| 16 #overview 待辦 | 六角色按來源權限分別納入 11–15、20 | I1 提案 GET /operations/inbox，無 client | 無 handler 或統一快照，沿用各來源讀權 | 缺 as_of、綁範圍游標、事件版本去重 | T01/T05 補同鍵跨頁、單源故障、撤權重用游標 | T05 先驗權再計數及排序，T06 區分無權、未知與空清單 |

## UX-03　供應商與模型

| 列／頁面 | 使用者動作與範圍 | 路由與 client | handler、儲存與權限 | 版本、重送與錯誤 | 測試與待驗情境 | 已有、缺口與主責 |
| --- | --- | --- | --- | --- | --- | --- |
| 20 #providers、#providers/id/edit | I、S 讀全域服務，S 建立或修改 | B.providerAPI GET /providers、PUT D | listWorkbenchProviders、putWorkbenchProvider → providers，provider.read／provider.settings.write | expected_version，首次寫入即持久化，衝突重讀清單 | workbench_provider，兩人改端點 | 已有表單，手填 Provider ID。T08 四步接入、續查與憑證失效提示 |
| 21 #providers/id 主動同步 | S 同步 OpenAI 相容或 inbound MCP | B.sync POST D/sync | syncWorkbenchProvider → providers、provider_models，provider.settings.write | 停用回 403 policy_denied，outbound 回 409 invalid_state。sync_sequence 防舊結果，查最後成功時間 | workbench_provider，過期同步及失敗保留 | T07/T08 區分同步、可選與實際推論，禁止背景啟用 |
| 22 #providers/id 出站 | S 核發憑證，外部 Manager 連入 | B、providers.tsx POST D/credentials，服務 POST /v1/model-providers/{provider_id}/sessions | issueProviderCredential 需 provider.settings.write，openProviderSession 驗服務憑證 → provider_credentials、model_provider_sessions、provider_models | 無 endpoint，憑證只顯示一次。依 session_epoch、manager_revision 查回，不能重送核發取秘密 | workbench_provider_outbound，斷線、撤銷、舊清冊 | 已有連線狀態，T07/T08 補途中離開後續查與清冊確認 |
| 23 #providers/id 模型 | I、S 讀，S 逐筆全域啟停 | B.models、setModel，GET D/models、PUT D/models/{model_id} | listWorkbenchProviderModels、putWorkbenchProviderModel → provider_models，provider.read／provider.settings.write | 有模型 version，UI 只送 enabled，無 expected_version。Provider 版本不能保護此寫入 | workbench_provider，兩來源同名、隱蔽依賴、部分衝突 | 實作在 providers.tsx，T08 所列 models.tsx 不存在。I2 model-changes/preview、apply 均缺，T07 補逐項比對、收據及稽核，T08 多選及失敗重試 |
| 24 #providers、#projects/p | I、S 授權 W，WA、M 查可選模型 | B GET W/provider-grants、PUT W/provider-grants/{provider_id}、GET W/models | listWorkbenchProviderGrants、putWorkbenchProviderGrant 需 provider.grant.write，listWorkbenchEligibleModels 需 agent.write → provider_grants、provider_models | 授權送 enabled，撤權後重查，W 讀權與 P 的有效動作須分別查核 | workbench_provider、workbench_dispatch_scope，另一 W 不可選 | workbench-publication.tsx 已列可選。T07/T08 區分全域及 W 開關，T10 銜接選擇 |
| 25 #rudy、#rudy/work | S 首次 OpenAI 接入 | rudy-gateway-api.ts GET、PUT /rudy/gateway，POST 下層 discover、verifications、activate，GET verifications/{work_id} | getRudyGateway、putRudyGateway、discoverRudyGateway、verifyRudyGateway、getRudyVerification、activateRudyGateway → rudy_gateway_draft、rudy_gateway_verifications、providers，provider.settings.write | 草稿 expected_version、實測 connection_version、Idempotency-Key 及配額，啟用需具名、confirmed、work_id | rudy_gateway，換端點、未知用量查回 | 已有專用草稿。T08 明示費用、實測與啟用界線，普通來源無此草稿 |

## UX-04　專案建立與續作

| 列／頁面 | 使用者動作與範圍 | 路由與 client | handler、儲存與權限 | 版本、重送與錯誤 | 測試與待驗情境 | 已有、缺口與主責 |
| --- | --- | --- | --- | --- | --- | --- |
| 29 #projects 建 W | S 直接建立團隊 | A.createWorkspace POST /workspaces | createWorkspace → workspaces，平台 workspace.write | 手填 ID，回應遺失先查 GET W（getWorkspace，settings.read） | scopes，同名不同 ID | T10 區分建團隊與建專案，Rudy 入口見 42 |
| 30 #projects → #projects/p | WA 在 W 建 P 並查回 | A.createProject、project，POST W/projects、GET P | createProject 需 W 的 project.write，getProject 需 P 的 settings.read → projects | 建立送 name，選填 slug、limits、policy。以回傳 ID 查詢，名稱不能證明歸屬 | scopes，同 W 重複 Slug、另一 W 同名 | 資料庫產生正式 ID，管理台和 Rudy 使用回傳的 ID 續作 |
| 31 #projects/p/policy | WA 更新 P 限制 | A.savePolicy PUT P/policy | updatePolicy → projects、policy_versions，project.write，調整上界另核 platform.policy.write | expected_version 對 policy_version，409 重讀比較 | scopes、scope_revocation，過期與超限 | T10 分開說明零、未設及額度，費用另見 43 |
| 32 #projects/p 計畫 | WA 保存範本，各角色按來源權限接手 | I3 提案 GET、PUT P/setup | 尚無 handler、儲存或 client。擬 project.write 及逐來源讀權 | 缺 expected_revision，計畫失敗保留已建 P | T01/T09 補建立後中斷、部分可見、版本失效 | T09 進度契約，T10 五範本、缺項交接，依 24、31、33、50–52 重算 |
| 33 #projects/p/rehearsal、發布評估 | WA、M 在隔離 P 選合法測試 | workbench-rehearsal-api.ts GET P/rehearsals/targets、POST/GET P/rehearsals/runs，B.evaluation POST L/agents/{agent_id}/evaluation/quotes、runs | listWorkbenchRehearsalTargets、createWorkbenchRehearsal、listWorkbenchRehearsals、quoteEvaluation、submitEvaluation → rehearsal_runs、evaluation_runs，evaluation.run 及 evaluationScope 白名單 | 演練綁 publication_revision、idempotency_key。未發布不得自動補發布 | workbench_rehearsal、workbench_publications，非隔離 P、舊版本 | T10/T14 分列選路、評估收據、發布及可送件，不能由演練推論已實測 |

## UX-05　Rudy 診斷與確認

| 列／頁面 | 使用者動作與範圍 | 路由與 client | handler、儲存與權限 | 版本、重送與錯誤 | 測試與待驗情境 | 已有、缺口與主責 |
| --- | --- | --- | --- | --- | --- | --- |
| 40 各頁側欄 | S、I、WA、M、BM 按範圍對話 | rudy-chat-api.ts GET /rudy/chat、POST /rudy/chat/turns、GET /rudy/chat/turns/{work_id}，rudy-history-api.ts GET、POST W/rudy/conversations | getRudyChatState、postRudyChatTurn、getRudyChatTurn、listRudyConversations、createRudyConversation → rudy_chat_turns、rudy_conversations，rudy.model.diagnose，發問及歷史需具名、限本人 | Idempotency-Key、work_id，讀回再驗引用權 | rudy_chat、rudy_history，切 W、撤權、遲到回應 | 已有 rudy-context.tsx 側欄，T11 補跨頁證據、離線指引及隔離 |
| 41 模型診斷 | 同 40，W 或指定 P | rudy-model-diagnosis.tsx GET W/rudy/model-diagnosis，任務見 11 | getRudyModelDiagnosis → providers、provider_grants、tasks，rudy.model.diagnose，任務另驗 settings.read | 唯讀，按原範圍及證據時間重取 | rudy_model_diagnosis，同名模型、任務越域 | T11 限已註冊且可達目標，模型文字不授權 |
| 42 #rudy 建 W | 具名 S 在平台預檢、確認 | rudy-workspace.tsx POST /rudy/workspaces/preflights，GET 下層 {preflight_id}、POST {preflight_id}/apply | preflightRudyWorkspace、getRudyWorkspacePreflight、applyRudyWorkspace → rudy_workspace_preflights、workspaces，workspace.write | confirmed、期限、可用性及配額。首建 201，已套用重送 200 | rudy_apply，過期、換人及同 ID 重送 | 已有專用確認，T12/T13 保留原入口及前置檢查，不移入新預覽 |
| 43 #costs、#projects/p/costs | WA 調整 P × 幣別 | enterprise/costs.tsx PUT P/cost-budgets/{currency}，讀見 12 | putCostBudgetWithEvents → putCostBudget → cost_budgets，寫 budget.write，讀 cost.read | 依 W/P/currency 直接 upsert，無版本。UTC 日/月、shadow/hard、warning/limit micros 需分開比較 | enterprise_costs、key_cost_alerts，雙頁改同幣別、撤權 | T12 所有寫入者共用原子版本，T13 完成前側欄只導覽 |
| 44 #rudy 客服排序 | 平台 S 檢視、具名實測及調序 | rudy-chat-api.ts GET、PUT /rudy/chat/settings，POST 下層 verifications | getRudyChatSettings、verifyRudyChatModel、saveRudyChatSettings → rudy_chat_settings、rudy_chat_model_checks，provider.settings.write | expected_version、confirmed、實測證據，舊版 409，排序保留資料政策 | rudy_chat，失效實測、過期排序 | 已有設定頁。T12/T13 共用驗證、補差異及確認收據 |
| 45 側欄確認 | 只允許 30、43、44 的具型別動作 | I4 提案 POST /rudy/actions/previews、POST 下層 {id}/apply、GET {id} | 無共用 handler、client 或收據。沿用各列讀寫權及覆核 | 缺 actor、範圍、摘要、期限、版本與 request_id 同交易稽核 | T12 補同鍵異內容、並發、回應遺失再查 | T12 契約及交易，T13 預覽，T11 掛載。Key、憑證、審批與發布僅合法導覽 |

## UX-06　Agent、Group 與資源

| 列／頁面 | 使用者動作與範圍 | 路由與 client | handler、儲存與權限 | 版本、重送與錯誤 | 測試與待驗情境 | 已有、缺口與主責 |
| --- | --- | --- | --- | --- | --- | --- |
| 50 #company-agents、#projects/p/agents | S 管公司與分配，WA、M 查及客製 P | A.companyAgents、workspaceAgents、assignCompanyAgent、customizeCompanyAgent，GET /company-agents、GET P/agents、PUT/PATCH P/agents/{agent_id} | listCompanyAgentCatalog、putWorkspaceAgent 需 platform.policy.write，listWorkspaceAgents、customizeWorkspaceAgent 需 agent.write → company_agents、project_agents | 公司與分配 revision 分開，受直寫限制及授權委派約束。releaseCandidateGrant 拒絕改綁不同公司模型 | company_agents_test.go、company_tasks，無委派及不同模型 | 已有分配選單。T02 對齊公司目錄讀權，T14 顯示單一模型與版本，不能任意覆寫 |
| 51 #agent-resources、#projects/p/agent-resources | 平台或 P 查 Harness、Skill，S、WA、M 維護 | agent-resources-api.ts GET/POST /agent-resources 或 P/agent-resources，B.publicationAPI POST L/effective-resources | listAgentResources 經 session 及範圍，createAgentResource 需 harness.write 或 skill.write，getWorkbenchEffectiveResources 需 release.publish → agent_resources、agent_resource_versions、release_revisions | 固定來源、資源 ID 及 revision，依直呼或 Group 解析 | agent_resources、agent_resource_resolution，跨 P 引用及撤銷 | T14 以選取取代手填 ID、版本，分列草稿與有效結果 |
| 52 #projects/p 發布區 | WA、M 編輯直呼與 Group 成員、策略，具名預檢覆核發布 | B.publicationAPI、workbench-publication-editor.tsx，GET L，POST L/drafts、PATCH L/drafts/{draft_id}、POST 下層 preflight、approve、publish | getWorkbenchPublication 讀 settings.read 或 release.publish。createReleaseDraft、updateReleaseDraft、preflightReleaseDraft、approveReleaseDraft、publishReleaseDraft 走 release.publish → release_drafts、release_reviews、release_revisions | expected_draft_version、base_revision、依賴及審核，衝突重讀草稿與發布版本 | workbench_publications、workbench_dispatch_routes，重複成員、換序與舊草稿 | 已有 ordered、round_robin，成員仍為多行 ID。group.write 未單獨保護此路由。T14 共用草稿、拖放與鍵盤等效操作，T03 排序元件 |

## UX-07　固定兩步與通用流程

| 列／頁面 | 使用者動作與範圍 | 路由與 client | handler、儲存與權限 | 版本、重送與錯誤 | 測試與待驗情境 | 已有、缺口與主責 |
| --- | --- | --- | --- | --- | --- | --- |
| 60 #workflows、#workflows/id | WA、BM 按範圍與 task_id 追查 | E.workflows.list、detail GET /workflow-runs、/workflow-runs/{run_id} | listAdminWorkflowRuns、getAdminWorkflowRun → workflow_runs、workflow_steps、tasks，settings.read | cursor、workflow_version、核准狀態及期限 | workflows、workbench_operations，越域 run_id | 已有唯讀清單及詳情。T15 串回工作與收據，僅 workflow.approve 不足以讀清單 |
| 61 #workflows/id 核准 | 指定具名 S 或 WA，禁止本人核准自己的請求 | POST /workflow-runs/{run_id}/approval，enterprise/workflows.tsx 僅展示狀態，E 無寫入 | approveWorkflowRun → workflow_runs，workflow.approve 且符合 run 範圍及 approver_id | workflow_version、approval_version 須相符，已核准同版重送 200，錯版 409，另驗期限 | workflows，非指定者、逾時、重送 | T15 補核准、拒絕及結果讀回，不能以按鈕可見推定授權 |
| 62 [試點宿主](../../../examples/workflow-pilot/README.md) | P 消費端身分啟動、查詢、派工及回報 | /v1/projects/{project}/workflow-runs POST、GET 下層 {run_id}、POST 下層 {run_id}/steps/{step}/dispatch、{run_id}/reports | startWorkflowRun、getWorkflowRun、dispatchWorkflowStep、reportWorkflowEffect → workflow_runs、workflow_steps、workflow_reports、tasks，consumer 與原使用者 | 啟動與派工 idempotency_key，回報 event_id，比對內容摘要 | workflows，重啟對帳、同鍵異內容 | T15 保持宿主互通，管理台不代宿主派工 |
| 63 流程設計 | P 草稿、試跑、發布、按版本執行 | I5 提案 P/workflow-definitions，無前端 route 或通用宿主 client | 無通用 handler、定義版本表及核准契約，角色動作待定 | 缺圖驗證、不可變快照、逐步重驗、取消與未知結果對帳 | T16/T17 補循環、撤權、重送及取消 | T16 先定義契約與宿主驗收，T17 再接畫布及清單，不能送至 62 |

## UX-00／01　其餘導覽與受限入口

以下沿用領域頁面，T02 負責外框守衛，T11/T13 僅提供合法導覽，T18 回歸拒絕案例。

| 列／頁面 | 使用者動作與範圍 | 路由與 client | handler、儲存與權限 | 版本、重送與錯誤 | 測試與待驗情境 | 已有、缺口與主責 |
| --- | --- | --- | --- | --- | --- | --- |
| 70 #key-requests、#key-requests/id | WA 查申請及審核 | key-requests-api.ts GET /workspaces/{workspace_id}/key-requests、POST /workspaces/{workspace_id}/key-requests/{request_id}/approve | listKeyRequests 需 key.issue 或 key.approve，approveKeyRequest 需 key.approve → key_requests | 依 request_id 重查狀態及期限 | key_requests，異 P、過期 | T02 保留範圍與申請 ID |
| 71 #key-reviews | WA、U 查複核 | key-review-api.ts GET /key-reviews | listKeyReviews → key_reviews、keys，key.review 或 audit.read | 依複核週期及 Key 狀態重查 | key_review，唯讀稽核 | T02 分開讀取與處置 |
| 72 #key-leak-report | S 或另授權者從平台通報 | A.reportKeyLeak POST /security/leaked-tokens | reportKeyLeak → keys，按實際 P 驗 key.leak.report | 可能撤銷，未知先查狀態，不保留輸入 | key_leaks，無權及重複通報 | T13 不把秘密帶入側欄 |
| 73 #event-subscriptions、#event-subscriptions/id/deliveries | S 管訂閱與投遞 | A.saveEventSubscription、eventDeliveries，PUT /event-subscriptions/{id}、GET 下層 deliveries | putEventSubscription、listEventDeliveries → event_subscriptions、event_deliveries，event.subscription.write | 修改檢查新舊範圍，投遞失敗不自動重送 | events_test.go，跨範圍修改 | T02 保留平台入口限制 |
| 74 #audit、#audit/id/export | U 查事件，S 或額外授權者匯出 | E.audit GET /audit/events、B.auditExportAPI POST /audit/exports、GET 下層 {checkpoint_id} | listEnterpriseAudit 需 audit.read，createAuditExport、getAuditExport 另需 audit.export → audit、audit_checkpoints | 依 checkpoint 及 cursor 續讀 | enterprise_diagnostics、workbench_operations，僅讀者拒絕匯出 | T02 分開查詢與匯出守衛 |
| 75 #tasks/id/agent-configuration | WA、BM 比對當次與現況 | E.taskAgentConfiguration GET /tasks/{id}/agent-configuration | getTaskAgentConfiguration → tasks、attempts、project_agents，settings.read | 當次版本與目前版本分列 | task_agent_configuration_test.go，跨 P 比對 | T11 只引用授權快照 |
| 76 #audit/id/revision | U 回查公司或 P 的歷史版本 | E.governance.version GET /company-agents/{agent_id}/revisions/{revision} 或 P/agents/{agent_id}/revisions/{revision} | getReleaseRevision → release_revisions，公司需 audit.read，P 亦接受 release.publish | 依 revision 查，連結公司版本另走 agent-revisions | workbench_operations，改用另一 P 的版本 | T02 核對深連結與讀權 |
| 77 #company-agents/id/evaluation | S 查公司 Agent 可試跑目標 | enterprise/evaluation-api.ts GET /company-agents/{agent_id}/evaluation | evaluationOptions → company_agents、projects、workspaces，platform.policy.write，逐 P 驗 evaluation.run | 選定 P 與發布版後走 33 | evaluation、single-track.test.tsx，無可用版本 | T14 區分公司入口與專案評估，#projects/p/evaluation 在 projects.tsx 回到專案首頁 |

## AC00 重播交接

1. T01 以列號串接兩個同名 W（W1/P1、W1/P2、W2/P1，兩個 P1 同名同 ID）、六角色及雙來源。沿用 [RBAC](../../../contracts/fixtures/project-workbench/rbac/workbench.json)、[範圍](../../../contracts/fixtures/single-track/scope.json) 和 [統計](../../../contracts/fixtures/admin-workbench/statistics.json) 作輸入參考。前端 enterprise/fixtures.tsx、enterprise/overview-fixture.ts、enterprise/rudy-fixture.ts 與注入讀取只算隔離示範，必須明示來源。實際驗收用 Gateway、Flyway 測試庫及具名 session，分開記錄。
2. 02 先查有效動作。以僅有 W1 指派的 WA 在 W1/P1 讀 11、12、15、30、60，改帶 W2/P1 的完整鍵，驗清單無該筆、直達拒絕及總數不外洩。再由 S 透過 PUT /actors/{actor_id}/grant-revocations（setGrantRevocation）僅撤銷 W1/P2 的 cost.read，驗 12 在 P2 回 403、W1 彙總排除 P2、P1 仍可讀。用 BM 驗 12 可讀、43 不可寫，U 驗 74 查詢與匯出分離。
3. 23、24 用兩個 Provider 同名模型，僅授權其中一個給 W1，核對可選結果。I 可授權但不能做 23 的全域寫入，M 可在授權 W 查模型但不能授權。S 重播 03、25、42、44，再以非指定者驗 61。撤權後重查同 URL、舊游標、側欄與另一分頁，不顯示舊資料。
4. T18-B0 按列留存正反例、角色、範圍、版本、HTTP 與領域結果、去識別稽核參照。缺契約的 16、23 批次、32、45、63 只驗不可執行。T01 資料及環境重播完成後才回填 AC00。
