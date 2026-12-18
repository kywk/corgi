# SP7 下游改接差異｜Whippet

[開工](kickoff.md) · [計畫](plan.md) · [任務](tasks.md) · [驗收](acceptance.md) · [規格 Q42–Q46](spec.md#sp7-正式決策q42q46)

依 [SP6 交接](../../handoff/subproject.md#實驗部署與下游驗證)，下游改接後先回報可重現差異，再決定是否調整平台。本頁是 Whippet（測試平臺，母案＋每個業務工作區一個子案）在 `3d126ef` 改接後的回報。Whippet 已用隔離 PostgreSQL 與真實 Gateway 驗過建立、精查對帳、Open／Close、Invoke 與以原 messageId 重放。下列四項無法在平台現行能力下完成。Whippet 目前明確拒絕這些操作，不推算別名，也不直連 HTTP。

## 影響摘要

| ID | 差異 | 層級 | 下游影響 | 性質 |
| --- | --- | --- | --- | --- |
| G1 | 子案任務無法以需求名查詢、取消，重啟後讀不回終態 | SDK、Gateway 定址 | 送出後只能等到期結案，無法取消，非同步結果讀不回 | 程式 |
| G3 | 子案無工具核銷與資源租約路徑 | Gateway 授權 | 下游任務帶工具即整批拒絕，目前只有零工具任務可送 | 授權設計＋程式，或契約明定不提供 |
| G4 | Task 不含實際執行 node／attempt，無可驗證回條 | SDK、契約 | 下游不能對特定執行者交付測試帳密，也不能把結果當作已驗證執行 | 契約＋程式，或明定不提供 |
| G2 | Manifest 技能只有單一正文，無附件 | 契約 | references 須內嵌攤平，失去個別摘要 | 決策，二選一 |

另有六項測試支援需求，大多是 fixture、測試 Key 與文件，見 [§5](#5-測試支援)。

## 1. G1 任務查詢與取消

**現況**

- Go `*Subproject`（`sdks/go/subproject_runtime.go`）只提供 `Close`、`Status`、`Refresh`、`Invoke`。Java、Node 也一樣。
- 子案的本地消費者建立時已有 `{discover,invoke,read,resume,cancel}`（`internal/gateway/child_runtime.go`），權限足夠。問題出在定址：任務路徑以發布別名定位，但 `Invoke` 回傳的 Task 只有 ID、ContextID、Status、Output，不含別名。`childRuntimeRoute` 只放行 `/agents/` 前綴，子案也無法列出目錄。
- SDK 的任務釘選只存在記憶體，任務到終態就刪除。重啟後只憑 taskId 無法讀回（依程式閱讀，未實跑）。

**重現**：在 `integration/` 用既有 fixture 建立以下案例。需求 `writer` 配給到發布別名 `alternate`，送件後分別以兩個名稱讀取與取消。

```go
func TestSP7AliasTaskAccess(t *testing.T) {
	f := newSPExecutionFixture(t)
	b := f.create(t, "team-b")
	f.prepare(t, b, "alternate")
	f.configure(t, b, "writer", "alternate", true)
	pin := f.state(t, b, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")["writer"]
	id := f.send(t, b, pin, "m-1")
	for _, a := range []string{"writer", "alternate"} {
		r, _ := f.caller.request(t.Context(), "GET", b.httpPath(a)+"/tasks/"+id, nil)
		t.Logf("GET /agents/%s -> %d", a, r.status)
	}
	for _, a := range []string{"writer", "alternate"} {
		r, _ := f.caller.request(t.Context(), "POST", b.httpPath(a)+"/tasks/"+id+":cancel", object{})
		t.Logf("CANCEL /agents/%s -> %d %s", a, r.status, r.body)
	}
}
```

`3d126ef` 的結果：

| 動作 | 路徑 | 結果 |
| --- | --- | --- |
| GET task | `/agents/writer` | 404 |
| GET task | `/agents/alternate` | 200 |
| POST `:cancel` | `/agents/writer` | 404 TASK_NOT_FOUND |
| POST `:cancel` | `/agents/alternate` | 200 TASK_STATE_CANCELED |

**下游需要**

- 只憑持久化的需求名與 taskId 就能讀取狀態與終態輸出、取消任務，不依賴 SDK 記憶體。
- 取消冪等：已終態回明確狀態，不回 404。
- 配給已換時回可判定的錯誤（例如 409 加原因碼），不回模糊的 404。
- 三語同步。

方案見 [Q42](spec.md#sp7-正式決策q42q46)。下游接手時只需替換查詢與取消的實作，不需改 schema。

## 2. G3 工具核銷與資源租約

**現況**：`childRuntimeRoute` 的白名單只有 availability、`messages:send/stream`、mcp、`agents/*`、`/artifacts/download`。`/tool-grants/{id}/consume`、`/resources/leases`、`/registrations`、`/workflow-runs` 都不在名單內。註解寫明母案授權不涵蓋子案的租約與工作流，所以這是刻意的設計，不是遺漏。`go test -run TestChildRuntime ./internal/gateway` 可以確認。

**下游影響**：Whippet 的撰稿任務都帶工具（受管瀏覽器、草稿寫入）。這些工具由 Whippet 自己執行，不需要 Corgi grant，但目前契約無法表達「由消費端執行」，Whippet 只能整批拒絕。

**下游需要**（見 [Q43](spec.md#sp7-正式決策q42q46)，擇一並寫入契約）：

1. 開放子案在已核准配給範圍內核銷與租約，並提供超額、未配給、已撤銷的原因碼。
2. 明定子案不提供 Corgi 工具核銷，但允許任務宣告「消費端執行的工具」，結果由消費端回填。
3. 明定都不提供。下游會改成零工具任務，Agent 只回草稿文字，工具全部由 Whippet 執行。

## 3. G4 執行者識別與秘密交付

**現況**：worker-mcp-v1 與 agent-resource-runtime-v2 在節點端有 node_id、attempt_id、lease_version 及 resources loaded 回條，但消費端的 Task 不帶這些資訊。消費端無法確認任務由哪個執行者完成，也沒有綁定實際收件者的秘密通道。

**下游需要**（見 [Q44](spec.md#sp7-正式決策q42q46)）：

- Task 回傳執行的 node、attempt、lease_version，以及可驗證的回條（簽章，或可向 Gateway 查核）。
- 是否提供一次性、可稽核、可撤銷、綁定實際收件者的秘密交付。若不提供，請寫入契約。下游會在 Corgi 路徑永久只用受管帳密模式。

## 4. G2 技能附件

**現況**：Manifest 1.0 禁止套件與附件，資源只能有一份不超過 32768 bytes 的正文。Whippet 八份技能攤平後最大 9,709 B，未超限，但個別 reference 與摘要沒了。

**下游需要**（見 [Q45](spec.md#sp7-正式決策q42q46)）：Manifest 支援附件並帶摘要；或者正式指定由管理端 Skill 套件預裝於節點，並說明子案如何核對節點載入的版本與摘要。

## 5. 測試支援

| 項目 | 現況 | 需要 | 性質 |
| --- | --- | --- | --- |
| S1 Register 成功路徑 | integration 測試 Key 只有 discover／invoke／read，真實 Plan 回 permission_denied | 具 requestAgent／registerSkill 權限的測試 Key 與管理員核准範例 | fixture／設定 |
| S2 子案可用化 | 無從 PENDING 推進到 AVAILABLE 的完整範例 | 發布、當地配給、核准步驟的 fixture 與指南 | fixture／文件 |
| S3 節點載入技能 | 未以真實 Worker 驗 | 子案當地資源摘要一致、主文與 references 實際載入 | 整合測試 |
| S4 預算錯誤碼 | `task_budget_exhausted`（409）、`task_price_unavailable`（403）只在文件 | 實際回應形狀與 traceId | 契約核對 |
| S5 狀態詞彙 | 原生路徑回小寫原生狀態 | A2A 與原生狀態對照表 | 文件 |
| S6 同步終態 | 不清楚 Invoke 何時直接回終態 | 條件與回應形狀 | 文件 |

## 6. 下游驗證方式

Corgi 每放行一項就回報 SHA。Whippet 會更新內附 SDK，重跑它自己的 SP6 fixture 與 Corgi 整合測試，並重做 Whippet 的 T05（串接）、T14（子案管理）、T15（派工）。Whippet 有一個護欄測試，在 Corgi 補上能力時會失敗，提醒下游開放對應功能。

## 7. Whippet 升級說明

**程式與契約基準** `8f5c2d8619e21c350531c4c31f440d69b64740cf`。選用包含此提交的同一版本建置 Gateway、Worker 與內附 SDK。沿用 HTTP v1、握手及 Manifest 1.0，不提供相容層。Flyway V11 已更新，最高仍是 V18。以[新庫部署清單](../../../deploy/README.md)從空庫 migrate、validate，不共寫舊庫。

| 差異 | 已提供 | Whippet 修改與限制 |
| --- | --- | --- |
| G1 | 依需求名及 taskId 查詢、取消、讀回終態 | 保存子案參照及需求名，不自行推算別名。改用 GetTask、CancelTask，Java 與 Node.js 用小寫開頭。重複取消回目前狀態。403 project_inaccessible 或 task_action_denied 停止操作，404 task_not_found 核對身分與映射。409 task_binding_changed、task_project_transferred 改人工對帳 |
| G3 | 初次送件宣告 consumerTools，自訂 Worker 回 toolCall，消費端 SubmitToolResult | 在 Whippet 端保留工具允許清單、權限、冪等紀錄與稽核。403 tool_not_allowed 或 409 tool_result_conflict 不重做。未提供子案工具核銷、租約、註冊或工作流。無支援此協定的 Worker 時維持零工具草稿流程 |
| G4 | 可證實的受管成功執行回傳 executionReceipt，VerifyReceipt 向 Gateway 查核 | 比對實際結果摘要。403 receipt_invalid、410 receipt_expired 或缺證時不可採認。完成起 24 小時有效。未提供秘密交付，維持受管帳密模式 |
| G2 | 管理端發布固定版本套件，GetTaskResources 核對節點載入及逐檔摘要 | 不提供 Manifest 附件。預裝 SKILL.md 與 references，核准當地政策，核對預期技能。409 resource_load_unverified 等待載入證據，resource_digest_mismatch 停止使用 |

**S1–S6**　註冊用母案測試 Key 需 requestAgent、registerSkill，配合管理員覆核。測試執行 Key 需 discover、invoke、read、resume、cancel 與對應目標。子案只做 discover 握手。依[完整範例](../../../examples/subproject/README.md)發布、當地配給與逐項啟用。原生送件 409 task_budget_exhausted、403 task_price_unavailable 都保留 error.traceId。Invoke 回當下快照，詳見[狀態對照與錯誤](../../../contracts/http-v1.md#子案原生任務sp7)。

**下游複驗**　更新內附 SDK 及護欄預期，依序驗 T05（握手、註冊與權限）、T14（建立、配給、移轉與撤權）、T15（別名差異、程序重啟、工具回填、回條與摘要）。以[三語共用測資](../../../integration/testdata/subproject/sp7.json)核對回應形狀，測資中的樣本回條不能送正式服務。Whippet 自身驗收須另記版本及結果。
