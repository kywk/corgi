# 開工說明

從[規格](spec.md)判斷目標與批次，再依[任務](tasks.md)選擇最小閱讀範圍。只有通過[放行條件](acceptance.md)才可把計畫改成已提供功能。

## 第一次進場

1. 讀根目錄 [AGENTS.md](../../../AGENTS.md)，檢查 `git status -sb` 與所在分支。保留既有工作。若使用 worktree，依專案規則置於 `~/workspace/worktrees/corgi/` 下。根目錄有 .codegraph 才優先使用 CodeGraph。
2. 依[清冊](inventory.md)比對本次變動處及目前工作樹 [Flyway 遷移](../../../db/migrations/) 的最高版本。確認前置工作與檔案擁有者。實際本地部署與驗測先依私人環境入口，任何機密與環境紀錄不得進入共用文件。
3. 對照[各批實作與落差](plan.md)及[可執行入口](../../../integration/agent-gateway/README.md)，依變更選擇最小測試，另列需要隔離資料庫、企業 IdP、S3、代理、隔離網段、Collector 或雙瀏覽器的案例。
4. 互通測試依[三語操作](../../../integration/agent-gateway/interop/README.md)分開執行參考端及真實發布，核對用戶端與輸入摘要。
5. 每個變更同批更新正式契約、設定、範例、整合與操作文件。建立 commit 前依根規範載入 smart-commit。未執行案例與未可用環境分開交代。

## 最小閱讀範圍

| 任務 | 先讀 | 現有入口 |
| --- | --- | --- |
| EG02～05 | [介面](interfaces.md)、[資料 B1](data-model.md)、[上游](upstream.md) | go.mod、gateway.go、internal/gateway/auth.go、workbench_publications.go、db/embed.go |
| EG06～08 | [任務與故障圖](architecture.md)、[資料 B2](data-model.md) | invocation.go、dispatch_remote.go、internal/event、internal/artifact |
| EG09～12 | [下游](downstream.md)、[介面](interfaces.md)、[清冊](inventory.md) | protocol_routes.go、protocol_service.go、internal/protocol、internal/connector、examples/stem-demo、integration/harness_test.go |
| EG13～14 | [隔離拓撲](architecture.md)、[常駐連線](../outbound-sessions/kickoff.md)、[治理](../consumer-governance/kickoff.md) | connector.go、cmd/connector、governance_remote.go、internal/telemetry |
| EG15～16 | [上下游旅程](downstream.md)、[產品](../../../ui/admin/PRODUCT.md)、[設計](../../../ui/admin/DESIGN.md)、[原型](../../design/agent-platform/index.html) | ui/admin/src、ui/packages/design-system、examples/customer-assistant |
| EG17～18 | [驗收](acceptance.md)、[清冊](inventory.md)、[整合入口](../../../integration/README.md) | examples、integration、deploy、ui/scripts |

## 交付回報

每批附上編號、完成能力、未完成事項、改動契約與資料表、移除項目、實際指令、案例狀態、可重現的合成證據、下一批可用介面及阻塞原因。依[PM 接手指令](pm-prompt.md)交接。
