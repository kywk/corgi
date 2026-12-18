# SP70 核對結果與契約草案

2026-12-18，基準 `3d126ef`，本機 main 與 origin/main 一致。對照[下游回報](sp7-downstream.md)、[決策表](spec.md#sp7-正式決策q42q46)與[驗收矩陣](acceptance.md)。使用者已確認 A1、B、B、B、A。以下保留評估過程，正式決策見規格。

## 現況與證據

從空白 PostgreSQL 16 執行 Flyway migrate、validate 至 V18。以 Go overlay 執行回報中的原始重現，另在 SP6 預算拒絕測試記錄原生回應，保留狀態、代碼與零副作用檢查。下列八案均實跑，無略過。重現案例只記錄結果，不能作為 AC19 通過證據。

| 項目 | 核對結果 | 尚缺 |
| --- | --- | --- |
| G1 | TestSP7AliasTaskAccess 在同一筆任務以 writer、alternate 依序 GET 得 404、200，取消得 404 TASK_NOT_FOUND、200 TASK_STATE_CANCELED。三語子案控制代碼均缺查詢與取消。Go native.go 在終態刪除記憶體釘選 | 重啟後憑需求名讀取無現成方法。此次未做跨程序重啟測試 |
| G2 | consumer-manifest.schema.json、openapi-consumer-registration.json 限單一正文 32768 UTF-8 bytes。管理面已有 agent_resource_packages_test.go 的入口檔及附件摘要驗證 | 消費端 Manifest 無附件，缺子案核對實際載入的方法 |
| G3 | TestChildRuntimeRoutes、TestChildRuntimeSelection 通過。child_runtime.go 阻擋核銷、租約、註冊、工作流，送件須匹配當地配給 | 缺工具歸屬及回填協定。測試驗證路由與選擇邏輯，未逐條實送 URL |
| G4 | invocation_native.go 只回 taskId、contextId、status 與條件式 output。agent-resource-runtime-v2 有節點 loaded 事件及管理端診斷 | 消費端無可查核的完成證據或綁定收件者的秘密通道。載入成功也不能單獨證明完成 |
| S1 | TestRegistrationPartialActivation 通過，含 requestAgent、registerSkill 及 approve_and_enable。harness_test.go 的 grants 另有 resume、cancel，spIssueClient 只加 requestAgent | 重用註冊案例補母案測試 Key，不能讓子案註冊。未重跑 Whippet Plan |
| S2 | TestSubprojectAC08Availability 通過，依序為 PENDING_CONFIGURATION、PARTIALLY_AVAILABLE、AVAILABLE | 將 prepare、configure、enable 的發布、當地配給與核准步驟整理為下游範例 |
| S3 | subproject_execution_fixture_test.go 由測試節點領件及回報 | 仍須真實 Worker 比對當地主文、references、版本與摘要 |
| S4 | TestSP6AC18ParentOwnTask、TestSP6AC18Currency 通過。原生 409 task_budget_exhausted 對應 consumer，403 task_price_unavailable 對應 admin。兩者 error 均有 code、message、retryable=false、actionRequired 與非空 traceId | 補固定形狀斷言。A2A 兩者均為 403，依 reason 區分 |
| S5 | 對照 internal/protocol/a2a/task.go 和 invocation_native.go，見下表 | 同步到消費端指南 |
| S6 | TestCR32Native 通過。非串流 Invoke 回當下快照，新件可為 queued，完成後以相同 messageId 重放可直接回 completed | 補三語範例。僅具讀權且可取回單一文字或資料 part 時內嵌 output，檔案或多段結果另走支援 artifact 的傳輸 |

| 原生 status | A2A status.state（省略 TASK_STATE_） |
| --- | --- |
| queued | SUBMITTED |
| working、cancelling | WORKING |
| input_required、auth_required | INPUT_REQUIRED、AUTH_REQUIRED |
| completed、failed、canceled、rejected | COMPLETED、FAILED、CANCELED、REJECTED |

## Q42 任務定址與 AC19–20

建議 A。B 要求下游保存 alias、publicationId、bindingId、revision，舊任務缺定位資料。C 同時提供兩套資訊，增加暴露配給細節與測試成本。

以正式子案 ID 定義 `T = /v1/projects/{project}/requirements/{name}/tasks/{taskId}`。GET T 需 read，POST T:cancel 傳 {} 需 cancel，兩者回 200 原生任務。無 read 不回 output 或回條。取消中回 cancelling，已終態回原狀態，不重派、不重扣、不重複釋放。重啟後重新開啟子案即可操作，不要求可接新件、原記憶體釘選或可見發布目錄。

1. 依 ADR-0013、0014 重驗母案 Key、來源、子案與當前動作。無法看見專案時，在查任務前對不存在與無權一律回 403 project_inaccessible。可見但缺動作回 403 task_action_denied。這是新路徑提案，既有握手與歷史路徑的隱匿規則不變。
2. 以原主體、子案、接受時的需求名稱及穩定 ID、taskId 查原快照，不以目前同名發布替代。錯名、跨案、他人任務與不存在統一 404 task_not_found。移除再新增的同名需求不能承接舊權限。
3. **需一併確認 AC20 的取捨**。建議新路徑比對歸屬區間及配給版本，移轉回 409 task_project_transferred，換配給回 409 task_binding_changed，均不轉送新目標。這會限制新路徑讀取舊結果。另一選擇是仍有權就沿原快照讀回 200，僅取消回 409，須同步修訂 AC20。保留 SP4 歷史授權及明拒測資。

## Q43 工具與 AC21

建議 B。原生 messages:send、messages:stream 可帶 consumerTools 陣列，每項有 name 與 execution=consumer。只允許已核准需求的工具清單。等待工具時回 input_required 與 toolCallId、name、arguments。以 POST T/tool-results 回填 toolCallId、messageId、status、output，需同一原主體、resume 與有效配給。完全相同重送回原結果，內容衝突或非等待中回 409 tool_result_conflict，未宣告回 403 tool_not_allowed。Whippet 負責執行、權限、去重及稽核。回填屬消費端陳述，不能作為節點證明。

A 另須為 POST /v1/projects/{project}/tool-grants/{id}/consume 與 /resources/leases 設子案專屬核准、額度與撤銷檢查，拒絕分別為 403 tool_not_granted、409 tool_quota_exceeded、403 tool_revoked。C 維持零工具，僅回草稿，Whippet 在任務外操作。B、C 均拒絕直接核銷及租約，所有選項均禁止借用母案授權、註冊及工作流。

## Q44 回條與 AC22

建議 B。由 Gateway 依接受的最終執行紀錄產生 executionReceipt，含 receiptId、taskId、nodeId、attemptId、leaseVersion、resultDigest、issuedAt、expiresAt。限原主體且有 read，節點識別限該子案可見範圍。無可證實執行時省略，不能以最新派工猜測。POST T/receipt:verify 提交整份回條，以伺服器紀錄比對所有欄位與結果摘要，回 {valid:true}。先套用 T 的授權，再拒絕偽造、錯誤 attempt 或撤銷的回條（403 receipt_invalid）及過期回條（410 receipt_expired）。Whippet 僅採認查核成功且摘要相符的結果。

A 另需一次性秘密交付、綁定當下 node、attempt 與有效租約、到期、撤銷、稽核及重派失效。B、C 都只用 Whippet 受管帳密，禁止在任務或工具欄位夾帶秘密。C 無回條，須將 AC22 改為拒絕及不採認測試。

## Q45 技能與 AC23

建議 B。沿用管理端 Skill 套件及當地核准，Manifest 維持單正文。由管理員發布固定版本，子案逐項配給。GET T/resources 需 read，僅回原任務可見且核准的 skills，每項有 name、version、manifestSha256、files[{path,sha256}]、loaded。以該 attempt 已驗證的 loaded 事件比對快照與套件清單，缺證回 409 resource_load_unverified，摘要不符回 409 resource_digest_mismatch。禁止回傳正文、主機路徑及其他資源。與 Q44 獨立，無回條時由 Gateway 內部核對。Whippet 比對自己的版本與逐檔摘要，需協調管理員更新。

A 可讓 Whippet 自行在母案 Manifest 提交 attachments[{path,content,sha256}]，須擴充三語雜湊、審核、繼承與載入。建議每份技能含正文合計上限 32768 UTF-8 bytes，超限回 413 skill_too_large。兩方案均驗證相對路徑、重名、逸出與摘要，非法輸入回 400 invalid_skill_package。

## Q46 版本與三語方法草案

建議 A，直接更新 HTTP v1、握手 1.0、雙 OpenAPI、共用測資、三語 SDK、指南及 examples/subproject。Whippet 同步更新內附 SDK，依需求名與 taskId 恢復輪詢，處理上述拒絕，重跑 T05、T14、T15。B 改版可明確辨識新契約，需協調版本切換與不支援版本的拒絕測試。兩案皆無相容層。

| 功能 | Go *Subproject（首參數 ctx，末參數可帶 opts） | Java / Node.js SubprojectClient |
| --- | --- | --- |
| 查詢、取消 | GetTask(name, taskID)、CancelTask(name, taskID) 回 (*Task, error) | getTask(name, taskId)、cancelTask(name, taskId) 回 Java Task 或 Node.js Promise<NativeTask> |
| 工具回填 | SubmitToolResult(name, taskID, result) 回 (*Task, error) | submitToolResult(name, taskId, result) 回同上任務型別 |
| 查核回條 | VerifyReceipt(name, taskID, receipt) 回 (bool, error) | verifyReceipt(name, taskId, receipt) 回 boolean 或 Promise<boolean> |
| 載入證據 | GetTaskResources(name, taskID) 回 (TaskResources, error) | getTaskResources(name, taskId) 回 TaskResources 或 Promise<TaskResources> |

拒絕沿用原生 error 物件與 traceId，SDK 保留狀態及原因碼，不自動重送副作用。SP71–74 依決策落實，SP75 補 AC24，SP76 再跑 AC01–18 與 AC19–24。此處未宣告正式放行。
