# 更新單機容器站台

[English](README.md) | 繁體中文

用一組腳本更新以 Docker Compose 執行的單一 Gateway。流程會先備份，再換版，失敗時自動恢復舊版。資料、機密與站點設定都留在部署主機。

| 你的情況 | 看哪裡 |
| --- | --- |
| 已有站台，要換新版本 | 本文 |
| 全新環境，或直接執行程式檔 | [部署 Corgi](../README.zh-TW.md) |
| 兩個以上的 Gateway | [HA 部署](../ha/README.zh-TW.md)。本流程會短暫停機，不適用 |

## 需要的工具

- **工作站**：Bash、Git、patch、Python 3、curl、OpenSSL、shasum，以及 Docker（含 Buildx）。
- **部署主機**：Bash、flock、Docker Compose v2，並能以 SSH 金鑰登入。主機要已加入 `known_hosts`。
- **資料庫**：部署主機能執行 `psql`、`pg_dump` 和 `pg_restore`，可以是容器內的指令。

## 第一次設定

1. 把 [site.env.example](site.env.example) 複製到 Git 忽略的 `local/<環境>/site.env`，填入實際值。這個檔案不放密碼。
2. 新站台把 [compose.example.yml](compose.example.yml) 複製到部署主機的 `SITE_DIR/compose.yml`，再以 [gateway.env.example](../gateway.env.example) 建立 `SITE_DIR/gateway.env`，並把機密檔放進 `SITE_DIR/secrets/`。容器名稱、埠號與網路名稱可在 `SITE_DIR/.env` 以 `CORGI_CONTAINER`、`CORGI_PORT`、`CORGI_INGRESS_NETWORK`、`CORGI_DATA_NETWORK` 指定。容器以 UID 65532 執行，需要能讀取機密檔，並能寫入成果目錄。
3. 新站台的資料庫依[部署 Corgi](../README.zh-TW.md#2-準備資料庫)建立。

本腳本只更新**已經在執行且狀態正常**的站台。新站台的第一次啟動請在主機上執行 `docker compose up -d --wait`。

## 更新步驟

以下以 `local/example/site.env` 為例。最後的提交編號可省略，預設為 `HEAD`。只會打包已提交的內容。

```sh
site=local/example/site.env
deploy/container/update-site.sh "$site" check 1a2b3c4d
deploy/container/update-site.sh "$site" rehearse 1a2b3c4d   # 資料表有變更時才需要
deploy/container/update-site.sh "$site" deploy 1a2b3c4d
deploy/container/update-site.sh "$site" status 1a2b3c4d
```

| 指令 | 作用 | 會影響站台嗎 |
| --- | --- | --- |
| `check` | 確認補丁能套用到這個提交，並顯示現行版本、資料結構和執行中的任務數 | 不會停機 |
| `rehearse` | 下載一份資料庫備份，在本機測試轉換與退回 | 不會停機 |
| `deploy` | 建置、上傳、備份、轉換、換版，再檢查對外入口 | 短暫停機 |
| `rollback` | 恢復上一版的映像、設定和資料結構 | 短暫停機 |
| `status` | 顯示現況並檢查對外入口 | 不會停機 |

`check` 和 `status` 會在主機的 `SITE_DIR/releases/status/` 放一份檢查腳本，不會更動服務。

### `deploy` 的保護

- 有執行中的任務時不會開始。確定要繼續，才設定 `ALLOW_ACTIVE_TASKS=1`。
- 資料結構不同但沒有提供轉換 SQL 時，在停機前就停止。
- 停機後先備份。轉換或啟動失敗時，自動恢復上一版。
- 對外入口檢查失敗時**不會**自動退回，因為問題也可能出在反向代理。請先查代理，再決定是否執行 `rollback`。

## 資料表有變更時

`check` 會列出兩個 `schema` 數值，格式是「版本:校驗碼」。相同就能直接部署。

**目標版本多了新的版本檔**（例如現行是 `1:…`，目標是 `1:…,2:…`）時，先備份資料庫，再執行遷移，最後照常部署：

```sh
FLYWAY_URL=jdbc:postgresql://db.example.invalid:5432/corgi FLYWAY_USER=corgi FLYWAY_PASSWORD="$PASSWORD" scripts/flyway.sh migrate validate
```

遷移不需要停機，因為新的版本檔都讓上一版 Gateway 照常運作。需要退回時，直接退回映像即可。

### RC1 之前建立的站台

`1:` 後面的校驗碼不同，代表資料庫是在 `1.0.0-rc.1` 凍結 V1 之前建立的。有兩種做法：

- **重建資料庫**：資料會全部清除，所有 Key、憑證和 ID 都要重新建立。
- **保留資料**：為這個站台寫一次性的轉換 SQL。

專案不收錄轉換 SQL。請把轉換 SQL 放在 `local/<環境>/`，再設定 `MIGRATE_SQL` 與 `ROLLBACK_SQL`。兩份 SQL 都要符合以下條件：

1. 整份包在一個交易內，中途失敗時不留下部分變更。
2. 開頭先確認 `flyway_schema_history` 的校驗碼是預期的舊值，不符就中止。
3. 用 `SET LOCAL ROLE` 切換成資料庫擁有者，避免新物件的擁有者錯誤。
4. 結尾更新校驗碼。用以下指令取得新值：

```sh
git show 1a2b3c4d:db/migrations/V1__baseline.sql | python3 deploy/container/schema-checksum.py
```

`rehearse` 會在記憶體中的暫時資料庫確認四件事，全部通過才算完成：

- 轉換後的結構與全新資料庫相同，並通過 Flyway 驗證。
- 原有欄位的值全部不變。
- 退回後的結構與原本相同。
- 退回後，原有欄位的值全部不變。

它會列出新增與移除的欄位。**移除的欄位不在比對範圍內**，請自行確認資料已轉到新欄位。原有欄位若必須改值，`rehearse` 會回報失敗，這時要另外核對差異。

## 退回上一版

```sh
deploy/container/update-site.sh "$site" rollback
```

- 只能退回一次，也就是回到最近一次部署之前的版本。
- 換版後新增的資料會保留，但只存在於新欄位的內容會消失。
- 舊映像必須還在主機上。清理映像前，先保留上一版。
- 若無法自動退回，依錯誤訊息用該次的 `database.dump` 還原。這會失去換版後的資料。

每次部署的備份、設定和 SQL 都在主機的 `SITE_DIR/releases/<時間>-<提交>/`。備份含有憑證雜湊與加密後的憑證，請維持 0700 權限，不再需要時刪除。

## 站點補丁

預設的映像適合獨立網域和專用的 Redis。以下情況目前要用 `SITE_PATCH` 修改原始碼：

- 管理台放在子路徑，例如 `https://example.invalid/corgi/`。
- 多個系統共用 Redis，需要指定 ACL 帳號或鍵前綴。

補丁必須完全吻合該版原始碼，否則建置會停止。每次換版都要先執行 `check`。同一個提交若要用不同補丁重新部署，先修改 `IMAGE_TAG_PREFIX`，否則上一版的映像會被覆蓋。

## 部署後驗收

`deploy` 只確認容器健康、JWKS 和管理台首頁。還要自行檢查：

1. 登入管理台，開啟各頁確認能讀取資料。
2. 用每個消費端自己的 Key 執行探索，確認目標為 `available`，並能取得 Agent Card。
3. 用某個消費端的 Key 查詢其他 Workspace，確認遭到拒絕。
4. 確認 Outbound 節點已重新連線。
