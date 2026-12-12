# 遠端 Agent 管理與 AT-06

路徑以 `/v1/admin` 開頭。公司目錄與 Project 分配沿用 `platform.policy.write`。授權須有該 Workspace 的 `provider.grant.write`。Project 查詢沿用該範圍的 `agent.write`。使用具名管理者，身分由 Gateway 驗證。

## 登錄

`POST /company-agents` 回 201。省略 `kind` 或指定 `managed` 走受管流程。遠端請求範例如下。

```json
{
  "id": "summary-remote",
  "name": "摘要服務",
  "kind": "remote",
  "enabled": true,
  "capability": "summary",
  "remote": {
    "card_url": "https://upstream.example.invalid/.well-known/agent-card.json",
    "credential_ref": "SUMMARY",
    "connection_mode": "direct",
    "timeout_seconds": 60,
    "cost_policy_id": "per-task"
  }
}
```

省略 capability 時採用 id。逾時為 1～300 秒。未用認證時省略 credential_ref。不得傳入模型、工具、技能、資源、計價金額、目的地清單或權杖。啟用目錄項目不會自動核准、授權或發布。

獨立 Gateway 的 direct 模式以 `GATEWAY_REMOTE_TARGETS` 設定 JSON，例如 `{"https://upstream.example.invalid/.well-known/agent-card.json":{"allowed_endpoints":["https://upstream.example.invalid/a2a"],"credential_ref":"SUMMARY","cost_policy_id":"per-task","pricing":{"kind":"free"}}}`。範例憑證由環境變數 `GATEWAY_REMOTE_TOKEN_SUMMARY` 注入，僅傳往設定的名片與端點，不跟隨轉址。內嵌模式使用 `Config.RemoteConfig`。RemoteConfig 以完整 HTTPS Card URL 為鍵，不接受使用者資訊、查詢字串或片段。每個 RemoteTarget 設定下列欄位，服務期間唯讀。

- `ConnectionMode`、`CredentialRef`、`CostPolicyID` 須與登錄值完全一致。由宿主將成本政策解析為 `Pricing`（沿用 free 或 fixed）。
- `AllowedEndpoints` 列出該名片允許宣告的完整 HTTPS 介面 URL。registry 拒絕重新導向及任何未允許的介面。依名片順序選第一個支援的 A2A 介面。
- `Client` 由宿主配置 TLS 與上游認證。使用憑證或 connector 時須提供專用 Transport。connector 只能透過受管連線傳送，無可用通道時不得配置直連替代。空設定拒絕存取。

## 同步、覆核與分配

Gateway 啟動時及每分鐘檢查已啟用、在本機信任設定內的遠端 Agent。以 10 分鐘為自動重查間隔，透過共用資料庫中的探測紀錄協調多實例。連線失敗時仍遵守間隔。手動同步可立即重查。兩種探測共用健康檢查與差異判定，均不自動核准版本。

下表以 B 代表 `/company-agents/{agent_id}`，W 代表 `/workspaces/{workspace_id}`，P 代表 `W/projects/{project_id}`。

| 請求 | 主體與結果 |
| --- | --- |
| GET /company-agents、GET B | 清單提供摘要。詳情另含 remote 設定、credential_configured、health、sync_status、last_success_at、incompatible、discovered_revision、approved_revision、approved_by、candidate。只回報是否設定憑證。 |
| PATCH B | `{"enabled":true}` 只切換啟用狀態。連線與成本設定於登錄時固定。 |
| POST B/sync | 空主體或 `{}`。此版在請求內完成探索，回 202 與 sync_id、sync_status。成功另回 discovered_revision。失敗記錄 unhealthy、failed，保留上次成功時間及既有候選與核准版。 |
| POST B/approve | `{"expected_revision":1,"digest":"<候選 SHA-256>" ,"reason":"已核對介面與輸出結構","contract":{…}}`。contract 必填，依[發布契約](project-workbench-publication.md)填入，能力須相符，逾時與串流不得超出遠端設定。須由登錄者及該次同步者以外的具名管理者送出。只接受最近成功且健康的候選。回 200 與 approved_revision、approved_by。 |
| GET W/agent-grants/{agent_id} | 以 Workspace 的 `provider.grant.write` 查詢。回傳 workspace_id、agent_id、enabled、revision。已登錄但尚未授予的遠端 Agent 回 200、false 與版號 0。 |
| PUT W/agent-grants/{agent_id} | `{"enabled":true,"expected_revision":0,"reason":"核准使用"}`。首次填 0，後續填上次回傳的 revision。撤權送 false，保留既有分配並阻擋重新分配。 |
| PUT P/agents/{agent_id} | `{"remote_revision":1}`。須有有效授權、Project 政策允許該能力、目錄啟用且健康相容，並固定目前核准版。不得混填本機設定。 |
| GET P/agents、GET P/agents/{agent_id} | 回傳分配版號、remote_revision、grant_enabled 與目錄摘要，不揭露名片與連線資訊。 |

目錄 revision、遠端候選版號、Workspace 授權版號及 Project 分配版號各自計數。每次成功探索新增不可變候選。candidate 內含 digest、endpoint、protocol_version、card 與 diff。diff.changes 為相對核准名片有異動的最上層欄位。失聯、初次探索或名片變更時保守標示 incompatible，阻擋新分配。重新探索取得相同核准內容可恢復。核准只更新遠端核准指標，既有 Project 與發布版仍固定原版本。

格式錯誤回 400，未登入回 401，權限不足、自核或目的地不符回 403，越界或查無授權回 404。過期版號或摘要回 409 version_conflict，未核准、失聯或待覆核回 409 invalid_state。

## AT-06 驗收邊界

設定具 CREATEDB 的測試資料庫與 Flyway 後執行 `go test ./internal/gateway -run '^Test(RemoteDestinationBinding|PostgresRemoteAgentAT06|PostgresCompanyAgentManagement)$' -v`。確認不需模型或 Worker，模擬 503、恢復、streaming 與 outputSchema 改變，驗證自核、過期覆核、跨 Workspace、撤權及固定版號。

此處的 approve 只覆核探索候選。業務契約預檢、發布與派送須另外檢查指定版本、當前授權及健康狀態，交付前依發布版 Schema 驗證結果。單靠最新核准指標無法證明舊發布版仍相容。週期排程、Connector 實機連線與不相容結果攔截由整合驗收涵蓋。

## 遠端費用與對帳

`GET /v1/admin/costs?source=remote` 依可見範圍列出預留及結算，remote 欄位包含價格、用量、來源與對帳狀態。未知用量維持 null。具預算寫入權限者確認外部收據後可送 `POST P/remote-cost-reconciliations`，例如 `{"attempt_id":"attempt-example","dispatch_id":"dispatch-example","usage_count":"12"}`。同值重送不重複計費，衝突數值拒絕。尚未確認是否送達的任務不以補登用量解除。
