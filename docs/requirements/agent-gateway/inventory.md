# B0 契約與清理清冊

這份清冊按功能歸類，供 AT-01、AT-02 及 AT-26 逐項核銷。記錄現有依賴與移除責任，不建立舊版測試基線。實作時以當批搜尋結果補齊具體檔案。若條目仍有業務用途，只移除對舊契約的依賴。

| 現行入口與引用 | 目標處置 | 主責及證據 |
| --- | --- | --- |
| [HTTP 入口](../../../internal/gateway/tasks.go) 的 targets、tasks、resume、cancel 與 [result](../../../internal/gateway/agent_resource_verified_results.go) | 以發布名片、A2A HTTP+JSON／JSON-RPC 和 MCP 交付。移除消費端舊任務路徑，保留共用驗權與狀態交易。 | EG06、09、12，AT-09、14、27 |
| [單一 A2A](../../../internal/gateway/a2a.go)、a2a_params、a2aparams、a2a_list、a2a_tasks、gateway.go、cmd/gateway、GATEWAY_A2A_CONFIG | 移除固定根名片、根 RPC、手寫欄位轉換及內嵌專用開關。以 SDK 搭配發布別名，核對靜態管理頁不攔截路徑。 | EG02、10、12，AT-03、14、18 |
| [消費端驗證](../../../internal/gateway/auth.go)、金鑰治理與 X-Gateway-User-ID | 捨棄自填使用者身分。保留 Key 譜系、暫停、交接與費用追查，補 OAuth 主體。 | EG04、14，AT-05、20 |
| [管理路由](../../../internal/gateway/http.go)、workflows、linear_definitions、resources、tool-grants | 保留管理任務查詢、流程核准與報告、租約及消耗工具授權。宿主取消和補件改接新生命週期，驗證父子關聯。 | EG06、12、15，AT-09、23、28 |
| workbench_providers、公司 Agent、發布與調度 | 保留真實模型、MCP Manager 及受管節點，移除強制遠端 Agent 綁定模型的假設。 | EG05、10、13，AT-06、07、15、19 |
| [Worker MCP](../../../contracts/worker-mcp-v1.md)、[上游工具](../../../contracts/mcp.md)、runtime、cmd/worker-mcp、plugins | 保留領件、租約與工具綁定。各自與消費端 MCP 隔離認證。重複協議解析由 SDK 接手。 | EG11、13，AT-16、17、19 |
| [資料庫](../../../db/README.md)、db/embed.go、internal/testdb | 新版 DDL 替換失效約束與索引，不改已合併檔。ExpectedVersion 依最高版號計算，驗證嵌入清單與空庫一致。 | EG03、06、18，AT-04、26 |
| contracts/http-v1.md、openapi-v1.json、a2a.md、workbench-dispatch-v1.md、fixtures、契約測試 | 管理 API、產品專用業務操作及選用目錄維護 OpenAPI。標準綁定依官方規格驗證。同步異動錯誤、範例與規格索引。 | EG05、12、18，AT-01、26、27 |
| examples/embedded、stem-demo、consumer-rate-limit、customer-assistant、workflow-pilot、linear-workflow | 分別驗內嵌、Web、限流、客服、流程及報告；改掉舊 URL、標頭與私有取件。 | EG09、12、16，AT-18、27、28 |
| examples/consumer-costs、event-receiver、key-scanner、worker-adapter、worker-mcp、rudy-* | 依成本、事件、Key、執行與管理用途逐一回歸，移除只驗舊行為的腳本。 | EG12～16，AT-17、20、26 |
| integration/harness_test.go、a2、a4、workbench、domain、manager_pools、consumer_*、customer_assistant、outbound-sessions、testdata | 共用 fixture 改用新發布與身分。保留跨租戶、節點、費用、合約及失效路徑的負向測例。 | EG12～17，AT-18～21、24～29 |
| ui/admin/src、ui/scripts、ui/admin/scripts、ui/starter | 更新目標設定、憑證、狀態型別與測試資料，清掉固定單一 Agent 及舊流程提示。 | EG12、15，AT-22、23 |
| README、AGENTS、docs/guides、handoff、requirements、architecture、deploy、容器建置、包裝清單 | 逐項換為可執行的新指南，移除只服務舊入口的操作、部署設定與失效連結。外部宿主列出另案驗證，不宣稱已改其他儲存庫。 | EG12、18，AT-02、26 |

## 驗收前重查

```sh
git grep -nE 'GATEWAY_A2A_CONFIG|A2AConfig|X-Gateway-User-ID|/v1/(targets|tasks)|/tasks/[^ ]*/result' -- .
git grep -nE 'result_ref|resultRef|/targets|/tasks|agent-card.json|/a2a' -- examples integration ui deploy contracts docs
git status --short
```

另核對動態拼接路徑、未追蹤新增檔及最終打包清單。搜尋無結果可能回傳 1。合法的 A2A 相對路徑、管理端工作查詢、內部儲存參照與不可變遷移須依用途判斷。核銷時刪除本文不再需要的過渡清單，只保留有效驗收結果。
