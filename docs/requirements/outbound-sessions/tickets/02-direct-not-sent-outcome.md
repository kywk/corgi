# 02: 內建直連 runtime 自動回報未送出

**對應需求：** 單軌已知限制「直連未送出自動回報」（[交接](../../../handoff/single-track.md#已知限制與後續票)）；`contracts/workbench-dispatch-v1.md` 的 Group 備援規則

**What to build:** 受管模型走 `gateway` 路由時，Gateway 回 `502 workbench_model_not_sent`，`runtime/worker.go` 把它轉成 `errWorkbenchModelNotSent`。`manager.go` 再於 `finish` 帶 `dispatch_outcome: "not_sent"`，Gateway 核對證據後換 Group 的下一個 Agent。

走 `node_direct` 路由（`w.direct != nil`）時，這段轉換被跳過。`model_direct.go` 的 `complete` 在所有直連路由都確定未送出後，回傳 `directModelError`，例如最後一條路由 `provider_connect_failed`，或沒有可用的備援 key。結果 runtime 只回報一般 `failed`，Group 不會換 Agent，需要執行端自行回報。

修改後，直連路徑在所有路由都確定未送出時，也會自動在 `finish` 帶 `dispatch_outcome: "not_sent"`。

**Blocked by:** 無

**Status:** done（合併回 `develop`）

## 決策

- **判斷依據：** 只看 runtime 本身已結算的收據，不推測。條件是本次推論每一條直連路由都以 `not_sent` 結算（`/model/settle` 已成功），且至少一條的 `route_failure` 是 `provider_connect_failed`。全部都是 `route_cooling_down` 時不回報 `not_sent`，因為 Gateway 的 `workbenchDeliveryEvidence` 要求至少一筆 `provider_connect_failed` 證據。這個規則不改。
- **一律不回報 `not_sent` 的情況：**
  - 有任一路由結果是 `unknown`、`failed` 或 `succeeded`。
  - 結算失敗或改由對帳（reconcile）處理。
  - 租約已失效。
  
  這些情況維持一般 `failed`。runtime 不追蹤工具 grant：只要模型收據全數確定未送出就回報 `not_sent`，是否已用過工具 grant 由 Gateway 的 `workbenchCompletion` 判定為 `unknown`。Gateway 端仍是最終裁決。
- **單一路由的連線失敗證據（2026-12-10 追加）：** 未設模型備援的直連路由，收據沒有 `route_key`。`/model/settle` 原本只在有 `route_key` 時接受 `route_failure`，帳本原因只會記成 `not_sent`，Group 換 Agent 的證據永遠不成立。修改為：沒有 `route_key` 但帶有效 `dispatch_token` 時，也接受 `route_failure: "provider_connect_failed"`，只寫入帳本 `reason_code`，不觸發路由冷卻或熔斷。有 `route_key` 的既有規則不變。
- **改動範圍：** Gateway 只改上述 `/model/settle` 驗證與帳本原因寫入；`finish` 驗證、`workbenchCompletion` 與 Group 判定規則不改。其他 Gateway 證據不足的情況先停下回報，不自行放寬。
- **不做相容處理：** 開發階段不保留舊行為，也不做相容開關。

## 驗收條件

- [x] `runtime`：直連路徑全數確定未送出時，`Worker` 回傳 `errWorkbenchModelNotSent`（或等價的明確錯誤型別），`manager` 的 `finish` 帶 `dispatch_outcome: "not_sent"`。判斷依據是已結算的收據狀態，不以錯誤字串比對。
- [x] `runtime` 單元測試，涵蓋四種情況：
  - 單一路由 `provider_connect_failed` 會回報 `not_sent`。
  - 第一路由連線失敗、備援路由也連線失敗，會回報 `not_sent`。
  - 第一路由連線失敗、備援路由 `unknown`，只回報 `failed`。
  - 全部 `route_cooling_down`，只回報 `failed`。
  
  另外補一個案例：已用工具 grant 後模型未送出時，runtime 仍回報 `not_sent`，Gateway 判定 `unknown`，不換 Agent。
- [x] Gateway `/model/settle`：無 `route_key`、帶有效 `dispatch_token` 的 `provider_connect_failed` 結算被接受，帳本 `reason_code=provider_connect_failed`，不觸發冷卻；缺 `dispatch_token` 或 `route_failure` 為其他值回 400。
- [x] PostgreSQL 測例：Group 目標的 `node_direct` 路由，第一個 Agent 的直連 Provider 連線失敗後，任務自動交給 Group 下一個 Agent。Agent 型目標維持 `failed`，不換 Agent。
- [x] 契約：
  - `contracts/workbench-dispatch-v1.md` 刪除第 28 行的已知限制。這一行裡外部同名模型那句已由 01 號票解決，一併移除。
  - 補述直連路由的自動回報條件，版本紀錄新增一列。
  - `TestOpenAPIV1MatchesRoutes` 仍通過。
- [x] `examples/`、`integration/`：檢查受影響的直連、Group 案例（例如 A2／A4 的 Group 備援），更新斷言並執行。
- [x] `go build ./...`、`go vet ./...`、`go test -count=1 -p 1 ./...` 通過（OpenCode 以 Go 1.27.5 跑 `-race` 全 repo 與 `integration/run.sh all` 通過，瀏覽器子案例略過）。
- [x] 文件同步：
  - 交接文件已知限制「直連未送出自動回報」改為已解決。
  - `acceptance.md` 第 147 行的限制註記更新。

## 寫入範圍

- `runtime/`：`worker.go`、`model_direct.go`、`manager.go`、`client.go` 及其測試。
- `internal/gateway`：`model_receipts.go`（`/model/settle` 驗證）、必要時 `model_ledger.go` 的原因寫入，以及 PostgreSQL 測例。
- `contracts/workbench-dispatch-v1.md`。
- `examples/`、`integration/` 受影響的案例。
- `docs/handoff/single-track.md`、`docs/requirements/single-track/acceptance.md`。
