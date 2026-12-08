# Rudy 線上客服 v1

全站 Rudy 和頁面內的「請 Rudy 排錯」共用客服入口。具名使用者以目前的 `rudy.model.diagnose` 權限在全平台或指定的 canonical Workspace／Project 提問。讀取任務引用另需 `settings.read`。指定 Gateway 實測需全平台 `provider.settings.write`。Sandbox 引用依已確認的範圍對應套用試跑查閱權限。Gateway 逐次檢查範圍與引用權限，讀取既有問答也會重新驗權。

## 問答

路徑前綴為 `/v1/admin/workbench/rudy/chat`。所有回應使用 `Cache-Control: no-store`。[OpenAPI](openapi-v1.json)

| 方法 | 請求與結果 |
| --- | --- |
| `GET` | 選填 `workspace_id`、`project_id`、`conversation_id`。回傳 `scope`、`can_ask`、`quota`、`plan`、`max_question_bytes`，以及適用的 `guidance` 和具名操作者在該範圍與對話的 `latest_turn`。 |
| `POST /turns` | `Idempotency-Key` 標頭，本文含 `question`、`hard_limit_tokens`，可附 `scope`、`context`、`conversation_id`、`accept_unknown_usage`。新工作完成回 `201`，重送既有結果回 `200`，原工作進行中回 `202`。 |
| `GET /turns/{work_id}` | 讀取自己的原工作，完成回 `200`，進行中回 `202`。工作識別可用於重開原結果。 |

`scope` 可為全平台的空物件或 Workspace 與其下的 Project。問題最多 1,536 個 UTF-8 位元組。`context.page` 使用工作台頁面代碼。引用單一資源時傳 `provider_id` 與選填的 `model_id`、`task_id` 與選填的 `attempt_id`、`verification_work_id`、`sandbox_run_id`，或下節的草稿識別與版本。Gateway 從資料庫查出已授權的版本、狀態、阻擋及工作識別。上游只取得問題、範圍和這些結構化欄位。端點、憑證、任務本文、草稿正文、工具資料及上游錯誤本文留在原服務。客服問題欄位拒絕可辨認的客服或接入草稿憑證。

`references.target` 或 `references.diagnosis.task` 保存受測工作的 Gateway 紀錄，包含指定目標、狀態和可核對的版本。工作結果以這些欄位為準。`answer` 是客服解說，`attempts[]` 是本次客服實際派送與略過的原因。客服取得備援回覆後，原模型實測及 Worker 試跑的狀態與證據依舊由各自的工作契約判定。無相容客服模型時，`guidance` 提供固定操作步驟。具備全域設定權時附 `support_settings` 入口。

### 草稿頁面引用

已儲存的 Gateway、Harness 或 Skill 草稿可在頁面選「用 Rudy 詢問草稿」。`context` 傳正整數 `draft_version` 及單一草稿識別。Gateway 使用 `gateway_draft_id`，在全平台範圍檢查 `provider.settings.write`。Harness 或 Skill 使用 `resource_id`，套用原草稿管理權限。公司資源使用全平台範圍，Project 自有資源使用已確認對應的 canonical Workspace 與 Project。

Gateway 送出前核對目前草稿版本，落後版本回 `409 rudy_chat_draft_changed`。`references.draft` 只含 `kind`、`resource_id` 及 `draft_version`，列於工作台「Gateway 引用與客服選路」的本次使用資料。既有問答保留當時版本，查閱時重新檢查原資源權限。 [草稿提問範例](../examples/rudy-chat/README.md#從草稿就地提問)

## 配額與重送

- `platform_support` 為全平台每日共用 65,536 Token，於 UTC 日界重置。估算為每次呼叫輸入約 1,024 Token，輸入及輸出上限分別為 4,096 和 256 Token。Gateway 以 UTF-8 長度加協定餘量檢查送出的輸入，將通過檢查的輸出送給使用者。
- 問答以設定中的候選數計算整筆硬上限。Gateway 在交易中預留完整路徑；餘額不足回 `409 rudy_chat_quota_exhausted`，核准上限已變更回 `409 rudy_chat_hard_limit`。當下無可派送的模型時，固定導引上限為 0。
- `usage` 回傳已量測的輸入、輸出、硬上限及入帳或預留用量。`measured` 按上游有效計量結算；`not_sent` 為 0；`unknown` 保留該次呼叫的上限。上游回報超額時停止後續客服選路，保留已核准額度並回傳原因。此配額獨立於 Project 預算、平台驗證配額及上游帳單。
- 同一具名操作者及 Workspace 內，以相同冪等鍵和請求取回原工作。重用鍵但變更請求回 `409 idempotency_conflict`。同一範圍與對話有不同問題進行中時回 `409 rudy_chat_in_progress`。上一筆相同問題及引用的用量待確認時，另開工作須傳 `accept_unknown_usage:true`。
- 每個上游請求至多 10 秒，並受 Gateway 更短的呼叫期限限制。瀏覽器斷線後，已預留的工作繼續結算。Gateway 中斷使工作超過期限時，下一次查詢顯示 `chat_interrupted` 並維持預留，供操作者核對用量。

## 客服模型設定

全域 `provider.settings.write` 可讀設定，實測和確認套用需要具名管理者。客服可選擇已啟用且清冊已確認的 OpenAI 相容 Provider、inbound MCP Manager 或 outbound 推論 Provider。首個 Gateway 的接入流程使用 OpenAI 相容端點，通過實測並具名啟用時可建立初始主要模型。已存在的選路按其具名確認版本生效。 [Provider 契約](workbench-providers-v1.md)

| 方法 | 請求與結果 |
| --- | --- |
| `GET /settings` | 回傳 `version`、`routes`、`verification_quota`、`verification_plan` 及近期 `verifications`。 |
| `POST /settings/verifications` | `Idempotency-Key`、`provider_id`、`model_id`、`hard_limit_tokens`，選填 `accept_unknown_usage`。沿用 128 Token 平台驗證方案，向指定模型送出固定測試文字。`201` 回新紀錄，同鍵重送時依狀態回 `200`／`202`。 |
| `PUT /settings` | `expected_version`、`confirmed:true`、由主要到備援排序的 `routes`。每筆帶 `provider_id`、`model_id`、`verification_work_id`、`data_policy`。回傳生效的 `version` 和 `routes`。 |

最多三個不同的模型配對，空陣列會啟用固定導引。實測證據綁定精確的模型配對與連線。傳入型連線變更端點或憑證後須重新同步與實測。MCP Manager 的證據另綁定連線模式與清冊 revision，revision 變更後須重驗。outbound Provider 以經驗證的 session 聯絡 Gateway，同一 Provider 以相同 revision 重連時可繼續使用原證據。正式選路版本保留確認者及時間。每次主要或備援派送都重新檢查設定版本、實測證據、Provider 可用性及 Workspace grant。`platform_only` 限全平台提問。`workspace_grant` 另允許當前已獲該 Provider 使用權的 Workspace。客服使用平台配額，Project 的模型別名由既有任務調度判定。指定模型實測始終針對該模型。 [首個 Gateway 契約](rudy-gateway-v1.md) · [Provider 授權](workbench-providers-v1.md)

inbound MCP Manager 使用 `corgi/models/chat`。outbound Provider 透過既有 session 接受 offer 並提交結果，適用客服的單次期限。確認未送達時用量為 `not_sent`，接受後逾時或失聯但沒有結果時保留 `unknown` 及該次 Token 上限。同一實測或問答的重送沿用原收據。外部 Worker／Manager 節點的 `worker_pools` 供任務派工使用，節點契約沒有可供客服直接調用的模型推論入口。 [節點 session 契約](node-sessions-v1.md#推論供應反向呼叫)

## 私人對話接線

- 工作台送出 Workspace 的第一則問題前會建立私人對話。有可查證的頁面引用時會一併連結工作證據。重開私人歷程選取對話後，可沿用同一 ID 繼續提問。全平台客服沿用全平台工作紀錄。 [私人歷程契約](rudy-history-v1.md)
- `rudy-chat-api.ts` 匯出 `RudyChatRequest`、`RudyChatTurn` 和 `rudyChatAPI`。`RudyChatPanel` 接受選定的 `conversationId`。前端以 Workspace／Project 與會話 ID 重建元件，回應帶 `conversation_id` 及穩定的 `work_id`。 [客服面板](../ui/admin/src/rudy-chat.tsx)
- `internal/gateway/rudy_chat_store.go` 的 `rudyChatHistory` 介面接受 `requireRudyConversation(workspaceID, conversationID string) error` 與 `appendRudyExchange(workspaceID, conversationID, workID, question, answer string) (bool, error)`。啟用歷程後，Gateway 在預留前驗證擁有權，結算交易中附加真正的問答或固定導引。無歷程接線時，帶 `conversation_id` 的請求回 `409 rudy_conversation_unavailable`。
- 對話刪除交易呼叫 `deleteRudyChatContent(workspaceID, conversationID string) error` 清除該使用者的重播密文。`gateway_rudy_chat_turns` 保存收據和冪等紀錄，`gateway_audit` 保存客服派送、完成及具名設定事件。問答文字存放於私人資料。原本已刪除的工作會回 `404`，晚到結果仍可結算正式收據及稽核。

[操作範例](../examples/rudy-chat/README.md) · [整合驗收](../integration/README.md#rudy-線上客服與備援)
