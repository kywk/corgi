# 消費端註冊與配給 HTTP 目標契約

[獨立 OpenAPI 3.1](../../../contracts/openapi-consumer-registration.json) 收錄完整目標。[現行 HTTP](../../../contracts/http-v1.md) 與 [OpenAPI v1](../../../contracts/openapi-v1.json) 以實作為準。CR2 已改用物件陣列握手，支援補送、進度、配給清單與退役申請。三語 SDK 不透過發布別名執行待審需求。原生送件與配給驗權由 CR3 提供，CR4 提供條件式心跳。管理端匯出時依同一正規化規則寫入 Client 範圍內的不可變索引，送件仍須驗證摘要、配給版本與當下權限。

## 共通規則

- P 為 `/v1/projects/{projectId}`，A 為 `/v1/admin/workspaces/{workspace_id}/projects/{project_id}`。正式 ID 沿用 prj_ 加小寫連字號 UUID，Slug 僅供解析。Access Client、配給、申請、項目、證據依序以 ac_、bind_、reg_、item_、ev_ 起首，後接 ASCII 英數、底線或連字號，總長至多 128。ID 不透明，revision 為正整數。時間為 UTC RFC 3339。雜湊與名稱依 [Manifest](manifest.md)。
- P 及握手每次以 Workspace Bearer API Key 驗證。權限取 Workspace、Project、Client、Key、目標及配給交集。註冊、配給歸 Client，輪替後重驗，不沿用舊憑證快取。任務、成本、流量、Context 另限譜系及主體。無 SDK Session。管理路徑只接受具名 gateway_admin_session，拒絕消費端及 bootstrap。
- JSON 請求使用 UTF-8，拒重複鍵、未知執行欄位與不合法值。握手、補送及精查的外層封包上限 4 MiB，供 2 MiB Manifest 加索引與摘要使用，完整內容另驗 Q70。其他沿用 HTTP v1。未附 ETag 的回應使用 private, no-store。所有清單游標綁定憑證、範圍與篩選，重驗後再分頁，limit 預設 50、最大 200。
- 每列另適用共通錯誤表。下表動作與 OpenAPI x-permission 對照。多種動作按項目及操作選擇，不能持一種權限執行其他動作。

## 消費端路由矩陣

| 方法與路徑 | 動作 | 版本、拒絕與成功投影 |
| --- | --- | --- |
| POST /v1/handshake | project access + source | protocolVersion、manifestVersion 各為 1.0。只比對，200 按 index 回 Project 快照、missing 與錯誤，必要能力不支援 400 |
| POST P/registrations | requestAgent / registerSkill / registerHarness | 分別驗需求、Skill、Harness，另驗 Namespace。按 manifestHash 去重，新建 201、沿用 200，回 registrationId、items、逐項錯誤，摘要不符 400 |
| GET P/registrations/{registrationId} | own item action | 同 Client 且有對應申請動作，逐項裁切 revision、狀態、相依、建議及原因。全不可見 404 |
| GET P/bindings | discover | 已授權核准配給分頁，含邏輯名、ID、版本、實際能力與契約，無探索權 403 |
| GET P/availability | discover | 可選 manifestHash 限已保存需求，省略為授權探索。200 Snapshot 或 304，未知或越界摘要同為 404，無探索權 403 |
| POST P/availability/query | invoke / requestAgent / discover | 依 name、requirementHash、指定配給組精查，僅 200 完整快照。includeDiscovered 預設 false，開啟另需 discover，否則 403 |
| POST P/retirements | requestAgent | 指明本 Client 的 bindingId、bindingRevision、operationId 及理由，201 或重送 200 申請單。版本衝突 409，不直接退役 |
| POST P/messages:send | invoke / resume | 新件 invoke，帶 taskId 續行 resume。指定配給組，200 Task，缺版 400、版本衝突 409 |
| POST P/messages:stream | invoke / resume | 同送件，200 text/event-stream，每個 data 為 Task，斷線不得換版重送 |

### 握手、補送與精查

SDK 每次一個 Project。ref 原樣帶入 project，回應 index 從 0 起，失敗項在 errors 帶 index，不得靜默移除。ID 與 Slug 不一致拒絕，已解析後固定 ID。accessClient 不符回 access_client_mismatch。能力 required 與 optional 不重複，支援 agent_bindings、incremental_sync。未知選用能力略過，必要能力不支援整份拒絕。supported 為支援清單，negotiated 為請求與支援交集。

```json
{"protocolVersion":"1.0","capabilities":{"required":["agent_bindings"],"optional":["incremental_sync"]},"projects":[{"ref":"accounting","manifestVersion":"1.0","source":"discover"}]}
```

```json
{"protocolVersion":"1.0","supported":["agent_bindings","incremental_sync"],"negotiated":["agent_bindings","incremental_sync"],"projects":[{"index":0,"id":"prj_019b4a2e-7c12-7000-8000-123456789abc","accessClient":"ac_erp","available":true,"revision":1,"agents":[],"missing":[],"slug":"accounting","name":"Accounting","parentProjectId":null,"permissions":{"access":true,"createSubproject":false,"actions":["discover","invoke"]}}],"errors":[],"workspace":{"id":"demo","name":"Demo"},"apiKey":{"name":"reports","expiresAt":"2027-12-31T23:59:59Z"}}
```

1. discover 取可探索配給。manifest 只查宣告。hybrid 合併，與 discover 均需探索權，同名不同配給回 binding_conflict，不覆蓋。manifest 與 hybrid須送 manifestHash、resources 完整索引和 agents 完整需求，每項另附 requirementHash。握手不收正文，missing 只列有權補送的資源。未配給但可申請的需求回 unassigned。plan、verify-only 不補送。
2. auto 或明確 register 以原 project、manifestVersion、manifestHash、agents、resources 重送完整索引。僅缺件加 content 與全部行為欄位，資源 version 標籤可另附。所有引用重驗，Gateway 以實際正文或可引用的既有版本重算，去掉傳輸欄位 requirementHash 再算需求。正文、行為或清單摘要不符整份拒絕。缺件、撤銷、未授權只阻擋相依項目，至少一項可受理才建單。相同申請再次驗權後回現有進度，不重開拒絕項目。每 Client × Project 滑動 60 秒限 60 份新申請，重送不重計，見[交易與限流](data-model.md)。
3. 空專案可連線。無 discover 只允許精查有 invoke 的既有需求或 requestAgent 的自身申請。無權、未知或尚未保存的識別同形，回輸入 name、四態 false / unknown / false / false 及 unassigned，不回猜測的 ID、摘要或候選。回應按宣告順序保留每項。SDK 保留本地未保存項目。無探索權或未保存時直接選 POST，GET 失去索引時下週期改用 POST，不放寬查詢。每週期每 Project 一次。
4. [心跳](heartbeat.md) 定義六個觀測標頭、證據期限和時鐘。GET 先驗權再比 If-None-Match，ETag 綁定身分、範圍、需求、狀態和期限。只有投影未變且證據未過期可回無正文 304。Date、ETag、Cache-Control 保留，304 不延長證據。POST 不使用條件標頭。不得揭露內部節點、Group 成員、其他負載或審核者資料。
5. 原生送件以 name、bindingId、bindingRevision、messageId、input（文字或物件）驗權。主體與 messageId 相同時，輸入、Context 及版本也須相同。續行固定原 taskId、contextId 與版本。新任務不得藉 Context 跨配給或契約。停用、撤銷及每次重試都重驗，不自動換版。

### 缺件補送範例

假設已有 Namespace 提交權，原宣告只含 erp.check，無 Agent。索引只含 kind、name、contentHash，補送附正文。摘要可由契約測試重算。

```json
{"manifestVersion":"1.0","project":"accounting","agents":[],"manifestHash":"sha256:57384448fe44e50737395e3cffa13fa70d15034e121b4cfdc3ab085673b767f7","resources":[{"kind":"skill","name":"erp.check","contentHash":"sha256:bf48db7f4416d0b7f664b1cf6e6f068ede5a3141f15e440fb4c4a1c8e7835b49","content":"檢查必填欄位。"}]}
```

```json
{"registrationId":"reg_demo","items":[{"itemId":"item_check","kind":"skill","name":"erp.check","revision":1,"status":"pending_review","actionRequired":"admin"}]}
```

## 管理路由矩陣

Workspace admin 或 superadmin 須有有效範圍與對應動作。Workspace manager 僅按指派讀取、配置、試跑與發布，不能自行授予 Namespace、擴權或匯出正文。ai manager、business manager、audit 不因角色取得這些操作，稽核另走既有入口。每次寫入以管理者、範圍、操作及 operationId 去重，異內容 409。preview 唯讀。expectedRevision 比對項目或目標版本。

| 方法與路徑 | 動作 | 版本、拒絕與成功投影 |
| --- | --- | --- |
| GET A/registrations | registration.read | status、accessClient、kind、cursor 篩選申請與項目版本，範圍外不列 |
| GET A/registrations/{registrationId} | registration.read | 項目原文、差異、相依、處理人與證據，另驗正文讀權，越界 404 |
| POST A/registrations/{registrationId}/preview | registration.preview | 項目預期版及可選候選組，回 policyRevision、候選版、缺件、權限與影響，過期 409 |
| POST A/registrations/{registrationId}/test | registration.test | 指定候選版、政策版及項目版，隔離試跑回 202 trialId。未授權工具 403 |
| GET A/registrations/{registrationId}/trials/{trialId} | registration.test | 試跑狀態、通過時的 evidenceId 與期限，跨單 404 |
| POST A/registrations/{registrationId}/decisions | registration.decide | 按項目版本、動作、理由、證據判定，200 逐項結果。自審 403、證據失效 409 |
| POST A/bindings/{bindingId}/actions | binding.manage | 指定版啟停、退役或撤銷，回狀態與影響。set_default、clear_default 僅限已啟用配給，改指定前須先清除原預設。非法轉移 409 |
| POST A/resources/{resourceId}/actions | resource.manage | 指定資源版與動作，反查配給及任務，越界 404、非法轉移 409 |
| POST A/access-clients/{accessClient}/export | binding.export | 逐組固定配給，預設 consumer。development 另驗每項 resource.export，缺權 403。回匯出 Manifest 並稽核 |
| GET A/access-clients/{accessClient}/instances | instance.read | 有效個體、版本、最近時間與在線數，依本 Project 裁切，越界 404 |

Agent 的 approve、approve_and_enable 可指定 dispatchPolicy，預設 require-online。allow-queue 允許離線排隊，仍須受額度與期限限制。派工政策納入核准摘要、歷程及不可變配給。第二人覆核必須核對相同政策。

依[狀態機](governance.md)逐項 submitted → pending_review → reviewing → testing → approved → enabled。要求修改另開新單，拒絕須具權重開。derive 指向固定受管草稿，須由消費端重新宣告該參照接受，原文不改。assign_namespace 另驗管理權，指定 ownerId 和 submitters。審核者不得為編輯者。高風險、擴權、套件或強制治理需兩位合格人員。啟用重驗指派、相依、政策、候選、案例版及試跑證據。approve_and_enable 另驗啟用權並分記兩項決策。依相依順序分組交易，決策與稽核同寫。部分成功回 200 與逐項錯誤，全失敗回對應 HTTP 錯誤。停用可重驗恢復，退役僅准既有工作完成，撤銷不可逆且中止後續操作。

### 審核詳情與試跑結果

清單省略歷程與正文。詳情以 Workspace、Project、Access Client 和申請 ID 限定範圍。提交時間取 `submittedAt`，`Review.history` 由早到晚列出已保存的項目決策和對應版本的管理操作。每筆含 `itemId`、`createdAt`、`actorId`、`action`、`target` 和 `revision`。item 使用決策前的項目版，binding 和 resource 使用實際管理版。合併核准與啟用分列一次，不回傳理由、群組、原始結果或操作請求。

- `ReviewItem.isDefault` 表示這個配給版是否為標準協定預設。可查到配給版時，若同一 Client 與發布目標已有預設，`defaultBinding` 提供其 ID 與版號。未指定則省略，不能推定最新版。
- `runtime` 依 Client、Project、配給版本彙整 enabled、online、available、ready 與 observedAt。reason、lastSubmittedAt、instanceCount 為選填，缺少觀測權時不揭露個體或送件活動。
- `diff` 對照同一 Client、同類同名、建立時間較早且仍啟用的最近候選，列出摘要、異動欄位與標籤衝突。無基準時標示新增。僅具 `resource.export` 者可取得仍保存的 `content`、`previousContent` 與需求輸入輸出契約。正文只以純文字顯示。
- `registration.test` 才能讀取 `Review.trials`（新到舊）與證據 ID。建立、查詢試跑與詳情共用 `Evidence`。每筆有操作者、時間與 `results`，逐項列試跑時的項目、候選及政策版、`passed`、已驗證的案例紀錄數 `verifiedCases` 和缺少證據的必要案例組數 `missingSuites`。不揭露案例內容、成員、工具參數、輸入輸出或執行紀錄。
- 整批通過才核發 `evidenceId` 與 `expiresAt`。歷程保留過期和失敗結果。項目的 `evidenceId` 與 `evidenceExpiresAt` 僅提示最近一次試跑的可用證據，失敗、過期或政策版不符時不回退舊證據。決策時仍依治理條件重驗。

## 既有入口變更清冊

以下路徑沿用 [HTTP](../../../contracts/http-v1.md)、[A2A](../../../contracts/a2a.md)、[MCP](../../../contracts/mcp.md) 的傳輸與錯誤包裝。K 代表 Workspace Key，S 代表 K 或綁定 Access Client 的 OAuth（再交集 scope、主體與原 Project）。B 為 P/agents/{alias}，R 為 P/workflow-runs/{run_id}，L 為 P/linear-runs/{run_id}。標準協定新工作沒有配給欄位時，按身分、正式 Project、發布別名解析管理者指定的唯一有效預設版。零筆拒絕，多筆衝突，不能取最新版。直接外部 A2A 不在此範圍。

| 入口 | 身分與操作 | 版、錯誤及可見結果 |
| --- | --- | --- |
| GET /v1/projects、GET P | K，Project access | 只列可見專案，越界 404，不附配給 |
| GET P/agents、GET B/.well-known/agent-card.json | K 目錄、S 名片，discover | 授權發布目錄或名片，不提供執行許可 |
| POST B/http/message:send、message:stream；POST B/a2a SendMessage、SendStreamingMessage | S，invoke 或 resume | 新件唯一版，補件原版，任務或事件。無配給拒絕 |
| GET B/http/tasks、tasks/{id}，POST tasks/{id}:subscribe；B/a2a ListTasks、GetTask、SubscribeToTask | S，read | 原主體任務與事件，不可見同查無 |
| POST B/http/tasks/{id}:cancel；B/a2a CancelTask | S，cancel | 原任務取消結果，不重解配給 |
| B/http/tasks/{id}/pushNotificationConfigs 集合與單筆、B/a2a Create/Get/List/DeleteTaskPushNotificationConfig | S，read 及既有推播政策 | 限原任務版本，僅回本主體設定 |
| POST P/mcp tools/list、tools/call | S，discover、invoke | 目錄裁切，呼叫需唯一有效版，否則協定錯誤 |
| POST P/mcp tasks/get、tasks/update、tasks/cancel | S，read、resume、cancel | 固定原任務版，越界同查無 |
| GET /.well-known/oauth-protected-resource/v1/projects/{project}/mcp | 公開，啟用 OAuth 時 | 僅認證中繼資料，不解析配給 |
| POST P/workflow-runs、R/steps/{step}/dispatch、R/reports | K，invoke | 起始固定各目標配給組，派工重驗，回本流程，版本失效 409 |
| GET R、POST R/steps/1/resume、POST R/cancel | K，read、resume、cancel | 本流程原主體與版本，越界 404 |
| POST P/linear-runs、L/dispatch、L/reports | K，invoke | 逐目標固定配給，僅回本次執行，版本失效 409 |
| GET L、POST L/cancel | K，read、cancel | 原主體與流程版，越界 404 |
| POST P/resources/leases、GET P/resources/leases/{id}、POST 同筆 renew、release | K，池政策及原租約主體 | 不授配給，關聯任務續租重驗撤銷，回本租約或 409 |
| POST P/tool-grants/{id}/consume | K，原主體與工具授權 | 重驗任務版、工具及參數摘要，撤銷拒絕，僅回授權結果 |

Node 領件、續租、工具、遠端派送及重試沿用節點或服務身分，內部查原任務固定版與即時撤銷，不接受節點自行改版。一般停用暫停排隊與重試，緊急撤銷取消並要求中止，保存未確認結果。

## 錯誤及重送

HTTP 失敗以 error 包覆 Problem，逐項錯誤直接用 Problem。必填 code、message、retryable、actionRequired（none、admin、consumer）、traceId。選填 retryAfter 秒、index 與有序 reasons。先裁切，再按身分範圍、撤銷、審核版本、相依政策、執行環境選主因。不可用項目必含 error，原因沿用 [Q35](spec.md)，忙碌可排隊時 reason 為 capacity_busy。未知安全語意拒絕。

| HTTP | 主要 code 與處置 |
| --- | --- |
| 400、413 | invalid_request、unsupported_capability、unsupported_version、hash_mismatch、payload_too_large，整份不落庫 |
| 401 | unauthenticated、credential_suspended，清除該憑證全部專案狀態 |
| 403、404 | permission_denied、access_client_mismatch、project_suspended；not_found 或 project_inaccessible，查無與不可見同形 |
| 409 | revision_conflict、version_mismatch、binding_conflict、evidence_expired、idempotency_conflict，重讀並確認 |
| 429 | rate_limited、quota_exceeded，遵循 Retry-After，不重計重送 |
| 502–504 | transport_error，與暫時網路錯誤同樣只重試安全操作或相同冪等識別，取較長等待 |

從根目錄執行 `uv run --with openapi-spec-validator --with pyyaml python contracts/test_consumer_registration.py`。此測試驗證目標封包與矩陣。實際跨範圍拒絕、併發去重、健康時鐘與三語行為須依[驗收矩陣](acceptance.md)驗證。
