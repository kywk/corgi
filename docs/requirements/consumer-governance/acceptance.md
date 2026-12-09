# 消費端治理驗收紀錄

本文件記錄決策與各批驗收結果。案例對應[規格](spec.md)的需求編號；執行環境見[實作計畫](implementation.md#驗收環境)。不得把 token、Authorization 標頭、webhook secret、使用者任務輸入或實際環境資料寫入紀錄。

## 決策紀錄

D1–D10 已於 2026-12-08 由使用者決議，內容見[規格的決策表](spec.md#決策)。之後若變更任何決策，在此記錄日期、變更內容與受影響的任務。

| 日期 | 決策 | 受影響任務 |
| --- | --- | --- |
| 2026-12-08 | 02、04 先開發；「同 Project 多支有效 Key」報表與受影響 Key 清單改為部署前由使用者在 `local/` 以唯讀指令產出，報表不入 git。 | 02、04 |
| 2026-12-08 | Ticket 16 可在 Project 限制新增 `limits.rate_limit_rps`，由既有 Project 政策更新路由讀寫。預設與明示 `0` 都代表不限，舊請求省略欄位沿用已儲存的上限。 | 16 |
| 2026-12-09 | 暫停 Key 數指標採 `gateway_keys_suspended{project,reason}`，保留原 `reason` 並附加 `project`。429 指標維持 `gateway_rate_limited_total{project}`，兩者皆省略 Key 與譜系識別標籤。 | 16 |
| 2026-12-08 | `key.leak.report` 比照 `audit.export`，可由 audit 角色指派的 `permissions` 個別授予；superadmin 預設擁有（依凍結契約既有文字實作）。 | 10 |

| 日期 | 決策 | 變更 | 受影響任務 |
| --- | --- | --- | --- |
| 2026-12-08 | 批次調整（非 D 變更） | 事件出口由第三批提前到 G2，因為交接、複核、閒置都需要通知。 | CG04、CG05、CG06 |
| 2026-12-08 | D10（已確認） | 可見範圍採「Project ∧ 使用者 ∧ 譜系」，保留使用者條件，修正原先只以譜系為界的方向。 | CG01、CG02、CG08 |
| 2026-12-08 | 派工單位（流程） | 派工改以 17 張垂直切片 ticket 進行（可見範圍過渡旗標併入 ticket 02）；CG01–CG08 改為工作範圍參照；遷移號碼改由 PM 依合併順序分配；分支改為 `feature/consumer-governance-tNN`。 | 全部 |
| 2026-12-08 | Ticket 05 環境補登（已核准） | 允許 PATCH 一次補登未指定環境的 Key，讓既有譜系在補齊中繼資料後可輪替。補登 `prod` 沿用 Key 管理權限，補登 `non_prod` 另需 `key.approve`。已指定環境時回 409，環境變更依申請單開立新譜系。補登成功記錄 `environment_backfilled` 稽核。 | 05、09 |
| 2026-12-09 | Ticket 09 原 Project 管理憑證可領取（使用者核准） | Project 管理憑證送件後可用同一支仍有效的憑證領取。Gateway 比對原送件的 Key ID，其他同 Project 憑證回 404，原憑證重複領取回 409。核准及駁回仍須由涵蓋申請範圍、具 `key.approve` 的另一個身分執行。 | 09 |

## 遷移分配表

PM 派工時依合併順序填入，執行 Agent 不得自行取號。

| 號碼 | Ticket | 內容 | 預計是否需要遷移 | 狀態 |
| --- | --- | --- | --- | --- |
| 045 | 02 | 譜系與可見範圍，含 Key 回填、任務／租約及冪等索引 | 是 | 已合併（cfbacc1） |
| 047 | 03 | 輪替前任關聯與預定撤銷時間 | 是 | 已合併（bc2aa09） |
| 048 | 04 | 舊 Key 期限及稽核資料回填 | 是，資料遷移 | 已合併（af53d42） |
| 051 | 05 | Key 中繼資料與治理設定 | 是 | 已合併（a728c7e） |
| 053 | 06 | Key 暫停時間與原因 | 是 | 已合併（4ac295f） |
| 054 | 07 | Project 狀態與變更資訊 | 是 | 已合併（4acc49b） |
| 046 | 08 | 事件 outbox、訂閱及投遞紀錄 | 是 | 已合併（bb4887d） |
| 055 | 09 | 正式環境 Key 申請單 | 是 | 已合併（8dcd7ff） |
| 050 | 10 | Key 格式版本 | 是 | 已合併（d0be6d7） |
| 057 | 11 | Key 交接狀態與期限 | 是 | 已合併（528bf25） |
| 058 | 12 | 譜系複核項目與確認紀錄 | 是 | 已合併（a64a4d9） |
| 059 | 13 | 閒置與到期通知的持久化去重 | 預計需要，待確認能否沿用 08 的事件儲存 | 已合併（fb99060） |
| 049 | 14 | 成本帳本與任務費用的 Key、譜系欄位 | 是 | 已合併（81c31b1） |
| 052 | 15 | 譜系成本警示設定與週期去重 | 是 | 已合併（92c3d91） |
| 056 | 16 | Key 每秒請求數與並行上限 | 是 | 已合併（aabc7cb） |

## Ticket 01 入口核對

核對基準為 `64e6c3a`。凍結後的契約見 [HTTP v1](../../../contracts/http-v1.md#消費端治理的身分與錯誤)及[消費端事件 v1](../../../contracts/consumer-events-v1.md)。新版操作在後續 ticket 啟用。

| 規格 | 現行入口與行為 | 與凍結介面的差異 |
| --- | --- | --- |
| CG-01、CG-02 可見範圍 | `auth.go` 的 `bearer` 已將資料庫 Key ID 放入 `principal.keyID`。任務和租約寫入會帶入 Key ID，內嵌宿主則沒有 Key ID。`tasks.go` 的 `ownedTask`、`resources.go` 的 `resource` 以 Project、使用者與 Workspace 授權讀取，`taskSubmission` 用 Project 查冪等鍵。 | 待加譜系與過渡設定。既有租約建立也以 Project 查冪等鍵。介面只指定新建任務改用譜系冪等範圍。 |
| CG-03–CG-05 輪替與期限 | `projects.go` 的 `rotateKey`、`saveKey` 核發同範圍 Key，`node_credentials.go` 的 `credentialExpiry` 預設 365 天。`revokeKey` 在同一操作呼叫 `op.expire`，執行中任務進入 `cancelling` 並記 `policy_revoked`。過期只影響後續認證。 | 待加前任關聯、定時撤銷、補期限及相應稽核。既有撤銷流程可作為自動撤銷的基線。 |
| CG-06、CG-09、CG-10 核發與審核 | `projects.go` 的 `issueKey`、`listKeys` 搭配 `workbench_authorization.go` 的 `workbenchKeyIssue`。現行讀取只有 Key 清單，輪替與撤銷按 Key ID 操作。 | 待加中繼資料、PATCH、警示標頭與申請單。介面的單筆 Key 形狀適用於異動回應。環境變更依申請單重開譜系，PATCH 欄位沿用介面設計。 |
| CG-07、CG-08 暫停與 Project 狀態 | `auth.go` 的 `bearer` 檢查 Key 的期限與撤銷。`projects.go` 的 `updateProject` 僅更新名稱與背景。 | 待加暫停狀態、Project 狀態路由、建立任務與租約的狀態檢查。 |
| CG-11 離職 | `setGrantRevocation` 與 `revokeActorSessions` 定義在 `auth.go`，由 `http.go` 註冊。工作台角色撤銷另由 `workbench_assignments.go` 處理，涵蓋個人及群組指派。 | 開工說明的 `http.go` 是註冊位置。既有入口分別處理撤權與會話，待新增統一的離職、交接與接手流程。 |
| CG-12、CG-13 複核與閒置 | `gateway.go` 的 `sweep` 既有工作為租約與試跑清理及佇列採樣。 `auth.go` 在認證時更新 `last_used_at`。 | 待加複核、閒置與到期排程。Ticket 01 從交易時間提供內部時鐘接縫，既有 heartbeat 節奏沿用。 |
| CG-14、CG-15 通報與格式 | `saveKey` 核發舊格式，`bearer` 以雜湊查找 Key。 | 待加通報、格式版本及檢查碼。檢查碼定義及離線向量已凍結在契約附錄。 |
| CG-16、CG-17、CG-20 成本與預算 | `costs.go` 的 `listCosts` 先限制 Project／Workspace 範圍，再彙總。`model_prices.go`、`model_receipts.go` 處理 Project 預算及模型預留與結算。 | 待加譜系篩選與分組、Key 門檻及週期事件。現行成本 API 可作為作用域基線。 |
| CG-18、CG-22 流量與觀測 | `scheduling_eligibility.go` 以 Project 並行上限評估派工，`metrics.go` 維護既有派工和租約指標。`projects.go` 的 Project 限制沒有每秒請求數欄位。 | 待加 Key 流量及並行上限、429 與治理指標。Ticket 16 須核對 Project 每秒請求上限的設定來源。 |
| CG-19 事件出口 | `audit.go` 的 `op.audit` 以操作交易寫入稽核，`gateway.go` 有既有背景工作生命週期。 | 待加 `op.emit`、outbox、訂閱、簽章及投遞器。HTTP 訂閱與投遞形狀和簽章輪替用法在事件契約定義。 |
| CG-21、CG08 管理台與舊版基線 | `ui/admin/src/keys.tsx` 與 `api.ts` 使用既有 Key 回應。`integration/README.md` 定義 PT、PW10 等基線及隔離驗收入口。 | 管理台、examples、integration 沿用現行 API。治理操作與新版顯示由後續切片接上，完整跨版重播於 ticket 17 驗收。 |
| CG-23 治理設定 | `workbench_authorization.go` 已有 `settings.read`，設定變更可沿用 `op.audit`。 | 待加治理專用設定路由、`governance.settings.write` 及可由排程讀取的設定。 |

## 驗收案例

| 案例 | 規格 | 正例 | 反例 |
| --- | --- | --- | --- |
| GA1 譜系可見範圍 | CG-01、CG-02 | 輪替後新 Key 讀取輪替前任務、結果與租約成功；遷移前任務仍可由原使用者讀取。 | 同 Project、同使用者 ID 的另一支 Key 讀取回 404；不同使用者 ID 回 404；過渡旗標到期後回 404。 |
| GA2 冪等範圍 | CG-01 | 同譜系相同冪等鍵重送回原 `task_id`。 | 不同譜系相同冪等鍵建立不同任務。 |
| GA3 輪替重疊期 | CG-03 | 重疊期內新舊 Key 都可送件；到期後舊 Key 撤銷且有稽核。 | `overlap_days` 超過上限回 400；對已有後繼者的 Key 再輪替回 409。 |
| GA4 補期限 | CG-04 | 遷移後所有有效 Key 都有 `expires_at`；每支有稽核事件。 | 重跑遷移不改變已補的期限。 |
| GA5 過期與撤銷 | CG-05 | 過期後執行中任務成功提交。 | 撤銷後執行中任務取消，原因 `policy_revoked`；過期 Key 送新任務回 401。 |
| GA6 中繼資料 | CG-06 | 管理台核發時必填欄位齊全；v1 缺欄位成功並帶 `Deprecation`。 | 強制日期後缺欄位回 400；未指定負責人的 Key 輪替回 409 `metadata_required`。 |
| GA7 暫停與 Project 狀態 | CG-07、CG-08 | 暫停後執行中任務完成；恢復後可送件；Project 暫停時可讀既有任務。 | 暫停 Key 回 401 `credential_suspended`；暫停 Project 送件回 403 `project_suspended`；封存後恢復 Project 回 409。 |
| GA8 分級核發與審核 | CG-09、CG-10 | `non_prod` 直接核發；`prod` 申請、他人核准、申請人領取一次 token；同範圍輪替免審。 | `prod` 直接核發 403；自己核准 403；非申請人領取 404；重複領取 409；7 天後申請單 `expired`。 |
| GA9 外洩與格式 | CG-14、CG-15 | 通報命中後 Key 撤銷、任務取消、`key.leaked` 送達；新 token 檢查碼可離線驗證。 | 不符 token 回 `matched:false`；無權限回 403；稽核與日誌查不到原始 token。 |
| GA10 事件出口 | CG-19 | 收端驗章成功；停機 10 分鐘後恢復收到積壓；secret 輪替期間新舊 secret 皆可驗。 | 交易回滾無事件；兩實例同時投遞無重複事件 ID；竄改 body 驗章失敗。 |
| GA11 離職交接 | CG-11 | 離職後 Key 待交接；接手後負責人更新並有稽核。 | 14 天未接手暫停；再 30 天撤銷；未接手前恢復回 409。 |
| GA12 定期複核 | CG-12 | 到期前收到 `review.due`；確認 `keep` 後重新計算下次到期；匯出含複核紀錄。 | 逾期寬限後暫停；`revoke` 撤銷整個譜系；跨範圍確認回 404。 |
| GA13 閒置 | CG-13 | 達通知門檻收到 `key.idle` 一次；再次使用後重置。 | 達暫停門檻自動暫停；dry-run 不寫入任何狀態。 |
| GA14 成本歸屬 | CG-16 | 依譜系篩選與分組的總額等於 Project 總額。 | 遷移前明細的譜系為 `null`，不歸入任何譜系。 |
| GA15 軟性警示與預算事件 | CG-17、CG-20 | 超過門檻發一次事件、請求成功；Project 預算警示與用盡各發一次。 | 同週期不重複發送。 |
| GA16 流量 | CG-18 | 超過每秒請求數回 429 與 `Retry-After`；並行額滿排隊原因 `key_concurrency_exhausted`。 | Key 上限高於 Project 上限回 400；未設定的 Key 不受影響。 |
| GA17 觀測 | CG-22 | 新指標輸出正確。 | 指標輸出沒有 `key_id`、`lineage_id` 標籤。 |
| GA18 管理台 | CG-21 | 鍵盤與 390px 完成核發、申請、核准、領取、暫停、恢復、接手、確認複核、訂閱設定。 | token 與 secret 離開頁面後無法再查看。 |
| GA19 相容 | 全部 | PT 與 PW10 舊版基線重播通過；舊版客戶端不帶新欄位可完成送件與讀取。 | 退回 G1 版本後舊行為恢復。 |

### Ticket 16 雙實例負載（2026-12-09）

隔離 PostgreSQL 由兩個 Gateway 共用。Key 上限為每秒 1 次，`GATEWAY_INSTANCE_COUNT=2`，各實例的初始容量為 1，補充速度為每秒 0.5 次。兩個實例各收到 24 筆並行的 Agent 清單請求。

| 實例 | HTTP 200 | HTTP 429 | Retry-After |
| --- | ---: | ---: | --- |
| Gateway 1 | 1 | 23 | 2 秒 |
| Gateway 2 | 1 | 23 | 2 秒 |

合入整合基準 `07eb70d` 後，48 筆請求在 151 毫秒內完成。46 筆 429 均回傳 `rate_limited`，各實例的 `gateway_rate_limited_total{project}` 為 23。從另一實例暫停 Key 後，兩端都依 `project`、`reason` 回報共用資料庫中的 1 支暫停 Key。

```sh
go test -race -count=1 -v ./integration -run '^TestGA16KeyRateLimitsTwoInstances$'
```

## 批次結果

| 批次 | 日期 | 版本 | 通過 | 略過 | 尚待環境驗證 | 備註 |
| --- | --- | --- | --- | --- | --- | --- |
| G0 | | | | | | |
| G1 | | | | | | |
| G2 | | | | | | |
| G3 | | | | | | |
