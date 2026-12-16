# 依 Key 譜系查詢成本

先登入管理台，選擇 `reports` Workspace 中具成本讀取權限的 `prj_00000000-0000-4000-8000-000000000001`。以下使用合成的 Workspace API Key 與 TWD 帳務資料。以已登入的同源 HTTP 客戶端送出查詢。

```http
GET /v1/admin/costs?workspace_id=reports&project_id=prj_00000000-0000-4000-8000-000000000001&currency=TWD&group_by=key_lineage
```

`entries` 的 `key_id` 識別送件的 Key，`key_lineage_id` 識別輪替前後共用的譜系。同一 Access Client 的獨立 Key 可共用配給，成本與流量仍分開計入各自譜系。從明細或彙總取出 `key_lineage_id` 再查詢，即可取得該譜系的明細和總額。

```http
GET /v1/admin/costs?workspace_id=reports&project_id=prj_00000000-0000-4000-8000-000000000001&currency=TWD&key_lineage_id=key-sample-root
```

每個 `totals` 項目代表一組譜系與幣別。以同幣別加總，未歸屬的 `key_lineage_id: null` 組也計入 Project 總額。由內嵌宿主身分送出的費用會出現在未歸屬組。成功任務費以最小貨幣單位計，模型估計成本與預留額以該單位的百萬分之一計。分頁時保留 `from`、`before`、原篩選及分組條件，將 `next_offset` 傳成下一頁的 `offset`。

管理台「成本與預算」可在「彙總方式」選擇「依 Key 譜系與幣別」。送出後選取彙總中的譜系，或把該 ID 填入「Key 譜系 ID」再查詢。 [HTTP v1](../../contracts/http-v1.md#key-譜系成本與流量) · [GA14 驗收](../../integration/README.md#消費端成本歸屬ga14)

## 設定 Key 成本警示

在 Workspace 的「API Keys」選取該譜系與計費專案，選擇幣別、UTC 日或曆月，再輸入微單位門檻。具 `budget.write` 且涵蓋該 Key 範圍的管理者也可用同源 HTTP 客戶端設定，請求主體見 [key-cost-alert.json](key-cost-alert.json)。

```http
PUT /v1/admin/workspaces/reports/projects/prj_00000000-0000-4000-8000-000000000001/api-keys/key-sample-root/cost-alerts/TWD
Content-Type: application/json

{"period":"day","warning_micros":"1000300"}
```

用相同路徑送出 `DELETE` 可移除該幣別的門檻。路徑填正式 Project ID 與譜系 ID（`lineageId`）。輪替後沿用同一筆設定，其他專案的門檻獨立。金額包含已入帳的任務費與可估算的模型費用，同幣別累計超過門檻時，每週期發出一次 `key.cost_warning`，請求仍可繼續。

訂閱 `budget.warning` 和 `budget.exhausted` 可收到 Project 預算事件。事件的 `estimated_micros` 是門檻判斷採用的估算成本加未結算預留。達警示門檻時發出 `budget.warning`，達硬上限時發出 `budget.exhausted`。 [事件契約](../../contracts/consumer-events-v1.md#事件目錄) · [驗章範例](../event-receiver/README.md) · [GA15 驗收](../../integration/README.md#消費端成本警示ga15)

在允許測試 fixture 複製 Flyway 資料庫的隔離環境，從儲存庫根目錄重跑譜系成本及預算警示。

```sh
go test -count=1 ./integration -run '^TestGA1(4CostLineage|5CostAlerts)$'
```
