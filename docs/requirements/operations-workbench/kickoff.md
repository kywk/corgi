# 維運工作台開工說明

B0 至 B7b 已整合。接手時請先核對[驗收缺口](acceptance.md)，再依下列流程重跑受影響案例。Gateway 須搭配 Flyway V8 與同版管理台，V5 至 V8 依序加入模型批次變更、專案啟用計畫、Rudy 操作收據及單線流程。主責及進度見[分工表](tasks.md)，交付順序見[實作計畫](plan.md)。[PM 接手指令](pm-prompt.md)

## 進場

1. 讀根目錄 AGENTS.md，檢查 `git status --short`、`git rev-parse HEAD` 與本批已存在的修改，區分已合併、工作樹與新增工作。保留前一輪修改。需要工作樹時放在 `~/workspace/worktrees/corgi/` 下。存在 `.codegraph/` 時先用 CodeGraph。
2. 只載入本票需求、相關介面、退出條件和下表資料。先核對依賴與唯一寫入者。發現現有程式已覆蓋目標，先補缺少的證據或回歸，不平行重寫。
3. 正式 React 入口為 `ui/admin`，共用元件為 `ui/packages/design-system`。原型僅供設計參考。API 依 [HTTP v1](../../../contracts/http-v1.md)、[OpenAPI](../../../contracts/openapi-v1.json)、handler、儲存層及契約測試四方核對。
4. 按[驗收環境](acceptance.md)建隔離 PostgreSQL，使用 `scripts/flyway.sh` 與專用測試庫。觸及本地實機先依 `local/AGENTS.md`、環境入口與指定說明進場。不要把實際端點、憑證、測試資料或操作紀錄寫入追蹤檔案。

## 依票索引

| 票 | 先讀 |
| --- | --- |
| T00、T01 | [原始矩陣](../project-workbench/integration.md)、[規格 UX-00](spec.md)、[介面缺口](interfaces.md)、AC00 |
| T02–04 | [產品](../../../ui/admin/PRODUCT.md)、[設計](../../../ui/admin/DESIGN.md)、[原型](../../design/agent-platform/index.html)、[互動](interaction.md)、[治理](../consumer-governance/kickoff.md) |
| T05–06 | UX-02、I1、[消費端治理介面](../consumer-governance/interfaces.md)、統計、工作與成本契約 |
| T07–08 | UX-03、I2、[供應商契約](../../../contracts/workbench-providers-v1.md)、[常駐連線開工](../outbound-sessions/kickoff.md) |
| T09–10 | UX-04、I3、[專案發布](../../../contracts/project-workbench-publication.md)、[宿主串接](../../guides/consumer-integration.md) |
| T11–13 | UX-05、I4、[Rudy 規格](../rudy-assistant/spec.md)、[正式旅程](../../guides/rudy-assistant.md)、[對應整合](../../../integration/README.md) |
| T14 | UX-06、[調度](../../../contracts/workbench-dispatch-v1.md)、[演練](../../../contracts/workbench-rehearsal-v1.md)、[資源政策](../agent-resource-policy/spec.md) |
| T15–17 | UX-07、I5、[固定兩步宿主](../../../examples/workflow-pilot/README.md) 及工作流契約 |
| T18 | [驗收](acceptance.md)、各票證據、[前台測試](../../../ui/README.md) |

## B0 交付格式

T00 依下表逐入口展開，從登入、總覽、模型啟停、專案建立、預算、Rudy 確認、Group 到工作流逐一追查。T01 將正向與跨範圍拒絕案例指向相同列。結果回填 [interfaces](interfaces.md) 或其直接連結的矩陣。下列為格式，未完成查證不得填通過。

| 需求及頁面 | 使用者動作／範圍 | 路由與 client | handler／儲存／權限 | 版本／重送／錯誤 | fixture／測試 | 已有、缺口及主責 |
| --- | --- | --- | --- | --- | --- | --- |
| UX-05 預算 | 預覽後調整單一專案與幣別 | P/cost-budgets，見 I4 | 核對 budget.write 與讀權 | 查核並發及回應遺失 | 兩分頁及撤權 | 需查原子版本保護，T12 |

每批變更由整合者核對相關資料表及檔案所有權。可修改或整併已合併的 Flyway 初始版本，依[資料庫說明](../../../db/README.md)從空庫驗證。

| 批次／票 | Flyway 版本及用途 | 主責 | 新庫驗證 |
| --- | --- | --- | --- |
| 尚未分配 | — | — | — |

## 交接模板

```text
批次／任務／需求／驗收案例
基準版本及依賴交付
使用者可完成的操作和重播步驟
異動檔案、契約、範例、遷移與整合入口
驗證環境與角色，通過／失敗／略過／待環境／待使用者驗證
資料範圍、拒絕、重送與稽核核對
剩餘限制、下一位主責及放行條件
```
