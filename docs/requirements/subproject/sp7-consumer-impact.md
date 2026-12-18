# SP7 對既有消費端的影響

比較 SP6 `3d126ef` 與 SP7 `deda7a8`（程式 `8f5c2d8`）。本文是程式與契約盤點。Corgi 的 [AC01–24](verification.md#sp7-執行面驗收2026-12-18) 已通過隔離驗收，兩個下游的實際部署仍須各自驗證。以下版本是盤點起點，改接前先核對最新提交與本地差異。

## 先判斷影響

| 既有用法 | SP7 影響 | 必要處理 |
| --- | --- | --- |
| 一般專案呼叫具名 Agent | HTTP v1、握手和 Manifest 1.0 維持原版。子案路徑不適用 | 保留原入口，重驗連線、串流、取消與讀回。勿送子案專用工具宣告 |
| 子案依需求名送件 | 可在新程序依原需求名操作任務。需求名與發布別名可能不同 | 保存正式子案 ID、需求名、taskId、原呼叫身分參照與業務請求識別。勿保存明文 Key 或自行猜別名 |
| 自行解析 Task、嚴格驗證回應 | 快照及串流可包含 toolCall、executionReceipt。HTTP 200 可能仍在 queued | 同步更新解析器、欄位白名單與測資。分開處理原生狀態和 A2A 狀態，缺 output 不視為空答案 |
| 已有環境或舊 SDK 鏡像 | Flyway V11 已改，最高仍是 V18。版本號相同無法證明結構或 SDK 一致 | 用空庫 migrate、validate，對齊 Gateway、Worker、SDK 的原始碼提交及產物摘要。禁止沿用舊庫或搬移舊任務 |
| 依賴舊 Key、專案 ID、配給或節點核准 | 重建後原記錄不存在，相同 slug 也無法承接原授權 | 停止舊送件與背景重試，隔離舊映射及未結案任務。重建身分、金鑰、發布、核准與配給，更新宿主允許清單及消費端設定。舊單另行對帳 |

## CP 智能客服

盤點前端 `fd383b6b`、後端 `ebf16f47c`，均為 `feat/cowyao`。

- 前端 `api/cowyao.ts` 經客服後端傳送訊息、查詢輪次、取得目錄。前端不持有 Corgi Key，SP7 未要求變更這三個入口。檢查功能旗標、反向代理、串流緩衝與逾時。測試用合成身分可隔離登入相依，仍須連到真實客服後端。
- 後端 `service/lib/README.md` 固定 SP6 Java SDK。依該檔流程以目標版重建並替換 JAR、POM，更新來源紀錄。相同 SNAPSHOT 座標可能命中舊快取，使用乾淨 Maven 快取並比對最終封裝的 JAR 摘要。
- `CorgiGateway.java` 以一般專案連線、訂閱、串流、查詢和取消。重新核准 `cowyao/agent/corgi.yaml` 的需求與預設配給，驗證目錄及 Answer v2。既有 `CorgiMapping.java` 把 input_required 視為失敗，若要引入工具回合必須先改狀態流程。檢查 runtime_unavailable 的未知錯誤分支，保留 traceId。
- 驗收執行 CorgiSdkCompatibilityTest、CorgiGatewayTest、前端客服測試，另顯式開啟預設排除的 corgi-live、golden-live。以合成資料驗 CorgiGatewayLiveTest、CorgiAnswerLiveTest、CowyaoGoldenReplayTest、連續送件、取消及轉真人。記錄席位不足與重複送件的差異。前端 IDP 列為排除項，模擬回應不得計入真實推論。

## 惠比特（Whippet）

盤點 `985fcb3`。惠比特 Workspace 是下游業務工作區，Corgi Workspace 是資源授權範圍。兩者不共用識別碼。

- `services/server/go.mod` 以 replace 指向 `third_party/corgi-sdk-go`。依 VENDORED.md 從目標提交整批更新來源、結構描述與模組檔，記錄 SHA，重建 Server 映像。Go 的 Task 與送件結構新增欄位，檢查無欄位名的結構初始化、狀態判斷與嚴格 JSON 驗證。
- `sp6_links.go` 在工作區首次選用 Corgi 時建立意圖。新建工作區且未選用時預期零子案。指派後由背景對帳，以同一母案下的 `whippet-<workspaceID>` 對應一個子案。以兩角色同時選用、解除再選及重啟證明只建一次。核對管理端和工作區連結的正式 ID，手工預建無法證明下游建立功能。
- `sp6_dispatch.go` 仍以 G1、G3、G4 缺口拒絕部分操作。更新 SDK 後需改接 Query、Cancel、結果查核及相應測試。母案申請兩項需求及技能，子案繼承後仍需當地發布、預覽、配給與啟用。建立成功不代表可接單。待配置、部分可用與撤權時不得重建或退回母案送件。
- 依 [Whippet 升級說明](sp7-downstream.md#7-whippet-升級說明) 分列 T05、T14、T15 的實測與缺口。仍須拒絕秘密交付。若 Worker 不支援消費端工具，僅能驗無工具流程，不能宣稱工具驗收通過。

## 所有子案呼叫端的處理規則

依 [HTTP 契約](../../../contracts/http-v1.md#子案原生任務sp7) 與[三語共用測資](../../../integration/testdata/subproject/sp7.json) 驗證 Go、Java、Node.js。Node.js 需同步更新執行階段的 schema 驗證。測資回條不能用於實機。

| 情境 | 處理 |
| --- | --- |
| 新程序查詢或取消 | 用原主體及原需求名。查詢需 read，取消需 cancel。取消用 POST 加 `:cancel` 及空物件，裸 POST 回 404。重複取消應保持終態及帳務 |
| 403 project_inaccessible、task_action_denied 或 404 task_not_found | 停止操作並核對可見性、動作、原 Key、需求與映射。不得換 Key 探查或自動重建 |
| 409 task_binding_changed、task_project_transferred | 停止追蹤新配給，保留原單對帳。勿把舊任務送到新目標 |
| 409 task_budget_exhausted、403 task_price_unavailable | 分查預算及計價設定，保留 traceId，不以重送繞過 |
| 工具等待 | 首次送件宣告 consumerTools，僅限已核准的受管子案。消費端驗權、去重、執行、稽核，以 resume 回填。403 tool_not_allowed 或 409 tool_result_conflict 不重做副作用 |
| 受管成功任務回條 | 有 read 且證據完整才可取得。每次可重新簽發，從完成起 24 小時到期。以完整回條向 Gateway 驗證並比對 answer 原始位元組摘要。缺證、403 receipt_invalid、410 receipt_expired 均不可採認。回條不含秘密或額外授權 |
| 技能載入 | 管理端預裝並核准固定版本。比對載入事件、SKILL.md 及 references 的摘要。409 resource_load_unverified 等待證據，resource_digest_mismatch 停用受影響流程。Manifest 不夾帶附件 |

每個消費端分別記錄版本、SDK 來源及封裝摘要、業務請求與任務關聯、實際節點及模型、終態、錯誤原因、後臺配置與費用核對。環境資料、截圖與原始結果僅留在 Git 忽略的私人目錄。未跑、模擬、被拒與實測通過分列。
