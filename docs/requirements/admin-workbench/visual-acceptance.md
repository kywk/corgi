# B／A／C 視覺互動驗收

設計修正前基準為 `8f9fb9d`。三個主畫面的截圖、量測及流程錄影於整合版 `94c9b8e` 的正式建置重新取得。用正式 Admin 建置、實際 Gateway 與一次性 PostgreSQL 驗收。兩名具名管理者從本機合成 OIDC 入口登入，Project、Workspace、Agent、歷史任務與帳務都是專用合成資料。錄影使用同一資料集，保存的畫面與結果不含登入憑證。

[設計規範](../../../ui/admin/DESIGN.md) · [功能規格](spec.md) · [檢查結果 JSON](visual-evidence/checks.json)（具名操作錄影不納入 Git，需重現時由 `ui/scripts/workbench_visual.py` 產生）

## 互動與證據

| 步驟 | 通過條件與觀察 |
| --- | --- |
| 1. A 公司概況 | 本期 16 件、前期 4 件。同為 `qa` 的兩個 Project 合計為兩個活躍 Workspace，成本依 EUR 與 USD 分列。圖表有同口徑的每日資料表。任務與成本下鑽核對實際請求的範圍、日期與維度，返回各自的原始連結焦點。[A 截圖](visual-evidence/02-a-overview.png) |
| 2. B Agent 工作台 | 鍵盤搜尋、篩選、排序、選列、開啟版本及返回保留原列焦點和捲動位置。1440px 顯示 224px 側欄與 360px 詳情欄，1280px 收起次要欄位，390px 改為獨立詳情。長中文名稱可換行。選取時「查看版本與草稿」為主要動作。[B 截圖](visual-evidence/01-b-workbench.png) |
| 3. C 發布審閱 | 候選設定與預檢結果在審閱首屏，作者看得到待核准原因。另一位具名管理者核准、發布後，從稽核讀回公司第 2 版。新 Workspace 分配另走草稿、預檢、雙人核准與發布，從稽核與生效設定讀回分配第 1 版。[C 截圖](visual-evidence/03-c-release.png) |

- 首次等待統一用有效值與缺樣本判讀。本期 4 筆、前期 1 筆缺首次領取時間且零有效樣本時，KPI 與排行均顯示「未知」。完全沒有樣本時顯示「尚無樣本」。瀏覽器另用相同 Gateway 回應重播舊的文案差異，僅把兩期的可用性改為 `partial`，樣本數照用 Gateway 的結果。
- 以實際 Gateway 回應驗證空集合、零分母、無比較基準及值班身分 403。延遲回應、501 和重新整理失敗由瀏覽器攔截個別讀取，驗證載入狀態、未支援訊息、保留觀測時間及重試。
- C 的阻擋原因可用鍵盤定位到模型 ID 差異。另一個具名身分修改草稿後，原視窗收到 409，重新讀取仍保留本地輸入。
- 表單量測包含模型 ID／請求上限、幣別／金額的上下緣及窄版單欄，並驗證 JPY 整數限制。紀錄也包含原生選單展開位置、鍵盤確認與取消、強制色彩箭頭及觸控目標。

## 瀏覽器量測

- Chromium 156 的三張截圖均為 1440 × 1300。B、A、C 的可見文字最低對比分別為 5.41:1、5.68:1、5.41:1，均高於 4.5:1。基準版的 C 預檢標題在第 1362 CSS px。縮短目標區並把生命週期移到審閱之後，核准按鈕下緣在第 827 CSS px，預檢和審閱都在 1080px 可視範圍。
- 1440、1280、390px 的頁面主體水平溢出均為 0px。1440px 以 Chromium 真實頁面縮放調到 200%，量得 720 CSS px，仍能預檢並定位阻擋項目，水平溢出為 0px。[Chromium 頁面縮放 API](https://developer.chrome.com/docs/extensions/reference/api/tabs#method-setZoom)
- 並排與單欄欄位均為 44px 高。桌機選單與欄位等寬，底部不足時往上展開。390px 使用 Chromium 觸控模擬。對比取畫面 DOM 的文字前景及背景色，手機系統選擇器與螢幕閱讀器需要對應裝置驗收。

## 重跑

從此工作樹根目錄執行。需要 Node.js 22.12 以上、Go、OpenSSL、Playwright Chromium、Docker 及本機已快取的 `postgres:17-alpine`。每次執行開新的 loopback 埠及暫存資料庫，結束時回收本次服務。資料庫連線由程式產生。

```sh
npm --prefix ui ci
npm --prefix ui run build
npm --prefix ui run e2e:install
go build -o /tmp/corgi-workbench-visual-gateway ./cmd/gateway
PLAYWRIGHT_BROWSERS_PATH="$PWD/ui/.venv/browsers" \
  ui/.venv/bin/python ui/scripts/workbench_visual.py \
  --gateway-bin /tmp/corgi-workbench-visual-gateway \
  --artifacts /tmp/corgi-workbench-visual-evidence
```
