# 企業版 E0／E4 容量基線

這套量測以現行 Gateway 與 PostgreSQL 建立單／雙實例的可比較基線，供平台、資安、SRE 與宿主確認預期負載及門檻。[企業版規格](../requirements/enterprise-agent-gateway/spec.md) · [實作計畫](../tracking/implementation.md#企業-agent-gateway)

## 執行

準備 Git、Docker Engine 與支援 `up --wait` 的 Docker Compose。首次建置需要取得 Go、PostgreSQL 映像與 Go 相依套件。從儲存庫根目錄依序執行兩種拓撲，讓兩份報告使用同一個提交、主機與 Docker 資源設定。

```sh
report_dir=$(mktemp -d "${TMPDIR:-/tmp}/corgi-baseline.XXXXXX")
./integration/baseline/run.sh 1 > "$report_dir/single.json"
./integration/baseline/run.sh 2 > "$report_dir/dual.json"
```

每次執行建立名稱唯一的 Compose project、內部網路及 PostgreSQL volume。服務連接埠僅供容器間通訊。腳本使用 fixture 內的測試憑證與專用資料庫位置，結束時移除該次資源與建置映像。Compose 與診斷訊息寫到 stderr。中斷後若仍有資源，依 stderr 的 project 名稱執行以下指令，將 `PROJECT` 換成該次的完整名稱。

```sh
docker compose --env-file /dev/null -f integration/baseline/compose.yml -p PROJECT down --volumes --remove-orphans
docker image rm PROJECT-baseline
```

預設持續送件 30 秒。大 Project 每秒送 40 件，小 Project 每秒送 2 件。兩者各自在同名 Workspace 使用自己的 Project key，並共用 8 個單席位 Worker。每件工作模擬處理 300 毫秒並以固定測試費率完成，模型路由使用 `none`。額外一個 Worker 持有探測任務，每秒以 heartbeat 續租並核對新的租約到期時間。雙實例共用同一 PostgreSQL，runner 在兩台 Gateway 間輪流送出 HTTP 請求。

快速驗證可使用下列參數。比較拓撲時對兩次執行使用同一組參數。`-duration` 須大於一秒。`-drain-timeout` 限制停止送件後的等待時間。

```sh
./integration/baseline/run.sh 2 -duration 4s -large-rate 16 -small-rate 2 \
  -workers 2 -work-time 200ms -drain-timeout 15s > "$report_dir/smoke-dual.json"
```

## 讀取報告

| 指標 | JSON 欄位與定義 |
| --- | --- |
| 負載與清空 | `workload` 記錄測試參數。`projects.*` 比對目標送件、實際送件、入列、領件、完成與入帳數。`drain_ms` 從停止排程送件起算至清空確認。 |
| 佇列 | `peak_sampled_oldest_queue_ms` 是送件期間每個 Project 佇列最老等待時間的取樣峰值。`queue_p95_ms` 以資料庫的建立與首次領件時間計算，含停止送件後領取的任務。 |
| 派工與小 Project | `claims_per_second_during_pressure` 與 `completions_per_second_during_pressure` 以送件期間為分母。`projects.small.claims_while_large_queued` 計算大 Project 尚有待領件時，小 Project 的領件數。`max_pressure_claim_gap_ms` 包含觀測起訖兩端的無領件時間。先確認 `database.large_queued_samples`，再用這些欄位判斷尖峰中小 Project 的進度。 |
| 租約 | `lease_expiry_rate` 為實際發生 `lease_expired` 的任務數除以領件數。`http.pressure.renewal_probe` 記錄探測 heartbeat 的 HTTP p95 與錯誤率，`renewal_probe.extended` 記錄到期時間確實延後的次數。以 `renewal_probe.target` 核對預定的探測次數。 |
| API | `http.pressure` 與 `http.drain` 依請求起始時間統計各操作的成功 p95、錯誤率、狀態碼及每台實例收到的請求數。領件回 `204` 表示暫無工作。狀態碼 `0` 表示尚未取得 HTTP 回應。 |
| 鎖 | `database` 約每 100 毫秒從 `pg_locks` 觀測共用 advisory lock `(741409, 1)`。報告包含出現等待的取樣次數、同時等待者峰值與取樣當下已等待時間的 p95。取樣粒度會略過較短的等待。[PostgreSQL `pg_locks`](https://www.postgresql.org/docs/16/view-pg-locks.html) |
| DB 連線 | `database.gateway_sessions` 以 `pg_stat_activity.application_name` 記錄各實例在 PostgreSQL 的總連線數與 active 連線數取樣峰值。Go 連線池內的等待時間及 E3 外送積壓須在後續監控交付時納入。 |
| 結算 | `charges` 與 `charge_mismatches` 核對固定費率。探測任務完成後，雙實例模式會把同一筆完成請求送到另一台再核對帳務，結果記在 `probe_settlement_verified`。 |

樣本不足以計算 p95 或比率時，欄位為 `null`。退出碼 `0` 表示量測與對帳完成。若 runner 來不及送達目標負載、到期仍有未完成任務或觀測／對帳失敗，退出碼為非零，已量測的資料及 `issues` 會保留在 JSON。啟動或 fixture 建立失敗時，查看 stderr 診斷。判讀容量時一併查看實際送件數、`issues` 及樣本數。

## 保存與簽認

保存單／雙實例 JSON、完整指令、提交 SHA、主機與 Docker CPU／記憶體配置。報告另記錄工作目錄狀態、容器架構、Go、PostgreSQL 版本與壓力時段。簽認前先用預期流量重跑，記錄現行調查流程由收到告警至定位原因的時間。

| 平台、資安、SRE 與宿主共同確認 | 待簽認項目 |
| --- | --- |
| 試行負載 | Project 數量、大小 Project 流量、尖峰持續時間、單／雙實例資源配置 |
| 容量門檻 | API／佇列／續租 p95、API 錯誤率、租約逾期率、最低吞吐、小 Project 最大領件間隔與資料庫等待上限 |
| 復原門檻 | 允許資料回退時間 RPO、允許恢復時間 RTO、還原所需金鑰與核對項目 |

EA4 演練沿用簽認的負載。持續送件時先將一台從測試入口摘除，待執行中請求排空後切換版本並確認健康，再加回入口。核對兩台在切換前後完成的任務與結算。另將測試備份還原到新建的隔離 PostgreSQL，用對應加密金鑰驗證模型設定可用並查詢歷史任務。記錄最後一筆可復原寫入與模擬故障時點的時間差（RPO），以及從故障宣告到入口可用且完成資料核對的時間（RTO）。[備份與復原程序](../../deploy/lab-masa/README.md#備份與復原)
