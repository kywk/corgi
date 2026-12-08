# 消費端治理分工任務

**派工單位已改為[垂直切片 ticket](tickets/README.md)。** 本文件的 CG01–CG08 保留為「工作範圍」參照：定義寫入範圍、共用介面的負責人與檔案衝突規則，開工說明依此對應各 ticket 的先讀文件。共用介面要變更時，先更新契約與 fixture（ticket 01 或其後的契約維護者），再通知受影響的 ticket。

## 任務

| 任務 | 批次 | 寫入範圍 | 依賴 | 交付與退出條件 |
| --- | --- | --- | --- | --- |
| CG01 契約整合 | G0、各批收尾 | `contracts/http-v1.md`、新增 `contracts/consumer-events-v1.md`、`contracts/openapi-v1.json`、`contracts/fixtures/consumer-governance/`、契約測試、本目錄文件 | 無 | 依[介面設計](interfaces.md)凍結端點、欄位、錯誤碼、事件與相容規則；建立遷移分配表；每批收尾回填契約變更與[驗收紀錄](acceptance.md)。 |
| CG02 Key 譜系與期限 | G1 | `internal/gateway/projects.go`（輪替、核發）、`auth.go`（譜系帶入身分）、`tasks.go`（可見範圍、冪等範圍、背景撤銷）、`resources.go`（租約可見範圍）、遷移（依分配表） | CG01 | CG-01–CG-05。PostgreSQL 測試涵蓋跨譜系 404、輪替後可讀舊任務、過渡旗標、重疊期自動撤銷、補期限冪等、過期與撤銷對執行中任務的差異。 |
| CG03 Key 治理狀態與審核 | G2 | `internal/gateway/projects.go`（中繼資料、暫停、申請單、外洩、token 格式）、新增 `key_requests.go`、`workbench_authorization.go`（新動作）、`auth.go`（暫停與 Project 狀態）、`http.go`（離職入口與路由）、遷移（依分配表） | CG02 | CG-06–CG-10、CG-14、CG-15、CG-23 與 CG-11 的離職入口。測試涵蓋自己核准拒絕、非申請人領取 404、重複領取 409、`prod` 直接核發 403、暫停 401、Project 封存撤銷全部 Key。 |
| CG04 事件出口 | G2 | 新增 `internal/gateway/events.go`、`event_delivery.go`、遷移（依分配表）、`gateway.go`（啟動投遞器）、`cmd/gateway` 設定 | CG01 | CG-19。提供 `op.emit(event)` 介面給 CG02、CG03、CG05、CG06 使用；交易回滾無事件、多實例不重複投遞、重試退避、secret 輪替並行簽章、投遞紀錄與重送。 |
| CG05 治理排程 | G2 | 新增 `internal/gateway/key_governance.go`、遷移（依分配表）、`gateway.go`（排程註冊） | CG03、CG04 | CG-11 的交接逾期、CG-12、CG-13 與到期提醒。以可注入時鐘測試每個門檻；提供 dry-run 輸出（不寫入、只列出將處理的 Key）。 |
| CG06 成本與流量 | G3 | `internal/gateway/costs.go`、`model_prices.go`、`model_receipts.go`、`scheduling_eligibility.go`、新增 `rate_limit.go`、`metrics.go`、遷移（依分配表） | CG03、CG04 | CG-16–CG-18、CG-20、CG-22。兩實例負載測試 429；並行上限排隊原因；預算事件每週期一次；指標無 `key_id`。 |
| CG07 管理台 | G1–G3 | `ui/admin/src/keys.tsx`、`api.ts`、新增申請單、複核、交接、事件訂閱、治理設定頁；`ui/packages/design-system`（必要時） | CG01（fixture）；整合時依各 Gateway 任務 | CG-21。G1 交付期限、最後使用、譜系；G2 交付其餘頁面；G3 交付 Key 流量與成本警示設定。鍵盤與 390px 驗收；token 只顯示一次。 |
| CG08 QA 與整合 | G0–G3 | `integration/`（新增 `consumer-governance/` 案例與 webhook 收端）、`examples/`（宿主處理 429、`credential_suspended`、webhook 驗章範例）、`docs/guides/`（Key 輪替與交接指南）、`ui/scripts/smoke.py` | CG01 起準備；放行依各批 | 各批驗收案例、舊版基線重播、兩實例演練；依 AGENTS.md 更新受影響範例；回填[驗收紀錄](acceptance.md)，區分通過、略過與尚待環境驗證。 |

## 共用介面主責

| 介面 | 唯一寫入主責 | 使用者 |
| --- | --- | --- |
| 契約、OpenAPI、fixture、事件目錄 | CG01 | 全部 |
| 遷移號碼分配 | CG01 | CG02–CG06 |
| `gateway_keys` 譜系與期限欄位、可見範圍條件 | CG02 | CG03、CG05、CG06 |
| `gateway_keys` 治理欄位、申請單、新工作台動作 | CG03 | CG05、CG07 |
| `op.emit` 與 outbox | CG04 | CG02（G2 後補發事件）、CG03、CG05、CG06 |
| 治理設定讀取函式 | CG03 | CG05、CG06 |

## 檔案衝突注意

- `projects.go` 由 CG02（G1）先改，CG03（G2）在 CG02 合併後接手；兩者不並行。
- `auth.go` 同上：CG02 加譜系，CG03 加暫停與 Project 狀態，CG06 加流量限制掛鉤。CG06 在 CG03 合併後開工。
- `gateway.go` 的背景工作註冊由 CG04、CG05 各加一行；後合併者負責解衝突。
