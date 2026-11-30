# WB-05 版本試跑驗收

2026-12-01 在分配工作樹驗收。使用專用 PostgreSQL 資料庫內的暫時 schema、正式 Gateway 路由、Admin 正式建置與 Chromium。具名管理者身分由受信測試宿主提供。模型回應由 loopback Chat Completions 供應商提供，案例、工具回覆、帳務和操作身分皆為合成資料。

| 情境 | 驗收結果 |
| --- | --- |
| 正式案例保存與授權 | 保存後重新開頁可讀回同一案例集。舊 suite revision 回 409。具名唯讀者可打開結果，寫入與預估回 403。撤權與跨 Workspace 的案例隱藏，舊權杖缺少試跑權限。 |
| 明確確認費用 | 預估前供應商呼叫為 0。兩個幣別分別顯示上限。案例集變更使舊預估失效，確認憑證綁定送出者。重送已接受的預估取得原試跑 ID。 |
| 同案例執行兩版 | PostgreSQL 專項固定發布版 1 與草稿第 1 版，兩筆案例各執行兩版。四次首輪各有一次工具回合，供應商共收到 8 次呼叫。比較版有 2 個案例改善。即使送出後編輯草稿，該筆試跑仍使用原版本。 |
| 費用與未知用量 | TWD 已知費用為 150,000 micros。JPY 有 1 次用量待確認，總費用保留未知，已知小計 106,000 micros、待對帳上限 8,432,000 micros。試跑帳本的 8 筆模型用量歸屬所選 Project、Workspace、Agent 與版本。 |
| 正式統計 | 以 PostgreSQL 時鐘固定查詢窗口，涵蓋正式任務及完整試跑。正式 Workspace 與整個 Project 的成功率、等待、日趨勢、Agent 統計及費用分組一致。兩者的正式任務數、成功數、活躍 Workspace 及首次等待樣本數皆為 1。成本下鑽只列正式成功任務費。 |
| 稽核、保存與中斷 | 驗證具名案例、試跑、結果讀取與費用稽核。到期清除加密輸入與結果節錄，保留判定與費用。模擬執行期限過期，保留既有結果與可能已送出的費用，供應商呼叫仍為 8 次。 |
| 瀏覽器操作 | 鍵盤從公司 Agent 詳情開啟試跑，儲存並重載案例，預估與確認後取得兩個結果。桌機 1440 px 並排，手機 390 px 堆疊。唯讀者可重開已保存比較，撤權者看不到案例或執行紀錄。 |

瀏覽器的單案例錄影使用 `evaluation-writer`，手機畫面使用 `evaluation-reader`。畫面中的 `alpha/evaluation` 是測試專用範圍。

- [桌機費用預估與確認](evidence/evaluation-quote-desktop.webp)
- [桌機版本結果對照](evidence/evaluation-comparison-desktop.webp)
- [手機唯讀結果](evidence/evaluation-comparison-mobile.webp)
- [具名平台管理者操作錄影](evidence/evaluation-workflow.webm)

## 重現驗證

```sh
npm run build --prefix ui
GATEWAY_TEST_DATABASE_URL='<專用 PostgreSQL DSN>' \
GATEWAY_EVALUATION_PLAYWRIGHT='<已安裝 Playwright 的 Python>' \
go test ./contracts ./internal/gateway \
  -run '^(TestOpenAPIV1MatchesRoutes|TestPostgresEvaluation(Browser)?)$' -count=1 -v
```

三項皆通過。可用 `GATEWAY_TEST_BROWSER_EXECUTABLE` 指定本機 Chromium，並用 `GATEWAY_EVALUATION_SCREENSHOTS` 與 `GATEWAY_EVALUATION_VIDEO_DIR` 指定輸出目錄。試跑支援具有效費率及 token 上限的 Gateway 代理模型、每版 1–8 次模型請求及案例工具替身。整合分支執行全套 Go 回歸。
