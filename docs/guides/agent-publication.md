# 從公司 Agent 到 Project 發布

以摘要服務為例。先依 [Gateway 啟動設定](../../README.md#啟動獨立服務)準備公開 HTTPS 基底與成果儲存。用兩個不同的具名管理帳號登入，透過 `GET /v1/admin/session` 核對動作及範圍。管理請求使用各自的管理會話和 JSON，勿共用 bootstrap 憑證覆核。[管理登入](../../contracts/http-v1.md#管理登入與設定) · [OpenAPI](../../contracts/openapi-v1.json)

下文以 `A=/v1/admin`、`W=A/workspaces/notes`、`P=W/projects/{正式ID}` 表示路徑。先用 `POST A/workspaces`、`POST W/projects` 建立範圍。建立專案可送 `{"name":"Notes","slug":"notes"}`，以回應的 `id` 填入管理路徑。請在 Project 上限和政策開放 `summary` 能力及所需容量。以下範例假設全新 Project。既有 Project 更新時務必保留完整清冊。

## 先定義業務契約

將下列 JSON 存成 `contract.json`，供後面的 jq 指令讀取。用合成輸入 `{"text":"週五完成報告"}` 測試上游，成功輸出應有字串欄位 `summary`。核對錯誤處理、保存期限與副作用，名片宣告 JSON 並不足以確認相容。

```json
{
  "contract_id": "summary", "version": 1,
  "input_schema": {"type":"object","required":["text"],"properties":{"text":{"type":"string"}}},
  "output_schema": {"type":"object","required":["summary"],"properties":{"summary":{"type":"string"}}},
  "semantics": {"capability":"summary","result":"繁體中文摘要"},
  "capabilities": {"streaming":false,"multi_turn":false,"input_required":false,"cancel":true},
  "side_effects":"none", "idempotency":"required", "timeout_seconds":30,
  "retention":{"mode":"timed","seconds":600}
}
```

同一 Project 的契約 ID 與版號固定內容。修改結構或語意時升版。四項能力都要明列，僅承諾已實測的功能。依資料政策改用 `metadata_only`（交付後清除內容）或經核准的 `persistent` 時，移除 `seconds`。受管文字或檔案另在 `semantics.artifact_media_types` 列出核准類型。[發布與相容性規則](../../contracts/project-workbench-publication.md#正式別名發布)

## 路徑一　遠端 A2A 服務

遠端不需要本機模型與 Worker。先設定專用目的地及費率，再登錄。以下為獨立 Gateway 直連設定，請以實際名片與宣告的所有介面 URL 替換範例。另由機密管理服務注入 `GATEWAY_REMOTE_TOKEN_SUMMARY`，重啟 Gateway。上游無需認證時兩處都省略 `credential_ref`。

```sh
export GATEWAY_REMOTE_TARGETS='{"https://upstream.example.invalid/agents/summary/.well-known/agent-card.json":{"allowed_endpoints":["https://upstream.example.invalid/agents/summary/http","https://upstream.example.invalid/agents/summary/a2a"],"credential_ref":"SUMMARY","cost_policy_id":"summary-free","pricing":{"kind":"free"}}}'
```

隔離網段先依 [Connector 部署](../../deploy/outbound-sessions/connector.md)配置 `GATEWAY_CONNECTORS`、路由憑證及允許的目的地。在上述項目加 `"connector_route":"east"`，下方登錄改為 `"connection_mode":"connector"`。上游權杖由隔離端載入。連線失效時檢查路由與 session，不切換到直連。

1. 具 `platform.policy.write` 的管理者用 `POST A/company-agents` 登錄以下內容，預期 201。連線模式、憑證參照與成本政策須符合部署設定，不傳實際憑證。

```json
{
  "id":"summary-remote","name":"遠端摘要","kind":"remote","enabled":true,"capability":"summary",
  "remote":{
    "card_url":"https://upstream.example.invalid/agents/summary/.well-known/agent-card.json",
    "credential_ref":"SUMMARY","connection_mode":"direct","timeout_seconds":60,"cost_policy_id":"summary-free"
  }
}
```

2. 令 `B=A/company-agents/summary-remote`。送 `POST B/sync` 和 `{}`，202 後用 `GET B` 檢查 `remote.health`、`sync_status`、`last_success_at` 及 `candidate` 的介面、協議、名片、`diff.changes`。驗證上游拒絕錯誤憑證、取消及實際輸出。將詳情回應存為 `detail.json`。
3. 由未參與登錄與該次同步的另一位具名管理者核對健康候選，以下列指令產生 `POST B/approve` 的本文。核准後記下 `approved_revision`。若摘要或版號過期，重新讀取並審查。失聯或名片改變時先排查 `incompatible`，勿自動核准。

```sh
jq --slurpfile c contract.json '.remote | {expected_revision:.discovered_revision,digest:.candidate.digest,reason:"已核對端點、合成結果及保存期限",contract:$c[0]}' detail.json
```

4. 具 Workspace `provider.grant.write` 者先用 `GET W/agent-grants/summary-remote` 讀取 `revision`。以下為首次授予，修改時須帶入剛讀取的版號。以 `PUT W/agent-grants/summary-remote` 送 `{"enabled":true,"expected_revision":0,"reason":"開放摘要測試"}`。保存回應的 grant `revision` 供下次異動使用。
5. 具 `platform.policy.write` 者以 `PUT P/agents/summary-remote` 送 `{"remote_revision":1}`，將 1 換成實際核准版。不得混入模型或本機資源。同步與核准都不會更新既有分配或發布。[遠端管理契約](../../contracts/remote-agents.md)

## 路徑二　受管 Agent

1. 依 [Provider 契約](../../contracts/workbench-providers-v1.md)用 `PUT A/providers/notes-provider` 登錄啟用的 OpenAI 相容服務、API 基底及專用憑證，首次 `expected_version` 為 0。用 `POST A/providers/notes-provider/sync` 同步，從 `GET A/providers/notes-provider/models` 確認 `assistant` 已啟用、在清冊中且允許 `gateway` 路由。
2. 用 `PUT W/provider-grants/notes-provider` 送 `{"enabled":true}`，從 `GET W/models` 確認配對。Project 政策和上限須允許模型、資源池與模型請求額度。依 [Manager](../../deploy/nodes/manager.md) 或 [Worker](../../deploy/nodes/worker.md) 核發節點身分並確認報到，能力與模型名稱改為本例值。需工具時另做 [MCP 綁定覆核](../../contracts/mcp.md#綁定審核與撤銷)。
3. 以 `POST A/company-agents` 建立以下項目。`node_direct` 改由節點保存模型憑證。`external` 則須綁定在線的 MCP Manager Provider 與其模型，`model_requests` 設為 0。[節點路由](../../contracts/agent-nodes-v1.md)

```json
{
  "id":"summary-managed","name":"受管摘要","kind":"managed","enabled":true,"capability":"summary",
  "provider_id":"notes-provider","model_id":"assistant","model_route":"gateway","model_requests":1,
  "harness":"僅輸出含 summary 字串的 JSON 物件。","tools":[],"skills":[],"pricing":{"kind":"free"}
}
```

4. 用 `PUT P/agents/summary-managed` 送 `{"allow_project_customization":false}`。受管分配依已授權的 Provider 建立初始 Agent grant，不覆寫停權。上節的 `agent-grants` 寫入端點僅接受遠端 Agent。確認 Worker 在 `output_required` 時直接提交符合契約的 JSON 候選成果，按需設定 [Gateway 驗證結果與節點能力](agent-resource-policy.md)。

## 雙人覆核與發布

1. 用 `GET P/agents/{agent_id}` 讀回所選分配，存為 `assignment.json`。用 `GET P/publication` 讀現行版，已確認範圍正確且首次尚未發布時以 0 為基準。下列 jq **只適用首版單一目標**，產生 `POST P/publication/drafts` 的完整本文。遠端固定核准版，受管固定公司版，兩者都固定分配版。

```sh
jq --slurpfile c contract.json '
  .agent_id as $id |
  (if .remote_revision then {remote_revision:.remote_revision}
   else {company_revision:.agent.revision} end) as $pin |
  {base_revision:0,change_reason_code:"initial_release",settings:{
    direct_agent_ids:[$id],groups:{},
    agents:{($id):($pin + {assignment_revision:.revision,contract:$c[0]})},
    aliases:[{target:{type:"agent",id:$id},alias:"notes-summary",tool_name:"notes_summary",contract:$c[0]}]
  }}' assignment.json
```

2. 若發布 Group，在 `agents` 固定每位成員及其契約，`groups` 可填 `{"team":{"strategy":"ordered","agent_ids":["summary-managed","summary-remote"]}}`。僅發布此 Group 時 `direct_agent_ids` 為空陣列，別名項的 `target` 改為 `{"type":"group","id":"team"}`。混合 Group 不掛載 Group 資源。契約內容須一致，互動能力取交集。每個直呼及 Group 各有一筆別名，別名及工具名各自在 Project 內唯一，其他專案可使用同名別名。漏列別名會影響現有服務。
3. 兩位管理者都需該 Project 的 `release.publish`。記下 201 回應的 `draft_id` 與 `draft_version`。對 `P/publication/drafts/{draft_id}` 依序 POST `/preflight`、`/approve`、`/publish`，每次送 `{"expected_draft_version":1}` 並換成當版數值。先檢查 `target_checks`，由提案人及編輯者以外的具名管理者核准。依賴改變或 409 時重新核對版本、更新草稿、預檢與覆核。
4. 讀回 `GET P/publication` 的 `publications[]`。將 `card_path`、`http_path`、`jsonrpc_path` 各接在公開基底與一個斜線後方，保留部署前綴。確認名片位於 `/v1/projects/{正式ID}/agents/{alias}/.well-known/agent-card.json`，兩個介面也在同一專案和別名下。交付完整網址、專案 MCP URL（`/v1/projects/{正式ID}/mcp`）、工具名、契約、合成樣本與[消費端授權方式](consumer-integration.md)。別名消失時先查發布內容、成員啟用、健康及有效授權。

## 切換 Project、Agent 與 Group

1. 以具名管理身分（`settings.read` 或 `release.publish`）讀取 `GET P/availability` 或 `GET P/publications/{alias}/availability`。核對 `projectId`、`enabled`、`affectedAliases`，後者另核對 `kind`、`targetId`。停用 Agent 前確認哪些 Group 會少一名可用成員。
2. 在相同路徑 PUT `{"enabled":false,"revision":42}`，替換成剛讀取的版本。專案需 `project.write`，Agent 或 Group 需 `release.publish`。409 時重讀並再次確認。恢復使用最新版本及 `enabled:true`。封存才使用 `PUT P/status` 與 `{"status":"archived","reason":"結束服務"}`，此操作不可逆。
3. 用消費端憑證讀 `GET /v1/projects/{project}/availability`，分別核對開關與實際可用性。先關閉 A 的摘要 Agent，再停用及恢復 A，該 Agent 應保持停用。B 的同名 Agent 全程可呼叫。獨立關閉 Group 不變更成員開關，恢復後仍需合格成員。

## 變更與撤權演練

- 使用各自授權的 Web 後端和 AI Agent 跑同一輸入，核對輸出 Schema、實際成員、版本、費用與稽核。再以另一 Project 測試拒絕。驗證替換時讓同一 Group 換用另一種相容成員，重新發布並沿用原別名與工具名。
- 遠端以原 grant 路徑送 `{"enabled":false,"expected_revision":1,"reason":"停止測試"}`，填入最近 grant 版本。受管單一分配用 `DELETE P/agents/{agent_id}`，整個 Workspace 停用該 Provider 才用原 Provider grant 路徑送 `{"enabled":false}`。公司全面停用可 `PATCH A/company-agents/{agent_id}` 送 `{"enabled":false}`。
- 用舊名片與快取工具名再試，確認撤權成員沒有新派工。Group 尚有可用成員時查實際選路。對在途任務追蹤取消確認與收據，結果未知先對帳，未知用量不可記零。[遠端費用](../../contracts/remote-agents.md#遠端費用與對帳)
- 隔離測試庫需 Flyway、具 CREATEDB 的 `GATEWAY_TEST_DATABASE_URL` 與 Go 模組快取。從根目錄執行 `./integration/agent-gateway/run.sh B1` 驗證身分、登錄及發布，`./integration/run.sh workbench` 驗受管路徑。實際 IdP、Connector、外部上游與站點撤權另留驗收紀錄。
