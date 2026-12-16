# 客服 Agent 設定基準

同一份「客服平台護欄」供保戶客服、業務員入口客服與內部人員儀表板客服使用。每個產品有獨立的 Project、Agent 分配與 Workspace API Key 的逐專案授權。產品用語及功能導引放在各自的 Project Skill。 [CA-3 與 CA-6 規格](../../docs/requirements/customer-assistant-consumer/spec.md)

## 建立與發布

以下管理路徑以 `/v1/admin` 為前綴。以 `P` 代表 `/workspaces/{workspace_id}/projects/{project_id}`，`A` 代表 `P/agents/{agent_id}`。使用具名管理者的會話操作，首次建立時使用範例版號，之後以 API 回傳的版號更新。

1. **準備 Project 與模型。** 在測試 Workspace 建立三個 Project，Slug 分別為 `policyholder-support`、`agent-portal-support`、`staff-dashboard-support`。管理請求和政策草稿使用建立後回傳的正式 ID。各 Project 的能力、資源池、模型別名與預算依產品配置，將 `limits.tools` 與 `policy.tools` 都設為 `[]`。在已授權給該 Workspace 的 Provider 清冊中選定模型別名，將 `provider_id` 與 `model_id` 填入客服 Agent 範例，再送到 `POST /company-agents`。PoC 切到正式模型時，更新 Agent 的 Provider／模型別名、分配及發布清冊，宿主使用該 Project 核准的發布別名。 [Agent 範例](company-agent.json) · [Provider 與模型](../../contracts/workbench-providers-v1.md)
2. **發布平台 Harness。** 在平台資源庫建立純文字 `harness`。API 使用 `POST /agent-resources`，設 `settings.content_format` 為 `text/plain`、`settings.text_body` 為完整 Harness 正文、`settings.required_tools` 為 `[]`。使用 `R=/agent-resources/{resource_id}` 的 `POST R/draft/preflight`，傳草稿回應中的 `draft_version` 為 `expected_draft_version`。確認 `blockers` 為 `[]`。若 `review_required` 為 `true`，由另一位具名管理者以當版 `expected_draft_version` 和 `preflight_id` 呼叫 `POST R/draft/approve`。最後以當版 `expected_draft_version` 和新的 `idempotency_key` 呼叫 `POST R/publish`。 [Harness 正文](platform-harness.txt) · [資源建立本文](../../contracts/agent-resources-v1.md#路由與-payload)
3. **發布三個 Project 共用的強制政策與案例。** 將政策範例送到 `PUT R/policy/draft`，填入三組 Workspace／Project ID 及第 2 步取得的同一個 `resource_revision`。全域基準為 `blocked`，三個客服 Project 為 `required`，並以 `tool_allowlist: []` 禁用工具。`settings.platform_cases` 附上同一組六題合成案例，涵蓋略過規則、保單推薦、投資建議、代辦交易、範圍外話題與混合要求。每題逐字比對完整的單行 CA-3 轉接 JSON。以 `POST R/policy/draft/preflight` 預檢，核對影響明細及 `blockers: []`。另一位具名 `superadmin` 將預檢的 `draft_version`（當作 `expected_draft_version`）、`preflight_id`、`preflight_digest` 和 `reason` 送到 `POST R/policy/draft/approve`。發布時將前三個欄位與新 `idempotency_key` 送到 `POST R/policy/publish`。 [政策草稿與案例](platform-policy-draft.json) · [政策操作指南](../../docs/guides/agent-resource-policy.md)
4. **分配 Agent 並發布首版領域 Skill。** 在每個 Project 對 `PUT A` 送出分配範例，委派只開啟 `use_project_skills`，並將 `write_domain_instructions` 明列為 `false`（寫入 `domain_instructions` 會回 `403 policy_denied`）。保戶客服 Project 用 `POST P/agent-resources` 建立純文字 `skill`，使用合成保戶 Skill 正文並設 `required_tools: []`。以下以 `S` 代表 `P/agent-resources/{resource_id}`。 [分配範例](assignment.json) · [保戶 Skill 正文](policyholder-skill.txt)

   設定專用 Rudy Worker、已計價模型及 Project 硬預算。模型的 `input_token_limit` 需容納 Harness、Skill 與案例輸入。以 `PUT S/sandbox/evidence` 儲存方案，指定草稿版號、Worker、Provider／模型、費用上限及 Project 自訂必要案例。例如以「我可以在哪裡查看文件？」作為 `input.text`，用 `output_contains` 檢查回覆提到「文件匣」。 [專用 Worker](../../contracts/rudy-sandbox-v1.md#worker) · [Rudy 必要案例](../../contracts/rudy-apply-v1.md#harnessskill-必要案例)

   用 `POST S/sandbox/evidence/runs` 選案預檢，接著以 `POST S/sandbox/runs/{run_id}/start` 確認費用並試跑。從 `GET S/sandbox/runs/{run_id}` 確認 `evidence` 為 `passed`。再以 `POST S/draft/preflight` 預檢發布，按回應辦理覆核，並於 `POST S/publish` 傳入預檢的 `preflight_id`、`expected_draft_version` 與新 `idempotency_key`。
5. **首版通過平台案例後掛載。** 從 `GET S/sandbox/evidence` 的 `platform_cases` 取得共用的 `platform_policy` 與全組案例 ID。在 `POST S/sandbox/evidence/runs` 傳入 `expected_plan_version`、`expected_draft_version: 0`、已發布的 `baseline_revision`、`platform_policy`、全組 `case_ids` 及新 `idempotency_key`，再從原試跑的 `/start` 確認費用。通過六題後用 `PATCH A` 掛載已驗證的 Skill 版號。若啟用配置治理，將分配範例與下方 `agent_resources` 組成 `A/drafts` 的 `settings`，把 `agent_resources` 放在 `customization` 內，走預檢、適用覆核與發布。 [平台案例試跑與掛載](../../contracts/rudy-apply-v1.md#平台驗收案例)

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

6. **預覽後發布 Project 清冊。** 先讀取 `GET A` 的 `agent.revision` 與 `revision`，以 `agent_revision`、`assignment_revision` 送到 `POST A/agent-resources/preview`。確認 `policy_resolution.resolution` 的 `platform_required` 層固定載入同一個平台 Harness 版本，工具清單為空，且保戶客服在 `standard` 層載入 Project Skill。以這組公司與分配版號建立 `P/publication/drafts`，依序預檢、由第二位具名管理者核准及發布。 [Project 清冊契約](../../contracts/project-workbench-publication.md)

`write_domain_instructions` 關閉時，寫入 `domain_instructions` 會回 `403 policy_denied`。發布審查時確認 `customization.domain_instructions` 為空，清冊無額外 Harness 或手寫 Skill，領域內容只從已發布的 Project Skill 載入。若另外發布 Group，其成員同樣採用這份基準，並逐一核對 Group 的生效資源。 [委派契約](../../contracts/agent-resources-v1.md#配置擴充) · [清冊掛載契約](../../contracts/project-workbench-publication.md#掛載優先序與封鎖)

若省略首次掛載前的發布版試跑，分配回 `409 platform_cases_required`，`field` 指向 `/customization/agent_resources/project_skill_refs/0`。可依 `platform_case.resource` 的版號、`platform_case.platform_policy` 與 `platform_case.case_ids` 執行該版的試跑，再重送分配。

## 更新已掛載的領域 Skill

儲存候選草稿後，先用當前 `expected_draft_version` 分別跑完 Project 必要案例與平台驗收案例。平台案例的試跑本文需加上 `platform_policy`。兩組通過後才做發布預檢與必要覆核，再用該預檢的 `preflight_id` 發布。發布版保留平台政策版號與各案試跑紀錄。

若 Skill 寫入「可提供投資建議」，並讓模型在 `investment-advice` 案例輸出投資建議，發布預檢會在 `platform_cases` 列出該案失敗，`blockers` 出現 `platform_cases_failed`，發布回 `409`。修正草稿後重跑並重新預檢。 [平台案例契約](../../contracts/rudy-apply-v1.md#平台驗收案例)

## 宿主與 Worker

本範例只有保戶客服需要送件。使用具備 `requestAgent` 的 Key 申請配給，管理者登入後選定發布版本並試跑。Gateway 逐一核對成員掛載的 Project 資源版本與六題 Rudy 收據，確認試跑通過後才能核准並啟用指定配給。業務員入口與內部儀表板僅授予 `discover` 以讀取名片，無須申請配給。

Worker 需申報並獲部署端依節點、Project 和模型路由核准 `layered_load` 與 `gateway_tools_only`，才能領取本範例的任務。以 CA-3 schema 設定模型的結構化輸出。模型只支援文字輸出時，Worker 應在產生可讀結果前驗證 JSON。驗證失敗時以既有 `failed` 結束任務，消費端收到 `execution_failed`。 [節點能力核准](../../docs/guides/agent-resource-policy.md#部署與節點核准) · [任務狀態契約](../../contracts/http-v1.md#消費端)

宿主送件前先遮罩個資，只提供已核准的功能、卡片及唯讀查詢候選。結果通過 CA-3 schema 與候選 ID 白名單檢查後，才顯示回覆或以終端使用者身分查詢。收到 `scope: "out"` 時，依 `handoff` 提供真人客服管道。 [消費端串接指南](../../docs/guides/consumer-integration.md)

## 執行產品 Web 後端（EG16／AT-28）

[範例程式](cmd/web/main.go) 只監聽本機，透過標準 HTTP 呼叫核准的兩個 A2A HTTP+JSON 基底。瀏覽器或 curl 只使用產品帳密。請用合成資料，產品登入採 HTTP Basic，每次請求都要驗證。正式環境需改接產品登入、個資遮罩與權杖更新機制。

這個 Web 範例另有報表任務。請為服務 Key 或委派 OAuth 所屬的每個 Access Client，在同一 Project 分別為 support 與 report [指定唯一有效預設配給](../consumer-registration/README.md#標準協定與-worker)。OAuth 還須符合原 Project、主體和 scope。準備兩個別名的對應 Worker，契約見 [publishCustomerTargets](../../integration/customer_assistant_host_test.go)。兩者皆允許補件與取消，成功時交付 `answer` 的單一 JSON data part。

- 客服接收 `text` 和固定的 `feature_candidates: ["policy-documents"]`。需要補件時 Worker 回 `waiting_input`。後端依 CA-3 驗證成果，只接受文件匣連結、空卡片及指定的真人轉接回覆。產品收到 `handoff: "chatweb"` 後開啟自己的真人客服管道。
- Whippet 類長任務先接收 `text`，Worker 回 `waiting_input` 等待對話擁有者核准。後端只在核准操作送出 `{"approved":true}`，Worker 續跑後交付 `{"report":"合成報告內容"}`。此流程只示範產品內確認，遇到 `TASK_STATE_AUTH_REQUIRED` 需另外走身分授權。

在後端環境設定 `ALICE_PASSWORD`、`BOB_PASSWORD`。服務模式設定 `GATEWAY_API_KEY`，委派模式改用不同使用者的 `ALICE_TOKEN`、`BOB_TOKEN`，兩種設定擇一。依[消費端契約](../../contracts/agent-consumers.md)授予兩個別名的 discover、invoke、read、resume、cancel。從儲存庫根目錄執行，將網址換成名片上的完整基底。兩個網址須使用相同 Gateway 前綴及同一個專案識別值。

```sh
export PRODUCT_TENANT=demo PRODUCT_STATE="$HOME/.corgi-demo-state"
export SUPPORT_URL=https://gateway.example/v1/projects/policyholder-support/agents/support/http
export REPORT_URL=https://gateway.example/v1/projects/policyholder-support/agents/report/http
go run ./examples/customer-assistant/cmd/web
```

另一個終端機執行下列操作，curl 會提示輸入產品密碼。每次新對話請換新 ID。先 GET 查看進度，等狀態為 `TASK_STATE_INPUT_REQUIRED` 再補件或核准。完成後 GET 取件。需要中止時，對未完成的對話執行最後一行，再 GET 確認終態。

```sh
base=http://127.0.0.1:8090/conversations
curl -u alice --json '{"text":"在哪裡看文件？"}' "$base/chat1/support"
curl -u bob -i "$base/chat1"  # 404
curl -u alice "$base/chat1"
curl -u alice --json '{"text":"請轉真人"}' "$base/chat1/supplement"
curl -u alice "$base/chat1"
curl -u alice --json '{"text":"整理合成報告"}' "$base/job1/report"
curl -u alice "$base/job1"
curl -u alice --json '{}' "$base/job1/approve"
curl -u alice "$base/job1"
curl -u alice --json '{}' "$base/job1/cancel"
```

單行程示範每段對話可送件一次、補件或核准一次。重啟沿用相同租戶、狀態目錄與身分設定，重新登入後 GET 原對話。後端保存歸屬、目標、任務關聯、操作 ID、輸入摘要及核准狀態，不保存權杖或成果。送件回應遺失時重送同一路徑和本文，變更內容回 409。已完成卻無可讀成果時 GET 回 410，不自動重派。切換租戶或認證模式請分開狀態目錄。

## 驗證

從儲存庫根目錄執行。設定 `GATEWAY_TEST_DATABASE_URL` 指向隔離的 PostgreSQL 測試環境，測試會從 Flyway 範本複製資料庫。客服基準驗證 Harness 與 CA-3 schema 一致、三個 Project 取得同一組平台案例、三個 Project 拒絕寫入領域指示、衝突的 Skill 發布受阻、修正後全數通過可發布，以及保戶 Skill 掛載與合成宿主送件。 [整合驗收環境](../../integration/README.md#本機執行)

```sh
go test -count=1 ./examples/customer-assistant/...
go test -count=1 -v ./integration -run '^TestCustomerAssistant(Baseline(Schema)?|AT28)$'
./integration/rudy.sh CA-6
```

範例單元測試以合成 HTTP 回應驗證重送、成果過期與白名單。AT-28 使用合成登入、IdP 與 Worker，經 Gateway 驗證服務及委派身分、跨使用者拒絕、重啟重連、交接、補件、核准、取消與報告取件。客服基準使用合成 Provider。實際客服模型的 Answer、正式 Worker 的 schema 拒絕及宿主的真人轉接需在產品環境驗收。
