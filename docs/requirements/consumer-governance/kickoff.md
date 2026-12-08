# 消費端治理開工說明

給派工者與執行 Agent 的進場說明。派工單位是 [ticket](tickets/README.md)；每張 ticket 只讀下列「先讀」文件，不要預先載入整個目錄或其他需求文件。PM 的接手指令見 [PM prompt](pm-prompt.md)，目前進度見[交接文件](../../handoff/consumer-governance.md)。

## 進場前檢查

1. 以 `develop` 為基準，工作樹放在 `~/workspace/worktrees/corgi/<分支>`。整合分支為 `feature/consumer-governance`，ticket 分支為 `feature/consumer-governance-tNN`，例如 `feature/consumer-governance-t02`（git 不允許整合分支與 `feature/consumer-governance/tNN` 並存）。
2. 確認 ticket 的 **Blocked by** 都已合併到整合分支，狀態為 `done`。
3. 若 ticket 需要遷移，向 PM 取得驗收紀錄「遷移分配表」中的號碼，不要自行取號。
4. 根目錄有 `.codegraph/` 就用 CodeGraph 查程式，否則用 `rg`。
5. 準備隔離的 PostgreSQL，設定 `GATEWAY_TEST_DATABASE_URL`。不得連到任何共用或正式資料庫。

## 各 ticket 先讀

先找出 ticket 對應的工作範圍，再讀下表該範圍的列。

| Ticket | 工作範圍 |
| --- | --- |
| 01 | CG01（另加 CG04 的背景工作入口，用於可注入時鐘） |
| 02、03、04 | CG02、CG07 |
| 05、06、07、09、10 | CG03、CG07 |
| 08 | CG04、CG07 |
| 11、12、13 | CG05、CG07 |
| 14、15、16 | CG06、CG07 |
| 17 | CG08 |

每張 ticket 都包含管理台與 examples／integration 的對應變更，CG07、CG08 的先讀文件一併適用。

| 工作範圍 | 先讀 | 現有程式入口 |
| --- | --- | --- |
| CG01 | [規格](spec.md)、[介面設計](interfaces.md)、[HTTP v1](../../../contracts/http-v1.md) 的「通用格式與身分」「作用域與管理路由」「機器憑證期限與輪替」「模型成本、預算與對帳」 | `contracts/openapi_test.go`、`contracts/project_workbench_rbac_test.go`、`contracts/fixtures/` |
| CG02 | 介面設計的「Key 物件」「可見範圍」「輪替與期限」「資料與遷移」 | `internal/gateway/projects.go`（`rotateKey`、`saveKey`、`revokeKey`）、`auth.go`（`bearer`）、`tasks.go`（`ownedTask`、`expire`）、`resources.go`、`node_credentials.go`（`credentialExpiry`） |
| CG03 | 介面設計的「中繼資料與核發」「暫停、Project 狀態與離職」「外洩通報與 Key 格式」「治理設定」「認證行為」 | `internal/gateway/projects.go`、`workbench_authorization.go`（`workbenchRoleActions`）、`http.go`（`setGrantRevocation`、`revokeActorSessions`）、`auth.go` |
| CG04 | 介面設計的「事件出口」、新契約 `contracts/consumer-events-v1.md` | `internal/gateway/gateway.go`（背景工作迴圈）、`audit.go`（`op.audit` 的交易寫法） |
| CG05 | 介面設計的「暫停、Project 狀態與離職」「複核與閒置」「治理設定」 | `internal/gateway/gateway.go`、CG03 的治理欄位、CG04 的 `op.emit` |
| CG06 | 介面設計的「成本與流量」「指標」 | `internal/gateway/costs.go`、`model_prices.go`、`model_receipts.go`、`scheduling_eligibility.go`、`metrics.go` |
| CG07 | 規格 CG-21、介面設計的 Key 與申請單欄位、[設計](../../../ui/admin/DESIGN.md) | `ui/admin/src/keys.tsx`、`api.ts`、`routes.ts`、`ui/packages/design-system` |
| CG08 | [實作計畫](implementation.md)的「驗收環境」、[驗收紀錄](acceptance.md)、[隔離整合測試](../../../integration/README.md) | `integration/`、`examples/embedded/`、`ui/scripts/smoke.py` |

## 任務指令範本

派工時把角括號換成實際值，交給執行 Agent。

```text
你負責 Corgi 消費端治理的 ticket <NN> <標題>。
先讀：docs/requirements/consumer-governance/tickets/<NN>-<slug>.md、<先讀清單>。
遷移號碼：<分配的號碼或「不需要」>。
寫入範圍限於：<寫入範圍>。超出範圍的變更先回報，不要自行修改。
完成條件：ticket 的所有勾選條件，加上管理台、examples 與 integration 的對應變更。
驗證：
- go test -race -count=1 ./internal/gateway/... ./contracts/...（設定 GATEWAY_TEST_DATABASE_URL）
- <任務專屬驗證，例如 integration 案例、UI smoke>
交付時回報：勾選結果、提交、異動檔案、相容性變更、使用的 fixture、重跑指令與結果、通過／略過／尚待環境驗證項目。
不得在程式、測試輸出或回報中包含 token、Authorization 標頭或 webhook secret。
```

## 派工順序

依 [ticket 派工前沿](tickets/README.md#派工前沿)派工：Blocked by 全部 `done` 的 ticket 即可開工，同一時點可並行。會改到相同檔案的 ticket 已用 Blocked by 串成鏈（02→03→05→06），不要為了加速而拆開。

## 已知前置事項

- `KeyEntry`（`ui/admin/src/api.ts`）目前沒有 `expires_at` 與 `last_used_at`，CG07 在 G1 補上。
- 背景撤銷目前只檢查 `revoked_at`，不檢查 `expires_at`。這符合 D7（過期讓任務跑完），CG02 只補測試與註解，不改行為。
- 現行沒有單一離職入口；CG03 新增 `POST /v1/admin/actors/{actor_id}/offboard`，組合既有撤權與會話撤銷。
- 輪替的稽核事件以新 Key 作為 `credential_id`，`manageKey` 沒有另外記錄舊 Key，無法可靠回推歷史譜系；遷移 045 把每支既有 Key 視為獨立譜系。若 CG02 確認稽核的路由資訊能可靠對應新舊 Key，可改為回填，並在驗收紀錄記錄。
