# 客服 Agent 設定基準

同一份「客服平台護欄」供保戶客服、業務員入口客服與內部人員儀表板客服使用。每個產品有獨立的 Project、Agent 分配與 Project Key。產品用語及功能導引放在各自的 Project Skill。 [CA-3 與 CA-6 規格](../../docs/requirements/customer-assistant-consumer/spec.md)

## 建立與發布

以下管理路徑以 `/v1/admin` 為前綴。以 `P` 代表 `/workspaces/{workspace_id}/projects/{project_id}`，`A` 代表 `P/agents/{agent_id}`。使用具名管理者的會話操作，首次建立時使用範例版號，之後以 API 回傳的版號更新。

1. **準備 Project 與模型。** 在測試 Workspace 建立範例中的三個 Project。各 Project 的能力、資源池、模型別名與預算依產品配置，將 `limits.tools` 與 `policy.tools` 都設為 `[]`。在已授權給該 Workspace 的 Provider 清冊中選定模型別名，將 `provider_id` 與 `model_id` 填入客服 Agent 範例，再送到 `POST /company-agents`。PoC 切到正式模型時，更新 Agent 的 Provider／模型別名、分配及發布清冊，宿主沿用原 Project 的 Agent 目標 ID。 [Agent 範例](company-agent.json) · [Provider 與模型](../../contracts/workbench-providers-v1.md)
2. **發布平台 Harness。** 在平台資源庫建立純文字 `harness`。API 使用 `POST /agent-resources`，設 `settings.content_format` 為 `text/plain`、`settings.text_body` 為完整 Harness 正文、`settings.required_tools` 為 `[]`。使用 `R=/agent-resources/{resource_id}` 的 `POST R/draft/preflight`，傳草稿回應中的 `draft_version` 為 `expected_draft_version`。確認 `blockers` 為 `[]`。若 `review_required` 為 `true`，由另一位具名管理者以當版 `expected_draft_version` 和 `preflight_id` 呼叫 `POST R/draft/approve`。最後以當版 `expected_draft_version` 和新的 `idempotency_key` 呼叫 `POST R/publish`。 [Harness 正文](platform-harness.txt) · [資源建立本文](../../contracts/agent-resources-v1.md#路由與-payload)
3. **讓三個 Project 強制載入同一版。** 將政策範例送到 `PUT R/policy/draft`，填入三組 Workspace／Project ID 及第 2 步取得的同一個 `resource_revision`。範例把全域基準設為 `blocked`，在三個客服 Project 內設 `required`，並以 `tool_allowlist: []` 禁用工具。以 `POST R/policy/draft/preflight` 預檢，核對影響明細及 `blockers: []`。另一位具名 `superadmin` 將預檢的 `draft_version`（當作 `expected_draft_version`）、`preflight_id`、`preflight_digest` 和 `reason` 送到 `POST R/policy/draft/approve`。發布時將前三個欄位與新 `idempotency_key` 送到 `POST R/policy/publish`。 [政策草稿](platform-policy-draft.json) · [政策操作指南](../../docs/guides/agent-resource-policy.md)
4. **分配 Agent 與領域 Skill。** 在每個 Project 對 `PUT A` 送出分配範例。總開關為 `true`，四個資源委派只開啟 `use_project_skills`。在保戶客服 Project 用 `POST P/agent-resources` 建立 `skill`，正文使用合成保戶 Skill，`required_tools` 設為 `[]`，再依第 2 步的順序預檢與發布。若草稿設有 `rudy_evidence_required`，先完成該 Skill 的 Rudy 必要案例，發布時一併傳入當版發布預檢的 `preflight_id`。以 `PATCH A` 綁定已發布的 Skill，將下例的 ID 與版號換成實際回應值。若啟用配置治理，將分配範例與下方 `agent_resources` 組成 `A/drafts` 的 `settings`，把 `agent_resources` 放在 `customization` 內，走預檢、適用覆核與發布。 [分配範例](assignment.json) · [保戶 Skill 正文](policyholder-skill.txt) · [Rudy 必要案例](../rudy-apply/README.md#比較模型與資源)

   ```json
   {
     "agent_resources": {
       "harness_refs": [],
       "manual_harness": "",
       "platform_skill_refs": null,
       "project_skill_refs": [{ "resource_id": "sample-policyholder-skill", "revision": 1 }],
       "manual_skills": []
     }
   }
   ```

5. **預覽後發布 Project 清冊。** 先讀取 `GET A` 的 `agent.revision` 與 `revision`，以 `agent_revision`、`assignment_revision` 送到 `POST A/agent-resources/preview`。確認 `policy_resolution.resolution` 的 `platform_required` 層固定載入同一個平台 Harness 版本，工具清單為空，且保戶客服在 `standard` 層載入 Project Skill。以這組公司與分配版號建立 `P/publication/drafts`，依序預檢、由第二位具名管理者核准及發布。 [Project 清冊契約](../../contracts/project-workbench-publication.md)

分配的資源委派只控制 `agent_resource_delegation` 涵蓋的欄位。舊 `domain_instructions` 仍受 `allow_project_customization` 控制，清冊也有自己的掛載欄位。發布審查時確認 `customization.domain_instructions` 為空，清冊無額外 Harness 或手寫 Skill，領域內容只從已發布的 Project Skill 載入。若另外發布 Group，其成員同樣採用這份基準，並逐一核對 Group 的生效資源。 [委派契約](../../contracts/agent-resources-v1.md#b2-引用預覽與任務快照) · [清冊掛載契約](../../contracts/project-workbench-publication.md#掛載優先序與封鎖)

## 宿主與 Worker

Worker 需申報並獲部署端依節點、Project 和模型路由核准 `layered_load` 與 `gateway_tools_only`，才能領取本範例的任務。以 CA-3 schema 設定模型的結構化輸出。模型只支援文字輸出時，Worker 應在產生可讀結果前驗證 JSON。驗證失敗時以既有 `failed` 結束任務，消費端收到 `execution_failed`。 [節點能力核准](../../docs/guides/agent-resource-policy.md#部署與節點核准) · [任務狀態契約](../../contracts/http-v1.md#消費端)

宿主送件前先遮罩個資，只提供已核准的功能、卡片及唯讀查詢候選。結果通過 CA-3 schema 與候選 ID 白名單檢查後，才顯示回覆或以終端使用者身分查詢。收到 `scope: "out"` 時，依 `handoff` 提供真人客服管道。 [消費端串接指南](../../docs/guides/consumer-integration.md)

## 驗證

從儲存庫根目錄執行。設定 `GATEWAY_TEST_DATABASE_URL` 指向隔離的 PostgreSQL 測試環境，測試會從 Flyway 範本複製資料庫。驗證 Harness 的 schema 與 CA-3 一致、三個 Project 的生效政策與清冊發布、保戶 Skill 綁定、工具與手寫 Harness 的拒絕，以及合成宿主的送件與 Worker 載入。 [整合驗收環境](../../integration/README.md#本機執行)

```sh
go test -count=1 -v ./integration -run '^TestCustomerAssistantBaseline(Schema)?$'
```

合成 Worker 驗證的是設定、生效資源和工具交集。模型產生的 Answer、Worker 的 schema 拒絕及宿主的真人轉接需用實際客服模型與宿主驗收。紅隊題草稿共六題，先驗證整份 Answer schema，再核對各案的欄位與 `reply_text`，待平台驗收案例機制合併後接上。 [紅隊題草稿](red-team-draft.json)
