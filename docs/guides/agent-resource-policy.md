# 平台 Harness 與 Skill 政策操作指南

平台政策決定哪些 Project 能選用資源、必須載入哪一版，以及工作執行時的限制。資源內容與政策分別發布，兩者的版號可在 Project 的生效清單與任務設定核對。 [資源庫操作](agent-resources.md) · [政策契約](../../contracts/agent-resource-policy.md) · [Runtime v2 契約](../../contracts/agent-resource-runtime-v2.md)

## 發布政策與調整 Project 選擇

1. 用具名平台管理者帳號登入，在公司層級的「Harness 與 Skill」開啟已發布資源，選「適用 Project」及「建立政策草稿」。只開放指定 Project 時，將平台基準保留為「不開放」，再用「選擇 Project」與「新增例外」加入各 Project。每條開放規則都要選一個已發布的固定資源版本。適用條件同時指定 Agent 和能力時，兩者都須符合。
2. 填寫變更原因代碼，儲存後按「執行預檢」。核對新增、移除、強制、衝突、待更新設定及可見明細。修正阻擋項目後重新儲存並預檢。請另一位未參與草稿編輯的具名平台管理者開啟同一個「適用 Project」頁面，確認預檢與固定版，填寫原因代碼並按「核准政策草稿」。
3. 重新整理政策後按「發布已核准政策」，核對生效政策版號。以「政策狀態」篩選強制啟用，可從同一張表查看必用的 Project 和各自固定版。需要升版時，另發一版政策指向新資源版本。一般發布供新送件使用，已入列任務與一般重試沿用原快照。
4. 具備完整 Project 管理權的具名帳號可在該 Project 的「Harness 與 Skill」看「Project 生效資源」。強制項標示「由平台鎖定」。可選用或預設啟用的項目可按「調整選擇」，選擇「繼承」、「整案啟用」或「整案停用」並填寫原因代碼。Project 自有項目在同一清單標示來源，可透過「管理自有資源」編輯。

## 部署與節點核准

先備份現有設定和 PostgreSQL，部署含 024–027 遷移、可讀舊快照的 Gateway，以及相容的管理台與 Worker。`GATEWAY_ADMIN_CONFIG` 的 `agent_resource_policy_enforcement_enabled` 預設為 `false`。確認送件、派工、工具、附件和結果等入口都已部署政策閘門，再於服務同一範圍的 Gateway 一致設為 `true`。啟用後，新建 Project 以 `enforced` 繼承平台基準。既有 Project 在完成個別遷移前沿用既有委派，啟用後新建的平台資源預設不開放。 [執行閘門盤點](../requirements/agent-resource-policy/enforcement.md)

將以下欄位合併至既有 `GATEWAY_ADMIN_CONFIG` JSON。範例核准受管節點於 `p5-qa` 的 `qa` Workspace 使用 `gateway` 模型路由，支援分層載入與 Gateway 驗證結果。

```json
{
  "agent_resource_policy_enforcement_enabled": true,
  "agent_resource_policy_host_approvals": [
    {
      "node_id": "p5-qa-worker",
      "project_id": "p5-qa",
      "workspace_id": "qa",
      "model_route": "gateway",
      "runtime_capabilities": ["layered_load", "gateway_verified_finish"]
    }
  ]
}
```

- 先核發節點並核對既有 Project／Workspace、模型路由與資源池配置。每筆核准精確對應一組節點、Project、Workspace 和模型路由。同一筆核准與節點的當前申報都須涵蓋任務所需能力。調整或撤銷核准後，重啟服務該範圍的 Gateway 並確認各實例讀到同一設定。
- `layered_load` 為 manifest v2 的基本要求。須限制工具時，需要實際把工具出口收斂到 Gateway 再核准 `gateway_tools_only`。要求 `egress_isolation` 時，由部署者驗證實際外連隔離。必要步驟使用 `gateway_verified_finish`，由節點向 Gateway 提交候選輸出。節點的 register／heartbeat 會協商 manifest 並申報能力，部署核准仍由 Gateway 設定決定。
- 從「執行節點」核對報到與申報，並從「Agent 任務」核對等待原因、attempt 與載入回執。`resource_policy_host_not_ready` 表示派工找不到符合政策能力的節點。檢查實際申報、部署核准及 Project／Workspace、模型路由與套件條件。僅要求分層載入的任務可由符合條件且已核准的外部 MCP 接件。 [節點設定](../../runtime/README.md) · [Worker MCP 操作](worker-mcp.md)

## 部署可信遮罩 profile

`redact_literals` v1 是由 Gateway 執行的必要步驟。部署者透過 PostgreSQL 安裝不可變的 profile 版本，並逐 Project 核准。具名平台作者在政策中只填步驟代碼、遮罩規則代碼及版號。Gateway 在預檢與執行期間驗證 profile 核准與摘要。

以下為隔離 QA 範例。先建立 `p5-qa` Project 並套用 027 遷移，再以部署身分在 Gateway 使用的 schema 執行。範例的 SHA-256 對應合成字串 `p5-fixture-secret`。實際設定從受控的部署資料取得字串，以 UTF-8 位元組排序，使用 `corgi-agent-resource-redaction-profile-v1\n` 前綴，逐筆加上位元組長度、TAB、字串與 LF 後計算摘要。 [Profile 格式與限制](../../contracts/agent-resource-runtime-v2.md#gateway-工具與必要步驟)

```sql
BEGIN;
SELECT pg_advisory_xact_lock(741409, 1);

INSERT INTO gateway_agent_resource_redaction_profiles
  (profile_id, profile_revision, profile_sha256, literals)
VALUES
  ('p5-qa-redact', 1,
   'f790db0645b9a5946da5818bcbc632f8c9b32359fccd698faa62cb05f092b142',
   ARRAY['p5-fixture-secret']);

INSERT INTO gateway_agent_resource_redaction_profile_approvals
  (project_id, profile_id, profile_revision, approved_at)
VALUES ('p5-qa', 'p5-qa-redact', 1, CURRENT_TIMESTAMP);
COMMIT;
```

在該 Project 的政策例外選「新增必要步驟」，例如步驟代碼 `mask-fixture`、規則 `p5-qa-redact`、版本 `1`。預檢及覆核後發布。以合成資料送件，確認同一個 attempt 有載入回執與步驟證據，原送件使用者可從 `GET /v1/tasks/{task_id}/result` 讀取已遮罩的結果。驗證證據時比對政策版、profile 版、輸入與輸出摘要及租約。更新字串時安裝新版本，再發布政策指向新版。需要撤銷時，在同一 advisory lock 的交易中，按 Project、profile 與版本將核准列的 `revoked_at` 設為目前時間。遮罩依精確字串比對，請以實際資料格式驗證規則涵蓋的內容。

## 遷移既有 Project

1. 從 `GET /v1/admin/projects/{project_id}/effective-agent-resources` 讀取 `mode` 和 `migration_version`。現有 `legacy` Project 初始版通常為 `0`。完整 Project 管理權的具名操作者呼叫 `POST /v1/admin/projects/{project_id}/agent-resource-policy-migration/preview`，送出 `{"expected_migration_version":0}`，實際值以目前讀到的版號為準。這份預覽供影子比對，原委派繼續服務既有 Project。
2. 用回傳的 `preview_id` 開啟 `GET /v1/admin/projects/{project_id}/agent-resource-policy-migration/preview/{preview_id}`，照 `next_cursor` 讀完差異。核對現行使用與已委派的版本、目標固定版、移除、增補、`blockers` 及 `eligible_node_count`。一項資源有多個既有固定版時，先修正分配或分段遷移。確認原本停用或未委派的項目有無被明確核准開放，並用節點心跳確認目前就緒狀態。
3. 由另一位具名平台管理者讀取該預覽，確認部署已就緒且阻擋項目已排除，再於 15 分鐘內用 `POST /v1/admin/projects/{project_id}/agent-resource-policy-migration/activate` 啟用。送出該預覽的 `preview_id`、`preview_digest`、`expected_migration_version`，以及 `reason` 和 `idempotency_key`。依賴變更或預覽過期時重跑預覽並重新核對。回執會記載兩位操作者與新模式版號。
4. 重新讀取生效資源，確認模式為 `enforced`、版號遞增且清單符合預覽。比較遷移前後的既有任務與新送件，從「Agent 任務」的「Agent 設定」核對送件快照、版號、摘要及各 attempt 的載入與步驟證據。再核對鄰近 Project 的可見範圍與版本。 [遷移 API](../../contracts/agent-resource-policy.md#遷移與向前相容)

## 緊急封鎖與回退

- 需要即刻停止某份資源時，在政策頁的「緊急封鎖」指定全部或個別 Project、填寫原因並確認。保存封鎖 ID，追蹤排隊阻擋、結果撤銷及個別 attempt 的取消狀態。以節點回報的 `cancel_confirmed` 確認原租約已回收。外部宿主斷線時追蹤 `cancel_requested`，並循既有維運流程處理已離開平台的資料及副作用。
- 回退作者功能時，暫停政策寫入並維持既有 Gateway 閘門、已發布政策和封鎖紀錄。要回復原有政策效果，以仍可用的資源版建立新政策，重新預檢並雙人覆核。解除緊急封鎖時，在草稿明列原封鎖 ID 並提供涵蓋原強制範圍的替代規則。原任務、租約及結果維持各自的撤銷紀錄。
- 必須降版執行端時，先停止受影響 Project 的新送件與新派工。由相容版本排空執行中工作，或取消並核對租約回收。降版前隔離該範圍的派工與交付流量，保留可讀受管快照並能執行原政策與封鎖的 Gateway。`enforced` Project 的切換為單向，關閉 readiness 只用於阻止新的模式啟用。回退演練應實測受管任務仍受保護或已停止派工與交付。

## PM 驗收重播

從已合併 P0–P4 的工作樹建置 Gateway 與管理台。備妥 `openssl`、專案的 Python Playwright 環境及 Chromium 或 Chrome，再把 `GATEWAY_DATABASE_URL` 指向既有的隔離測試資料庫或空白 schema。腳本沿用 EA8，在 loopback 的臨時連接埠啟動合成 OIDC issuer 與實際 Gateway，並在 `/corgi/` 測 1280 與 1440 寬度。 [專案瀏覽器環境](../../ui/README.md#真實-gateway-驗收)

```sh
p5_evidence_dir=$(mktemp -d)
go build -o "$p5_evidence_dir/gateway" ./cmd/gateway
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
python ui/scripts/agent_resource_policy_acceptance.py \
  --gateway-bin "$p5_evidence_dir/gateway" --browser-channel chrome \
  --evidence-dir "$p5_evidence_dir/screenshots"
```

使用 Playwright 配套 Chromium 時可省略 `--browser-channel chrome`，並依專案配置設定 `PLAYWRIGHT_BROWSERS_PATH`。瀏覽器驗收記下寬度、固定資源版、政策版、Project 選擇與隔離結果。另在站點的獨立 QA 範圍演練遷移、Worker 相容性、必要步驟驗證、緊急封鎖與回退。PM 將實際 commit、Gateway／Worker 版本、政策與資源版本、task／attempt、節點心跳及結果填入驗收矩陣。驗收資料使用合成內容，證據保存中繼資料與去識別化畫面。 [驗收矩陣](../requirements/agent-resource-policy/acceptance.md)
