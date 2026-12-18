# 平台 Harness 與 Skill 政策操作指南

平台政策決定哪些 Project 能選用資源、必須載入哪一版，以及工作執行時的限制。資源內容與政策分別發布，兩者的版號可在 Project 的生效清單與任務設定核對。 [資源庫操作](agent-resources.md) · [政策契約](../../contracts/agent-resource-policy.md) · [Runtime v2 契約](../../contracts/agent-resource-runtime-v2.md)

## 發布政策與調整 Project 選擇

1. 用具名平台管理者帳號登入，在公司層級的「Harness 與 Skill」開啟已發布資源，選「適用 Project」。只開放指定 Project 時，將預設保留為「不開放」，直接在各 Project 列選擇開放方式與固定版本。選「沿用預設」可移除原先的個別規則。Agent、能力條件和執行限制可在「進階設定」編輯。適用條件同時指定 Agent 和能力時，兩者都須符合。
2. 填寫變更原因代碼並儲存政策草稿，再按「執行預檢」。核對新增、移除、強制、衝突、待更新設定及可見明細。修正阻擋項目後重新儲存並預檢。請另一位未參與草稿編輯的具名平台管理者開啟同一頁，確認預檢與固定版，填寫原因代碼並按「核准政策草稿」。
3. 按「重新整理草稿」及「發布已核准政策」，核對生效政策版號。從「已發布的開放方式」篩選強制啟用，可查看必用的 Project 和各自固定版。需要升版時，另發一版政策指向新資源版本。一般發布供新送件使用，已入列任務與一般重試沿用原快照。
4. 具備完整 Project 管理權的具名帳號可在該 Project 的「Harness 與 Skill」看「Project 生效資源」。強制項標示「由平台鎖定」。可選用或預設啟用的項目可按「調整選擇」，選擇「繼承」、「整案啟用」或「整案停用」並填寫原因代碼。Project 自有項目在同一清單標示來源，可透過「管理自有資源」編輯。

## 部署與節點核准

政策一律強制執行：每個 Project 皆繼承平台基準，新建的平台資源預設不開放。送件、派工、工具、附件和結果等入口都經過政策閘門。 [執行閘門盤點](../requirements/agent-resource-policy/enforcement.md)

將以下欄位合併至既有 `GATEWAY_ADMIN_CONFIG` JSON。範例核准受管節點於 `qa` Workspace 的 `p5-qa` Project 使用 `gateway` 模型路由，支援分層載入與 Gateway 驗證結果。請以建立時回傳的正式 ID 取代下方 project_id。

```json
{
  "agent_resource_policy_host_approvals": [
    {
      "node_id": "p5-qa-worker",
      "project_id": "prj_019b4a2e-7c12-7000-8000-123456789abc",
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

以下為隔離 QA 範例。先在 `qa` Workspace 建立 `p5-qa` Project，以 psql 的 `-v workspace_id=qa -v project_id=正式ID` 傳入兩個正式識別碼，再以部署身分在 Gateway 使用的 schema 執行。範例的 SHA-256 對應合成字串 `p5-fixture-secret`。實際設定從受控的部署資料取得字串，以 UTF-8 位元組排序，使用 `corgi-agent-resource-redaction-profile-v1\n` 前綴，逐筆加上位元組長度、TAB、字串與 LF 後計算摘要。 [Profile 格式與限制](../../contracts/agent-resource-runtime-v2.md#gateway-工具與必要步驟)

```sql
BEGIN;
SELECT pg_advisory_xact_lock(741409, 1);

INSERT INTO gateway_agent_resource_policy_step_profiles
  (profile_id, profile_revision, workspace_id, project_id, sha256)
VALUES
  ('p5-qa-redact', 1, :'workspace_id', :'project_id',
   'f790db0645b9a5946da5818bcbc632f8c9b32359fccd698faa62cb05f092b142');

INSERT INTO gateway_agent_resource_redaction_profiles
  (profile_id, profile_revision, literals)
VALUES ('p5-qa-redact', 1, ARRAY['p5-fixture-secret']);
COMMIT;
```

在該 Project 的政策例外選「新增必要步驟」，例如步驟代碼 `mask-fixture`、規則 `p5-qa-redact`、版本 `1`。預檢及覆核後發布。以合成資料送件，確認同一個 attempt 有載入回執與步驟證據，以原消費端與主體從[發布別名的 A2A 任務成果](consumer-integration.md)核對遮罩結果。驗證證據時比對政策版、profile 版、輸入與輸出摘要及租約。更新字串時安裝新版本，再發布政策指向新版。需要撤銷時，在同一 advisory lock 的交易中，按 Project、profile 與版本將核准列的 `revoked_at` 設為目前時間。遮罩依精確字串比對，請以實際資料格式驗證規則涵蓋的內容。

## 核對 Project 生效資源

從 `GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/effective-agent-resources` 讀取生效清單。比較新送件的快照，從「Agent 任務」的「Agent 設定」核對送件快照、版號、摘要及各 attempt 的載入與步驟證據，並核對鄰近 Project 的可見範圍與版本。

## 緊急封鎖

- 需要即刻停止某份資源時，在政策頁的「緊急封鎖」指定全部或個別 Project、填寫原因並確認。保存封鎖 ID，追蹤排隊阻擋、結果撤銷及個別 attempt 的取消狀態。以節點回報的 `cancel_confirmed` 確認原租約已回收。外部宿主斷線時追蹤 `cancel_requested`，並循既有維運流程處理已離開平台的資料及副作用。
- 解除緊急封鎖時，在草稿明列原封鎖 ID 並提供涵蓋原強制範圍的替代規則，重新預檢並雙人覆核。原任務、租約及結果維持各自的撤銷紀錄。

## PM 驗收重播

從已合併 P0–P4 的工作樹建置 Gateway 與管理台。備妥 `openssl`、專案的 Python Playwright 環境及 Chromium 或 Chrome，再把 `GATEWAY_DATABASE_URL` 指向已由 Flyway 建立 schema 的隔離測試資料庫。腳本沿用 EA8，在 loopback 的臨時連接埠啟動合成 LDAPS 目錄與實際 Gateway，並在 `/corgi/` 測 1280 與 1440 寬度。 [專案瀏覽器環境](../../ui/README.md#真實-gateway-驗收)

```sh
p5_evidence_dir=$(mktemp -d)
go build -o "$p5_evidence_dir/gateway" ./cmd/gateway
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
python ui/scripts/agent_resource_policy_acceptance.py \
  --gateway-bin "$p5_evidence_dir/gateway" --browser-channel chrome \
  --evidence-dir "$p5_evidence_dir/screenshots"
```

使用 Playwright 配套 Chromium 時可省略 `--browser-channel chrome`，並依專案配置設定 `PLAYWRIGHT_BROWSERS_PATH`。瀏覽器驗收記下寬度、固定資源版、政策版、Project 選擇與隔離結果。另在站點的獨立 QA 範圍演練 Worker 能力核准、必要步驟驗證與緊急封鎖。PM 將實際 commit、Gateway／Worker 版本、政策與資源版本、task／attempt、節點心跳及結果填入驗收矩陣。驗收資料使用合成內容，證據保存中繼資料與去識別化畫面。 [驗收矩陣](../requirements/agent-resource-policy/acceptance.md)
