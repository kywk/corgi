# 現況盤點與改動入口

盤點基準為本機 main 的 dcb3ba5。開工時以最新 HEAD 重核。[HTTP v1](../../../contracts/http-v1.md) 尚未提供建立路由。舊 B5、預留欄位或合成資料不可當放行證據。

| 領域 | 現況 | 改動重點 |
| --- | --- | --- |
| Schema | [V1](../../../db/migrations/V1__baseline.sql) 為 Workspace 複合鍵，[V10](../../../db/migrations/V10__agent_gateway.sql) 有建立權預留 | 核對配給、發布與 V11–V18 歷史依賴，新增關係及版本化歸屬 |
| 控制 | [一般建立](../../../internal/gateway/scopes.go)、[授權](../../../internal/gateway/key_grants.go) 拒絕子案建立權 | 一般建立無法繞過限制，接入 Access Client 管理及子案交易 |
| 身分 | [解析](../../../internal/gateway/consumer_identity.go) 依 Key 所屬 Workspace 找專案 | 先核對來源授權，限定子案映射，保留其他範圍拒絕 |
| 執行 | [握手](../../../internal/gateway/consumer_registration.go) 固定 null／false，[可用性](../../../internal/gateway/consumer_availability.go) 已有摘要 | 同步 [OpenAPI](../../../contracts/openapi-v1.json)、[註冊契約](../../../contracts/openapi-consumer-registration.json)、狀態及所有送件入口 |
| SDK | [Go](../../../sdks/go/registration.go) 限制母案 ID，[Java](../../../sdks/java/src/main/java/com/whippet/corgi/sdk/RegistrationProtocol.java) 與 [Node.js](../../../sdks/node/src/registration.ts) 限制建立權 | 執行端、管理端、型別、錯誤分類、CLI、範例與共用測資同步 |
| 操作 | [授權表](../../../ui/admin/src/keys/grants.tsx) 與 [整合入口](../../../integration/README.md) | 增加工作台、瀏覽器案例、三語同 Key 跨範圍真實派工 |

SP0 須逐一盤點按 Workspace 列舉 Project 的 SQL、任務結果與附件、快取及推播。確認現有同名目標不跨案解析，列出新增拒絕測試。
