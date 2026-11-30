# Gateway 跨元件驗收

這套驗收以真實 Gateway 和 PostgreSQL 重播 A2 節點直連、A4 外部 Worker 及 PT 三產品租戶案例。A2、A4 使用內建 Worker 與外部 Worker MCP 轉接器。PT 使用合成宿主、Worker 及資料授權。平台管理者在 fixture 中建立並分配公司 Agent，消費端以 Workspace 的 Project key 及原使用者送件。所有識別與憑證皆在測試環境中建立或設定。 [A2 節點直連](../contracts/agent-nodes-v1.md#舊節點升級與契約案例) · [A4 外部 Worker](../contracts/worker-mcp-v1.md#錯誤與驗收範例) · [PT 租戶驗收](../docs/guides/product-tenant-acceptance.md)

## 執行

需已合併 Gateway 核心、runtime 與 `cmd/worker-mcp`，並備妥可用的 Docker Engine 與 Docker Compose。首次建置會取得 Go 與 PostgreSQL 等映像及 Go 相依套件。從儲存庫根目錄執行以下指令。

```sh
./integration/run.sh
./integration/run.sh A2
./integration/run.sh A4
./integration/run.sh PT
```

每次執行都建立獨立的 Compose project 和 PostgreSQL，結束時清除容器與 volumes。成功時退出碼為 `0`，驗收失敗會輸出失敗案例並傳回非零退出碼。預設重跑 A2、A4 和 PT。合併後的驗收紀錄可保留提交 SHA、執行指令及各案例的測試輸出。

以下指令可從儲存庫根目錄檢查 Go 編譯與 Compose 設定。

```sh
go test ./integration/...
docker compose -f integration/compose.yml config --quiet
bash -n integration/run.sh
```

一般 `go test` 會驗證 PT 合成配置並跳過需隔離環境的案例，`run.sh` 會在 Compose 內啟用它們。

## 驗收內容

Gateway、PostgreSQL 與 runner 各自使用 `network_mode: none`。Gateway 透過 `gateway.OpenWithAdmin` 套用資料庫遷移，以 Unix socket 連接 PostgreSQL，並在另一個 Unix socket 提供 API。PT 的兩個具名管理者由隔離 fixture 的身分提供器識別，以便驗證發布與回復。Runner 內的本機代理掛載 `/corgi`，並可在 Gateway 已提交交易後切斷回應或暫停節點連線。A2、A4 以部署用的執行檔啟動 Worker 與 MCP 轉接器。A4 的費率斷言透過 PostgreSQL socket 讀取測試資料庫的入帳紀錄。驗收環境使用一秒心跳、五秒租約。

| 案例 | 驗收證據 |
| --- | --- |
| A2 離線 Gateway | Runner 能連到假 provider，Gateway 從自己的網路命名空間探測同一位址時失敗。實際節點以 `node_direct` 完成任務，provider 收到一次請求，以實收位元組的 SHA-256 查得同 attempt 的已結算收據，任務擁有者可透過 `result_ref` 讀取領域結果。 |
| A2 就緒隔離與中斷 | 用同一節點身分重啟並移除任務 Project 的本機模型，另一個 Project 保有同名就緒模型。實際 claim 回 `204`，任務維持 `queued`／`model_not_ready`。恢復本機模型後，讓 provider 在收到請求後中斷連線，核對 `unknown` 或 `failed` 收據、無 Gateway 模型呼叫與無新結果。 |
| A2 設定覆寫與節點替換 | HTTP 拒絕舊送件格式、額外執行欄位及未分配的 Agent。兩個 A2A 路徑都拒絕執行覆寫，並將合法請求解析成同一個 Agent 任務。更換節點後，重送原請求仍取回原任務，同一 Agent 的新任務由替換節點完成。 |
| A4 完成、越權與重送 | 以 MCP stdio 報到、領件、呼叫授權的領域工具，再提交結果。領域服務透過 Gateway 消費 grant，另驗未授權工具、其他 attempt 及自訂 Workspace 不會觸發回呼。依序丟棄已提交的 claim、結果回呼與 finish 回應，確認只有一個 attempt、一次領域結果寫入，任務擁有者仍可讀取結果。領件後改價，完成及重送後仍只按原費率入帳一次。 |
| A4 無件、失敗、取消與過期 | 只有受管模型或其他 Workspace 的任務時取得 `empty`。失敗及取消任務產生零筆費用。取消後晚到的成功提交回 `stale_lease`，確認停止後可回收席位。對結果未知的領域工具模擬 Gateway 斷線，原租約過期後成功提交遭拒，MCP 斷線及轉接器重啟後仍保留席位。 |
| PT 三個產品租戶 | 驗證同名 Workspace 的 Project 隔離、範圍憑證、共讀矩陣、單租戶 Skill 升版和回復、宿主送件重播、取消／撤權及結果閘門。 [PT 驗收內容與待站點簽認](../docs/guides/product-tenant-acceptance.md#重播與證據) |

## 實機結果

lab-masa 的隔離部署、本機兩個角色的結果、三個 Agent 客戶端的接線與待驗項目記於[整合驗收紀錄](../docs/tracking/implementation.md)。

企業版單／雙實例容量量測使用獨立的 [E0／E4 基線腳本與操作指南](../docs/guides/enterprise-capacity-baseline.md)。
