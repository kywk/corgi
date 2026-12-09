# 02: 內建直連 runtime 自動回報未送出

**對應需求：** 單軌已知限制「直連未送出自動回報」（[交接](../../../handoff/single-track.md#已知限制與後續票)）；`contracts/workbench-dispatch-v1.md` 的 Group 備援規則

**What to build:** 受管模型走 `gateway` 路由時，Gateway 回 `502 workbench_model_not_sent`，`runtime/worker.go` 把它轉成 `errWorkbenchModelNotSent`。`manager.go` 再於 `finish` 帶 `dispatch_outcome: "not_sent"`，Gateway 核對證據後換 Group 的下一個 Agent。

走 `node_direct` 路由（`w.direct != nil`）時，這段轉換被跳過。`model_direct.go` 的 `complete` 在所有直連路由都確定未送出後，回傳 `directModelError`，例如最後一條路由 `provider_connect_failed`，或沒有可用的備援 key。結果 runtime 只回報一般 `failed`，Group 不會換 Agent，需要執行端自行回報。

修改後，直連路徑在所有路由都確定未送出時，也會自動在 `finish` 帶 `dispatch_outcome: "not_sent"`。

**Blocked by:** 無

**Status:** todo

## 決策

- **判斷依據：** 只看 runtime 本身已結算的收據，不推測。條件是本次推論每一條直連路由都以 `not_sent` 結算（`/model/settle` 已成功），且至少一條的 `route_failure` 是 `provider_connect_failed`。全部都是 `route_cooling_down` 時不回報 `not_sent`，因為 Gateway 的 `workbenchDeliveryEvidence` 要求至少一筆 `provider_connect_failed` 證據。這個規則不改。
- **一律不回報 `not_sent` 的情況：**
  - 有任一路由結果是 `unknown`、`failed` 或 `succeeded`。
  - 結算失敗或改由對帳（reconcile）處理。
  - 租約已失效。
  - 已使用過工具 grant。
  
  這些情況維持一般 `failed`。Gateway 端仍是最終裁決，runtime 回報後由 `workbenchCompletion` 核對 ledger 與工具證據。
- **改動範圍：** Gateway 的 `finish` 驗證、`workbenchCompletion` 與 ledger 規則不改；只改 runtime。若實作發現 Gateway 證據不足以涵蓋直連，先停下回報，不自行放寬。
- **不做相容處理：** 開發階段不保留舊行為，也不做相容開關。

## 驗收條件

- [ ] `runtime`：直連路徑全數確定未送出時，`Worker` 回傳 `errWorkbenchModelNotSent`（或等價的明確錯誤型別），`manager` 的 `finish` 帶 `dispatch_outcome: "not_sent"`。判斷依據是已結算的收據狀態，不以錯誤字串比對。
- [ ] `runtime` 單元測試，涵蓋四種情況：
  - 單一路由 `provider_connect_failed` 會回報 `not_sent`。
  - 第一路由連線失敗、備援路由也連線失敗，會回報 `not_sent`。
  - 第一路由連線失敗、備援路由 `unknown`，只回報 `failed`。
  - 全部 `route_cooling_down`，只回報 `failed`。
  
  另外補一個案例：已用工具 grant 後模型未送出時，Gateway 判定 `unknown`，不換 Agent。
- [ ] PostgreSQL 測例：Group 目標的 `node_direct` 路由，第一個 Agent 的直連 Provider 連線失敗後，任務自動交給 Group 下一個 Agent。Agent 型目標維持 `failed`，不換 Agent。
- [ ] 契約：
  - `contracts/workbench-dispatch-v1.md` 刪除第 28 行的已知限制。這一行裡外部同名模型那句已由 01 號票解決，一併移除。
  - 補述直連路由的自動回報條件，版本紀錄新增一列。
  - `TestOpenAPIV1MatchesRoutes` 仍通過。
- [ ] `examples/`、`integration/`：檢查受影響的直連、Group 案例（例如 A2／A4 的 Group 備援），更新斷言並執行。
- [ ] `go build ./...`、`go vet ./...`、`go test -count=1 -p 1 ./...` 通過。
- [ ] 文件同步：
  - 交接文件已知限制「直連未送出自動回報」改為已解決。
  - `acceptance.md` 第 147 行的限制註記更新。

## 寫入範圍

- `runtime/`：`worker.go`、`model_direct.go`、`manager.go`、`client.go` 及其測試。
- `internal/gateway`：只新增 PostgreSQL 測例，不改正式程式。
- `contracts/workbench-dispatch-v1.md`。
- `examples/`、`integration/` 受影響的案例。
- `docs/handoff/single-track.md`、`docs/requirements/single-track/acceptance.md`。
