# 消費端註冊開工說明

[最新交接與驗證狀態](../../handoff/consumer-registration.md) · [下一位 Agent 接手提示](pm-prompt.md)

**進度**　Q1–Q74 已確認。CR0–CR6 已交付，含審核中心、心跳、三語生命週期與 CLI。驗收證據與環境限制見[交接](../../handoff/consumer-registration.md)。使用中的介面仍查 [HTTP v1](../../../contracts/http-v1.md) 與 [OpenAPI](../../../contracts/openapi-v1.json)。

## 閱讀順序

1. [根規範](../../../AGENTS.md) → [目標規格](spec.md) → [架構及流程圖](architecture.md) → [計畫](plan.md) → [分工](tasks.md) → [必要驗收](acceptance.md)。
2. 協定與三語看 [HTTP](interfaces.md)、[Manifest](manifest.md)、[SDK](sdk.md)、[心跳](heartbeat.md)、[消費端設定指南](../../guides/consumer-registration.md)。
3. 後端看[資料模型](data-model.md)與[治理](governance.md)。工作台看[操作設計](admin-ux.md)及既有產品、設計與原型。
4. 執行 git status -sb，確認共享檔案及負責人。已有 .codegraph/ 才使用 CodeGraph。實際本地操作依私人環境入口。

## CR0 已完成的開工檢查

CR00、CR01、CR02 的結果見交接紀錄。盤點既有路由、資料表、授權測試、版本檢查、SDK 與發布資產。將下列工程細節落到共用 fixture，逐項關閉後才進 CR1。

- 統一 wire 欄位、正式 ID、版本條件、正規化數值及錯誤。凍結最大 Manifest、未知欄位與同名版本競爭測試。
- 驗證未保存需求的快照查詢、無 discover、ETag、健康證據期限和低頻心跳抖動。確定執行個體觀測保留設定與註冊限流預設。
- 凍結三語簽章、依賴套件、CLI 輸出及重試取消。驗證原型與管理權限矩陣，確認第一批負例可重現。

## 測試入口

先核對各 README 的工具鏈與隔離資料庫。以下是現有入口，按變更範圍選用，尚未執行本工作包功能驗收。

```sh
scripts/flyway.sh migrate
scripts/flyway.sh validate
go test ./internal/gateway/... ./internal/protocol/...
(cd sdks/go && env -u GOROOT go test -count=1 -race ./...)
mvn -f sdks/java/pom.xml test
(cd sdks/node && npm test)
```

整合依 [integration](../../../integration/README.md) 與 [UI](../../../ui/README.md) 操作，補上 CR 專屬案例。各批建立可重現的失敗案例後實作，依退出條件記錄結果。文件與測試同批更新，不得以本頁預覽取代正式使用說明。
