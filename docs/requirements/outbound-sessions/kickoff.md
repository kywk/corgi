# 對外常駐連線開工說明

給派工者與執行 Agent 的進場說明。每個任務只讀下列「先讀」文件，不要預先載入整個目錄或其他需求文件。PM 的接手指令見 [PM prompt](pm-prompt.md)。

## 進場前檢查

1. 以 `develop` 為基準，在獨立工作樹開分支 `feature/outbound-sessions/<任務編號小寫>`，例如 `feature/outbound-sessions/os03`。整合分支為 `feature/outbound-sessions`。
2. 確認依賴任務已合併到整合分支（見[分工任務](delegation.md#任務)）。
3. 根目錄有 `.codegraph/` 就用 CodeGraph 查程式，否則用 `rg`。
4. 準備隔離的 PostgreSQL，設定 `GATEWAY_TEST_DATABASE_URL`。不得連到 18081 或任何正式資料庫。

## 各任務先讀

| 任務 | 先讀 | 現有程式入口 |
| --- | --- | --- |
| OS01 | [規格](spec.md)、[介面設計](interfaces.md)、[節點契約](../../../contracts/agent-nodes-v1.md)、[Provider 契約](../../../contracts/workbench-providers-v1.md)、[Worker MCP v1](../../../contracts/worker-mcp-v1.md) | `contracts/openapi_test.go`、`contracts/fixtures/` |
| OS02 | 介面設計的「共通規則」「Session 與傳輸」「指標」 | `internal/gateway/gateway.go`（`Open`、背景工作）、`cmd/gateway/main.go`（HTTP 逾時）、`cmd/gateway/metrics.go` |
| OS03 | 介面設計的「Session 與傳輸」「節點 session」「資料與遷移」 | `internal/gateway/nodes.go`（`heartbeatNode`、`claimTask`、離線判定）、`internal/gateway/migrations/` |
| OS04 | 介面設計的「Session 與傳輸」「節點 session」 | `runtime/manager.go`（`nodeSession.run`、`pulse`）、`runtime/client.go` |
| OS05 | 介面設計的「Session 與傳輸」「節點 session」、Worker MCP v1 | `cmd/worker-mcp/bridge.go`（`heartbeatLoop`、`pulseWithResources`）、`cmd/worker-mcp/gateway.go` |
| OS06 | 介面設計的「常駐服務」、Worker MCP v1 的「一次領件與回收」 | `cmd/worker-mcp/main.go`、`stdio.go`、`journal.go`、`lease.go`、`plugins/worker/` |
| OS07 | 規格 OS-07、介面設計的「Manager 模式」「資料與遷移」、節點契約的「Gateway 配置與報到」 | `internal/gateway/nodes.go`（註冊、外部節點容量檢查、領件條件）、公司 Agent 設定的 handler |
| OS08 | 規格 OS-06、OS-07、介面設計的「Manager 模式」「常駐服務」 | OS06 交付的 `serve` 程式、`plugins/manager/` |
| OS09 | 介面設計的「推論供應反向呼叫」「推論期限與長推論」「資料與遷移」、Provider 契約 | `internal/gateway/models.go`（`invokeModel`、`errModelPending`）、`workbench_provider_discovery.go`、`workbench_providers.go`、`gateway.go`（`modelHTTP`）、`runtime/provider_manager.go` |
| OS10 | 介面設計的「Session 與傳輸」「推論供應反向呼叫」 | `plugins/manager/skills/corgi-manager/scripts/manager.py`、`plugins/manager/test_manager.py` |
| OS11 | 規格 OS-07、OS-13，介面設計的 Provider 與節點回應欄位，[設計](../../../ui/admin/DESIGN.md) | `ui/admin`、`ui/packages/design-system` |
| OS12 | [實作計畫](implementation.md)的「驗收環境」、[隔離整合測試](../../../integration/README.md) | `integration/`、`deploy/` |

## 任務指令範本

派工時把角括號換成實際值，交給執行 Agent。

```text
你負責 Corgi 對外常駐連線的 <任務編號> <任務名稱>。
先讀：<先讀清單>。
寫入範圍限於：<寫入範圍>。超出範圍的變更先回報，不要自行修改。
完成條件：<交付與退出條件>。
驗證：
- go test -race -count=1 <相關套件>（設定 GATEWAY_TEST_DATABASE_URL）
- <任務專屬驗證，例如 integration 案例或 Python 測試>
交付時回報：提交、異動檔案、相容性變更、使用的 fixture、重跑指令與結果、尚待驗證項目。
不得在程式、測試輸出或回報中包含 token、Authorization 標頭或推論正文。
```

## 派工順序

1. **第一波：** 只有 OS01。
2. **第二波（OS01 合併後）：** OS02 完整交付，先提供介面與假實作；OS04、OS10、OS11 以 fixture 開發；OS12 建立多實例、網路故障與負載測試骨架。
3. **第三波：** OS02 交出介面後派 OS03 與 OS09。
4. **第四波：** OS03 合併後派 OS05 與 OS07；OS05 合併後派 OS06。
5. **第五波：** OS06 與 OS07 都合併後派 OS08。
6. **收尾：** OS11、OS12 整合驗收，OS01 更新架構文件。

## 已知前置事項

工作區有三處看起來是同步工具造成的異動，須在相關任務開工前還原：

- `plugins/manager/manager.py` 原本是指向 `skills/corgi-manager/scripts/manager.py` 的 symlink，現在被換成缺少容量回報與 `--check-config` 的舊版實體檔。OS10 開工前處理。
- `skills/corgi-worker`（symlink）被刪除。OS06 開工前處理。
- `plugins/worker/skills/corgi-worker/scripts/worker.sh` 失去執行權限（100755 → 100644）。OS05 開工前處理。
