# lab-masa 離線部署

在可連外的工作站，將 Corgi 工作目錄切到要部署的提交，再執行 `bash deploy/lab-masa/deploy.sh`。腳本啟動時記錄 `HEAD` 的完整 SHA，從該提交的封存檔建置 `linux/amd64` 映像與管理台，並取用同版本的 Compose、安裝腳本及 nginx 設定。映像標籤為 `corgi:lab-` 加 SHA 前 12 碼，完整 SHA 寫入 `org.opencontainers.image.revision`。部署檔案經 SSH 傳至 lab-masa 並在安裝前校驗。工作站需 Docker、SSH 及部署帳號，SSH 別名預設為 `lab-masa-root`，可用 `LAB_SSH_HOST` 指定。

Corgi 在 `/nfs/src/corgi/` 保存 Compose 與設定，使用共用 PostgreSQL 內的 `app_corgi` 專用資料庫及帳號，實體資料位於 `/nfs/var/postgresql/data`。管理權杖與加密金鑰分別存於部署目錄下的 `secrets/admin-token` 與 `secrets/encryption-key`。

管理台位於 `https://lab-masa.nanshan.com.tw/corgi/`，對外健康檢查為 `/corgi/healthz`。`GATEWAY_ADMIN_ORIGIN` 設為 `https://lab-masa.nanshan.com.tw`。節點的 `gateway_url` 設為 `https://lab-masa.nanshan.com.tw/corgi`，用戶端會加上 `/v1/nodes/…`。共用 HTTPS 入口亦提供 Whippet、Keycloak、Recruitment 與登入服務路由。若使用 `gateway` 模型路由，請確認 Gateway 容器可連至核准的模型端點。[Manager 快速指南](../nodes/manager.md)

首次套用資料庫遷移 004 時，Gateway 會在啟動交易中為任務清單建立索引。建置期間 PostgreSQL 會等候並阻擋對任務表的寫入，歷史資料量大的部署宜安排在低流量時段。

## 具名登入與發布治理

在 lab 主機以 root 建立 `/nfs/src/corgi/secrets/admin-config.json`，檔案權限設為 `0600`。安裝程式每次從該檔讀取 JSON，寫入新產生的 `secrets/service.env` 作為 `GATEWAY_ADMIN_CONFIG`，並沿用既有管理權杖及加密金鑰。未提供設定檔時維持權杖登入。既有手動寫入 `service.env` 的管理設定應先移至 `admin-config.json`。備份時一併保護此設定檔和既有憑證。

在核准的 IdP client 登記 `https://lab-masa.nanshan.com.tw/corgi/v1/admin/session/oidc/callback`，並確認 Gateway 容器能以 TLS 讀取該 issuer 的 discovery、token 及 JWKS 端點。ID Token 的 `groups` 須為字串陣列，且與核准的 `group_grants` 對應。以下為設定格式，請換成實際 issuer、憑證、群組及範圍。

```json
{
  "base_path": "/corgi",
  "oidc": {
    "issuer": "https://issuer.example.invalid/realms/example",
    "client_id": "corgi-lab",
    "client_secret": "<client-secret>",
    "redirect_url": "https://lab-masa.nanshan.com.tw/corgi/v1/admin/session/oidc/callback",
    "group_grants": {
      "approved-platform-admins": [{"role": "platform_admin", "scope": {}}],
      "approved-project-admins": [{"role": "project_admin", "scope": {"project_id": "pilot"}}],
      "approved-operators": [{"role": "operator", "scope": {"project_id": "pilot", "workspace_id": "qa"}}],
      "approved-auditors": [{"role": "auditor", "scope": {"project_id": "pilot"}}]
    }
  }
}
```

兩名測試管理者各自從 `/corgi/` 的「使用企業帳號登入」入口登入。透過 `GET /corgi/v1/admin/session` 核對不同的具名 actor ID 與各自的有效 grant。既有權杖仍可進相容管理台。發布治理的全域與 Project 開關保存在 PostgreSQL。具名平台管理者可用 `GET /corgi/v1/admin/release-governance` 或 `GET /corgi/v1/admin/projects/{project_id}/release-governance` 核對生效範圍，經核准後以對應的 `PUT` 開啟試行 Project。擴權及改價草稿由另一名具備目標範圍權限、未參與編輯的具名管理者核准。 [管理登入與設定](../../contracts/http-v1.md#管理登入與設定) · [配置治理與版本](../../contracts/http-v1.md#配置治理與版本)

要啟用責任人與用途，在已核准的群組 grant 加入 `agent.lifecycle.read`，編輯者另需 `agent.lifecycle.edit`。版本試跑由具名全域平台管理者進入，在核准的目標範圍授予 `agent.evaluation.read`，可保存案例、預估與送出者另需 `agent.evaluation.run`。在同一個 `admin-config.json` 的頂層 `evaluation_scopes` 列出專用 Project 與 Workspace，以該 Project 的評測模型帳戶、費率與 token 上限執行。 [版本試跑契約](../../contracts/http-v1.md#agent-版本試跑)

## 本機直連節點

1. 先升級共用資料庫的 Gateway 實例。從工作站確認 `curl --fail https://lab-masa.nanshan.com.tw/corgi/healthz` 成功。若入口使用私有 CA，安裝信任根或依 Worker 指南設定 `gateway_ca_file`。
2. 準備有呼叫紀錄的測試 provider。由 lab-masa 操作者在 `/nfs/src/corgi/` 內用下列指令檢查 Gateway 容器到同一端點的連線，並留存去識別的 DNS 或連線失敗證據。`401`、`403`、`405` 等 HTTP 狀態代表已連到服務。

   ```bash
   docker compose exec -T corgi wget -S -T 5 -O /dev/null \
     'https://provider.example/v1/chat/completions'
   ```

3. 依 [Worker 快速指南](../nodes/worker.md) 建立測試 Project、Workspace、只開 `node_direct` 的模型、專用 Worker ID 和 token。將 `worker.json` 的 `gateway_url` 改為 `https://lab-masa.nanshan.com.tw/corgi`，其餘欄位填測試 Project 的結果端點與本機 provider 設定。從工作站用專用 token 啟動 Worker。
4. 管理端確認 `model_route: node_direct`、Project 的 `ready_models` 與持續更新的心跳。用測試 Project 的消費端身分送一件一個模型額度的任務。記錄任務的 `attempt_id`、同一 attempt 的模型放行與結算 `request_id`、provider 的單次呼叫，以及原使用者可取得的 `result_ref` 和對應輸出。保存時間與識別碼，遮蔽憑證及任務內容。
5. 對本機 Worker 送 `SIGTERM` 或按 `Ctrl+C`。確認它完成對帳並退出，再用原身分重啟。若另有 Manager，核對該節點的 `last_heartbeat_at` 在 Worker 停止期間仍更新。

## 備份與復原

部署前會將 nginx 設定備份到 `/nfs/var/corgi/backups/`。升級既有部署時，同一備份目錄也保存 `compose.yml`、`.env` 與 `app_corgi.dump`。

安裝失敗時，腳本依部署進度嘗試還原 `compose.yml`、`.env`、`secrets/service.env`、遭覆寫的映像標籤、原 Corgi 服務及 nginx 設定。首次部署失敗時，則嘗試移除本次建立的容器。若需還原資料庫，須手動以 `pg_restore` 從該次升級前的 `app_corgi.dump` 還原 `app_corgi`，並使用備份對應的原加密金鑰。
