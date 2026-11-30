# lab-masa 離線部署

在可連外的工作站，將 Corgi 工作目錄切到要部署的提交，再執行 `bash deploy/lab-masa/deploy.sh`。腳本啟動時記錄 `HEAD` 的完整 SHA，從該提交的封存檔建置 `linux/amd64` 映像與管理台，並取用同版本的 Compose、安裝腳本及 nginx 設定。映像標籤為 `corgi:lab-` 加 SHA 前 12 碼，完整 SHA 寫入 `org.opencontainers.image.revision`。部署檔案經 SSH 傳至 lab-masa 並在安裝前校驗。工作站需 Docker、SSH 及部署帳號，SSH 別名預設為 `lab-masa-root`，可用 `LAB_SSH_HOST` 指定。

Corgi 在 `/nfs/src/corgi/` 保存 Compose 與設定，使用共用 PostgreSQL 內的 `app_corgi` 專用資料庫及帳號，實體資料位於 `/nfs/var/postgresql/data`。管理權杖與加密金鑰分別存於部署目錄下的 `secrets/admin-token` 與 `secrets/encryption-key`。

管理台位於 `https://lab-masa.nanshan.com.tw/corgi/`，對外健康檢查為 `/corgi/healthz`。`GATEWAY_ADMIN_ORIGIN` 設為 `https://lab-masa.nanshan.com.tw`。節點的 `gateway_url` 設為 `https://lab-masa.nanshan.com.tw/corgi`，用戶端會加上 `/v1/nodes/…`。共用 HTTPS 入口亦提供 Whippet、Keycloak、Recruitment 與登入服務路由。若使用 `gateway` 模型路由，請確認 Gateway 容器可連至核准的模型端點。[Manager 快速指南](../nodes/manager.md)

首次套用資料庫遷移 004 時，Gateway 會在啟動交易中為任務清單建立索引。建置期間 PostgreSQL 會等候並阻擋對任務表的寫入，歷史資料量大的部署宜安排在低流量時段。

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
