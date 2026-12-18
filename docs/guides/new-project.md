# 新 Project 設定指南

[部署平台](../../deploy/README.md) → 建立專案與執行資源 → 核發服務身分 → 申請並覆核需求 → 後端握手 → 驗收與交接

已經有 Gateway 時直接從本頁開始，不需要重建資料庫。以下以發票審核服務為例，使用 [三語範例清冊](../../examples/consumer-registration/corgi.yaml)。要整合既有產品時，改用該產品的業務清冊與角色，勿把發票範例送到正式專案。

## 1. 先選對範圍

| 需求 | Corgi 設定 | 消費端保存 |
| --- | --- | --- |
| 一個服務在同一範圍內處理請求，例如 CP 客服 | 一般 Project，為客服需求核准一份預設配給 | Project 正式 ID、清冊摘要、需求名、身分與每輪任務關聯 |
| 每個業務工作區有獨立配給，例如惠比特 | 獨立母案，服務自行建立子案。同工作區的設定與 QA 角色共用該子案 | 來源、母案、穩定外部 ID、建立鍵與原文、子案 ID、角色對應需求及各次 Run |

多個服務各有自己的 Access Client 和 Key。在同一 Workspace 中也要分開授權。業務工作區與 Corgi Workspace 是兩種不同的識別碼。先決定契約、是否有副作用、允許排隊與否、保存模式、費率及預算。

## 2. 管理員建立並發布

1. **建立範圍**　具名管理員選擇或建立 Workspace，指派管理者，再建立 Project。例如在既有工作區執行 `POST /v1/admin/workspaces/{workspace}/projects`，本文為 `{"name":"發票審核","slug":"accounting"}`。保存回應的正式 `id`。清冊可用 Slug，節點授權、管理路徑與 availability 請用正式 ID。
2. **準備執行端**　為 Workspace 開放 Provider、模型與能力，再限定 Project、節點、路由、資源池及席位。受管節點見 [Manager](../../deploy/nodes/manager.md) 或 [Worker](../../deploy/nodes/worker.md)，外部宿主見 [Worker MCP](worker-mcp.md)。節點 token、Provider 憑證與消費端 Key 分開保管。逐案核對[部署核准](agent-resource-policy.md)、節點實際申報與負責模型。外部宿主需有相符的 Provider 與可執行模型，不能只看節點 online。
3. **發布資源與 Agent**　依[資源庫](agent-resources.md)發布 Harness、Skill 與附件，建立 Agent 與契約，再依[資源政策](agent-resource-policy.md)限制適用範圍。若政策指定 Agent，先確認該 Agent 已存在。將 Agent 分配至 Project，預覽完整清冊，由另一名有權限的管理者覆核並發布。保留同案原有發布及版本，檢查目標與別名唯一。詳見[發布指南](agent-publication.md)。
4. **分配服務權限**　建 Access Client，設定 Project、動作和發布目標上限。核發同一 Client 下不同用途的 Key，實際權限取交集。申請用 Key 依清冊開放 `requestAgent`、`registerSkill`、`registerHarness`。執行用 Key 依需要授 `invoke`、`read`、`cancel`、`resume`，探索另授 `discover`。核發與輪替見[治理指南](consumer-key-governance.md)。獨立新發的 Key 即使同 Client，也不保證能讀原譜系任務。
5. **確認節點就緒**　檢查兩次心跳時間遞增、Provider connected、正確模型和空席。隔離測試可將兩個模型系列各限一案一席，確認跨案 Key、反向節點和錯誤資源池都不能領件。切換家族前先停派排空，確認離線，逐項更新授權與宿主核准，再啟動並重查。

## 3. 消費端申請，管理員覆核

從 Corgi 原始碼根目錄執行。先把部署包的 bin 加入 PATH。以下只建立本機範例，清冊與相對路徑的 Skill 必須一起複製。

```sh
set -eu
umask 077
work=$(mktemp -d)
cp examples/consumer-registration/corgi.yaml examples/consumer-registration/check.md "$work/"
cd "$work"
corgi manifest validate --json
```

確認 `project` 與命名空間，依需求調整必填、選填項目與技能，修改後重新驗證。由機密管理工具注入後端環境變數 `CORGI_ENDPOINT`（例如 `https://gateway.example.invalid/corgi`，不加 /v1）與 `CORGI_API_KEY`（原值，不加 Bearer）。這是 CLI 與範例的變數名，產品服務應映射至自己的設定。

- 先用申請身分執行 `corgi manifest plan --json`。核對回傳的範圍、缺件和待審狀態。確定需要申請時才執行 `corgi manifest register --json`。保存 registrationId。中斷後先查原申請，勿重複送件。
- 管理者到註冊審核中心核對來源與摘要，依序處理命名空間、技能、Harness、需求。選擇符合契約的已發布目標，試跑、預覽資源、覆核、啟用。每個需求只選一個預設版本，重新整理後檢查稽核與實際配給。申請受理不代表可派工。
- 換成執行身分，在同一份清冊目錄查詢。正式服務建議選 `verify-only`，SDK 預設 `auto` 可能自動補件。只有已核准的匯出設定時，先比對來源與版本，無須另建申請。

```sh
corgi manifest status --verify-only --json
corgi agent status invoice-reviewer
corgi agent wait invoice-reviewer --ready --timeout 60s
```

範例中的 `invoice-reviewer` 是需求名稱。即使發布別名不同，也用原需求查回與取消。多版並存時核對 manifestHash、bindingId、bindingRevision 和預設版本。若指定 preferredAgent，確認實際打包或掛載的清冊與核准內容一致。政策改版可能讓原配給回 `dependency_unavailable`，先查資源快照與政策版號。

## 4. 設定後端 SDK

[安裝與版本鎖定](subproject-consumer.md)適用一般案與母案。服務啟動時建立長期共用 Client，關閉時釋放。瀏覽器只連產品後端。各 SDK 的初始化與錯誤處理見下表，三語共用[同一組可執行程式](../../examples/consumer-registration/README.md)。

| SDK | 選擇一般案需求 | 交付時核對 |
| --- | --- | --- |
| [Go](../../sdks/go/README.md) | `client.Project("accounting").Agent("invoice-reviewer")` | go.mod、實際 replace 或內附來源、建置版本 |
| [Java](../../sdks/java/README.md) | `client.project("accounting").agent("invoice-reviewer")` | Maven 相依樹、服務包內單一 SDK 與 classpath 清冊 |
| [Node.js](../../sdks/node/README.md) | `client.project("accounting").agent("invoice-reviewer")` | npm 套件、lockfile 完整性及實際載入入口 |

先確認指定的 Project 已載入。Go 找不到本機參照時會回 nil，須先檢查再取得 Agent。依[SDK 連線步驟](consumer-integration.md#三語-sdk-連線)逐案核對握手 errors、必要項、啟用狀態與配給。HTTP 200 或 enabled 單獨都不足以送件。需要即時回答的服務要等 ready，讓模型期限短於後端期限，後端短於前端。取得 taskId 後保存原身分、需求、contextId、messageId 與業務關聯。若為 metadata_only，首次交付時驗答並依業務政策保存必要結果，後續讀回可能沒有正文。

### 需要子案時

僅在母案註冊需求。母案管理員另對來源 Client 開放建立權，握手核對 `permissions.createSubproject`。由產品依[子案改接流程](subproject-consumer.md#服務端改接順序)建立及精確找回。回應遺失時沿用同一鍵與內容，禁止手工補建。等取得正式子案 ID 才綁定子案節點與宿主核准。子案要明確掛載必要套件並逐需求核准當地配給。未配置、部分可用或離線時只依指定需求狀態決定能否執行，禁止自動改派母案或另一模型。

## 5. 上線判定

- 用合成資料走真實前端或服務入口。核對原身分查回、他人遭拒、實際模型、資源版本、輸出、執行次數及費用。傳輸失敗先查原件，取消中等到終態。外部用量不可觀測時另列未知。
- 對可拋棄的測試案驗證重啟查回、排隊取消、撤權及離線恢復。已核准但離線的需求應保留配置，`require-online` 下不能排隊。遇 `409 task_binding_changed` 保留原件，重新核對快照，勿換 Key 重送。
- 交付服務負責人版本摘要、配給與政策版號、身分參照、期限、停派和復原步驟。具體環境資訊存於私人操作目錄。詳見[真實驗收紀錄](../requirements/subproject/sp8/acceptance.md)。
