# Outbound Agent 的網路與代理設定

[English](../en/guides/outbound-sessions-deploy.md) | 繁體中文

Outbound Agent 由內網主動連到 Gateway，不需要對外開放連入埠。通常以 [corgi-bridge](upstream-agent-integration.md#4-corgi-bridge-與標準-skillmd) 建立連線。

| 端點 | 用途 |
| --- | --- |
| `GET /v1/upstream/outbound/connect` | WebSocket 長連線，優先使用 |
| `POST /v1/upstream/outbound/poll` | 無法使用 WebSocket 時的長輪詢 |
| `POST /v1/upstream/outbound/send` | 搭配長輪詢送出事件與回應 |

三個端點都由 `control-plane` 與 `all` 模式提供，以 `Authorization: Bearer <Agent 憑證>` 驗證。帧格式見 [OpenAPI](../../contracts/openapi-v1.json)。

- 代理須保留 `Authorization`，允許 WebSocket 升級，閒置逾時要長於長輪詢的等待時間。
- 控制面有多個副本時不需要黏著連線。工作階段與槽位存放在共用的 Redis。
- 斷線後重新連線即可續接。執行中的任務以 `attemptId` 核對，過期的回報會被拒絕，見[故障驗收](../architecture/execution.md)。
- 停用 Agent 或撤銷憑證後，既有連線也無法再領取工作。

受管宿主的 [取消與退出流程](upstream-agent-integration.md#受管宿主的取消與退出) 需要所有副本使用相同版本及共用 Redis。先排空舊版正在執行的工作。請保護 Redis 的持久資料並避免淘汰保留紀錄。若 Redis 資料遺失，停止派工，逐一核對 PostgreSQL 領件、停止紀錄及宿主程序，再恢復服務。重連只補送原代次的取消，無法重建已終止 Bridge 行程的狀態。
