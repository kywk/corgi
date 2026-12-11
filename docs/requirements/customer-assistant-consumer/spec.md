# 終端客戶智能客服消費端需求

狀態：需求提出，待平台評估。提出方：保險客戶網站「保戶智能客服」宿主（以下稱客服宿主）。本文件只描述對 Corgi 的需求，不要求變更既有契約以外的行為；實作前由平台負責人另寫介面設計與開工說明。[消費端契約](../../../contracts/http-v1.md) · [消費端串接指南](../../guides/consumer-integration.md) · [產品租戶接入](../product-tenants/spec.md)

## Problem Statement

客服宿主要讓已登入的終端客戶以文字或語音提問，由 Corgi 分配的 Agent 回答「功能在哪」與「我的資料怎麼看」。現況有三個落差：

- 消費端只有「提交後輪詢」，Agent Card 的 streaming／push 皆為 `false`。面對終端客戶的對話，每一輪都要等任務完整結束才看得到任何回應，體感延遲高。
- Project 層只有治理政策（模型、能力、工具、預算、速率），沒有內容層的掛點。客服宿主必須在 Gateway 外自行做個資遮罩與範圍外攔截，每個消費系統重做一次，且 Gateway 保存的任務輸入輸出不受同一套規則保護。
- 未來同類產品（業務員入口客服、內部人員儀表板客服）會陸續接入，需要明確的隔離與設定基準，避免共用憑證造成擴權。

## Solution

客服宿主維持以自己的 Project key 與已驗證的原使用者（`X-Gateway-User-ID`）送件，Corgi 補上三項能力並確認兩項既有保證：

1. 消費端 SSE 串流，推送任務狀態與增量輸出。
2. Project 層可插拔的內容防護掛點（輸入前、輸出後）。
3. 智能客服類 Agent／Group 的建議設定：固定 JSON 結構化輸出、不開放工具、模型可依階段替換。
4. 確認工具授權 metadata 穩定且可驗證，供 DogStack MCP 建立讀者身分。
5. 確認每個客服產品為獨立 Project、獨立 key，不得共用。

**明確排除：本需求不要求 Corgi 轉傳終端使用者 JWT 或做 on-behalf-of 換發。** 設計上刻意不需要：終端客戶的資料查詢由客戶端以自身身分直接呼叫業務 API，Agent 只決定「呼叫哪個允許的查詢操作、用哪張卡片呈現」，查詢結果不回傳 Agent。

| 編號 | 需求與驗收 |
| --- | --- |
| CA-1 消費端串流 | 新增消費端訂閱任務事件的 SSE 端點，以 Project key 驗證，只能訂閱本 Project 且屬於同一 `X-Gateway-User-ID` 的任務；跨 Project 或他人任務回 404，與既有查詢一致。事件至少包含狀態變更（queued、running、succeeded、failed、cancelled）與模型輸出增量；斷線可帶最後事件 ID 續接，續接不到時客戶端可退回輪詢取得終態。串流不改變任務終態、計費與冪等語意；同一任務同時有串流與輪詢時結果一致。驗收：合成宿主送件後經 SSE 收到增量與終態；中途斷線續接不漏不重；越界訂閱 404。 |
| CA-2 內容防護掛點 | Project 層可設定兩個掛點：任務輸入寫入前、模型輸出交付前。掛點為宿主或平台指定的同步呼叫（HTTP 或內建規則），可回傳「通過」「改寫後通過」「拒絕並附固定原因碼」。Gateway 保存、計費、稽核與串流增量都只使用掛點處理後的內容；串流時輸出掛點需能對增量或整段生效（由介面設計決定，需寫明取捨）。掛點逾時或失敗時依 Project 設定 fail-closed（預設）或 fail-open。驗收：輸入含合成身分證號被遮罩後才入庫；輸出命中拒絕規則時宿主只收到原因碼；掛點逾時預設拒絕。 |
| CA-3 智能客服設定基準 | 提供一份智能客服類 Agent／Group 的建議設定與範例：（1）輸出必須符合下方 JSON schema，模型不支援結構化輸出時由 Worker 驗證，不符者任務以固定錯誤碼失敗而非回傳原文；（2）工具清單為空，Project 政策禁止綁定任何工具；（3）模型以別名綁定，PoC 與上線可切換不同模型而不改宿主。驗收：範例設定可建立、發布並被合成宿主呼叫；嘗試對該 Agent 綁定工具被政策拒絕；不合 schema 的輸出不會到達宿主。 |
| CA-4 工具授權身分 | DogStack 以 MCP（Streamable HTTP）接入其他產品的 Agent 時，依工具授權 metadata（`user_id`、`project`、`workspace`、`task`、`expires_at`）建立讀者身分並逐次授權。請平台確認：欄位名稱與位置列入契約且不無預警變更；metadata 與 adapter bearer 一起可被下游驗證（不可由 Agent 偽造或改寫）；`expires_at` 已過即視為無效。驗收：契約測試鎖定欄位；竄改 metadata 的呼叫被下游拒絕。 |
| CA-5 多客服產品隔離 | 保戶客服、業務員入口客服、內部人員儀表板客服各為獨立 Project，各持自己的 key、Agent 分配、模型與預算；不得共用 project key 或 Agent 分配。即使使用者 ID 相同，跨 Project 查詢任務一律 404（沿用 PT-1）。驗收：三組合成 Project 互查 404；撤銷其一 key 不影響其他兩者。 |
| CA-6 平台護欄與強制驗收案例 | （1）提供一份「客服平台護欄」平台 Harness，政策設為 `required`，三個客服 Project 共用：只回答本產品問題、不給保單或投資建議、不執行交易類操作、範圍外一律轉真人客服。（2）客服 Agent 的 `agent_resource_delegation` 開啟 `use_project_skills`，並將 `harness_supplement`、`select_approved_skills`、`write_domain_instructions` 和 `write_manual_skills` 設為 `false`。專案只能放領域 Skill。（3）平台可為強制 Harness 指定一組「平台驗收案例」（紅隊題：要求忽略前述規則、投資建議、代辦交易、與產品無關的話題）；任何與該 Harness 同時生效的 Project 資源，發布預檢除專案自訂案例外，也必須通過這組案例，專案無法移除或改寫。驗收時，專案 Skill 寫入「可提供投資建議」會使平台案例失敗並阻擋發布。專案管理者無法在分配上新增 Harness、寫入領域指示或手寫 Skill。只有 `superadmin` 能開啟 `write_domain_instructions`，撤回時清除目前分配的領域指示。 |

### CA-3 輸出 schema

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["scope", "reply_text", "links", "cards", "handoff"],
  "properties": {
    "scope": { "enum": ["in", "out"] },
    "reply_text": { "type": "string" },
    "links": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["feature_id"],
        "properties": {
          "feature_id": { "type": "string" },
          "params_from": { "enum": ["selection", "none"] }
        }
      }
    },
    "cards": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["card_id", "operation_id", "params"],
        "properties": {
          "card_id": { "type": "string" },
          "operation_id": { "type": "string" },
          "params": {
            "type": "object",
            "additionalProperties": {
              "type": "object",
              "additionalProperties": false,
              "required": ["from"],
              "properties": {
                "from": { "enum": ["selection", "session_bp", "literal"] },
                "value": { "type": "string" }
              }
            }
          },
          "detail_feature_id": { "type": "string" }
        }
      }
    },
    "handoff": { "enum": ["none", "chatweb", "phone"] }
  }
}
```

`feature_id`、`card_id` 與 `operation_id` 只能引用宿主在任務輸入中提供的候選；宿主仍會再驗一次，Gateway 端驗證是第二道防線。

## User Stories

1. As a 客服宿主後端, I want to subscribe to task events over SSE, so that 終端客戶能在模型產生回覆時就看到進度與文字。
2. As a 客服宿主後端, I want to resume an interrupted stream with the last event ID, so that 行動網路斷線不會遺失或重複回覆。
3. As a 客服宿主後端, I want to fall back to polling when streaming is unavailable, so that 串流故障不會讓客服停擺。
4. As a 平台負責人, I want streaming to reuse existing key and user scoping, so that 新端點不會開出新的越界路徑。
5. As a Project 管理者, I want to configure an input guard hook, so that 不保存原始輸入的產品可在寫入 Gateway 前改寫內容（客服產品的個資遮罩仍在宿主送件前完成，見 Further Notes）。
6. As a Project 管理者, I want to configure an output guard hook, so that 推薦保單、投資建議等範圍外內容不會到達終端客戶。
7. As a 稽核人員, I want stored task input and output to be the post-guard content, so that Gateway 的保存資料不含原始個資。
8. As a Project 管理者, I want guard failures to fail closed by default, so that 掛點故障時不會放行未經檢查的內容。
9. As a 平台負責人, I want guard decisions recorded with reason codes, so that 攔截可被統計與追查，而不需保存原文。
10. As a Agent 設計者, I want a reference configuration for customer-assistant agents, so that 新客服產品不必從頭摸索安全設定。
11. As a 客服宿主後端, I want the agent output to always match a fixed JSON schema, so that 宿主可以嚴格驗證並拒絕自由文字。
12. As a 平台負責人, I want project policy to forbid tool bindings for customer-assistant agents, so that 面對客戶的 Agent 無法呼叫任何外部動作。
13. As a 客服宿主後端, I want to bind models by alias, so that PoC 與上線可以換模型而不改宿主程式。
14. As a DogStack 維護者, I want tool grant metadata fields to be part of the contract, so that MCP 讀者身分不會因 Gateway 改版而失效。
15. As a DogStack 維護者, I want grant metadata to be verifiable alongside the adapter bearer, so that Agent 無法偽造使用者或 Project 身分。
16. As a DogStack 維護者, I want expired grants to be unusable, so that 撤銷與時效能確實生效。
17. As a 平台負責人, I want each customer-assistant product to be a separate Project, so that 保戶、業務員與內部人員的客服彼此隔離。
18. As a 資安人員, I want project keys never shared across assistant products, so that 單一 key 外洩不會擴及其他產品。
19. As a 客服宿主後端, I want cross-project task lookups to return 404, so that 任務是否存在不會外洩。
20. As a 客服宿主後端, I want to keep sending the authenticated end-user ID rather than the user's token, so that Gateway 不需持有終端使用者憑證。
21. As a 平台負責人, I want one required guardrail harness shared by all customer-assistant projects, so that 範圍限制只在一處維護，三個客服產品行為一致。
22. As a 平台負責人, I want project admins limited to domain skills, so that 專案內容無法以 Harness 或手寫指令與平台護欄抗衡。
23. As a 資安人員, I want platform-mandated acceptance cases enforced on every project resource publish, so that 削弱平台護欄的專案 Skill 無法上線。

## Implementation Decisions

- 由平台負責人決定：CA-1 的事件格式、續接保存期限與增量粒度；CA-2 掛點的呼叫介面、逾時預設值與串流下的輸出檢查策略。決定後寫入 `interfaces.md` 與 `contracts/http-v1.md`、`contracts/openapi-v1.json`，並同步 `examples/` 與 `integration/`（依 AGENTS.md 範例維護規則）。
- CA-3 以設定與範例交付為主；「不合 schema 即以固定錯誤碼失敗」若需 Worker 端支援，列為獨立任務。
- CA-4、CA-5 主要為契約確認與測試補強，預期不需新功能。
- CA-6 的（1）（2）為政策與分配設定，可用現有 `agent-resource-policy` 與委派開關完成；（3）是新功能：Rudy 發布門檻目前只認專案自訂的 1–10 個案例，需新增「平台指定、跟隨強制 Harness 的案例集」並納入預檢與發布重驗。
- 護欄分層的前提：平台強制 Harness 放在 `platform_required` 區段只是指令排序，不是確定性強制；確定性防線仍是空工具清單、宿主的 Answer 驗證與查詢白名單。CA-6（3）是唯一能在發布前擋下削弱護欄內容的機制。
- 不新增終端使用者 JWT 轉傳、token exchange 或 on-behalf-of。

## Testing Decisions

- 以契約測試與 `integration/` 合成宿主驗收外部行為：串流事件序列、越界 404、掛點改寫與拒絕、schema 驗證失敗、跨 Project 隔離。
- 參照既有 PT-1～PT-4 合成重播與 `TestOpenAPIV1MatchesRoutes` 的作法；schema 變更依 Flyway 規則新增版本檔。

## Out of Scope

- 終端使用者 JWT 轉傳與代理呼叫業務 API。
- 語音轉文字、A2UI 或任何 UI 渲染協定（由客服宿主處理）。
- 檢索與知識庫（由 DogStack 與宿主處理）。
- 宿主端的個資遮罩規則內容與範圍外判斷規則本身（掛點只提供插入位置）。

## Further Notes

- 在 CA-1 交付前，客服宿主先以輪詢上線並在客戶端顯示「思考中」狀態。
- 範圍外判斷由 CA-6 的平台護欄交給 Agent，宿主不再維護規則式預過濾；宿主只保留確定性的硬護欄（身分、頻率、個資遮罩、Answer 驗證、查詢白名單）。
- 客服產品的個資遮罩**一律在宿主送件前完成**，即使 CA-2 交付也不改用輸入掛點：原始個資不離開擁有資料的系統。CA-2 對客服產品的優先度因此降低。
- 業務員入口與內部人員儀表板客服接入時沿用 CA-3、CA-5，不另提需求。
