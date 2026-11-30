# 自訂 Worker Adapter 指南

自治宿主可以把自訂 `runtime.Worker` 傳給 `runtime.NewManager`。Runtime 管理領件、租約與回收，Worker 接收 `context.Context` 與 `runtime.Assignment`，在工作及資源停止後回傳 `runtime.Outcome`。互動式 Codex、Pi、Claude Code 適用另一個入口。 [Runtime](../../runtime/README.md) · [外部 Worker MCP](worker-mcp.md)

## 跑最小範例

```sh
go run ./examples/worker-adapter
go test ./examples/worker-adapter
```

預期輸出為 `succeeded results/attempt-example 3 words`。範例用固定的字數計算函式代替框架呼叫，將結果存在記憶體。測試驗證原 assignment 的結果引用與取消後等待清理。 [Worker 範例](../../examples/worker-adapter/main.go) · [合約測試](../../examples/worker-adapter/main_test.go)

## 接上框架

1. 將 `assignment.input` 解碼成框架的輸入。依能力需要帶入 `background`、`resume_input` 或已授權的 `prior_result_ref`。以部署端設定決定框架與模型。需要受管模型路由的任務須逐次透過節點合約取得授權與計量。 [節點模型路由](../../contracts/agent-nodes-v1.md#角色與模型路由)
2. 以 `context.Context` 驅動一個受控的框架工作階段。框架若需要領域工具，只配置 assignment 快照與部署綁定的交集。使用原租約向 Gateway 取得 grant，再由 callback 或 MCP 核對原使用者身分及消費 grant。 [工具授權](../../contracts/http-v1.md#節點與租約) · [領域 MCP](../../contracts/mcp.md)
3. 取消時停止新增動作，將取消傳給框架，等待工具、子程序及外部資源都停止，再回 `Cancelled`。若無法確認清理，讓 Worker 維持待回收，交由宿主處理對帳。Runtime 以 Worker 返回視為回收依據。框架的取消確認或程序退出須搭配其工具及資源清理證據。
4. 將框架最終文字與原 assignment 交給 `runtime.ResultStore`。儲存以 attempt ID 與原內容去重，回傳可供原使用者讀取的 `result_ref`。已知輸入、執行或儲存錯誤可在資源停止後回 `Failed`。取消競態所保存的內容仍屬原 attempt，是否公開參照由 Gateway 核對租約後決定。 [結果 callback](../../runtime/README.md#獨立節點)

| 框架 | 取代範例中 `framework` 的部分 | 驗證狀態 |
| --- | --- | --- |
| Pi | 建立單次 SDK session，或由宿主管理 `pi --mode rpc`。送入 prompt 後等 session settled 再擷取最終輸出。取消時清理佇列、送出 `abort` 並核對工具停止。 [Pi SDK](https://docs.pi.dev/latest/sdk) · [Pi RPC](https://docs.pi.dev/latest/rpc) | Adapter 待驗 |
| Hermes Agent | 以 Python runner 封裝 `AIAgent.run_conversation`，將 `final_response` 轉成文字。由 runner 處理中斷並等待工具與資源清理，Go 端只收最終狀態及輸出。 [Hermes Python 整合](https://hermes-agent.nousresearch.com/docs/guides/python-library) | 待驗 |
| DeepSeek Harness (`dsh`) | 以 SDK bridge 執行指定 profile 的一輪工作，將終態與輸出傳回 Go。將工具白名單放在部署的 profile，依 SDK 的取消與等待機制回收該工作階段。 [dsh SDK client](https://github.com/deepseek-ai/deepseek-harness/tree/master/packages/sdk/client) | 待驗 |

框架專用 Worker 暫停開發。新增 Adapter 時可先以假框架覆蓋下列案例，再用所選框架重跑。

| 測試 | 觀察結果 |
| --- | --- |
| 正常完成 | 框架收到已解析的輸入。原 attempt 的輸出只保存一次，Worker 回 `Succeeded` 與 `result_ref`。 |
| 執行中取消 | 取消傳到框架。清理完成前 Worker 持續等待，晚到的模型輸出不發布，清理完成後回 `Cancelled`。 |
| 領域工具與權限 | 只執行原 task、Project、Workspace 及使用者的已授權工具，缺少 grant 或範圍不符時停在領域執行前。 |
| 斷線或結果不明 | 相同結果內容重送回同一參照。保留有副作用的呼叫收據與未確認的回收狀態。 |
