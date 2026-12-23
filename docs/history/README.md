# 歷史參考

這裡保存已停用的契約與已完成的計畫。內容描述過去的設計，端點、欄位與流程多數已不存在，**不能當成現行行為**。現況以[系統規格](../../SPEC.md)、[OpenAPI](../../contracts/openapi-v1.json) 與程式為準。

連結目標已不存在的地方改為純文字。這些檔案不再維護。

| 資料 | 保留原因 |
| --- | --- |
| [平台資源庫](agent-resources/library-v1.md)、[資源政策](agent-resources/policy.md)、[執行期 manifest](agent-resources/runtime-v2.md) | 日後設計平台共用 Skill 與強制政策時參考。現行做法見 [ADR-0020](../adr/0020-resource-mounts-belong-to-agent-version.md) |
| [舊 HTTP 契約](http-v1.md)、[E0 企業契約](enterprise-e0.md)、[專案發布](project-workbench-publication.md) | 正式 Key 審核、定期複核、交接與費用警示等未實作功能的設計 |
| [消費端身分](agent-consumers.md)、[MCP 工具](mcp.md) | 消費端 OAuth 與受管工具授權的設計 |
| [子專案 SP0](subproject-sp0.md)、[單線流程](linear-workflow-v1.md) | 決策過程 |
| [Rudy 契約](rudy/gateway-v1.md) | 產品功能已移除，相關議題尚未結案 |
| [v2 重構](plans/v2-refactor.md)、[上游標準化](plans/upstream-a2a-standardization.md) | 已完成的實作計畫 |
| [契約案例](fixtures/) | 上述契約引用的合成資料 |

監控規則、舊瀏覽器驗收腳本與消費端 manifest 所描述的指標與端點不存在，已直接刪除，需要時從版本紀錄 `7d288704` 取回。
