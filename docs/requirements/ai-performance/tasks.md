# 可分派任務與整合責任

[分批計畫](plan.md) · [驗收案例](acceptance.md) · [接手契約](architecture.md)

W0 的版本、能力與缺口見[基準清冊](baseline.md)，工具見[離線重播](../../../integration/performance/README.md)。W2 已有[三語互通入口](../../../integration/README.md#w2-按鍵接手與三語互通)，G10 的首次送件與租約驗證見[執行架構](../../architecture/execution.md)。G12 的跨主機演練仍待驗收。每卡由一位主責登記分支與修改範圍；測試與程式同卡維護。完成時附受影響的契約、版本、重現命令、指標與尚未涵蓋的情境。共用契約只由 G00／G22 的責任人收斂。

| ID | 主責與可寫範圍 | 前置 | 具體產物與完成條件 |
|---|---|---|---|
| G00 | 整合設計，需求與契約清冊 | 無 | 建立五庫基準版本表，逐一確認穩定送件鍵、回查、補件、串流續訂、取消、回條、資料保留及 SDK 支援。產出正反例，缺少的能力列入 G22 |
| G01 | 效能工程，integration 與合成量測工具 | G00 | 固定操作時間線、重疊區間及缺段測試，產出 L1 對照與重播入口 |
| G02 | 可觀測性，各案適配與用量匯出 | G00 | 採樣驗證跨程序誤差、版本及私密欄位遮罩；故障與正常分組可對帳 |
| G10 | 排程儲存，internal/scheduler、db/migrations | G01、G02 | 權威操作與租約模型，領件、續租、過期接手、舊代次拒絕及原子提交。空庫 migrate、validate，H1/H2/H4 |
| G11 | Outbound 與事件，internal/scheduler/outbound | G10 | 重接後舊 Session 不可回收新名額，通知缺口補查、斷線退避及對帳，H3/H5 |
| G12 | 整合 QA，雙副本失效腳本 | G10、G11 | 送件前後與回寫前故障、帳務及槽位對帳。W1 缺遠端識別時驗待確認；W2 再驗依鍵找回 |
| G20 | 委派，internal/scheduler/dispatch | G12 | waitForChild 改訂閱與狀態輕讀，對照完整快照查詢量。等待補件、取消及遺失通知仍可恢復 |
| G21 | 成果，internal/dataplane/a2a/store、internal/artifact | G12 | 先關閉 DB rows 再讀有界物件，核對順序、記憶體、完整性與超時，H6/H7 |
| G22 | 契約整合，contracts、各 SDK、examples、integration | G12、G00 | 依下方接手契約提供能力檢查與跨語案例。與 G20/G21 平行，完成後交付 WP-03、CPH-02、LA-38 |
| G30 | 消費端整合，跨庫案例及版本清單 | G20–22、各案 W3 | 跨工作區、關頁續跑、CP 選擇、Laddi 同版預覽、重連與撤權。對照 E1–E3 及 L1 |
| G40 | Agent 執行端，角色 Skill、Bridge 與範例宿主 | G30 | 角色最小工具集、原生結構化輸出及降級、輸入預算與版本固定。禁止在 Gateway 引入業務模型代理 |
| G41 | Runtime QA，隔離與成本比較 | G40 | 同模型測逐次啟動、預熱與常駐；在取消和崩潰後檢查工具、殘留與憑證。A2 未過禁止共用程序 |
| G50 | 品質 QA，CI 與合成評估集 | G41、各案 W5 | 固定與保留案例分開，真實評估依版本差異限量觸發。輸出 A1、A2 及退步阻擋理由 |
| G60 | HA QA，整合故障注入 | G50 | 相同版本組合跑 H1–H7，獨立記錄應用接手與共享依賴復原，核對副作用與受理數 |
| G61 | 發布整合，交接與證據清單 | G60、各案 W6 | 確認 E1–E3、版本、回條、影片、敏感資料掃描與遺留問題。合併及清理紀錄完整 |

## W0 首卡交接

讀取 [A2A 契約](../../../contracts/a2a.md)、[消費端指南](../../guides/consumer-integration.md)、[HA 現況](../../architecture/execution.md) 與各案實際送件點。依序填入下列欄位，先用合成請求對照現行行為。能力未證明前標為「待驗」，不可直接假定支援。

| 操作 | 目前可依賴的入口 | G00 必交反例 |
|---|---|---|
| 首次送件 | messageId、A2A 訊息或串流 | 受理後丟失回應，同鍵同內容和異內容 |
| 已取得 Task ID | 查詢、續訂、取消 | 跨專案或撤權，舊連線晚到 |
| 尚無 Task ID | 依穩定鍵追查能力待驗 | 相同外部鍵不同租戶、查無與確知未受理的差別 |
| 補件與回條 | 既有 Task、Context、新 messageId | 重複補件、錯誤來源或成果摘要不符 |

接手驗收至少涵蓋 Go、Java、Node.js，在同一批交付 SDK、範例、消費端指南與 integration。涉及控制面才更新唯一 OpenAPI 並重產。可用既有檢查包括 `go test -race ./contracts/...`、`go test ./internal/controlplane/... ./internal/dataplane/...` 及 `go test ./internal/scheduler/...`。實作卡只選相關檢查，W6 執行完整整合。
