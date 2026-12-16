# 驗證入口與放行紀錄

目前僅有設計文件。SP0–SP6 及 [AC01–18](acceptance.md) 均待實作驗證。以下是現有回歸入口，未新增子專案測試前不構成功能驗收。

## 環境

使用含 testing/synctest 的 Go 工具鏈、Maven、專案指定 Node.js 版本與已安裝依賴。依 [整合說明](../../../integration/README.md) 建立隔離 PostgreSQL，使用具 CREATEDB 的測試帳號，設定 GATEWAY_TEST_DATABASE_URL。Flyway 與測試須指向核准的隔離環境。只從空庫 migrate、validate，再複製範本。實際環境先讀本地入口，不在通用紀錄填入連線資訊。

## 從儲存庫根目錄執行

```sh
git diff --check
scripts/flyway.sh migrate
scripts/flyway.sh validate
env -u GOROOT go test -count=1 -v ./contracts ./internal/gateway ./integration
(cd sdks/go && env -u GOROOT go test -count=1 -race ./...)
mvn -f sdks/java/pom.xml test
npm test --prefix sdks/node
npm run build --prefix ui
```

- SP0 起將共用向量放入 integration/testdata/subproject，由三語及 Gateway 消費。新增契約與交易案例需逐一對應 AC 編號。檢查實際測試數與 skip 原因。
- SP1 起驗證併發建立、收到回應前中斷、限流與拒絕副作用。SP2 起參考[真實 Gateway 測試](../../../integration/sdk_availability/README.md)建立子案整合入口，分別記錄三語與 HTTP 直連的狀態、任務、派工、預留及收據數。
- SP3 起參考[瀏覽器驗證方式](../project-availability/verification.md)，在 ui/scripts 增加子案腳本。Chromium、WebKit 各驗寬窄畫面與無權角色。SP4 使用兩個 Gateway 實例交錯執行接受移轉、舊快照送件與原任務讀取。
- SP5 從乾淨環境跑完整鏈路、[範例](../../../examples/)與[指南](../../guides/consumer-integration.md)。SP6 增加跨期、併發、警示與去重對帳。合成向量、真實整合、瀏覽器結果分列。

| 批次 | 必要證據 | 目前狀態 |
| --- | --- | --- |
| SP0 | 契約差異、資料關聯試驗、共用向量 | 待開始 |
| SP1–SP2 | 空庫、拒絕、三語接真實 Gateway、派工次數 | 待開始 |
| SP3–SP4 | 瀏覽器、跨域、移轉競態、歷史歸屬 | 待開始 |
| SP5 | 完整情境、限制、交接 | 待開始 |
| SP6 | 預算競爭與彙總對帳 | 待開始 |

每次補日期、HEAD、工具版本、案例、命中數、通過、失敗、略過、待環境驗證與證據位置。未命中與略過均不得標示通過。
