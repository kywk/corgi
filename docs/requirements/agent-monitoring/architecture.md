# Agent 監控資料模型與 API

[需求與操作](spec.md)說明指標意義，[升級與回退](plan.md)說明部署順序。以下記錄已合入的資料流，REST 欄位及各操作接受的參數以 [OpenAPI](../../../contracts/openapi-v1.json) 為準。

## 從排程交易到歷史統計

任務鍵由工作區、使用專案與任務 ID 組成。上游鍵由工作區、發布來源專案與 Agent ID 組成。同一上游可以服務多案，呼叫量歸使用專案，容量屬整個上游。

| Flyway | 資料與寫入時機 |
| --- | --- |
| [V2](../../../db/migrations/V2__monitoring_events.sql) | [排程器](../../../internal/scheduler/monitoring.go)在狀態轉換交易寫入 monitoring_events。任務鍵加 source_seq 去重，保存發生、接收及處理時間，排除訊息、產物、憑證與模型用量。 |
| [V3](../../../db/migrations/V3__monitoring_facts.sql) | [投影程序](../../../internal/monitoring/projector/projector.go)按批次讀事件及舊排程證據，更新 monitoring_task_facts 與 monitoring_attempt_facts。只確認本批事件 ID，晚提交的小序號仍可處理。 |
| [V4](../../../db/migrations/V4__monitoring_capacity.sql) | 獨立觀測程序將上線狀態、槽位、占用與完整性寫入 monitoring_capacity_intervals。即時使用率另讀快照。 |
| [V5](../../../db/migrations/V5__monitoring_rollups.sql) | 事實與容量表的觸發器把受影響分鐘寫入 monitoring_rollup_dirty。[彙總程序](../../../internal/monitoring/rollup/rollup.go)在同一交易重算分鐘、合併小時與每日資料、取代 monitoring_rollups 舊值並移除待辦。 |

[背景工作](../../../cmd/corgi-gateway/monitoring_worker.go)共用獨立連線池，最多三條連線。投影每批 100 筆，彙總每批 1,000 筆，追上進度後等待 5 秒。容量觀測另行循環。混版期間，投影程序也會分頁核對舊版寫入，補登遺漏或狀態落後的任務。背景工作失敗會記錄並重試。排程交易仍依賴事件寫入，不能據此保證派工零延遲。

[投影 SQL](../../../internal/monitoring/projector/project.sql)按發布修訂找回群組，依嘗試、發布成員與資源紀錄取版本。舊資料的 updated_at 不能單獨證明終態時間，派工也不能證明實際開工。已知終態但缺完成時間的任務排除於活躍清單。結果、版本、排隊及等待時間各自依證據補登。

## 授權與查詢路徑

[Gateway](../../../cmd/corgi-gateway/monitoring.go)在授權及執行時查角色，先取已授權的工作區與專案配對，再套用要求的範圍。[讀取層](../../../internal/monitoring/reader/catalog.go)另查發布來源及所有子案的可見性。單筆嘗試可讀，不代表能看共用上游的總槽位。詳見[權限與容量](spec.md#授權與容量)。

- 一般查詢在授權範圍內讀取事實，保留入選任務的歷次嘗試，再篩版本、結果與原因。即時與提示另納入時間窗之前已開始且仍未結束的工作。
- 只有 [series](../../../internal/monitoring/history/series.go) 可走小時彙總。所有相關工作區都須具備全區查閱權，僅有專案授權時改查授權事實，以免彙總更新時間透露其他專案活動。報表時區須為 Asia/Taipei，本期與前期起迄均對齊整點，粒度為小時或日，依專案、目標、群組或版本分組，排序留空或用 start。可限工作區、使用專案、發布來源、群組及目標。
- 任務清單依時間排序且未篩選嘗試類條件時，在資料庫取到所需頁數即停止。其他條件讀完整期間後再排序。
- 彙總以耗時微秒值分組，才能算出精確百分位。耗時分散時小時資料列數接近嘗試數，容量估算不可假設彙總會大幅壓縮。
- 非上述條件（例如分鐘、指定 Agent、依上游分組、其他時區）、期間仍有待重算分鐘或缺可用彙總時，改讀授權事實。連敗順序必要時另查嘗試。合併耗時分布後計算百分位，禁止平均各桶 P95。儲存的日彙總固定按台北時間切日。

## 管理台 API

共同前綴為 `/v1/admin/monitoring`。指定 `projectId` 必須同帶 `workspaceId`。時間窗採 RFC 3339 的 `[from, before)`，自訂前期須成對提供 `previousFrom`、`previousBefore`。

| 操作 | 用途與限制 |
| --- | --- |
| GET /live | 當前連線、可派工狀態、槽位、排隊、逾時風險與近 5／15／60 分鐘統計，不接受歷史起迄 |
| GET /summary | 本期、前期、分組列與上游分布 |
| GET /series | 分鐘、小時或每日趨勢及日、週熱力資料 |
| GET /tasks | 任務或嘗試清單。預設 50 筆，上限 200，保留原條件傳回 nextCursor。游標是位移量，資料變動時不保證跨頁快照一致 |
| GET /tasks/{taskId} | 必填工作區及使用專案，依完整鍵查父子關係、逐次派工與版本證據 |
| GET /insights | 提示、門檻、樣本、相關任務，P95 另讀起點前七天 |
| POST /exports | JSON 的 report 可選 agents、projects、series、tasks、failureReasons。同步回傳含 csv、fileName、meta 的 JSON |

工作階段匯出須通過 Origin 與 X-CSRF-Token 檢查。[CSV](../../../internal/monitoring/report/csv.go)採固定欄位、跳脫分隔字元及防護公式注入。Gateway 依範圍記錄操作者、報表種類與起迄，稽核失敗不回傳報表。稽核不存原始篩選或 CSV，也無法證明瀏覽器已完成存檔。
