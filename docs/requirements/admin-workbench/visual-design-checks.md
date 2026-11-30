# 整合版 B／A／C 設計補驗

基準為 `4c9370e`。以 Chromium 156、正式 Admin 建置、本機合成 OIDC、實際 Gateway 和一次性 PostgreSQL 17 驗證。 [設計規範](../../../ui/admin/DESIGN.md)

| 查核 | 結果 |
| --- | --- |
| 字級 | 正文 16px／24px 行高，B 表格正文 16px，A 頁名、區塊標題、次要資訊及主數值為 32、20、14、40px。字體序列從 Inter、PingFang TC、Microsoft JhengHei、system-ui 依序取用。B 詳情標題由 22px 調為 20px，C 預檢及審閱標題由 18px 調為 20px。 |
| 間距與數值 | 共用內容內距與區塊間距 24px，A 趨勢與待處理、B 清單與詳情、C 比對與審閱欄間距 16px。C 預檢內距 16px、內容間距 12px、圓角 8px。A 排行與 B 生效版已用等寬數字靠右。A 預算金額及 C 請求上限／費率改為同樣對齊。C 在 390px 依序呈現靠左的「目前／草稿」標籤。 |
| 帳戶與作用域 | 1440px 平台管理者及 390px 觸控模擬的 Workspace 管理者都可用鍵盤查閱角色、具名身分與部署路徑，Tab 移到登出，Esc 關閉並返回帳戶焦點。切換 Workspace 後頁首與概況皆顯示所選範圍，換 Project 時清除舊 Workspace。限域身分看不到另一個 Project。 |
| 輪詢焦點 | B 選取 Agent 後收到成功的 session 輪詢，詳情標題仍有焦點，原列仍為目前項目。任務清單下一次輪詢讀到實際更新的時間，保留同一列的連結焦點。 |
| A 待處理原因與連結 | 3 筆排隊顯示最長等待。連結把期間與 `queued` 傳給 Gateway，清單顯示等待符合授權和能力需求的節點。USD 預算估計 150 達到 100 微單位警示門檻，連結落在同一 Project／幣別的預算表。兩條路徑返回皆恢復連結焦點。Workspace 範圍只顯示有權限的排隊連結，無待處理項目的 Project 不顯示該面板。 |
| A 排行分頁 | 隔離資料新增 53 個 Agent 的任務，另加兩筆分別取自其他 Project 和 Workspace 的任務。實際點「下一頁／上一頁」得到 **50 → 4 → 50** 列。Gateway 查詢位移為 **0 → 50 → 0**，維持 `visual-notes/qa` 與相同 UTC 起訖。兩頁剛好涵蓋範圍內 54 個 Agent，返回後第一頁的 50 列順序一致。 |

帳戶、輪詢及待處理操作結果取自基準版補驗。修正後重測改動的樣式與排行切頁，Admin 型別檢查與建置通過。

## 重跑

沿用 [視覺驗收環境](visual-acceptance.md#重跑)，在工作樹根目錄執行。

```sh
npm --prefix ui run build:ui
npm --prefix ui run build -w @agent-gateway/admin
go build -o /tmp/corgi-workbench-design-gateway ./cmd/gateway
PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" \
  ui/.venv/bin/python ui/scripts/workbench_design.py \
  --gateway-bin /tmp/corgi-workbench-design-gateway
```

加上 `--layout-and-ranking` 可單獨重跑樣式與排行分頁。程式輸出實際瀏覽器量測及頁數。
