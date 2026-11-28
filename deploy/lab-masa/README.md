# lab-masa 離線部署

在可連外的工作站，從 Corgi repo 執行 `bash deploy/lab-masa/deploy.sh`。部署會從目前提交的原始碼產生 linux/amd64 映像與管理台，校驗後經 SSH 傳至 lab-masa。工作站需使用 Docker、SSH 及能存取 lab-masa 的部署帳號；預設 SSH alias 為 `lab-masa-root`，可用 `LAB_SSH_HOST` 指定。

Corgi 在 `/nfs/src/corgi/` 維護 Compose 與設定，共用 PostgreSQL 內的 `app_corgi` 專用資料庫及帳號，實體資料位於 `/nfs/var/postgresql/data`。管理 token 存在 `/nfs/src/corgi/secrets/admin-token`，加密金鑰存在同目錄的 `encryption-key`；還原資料庫時一起還原此金鑰。既有部署升級前，部署程序於 `/nfs/var/corgi/backups/` 保存資料庫備份、Compose 版本與 nginx 設定。共用 HTTPS 入口另保留原本的 Whippet、Keycloak、Recruitment 與登入服務路由。

管理台為 `https://lab-masa.nanshan.com.tw/corgi/`，應用程式設定的 origin 為 `https://lab-masa.nanshan.com.tw/corgi`，健康檢查路徑為 `/corgi/healthz`。節點透過該 origin 報到。若使用需要外網的模型端點，須先提供 Gateway 容器可連線的核准端點。
