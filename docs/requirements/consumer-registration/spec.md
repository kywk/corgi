# 消費端註冊、Agent 配給與握手

**設計已確認，功能待分批實作。** [開工導覽](kickoff.md) · [架構流程圖](architecture.md) · [後臺操作](admin-ux.md) · [計畫](plan.md) · [分工](tasks.md) · [驗收](acceptance.md) · [設定指南](../../guides/consumer-registration.md)

本頁記錄已確認的目標設計。現行握手見 [HTTP v1](../../../contracts/http-v1.md#握手與可用性)，設計理由見 [ADR-0011](../../adr/0011-consumer-agent-assignment.md) 與 [ADR-0012](../../adr/0012-resource-and-binding-versions.md)。實作時直接更新契約、三語 SDK 和 Flyway 初始結構，不保留舊版流程或搬移資料。

## 兩種入口

- 管理者先配置 Project，核准配給並匯出設定。SDK 載入後，Gateway 在握手時確認各項配給仍有效。匯出檔攜帶穩定的配給識別碼與版本，檔案本身不授予權限。
- 管理者建立空 Project 並核發憑證。消費端首次握手可提出 Agent 需求及 Skill、Harness 註冊申請。管理者在後臺檢視、測試並啟用前，申請中的內容不可供業務呼叫。自動比對只提供建議。

沿用[各 Project 獨立握手與啟停](../project-availability/spec.md)。若四項需求中三項已配給且可用，第四項沒有配給，SDK 應保留全部四項結果，僅第四項顯示 unavailable。Gateway 對 SDK 與直接 HTTP 呼叫都要在執行時驗證有效配給與版本。

## 授權與識別（Q1–Q5）

1. Project 限定可用目標，管理者再明確授權各 Access Client。ERP 獲准後，CRM 仍須另獲授權。多個消費端可以共用同一目標。
2. Access Client 是 Workspace 內下游服務的持久身分。同一服務的多個執行個體可共用身分、持有多把 API Key 並存取多個獲授權的 Project。輪替憑證保留註冊與配給，實際呼叫仍須驗證當前憑證。
3. 消費端以邏輯名稱宣告 Agent 需求。管理者可將 invoice-reviewer 配給 enterprise-finance-agent，日後改配其他目標仍保留原需求名稱。變更目標須經管理者確認。
4. 配給目標可以是 Agent 或 Group。所有可能被選中的成員各自都須滿足全部必要能力與資源條件。兩個成員各自只具備一部分 Skill，即使聯集完整也不合格。
5. 資源由 Project、Namespace、類型及名稱共同識別。不同 Project 可同名，Skill 與 Harness 分開計名。Namespace 有明確管理權和提交權，平台保留專用名稱。獲准引用其他消費端的資源不授予覆寫權。

## 不可變版本與審核（Q6–Q7）

Gateway 依收到的實際內容自行計算雜湊。SDK 提供的雜湊僅用於比對與傳輸最佳化。雜湊相同仍須查核身分、範圍、核准及撤銷狀態。

| 變更 | 處理 |
| --- | --- |
| Skill、Harness 指令、必要 Skill、工具或能力要求等影響執行行為的內容 | 建立不可變的新版本，重新審核 |
| 同一範圍重送相同版本 | 沿用審核結果，不重複送審 |
| 僅修改未進入模型且不影響執行的顯示資料 | 免重審 |
| 新版待審或被拒 | 舊版仍可依有效配給使用。要求新版者不可用，禁止自動降版 |
| 新版獲准啟用 | 允許新舊部署並行，各自使用獲准且符合配給的版本 |
| 舊版撤銷 | 禁止再以該版本發起呼叫，不影響其他仍有效的版本 |

## 需求宣告與候選篩選（Q8–Q13）

同一份設定可混用三種宣告。匯出設定以 `bindingId` 指定既有配給，Gateway 仍逐項驗證。消費端也可用 `preferredAgent` 提出偏好，或只宣告能力需求。偏好與能力比對都不會自動啟用新配給。

1. 依序查找該 Access Client 在本 Project 的既有配給、Project 已配置的 Agent 或 Group、Workspace 已獲授權的 Agent、公司目錄中可申請的 Agent。待補授權及內部候選清單僅供有相應權限的管理者查看。
2. 每個候選都須符合全部必要 Skill 及指定版本、必要 Harness、能力、工具、權限、適用政策與已宣告的輸入輸出契約。尚缺授權時須標示阻擋原因。優先沿用既有配給與 Project 資源，再考量額外權限風險及配置成本。
3. 缺少 `requiredSkills` 中任一項就不可用。缺少 `optionalSkills` 不阻擋呼叫，SDK 可查詢實際獲准的能力。新增或啟用選用項目仍須審核。
4. 管理者可直接配給合格目標、建立 Project 專屬衍生配置，或依需求建立新 Agent。缺少必要資源的方案只可產生草稿，須補足資源、通過政策檢查並經管理者確認後才能啟用。不得連帶修改其他 Project 的共用設定。
5. 多項需求可共用同一 Agent。Gateway 必須逐配給限制實際生效的 Skill、工具與執行能力。若讀取與寫入需求共用目標，讀取配給不得取得寫入能力。無法隔離時禁止該配給。

## 註冊申請單與退役（Q14–Q16）

同一 Access Client 在同一 Project 可整批提交需求與資源。後臺顯示相依關係，支援逐項或批次審核，每項獨立判定。假設 A、B、C 已核准，D 待審，E 被拒，則依賴 A、B 且已完成配給的需求可以使用，依賴 B、C、D 的需求仍待審，依賴 C、E 的需求受阻。

Gateway 須處理並行重送。即使 20 個執行個體同時送出相同宣告，也只產生一份申請。待審者共用進度，已核准者重驗配給，已拒絕或撤銷者維持原結果。影響行為的不同內容建立新版本。

一次握手省略既有項目不會移除配給。後臺分別記錄最後宣告與最後使用時間，長期未用項目列入複核。消費端可提出退役申請，由管理者決定移除，避免滾動部署中斷其他執行個體。

## 申請與執行權限（Q17）

| 權限 | 允許的操作 |
| --- | --- |
| `discover` | 探索已授權資源 |
| `invoke` | 呼叫已獲配給的 Agent |
| `requestAgent` | 提出 Agent 需求 |
| `registerSkill` | 提交 Skill 註冊申請 |
| `registerHarness` | 提交 Harness 註冊申請 |

新憑證預設採預先配置模式，僅可按授權查詢及使用已核准配給。建立空 Project 時可選開放申請模式，授予所需的申請權限。兩種模式下，消費端都無權自行核准或啟用。

## 資源格式與版本（Q18–Q22）

第一版接受文字型 Skill、文字型 Harness 及明列允許的結構化執行欄位。SDK 可引用獲准使用的資源，包括經平台核准的套件型 Skill、程式與腳本。不得上傳套件、程式、腳本、API Key、密碼或其他機密內容。需要機密時只能使用受控參照。協定保留資源類型及內容格式供擴充。

消費端可自訂選填的 `version`。Gateway 核發不可變的 `revision`，並依內容計算 `contentHash`。同一資源沿用版本號卻更改行為時，建立待審 Revision 並警示版本號重用。僅改版本號時沿用原內容及審核結果。

| 摘要 | 涵蓋內容 |
| --- | --- |
| Resource Hash | 指令、正文、必要工具與能力、相依資源及版本、參數定義與預設值，以及其他影響行為的資源設定 |
| Binding Hash | 需求版本、目標配置、實際掛載的 Skill 與 Harness 版本、生效順序、覆寫規則、工具與執行權限，以及影響行為的模型與執行政策 |

摘要標示演算法及正規化規格版本。結構化資料以 UTF-8 和確定性的 JSON 序列化計算，無序集合排序，有執行語意的序列維持原順序。Prompt 原樣保留空白、換行與 Unicode。排除時間戳記、SDK 版本及純顯示資訊。Gateway 與 Go、Java、Node.js 共用測試向量，以 Gateway 的計算為準。

SDK 可宣告偏好版本範圍，啟用時固定為明確版本。新版資源獲准不會改變現有配給。後臺列出可更新項目與受影響配給，管理者可批次測試、確認並產生新的配給版本。相同資源換到具有額外工具權限的目標，也須重新確認配給。

## 審核與啟用（Q23–Q26）

申請依序經過已提交、待審核、審核中、測試中、已核准、已啟用。審核或測試時可拒絕，後續由消費端修改再申請，或由管理者重新開案。允許「核准並啟用」的快捷操作，兩項決策分別記錄。已啟用版本可停用，重驗後可重新啟用。已啟用或停用的版本皆可撤銷，撤銷後不得恢復。

- 檢查格式、大小、完整性、相依資源與權限。具名管理者檢視完整內容與差異。適用的平台必要案例必須通過。配給啟用前必須在隔離環境以受控工具試跑實際組合，並由人員確認結果。無法獨立執行的 Skill 可在組合內驗證。
- 一般文字型 Skill、Harness 與低風險既有目標配給預設由一位具名管理者審核。新增高風險工具、擴大權限、可執行套件或企業強制治理模式須雙人覆核。管理者若參與撰寫或編輯，不得自行覆核。沿用[資源發布治理](../../../contracts/agent-resources-v1.md)的審查者資格限制。
- 原始申請不可覆寫。管理者可核准原文、要求消費端修改再提交，或建立受管衍生版本。消費端必須明確接受受管資源參照，才能採用不同於原始宣告的內容。

## 停用、撤銷與註冊審核中心（Q27–Q28）

| 操作 | 新任務 | 排隊任務與自動重試 | 執行中任務 |
| --- | --- | --- | --- |
| 一般停用 | 拒絕 | 暫停 | 允許完成，後續工具呼叫仍須通過有效政策 |
| 緊急撤銷 | 拒絕 | 取消排隊並禁止重試 | 立即要求中止，拒絕後續工具呼叫 |

Gateway 記錄中止結果及無法中止的原因，無法保證撤回已發生的外部副作用。後臺列出受影響的 Project、Access Client、Agent、Group 與任務。

工作台提供統一註冊審核中心，整合新服務接入、Agent 需求、資源更新與配給異動。申請明細呈現來源、內容及版本差異、相依關係、配給建議、權限變化與測試結果。管理者可在同一申請中配置、試跑、批次核准及啟用，系統逐項檢查相依順序及授權條件。保留已核准、生效、拒絕及撤銷項目與完整操作歷程。

## Project Manifest 與無狀態握手（Q29–Q32）

每個 Project 一份邏輯 Manifest。後臺匯出、YAML、JSON 與 SDK 程式化設定共用相同語意，經 HTTP 傳送 JSON。API Key 等機密從外部注入，需求清單可納入版本管理。

1. SDK 按 Project 並行送出身分憑證、專案參照、需求與資源摘要。Gateway 解析正式 Project ID，只在有權存取的範圍比對版本，避免透過摘要探測其他資源。已知版本在同一次交換回傳逐項配給及可用性。
2. 有缺漏時，Gateway 指明需要的內容。SDK 依註冊策略及權限補送指定項目。Gateway 重算摘要，依冪等規則建立或沿用申請，回傳逐項狀態。等待審核期間只更新狀態。
3. 每次請求以 API Key 驗證，Gateway 持久保存申請、配給與核准紀錄，無須建立 SDK Session 或固定 Gateway 實例。執行個體、應用程式及 SDK 版本只供診斷。

| 目標 API | 責任 |
| --- | --- |
| `POST /v1/handshake` | 驗證身分、解析 Project、協商能力及比對需求 |
| `POST /v1/projects/{projectId}/registrations` | 提交新增或變更的項目 |
| `GET /v1/projects/{projectId}/registrations/{registrationId}` | 讀取申請進度 |
| `GET /v1/projects/{projectId}/availability` | 同步可用性 |
| `GET /v1/projects/{projectId}/bindings` | 查詢該消費端已核准的配給 |

管理端審查、核准與啟用維持獨立管理介面。

## 就緒與狀態同步（Q33–Q37）

分別呈現連線、Project、註冊進度及個別 Agent 可用性。空專案可連線成功且接受註冊，即使所有 Agent 都在待審。SDK 的 `connect()` 完成本機驗證便回傳，背景握手。整體 `waitUntilReady()` 預設等待所有宣告的 Agent，可逐項以 `required: false` 排除選用 Agent。等待逾時由宿主決定如何處理，不影響其他可用項目的呼叫。

不可用結果提供主要原因及完整的可見阻擋原因，另附 `retryable`、`retryAfter`、`actionRequired` 和 `message`。原因碼涵蓋下列情境。

| 類別 | 原因碼 |
| --- | --- |
| 申請與配給 | `pending_review`、`changes_requested`、`rejected`、`unassigned`、`binding_disabled` |
| 資源 | `dependency_unavailable`、`version_mismatch`、`resource_revoked` |
| 專案與權限 | `project_suspended`、`permission_denied` |
| 執行與狀態 | `runtime_unavailable`、`status_expired` |

SDK 以 HTTP 心跳同步，頻率依 Q46。以 Revision 或 ETag 支援未變更回應，提供主動 `refresh()`，預留伺服器事件通知。暫時失聯時須同時符合快照期限與派工政策才可嘗試呼叫 Gateway。過期後本機阻擋送件，明確停用或撤銷立即失效。無效 Key 影響使用它的所有 Project。恢復後自動更新並通知宿主，重啟必須重新握手。

## 執行驗證與協定演進（Q38–Q40）

SDK 與直接 HTTP 發起業務請求都須帶 `bindingId` 及 `bindingRevision`。Gateway 逐次驗證 Access Client、Project、配給歸屬與核准狀態、指定版本、相依資源及即時執行政策。版本失效時 SDK 更新狀態並回報錯誤，不自動改版重送，不直接呼叫底層 Agent。

HTTP API、握手協定及 Manifest Schema 獨立版本化。握手交換 `protocolVersion`、`manifestVersion` 與必要及選用能力，Gateway 回覆支援與採用清單。可新增選填欄位而不升主版本。未知的必要功能或涉及授權、執行語意的未知欄位須明確拒絕。其他未知選用功能可略過。新資源類型沿用註冊、版本及審核流程。

| SDK 操作 | 行為 |
| --- | --- |
| `validate()` | 離線驗證 Manifest |
| `plan()` | 唯讀比對差異 |
| `register()` | 明確提交申請 |
| `connect()` | 握手並持續同步。預設 `auto` 依授權補送需求，`verify-only` 僅驗證既有核准內容 |

## 在線、可用與立即執行（Q41–Q44）

每項需求分別呈現配給是否啟用（`enabled`）、執行環境在線狀態（`online`）、是否接受任務（`available`）與能否立即執行（`ready`）。就緒不保證保留名額。管理者停用配給時，執行環境仍可能在線，但不得送件。

Gateway 依相容 Worker 或 Manager 的有效心跳、遠端 Agent 健康檢查或主動回報、必要推論服務的健康訊號判定在線狀態。遠端健康檢查與能力探索分開排程。Group 至少一個符合配給條件的成員在線即為在線。忙碌不等於離線。確認離線才回報 `offline`，缺少可靠證據、未取得或證據過期時回報 `unknown`。SDK 的 `isOnline()` 只在 `online` 時為真。

| 其他送件條件皆符合時 | 預設 `require-online` | `allow-queue` | ready |
| --- | --- | --- | --- |
| 在線且有可立即執行的名額 | 可提交 | 可提交 | 是 |
| 在線但忙碌，佇列可收件 | 可排隊 | 可排隊 | 否 |
| 離線或未知，佇列可收件 | 停止送件 | 可排隊 | 否 |

管理者限定各配給的派工政策，消費端只能收緊限制。離線排隊須限制期限、數量及資源。暫時失聯時即使允許排隊也須通過有效快取及 Gateway 即時驗權。

## 心跳與失聯恢復（Q45–Q47）

SDK 在背景共用 Project 的 Availability API，每週期每個 Project 一次取得所有相關需求的狀態。心跳不觸發推論、註冊或審核，也不因消費端數量增加而重複探測底層節點。

| 設定 | 目標預設 |
| --- | --- |
| 正常間隔 | `standard` 10 秒，取代 Q36 的 30 秒。可選 `realtime` 5 秒或 `background` 30 秒 |
| 請求與恢復 | 單次逾時 5 秒，失敗後從 5 秒指數退避至 60 秒，抖動 ±10%，遵守 Gateway 最短間隔與 Retry-After |
| 在線證據 | 最長 30 秒，底層證據更早到期時取較早者。反覆讀取同一筆證據不得延長效期 |
| 可用性快取 | 最長 90 秒，停用、撤銷或失去權限立即失效 |

連線從 Initializing 到 Connected。一次心跳失敗轉 Degraded，保留尚有效的證據。超過連線期限轉 Disconnected。Gateway 失聯不能推斷 Agent 離線，在線證據過期時轉 Unknown。重新驗證成功恢復 Connected，憑證失效轉 Unauthorized 並清除在線判斷，主動關閉轉 Closed。

## 狀態查詢、通知與消費端觀測（Q48–Q50）

三語 SDK 提供 `isOnline()`、`isAvailable()`、`isReady()` 及 `status()` 的對等操作。快照提供邏輯名稱、配給 ID 與版本、四項狀態、原因、註冊進度、觀測時間、最後在線時間、在線與可用性各自的有效期限。不得揭露內部主機、節點拓樸、Group 成員、其他消費端負載或未授權的配置。

Agent 可訂閱 online、offline、available、unavailable。Client 提供 connectionChanged、projectStatusChanged、agentStatusChanged、registrationChanged、bindingChanged。僅在狀態變更時通知，包含前後狀態、時間、原因與相關版本，處理事件不得阻塞心跳。

SDK 可回報應用程式名稱及版本、SDK 語言及版本、執行個體 ID、Manifest 摘要與 Project。Gateway 以有期限的觀測紀錄呈現 Access Client 最近心跳、在線執行個體數與版本使用情形，協助更新及退役。觀測資料不作為授權或登入 Session。不得收集主機名稱、私人路徑、環境變數及機密。

## 設定匯出與載入（Q51–Q55）

後臺預設匯出 Consumer Manifest，含預期 Access Client ID、正式 Project ID 與 Slug、Agent 邏輯名稱、Binding ID 與版本、輸入輸出契約、已授權能力描述、Skill 及 Harness 參照。Development Manifest 需要額外權限，且僅可附上逐項獲准匯出的正文。兩者都不得包含 API Key、密碼、平台機密或內部主機與節點配置。

正式匯出檔只適用原授權範圍。握手發現憑證所屬身分不同時回報 `access_client_mismatch`。自行撰寫的需求可省略 Access Client ID，交由 Gateway 從憑證解析。同一份自主宣告可跨環境使用，各環境獨立審核與配給。

- Project Manifest 描述業務需求。連線選項負責 Gateway 位址、環境對應的 Project、心跳、逾時及註冊模式。機密由外部提供。
- 定義資源正文時，`file` 與 `content` 擇一。相對路徑從 Manifest 所在目錄解析，只允許讀取指定資源目錄內的檔案，不自動下載外部網址。SDK 讀取正文並計算摘要，傳給 Gateway 的內容不含本機路徑。
- 需求來源和註冊策略分開設定。所有模式都要握手並驗證有效配給。

| 需求來源 | 行為 |
| --- | --- |
| `discover` | 只指定 Project 時的預設，取得已授權且允許探索的 Agent |
| `manifest` | 提供 Manifest 時的預設，限定清單內的需求 |
| `hybrid` | 合併探索結果與宣告需求，同名卻指向不同配給時明確回報衝突 |

## 三語 SDK 操作（Q56–Q59）

消費端以 Agent 需求的邏輯名稱操作。單一 Project 可使用 `client.agent(name)`，多 Project 必須明選 `client.project(ref).agent(name)`。SDK 管理配給識別與版本。Go、Java、Node.js 使用各自語言慣例，提供相同語意。

| 操作 | 行為 |
| --- | --- |
| `status()`、`isOnline()`、`isAvailable()`、`isReady()` | 查詢本機狀態 |
| `info()`、`capabilities()` | 查詢可見資訊與實際獲准的能力 |
| `waitUntilAvailable()` | 等待可以提交任務，包含可排隊的情況 |
| `waitUntilReady()` | 等待具備立即執行條件 |
| `send()`、`stream()` | 送出任務、接收串流 |
| `on()`、`subscribe()`、`refresh()` | 訂閱狀態事件、主動同步 |

兩種等待都可針對個別 Agent 或整體 Client。整體僅等待必要 Agent。等待支援逾時及取消，結束等待不關閉 Client 或中斷心跳。

`reloadManifest()` 明確載入並驗證新設定，比對差異，依權限與註冊策略處理變更。各項需求獨立等待核准，符合切換條件後更新本機參照。執行中任務維持原始版本，要求新版的呼叫禁止降級。預設不監看檔案。

SDK 錯誤包含穩定錯誤碼、原因、可否重試、建議等待時間與追蹤識別碼。單一 Agent 待審不導致整個 `connect()` 失敗。

| 類別 | 跨語言錯誤名稱 |
| --- | --- |
| 設定、身分與授權 | `ConfigurationError`、`AuthenticationError`、`AuthorizationError` |
| 握手、註冊與版本 | `HandshakeError`、`RegistrationError`、`ApprovalRequiredError`、`VersionConflictError` |
| 執行與傳輸 | `AgentUnavailableError`、`AgentOfflineError`、`RateLimitError`、`ExecutionError`、`TransportError` |

## 消費端 CLI（Q60）

核心 Gateway 與三語 SDK 優先完成。CLI 另批以 Go SDK 提供 `corgi manifest validate|plan|register|status` 與 `corgi agent list|status|wait`，等待可設定逾時。支援文字、JSON 與穩定的結束碼。憑證不得出現在命令列參數或紀錄中。CLI 不提供管理員核准或啟用操作。

## 多版本與名稱（Q61–Q64）

- Q61 同一 Access Client 的多個執行個體可同時使用不同 Manifest 摘要，依各自宣告固定不同的核准配給版本。同名可並行。後臺列出最近使用時間與執行個體數，保留到明確退役或撤銷。
- Q62 熱載入預設 `when-approved`，舊服務明示維持原核准版本，逐項顯示 activeRevision、desiredRevision 及 pendingApproval。新版本獲准、啟用並符合切換條件後才切換。`immediate` 立即採新需求，待審時不可用。只宣告新版的新程序不得回退。原任務固定原版本。
- Q63 名稱區段只用小寫英文字母、數字及連字號。Namespace 可用句點分段，Agent、Skill、Harness 名稱不可含句點。完整資源名以最後一個句點分隔。保留 corgi、system、platform 及其子範圍。非法名稱明確拒絕，顯示文字可用 Unicode。
- Q64 首次提交可同時申請 Namespace。先提交不取得所有權，管理者處理同名衝突並指定管理者及可提交的 Access Client。其他消費端可申請引用或共同維護。

## 授權與任務（Q65–Q68）

- Q65 有效權限取 Workspace、Project、Access Client、API Key 及適用配給各層的交集。不同 Key 可分別註冊、執行及監測，註冊與配給歸 Access Client 共用。任務可見性、成本、流量與 Key 譜系仍分別治理。
- Q66 Group 僅能派給已核准且當下仍合格的成員。新增成員或擴權須重驗並核准受影響配給。離線及恢復不重審。移除成員立即縮小可派工集合，剩餘合格者沿用核准，無合格成員時不可用。
- Q67 新任務必須驗證指定版本。補件、續行及重試固定原配給版本，每次重驗權限。相同 Context 的新任務仍須驗證新送件，配給不同或契約不相容時要求新 Context。緊急撤銷優先於快照。
- Q68 所有 Corgi 執行入口共用驗證。原生 HTTP 與 SDK 明帶配給 ID、版本。標準 A2A、OAuth 身分的協定請求與 MCP 若無對應欄位，按已驗證身分、Project、發布別名解析管理者指定的唯一有效配給版本，零筆或多筆均拒絕。直連外部獨立 A2A 服務由外部管理。

## 註冊保護、生命週期與稽核（Q69–Q74）

- Q69 消費端可要求工具或模型能力。不得自行定義可執行工具或指定正式憑證。平台選擇供應服務與模型。缺少必要授權時阻擋，擴權須重審。
- Q70 預設每份 Manifest 最多 100 項 Agent 需求、200 個 Skill、50 個 Harness、完整內容 2 MiB，單一正文 32 KiB。同一資源最多 5 個待審版本，每 Access Client 與 Project 組合最多 500 個待審項目。平台可調整，註冊頻率另限。先去重再計待審量，執行仍受組合總量限制。
- Q71 同一 Project 同一資源同內容可沿用有效審核，其他 Client 仍需引用與配給授權。跨 Project 分別審查，跨 Workspace 隔離。平台共用資源另驗適用與掛載權。內容儲存去重不轉移核准。
- Q72 停用可恢復。退役永久停止新任務，允許既有任務依政策完成。緊急撤銷依 Q27。刪除僅限保留政策允許且已無任務、審查或配給相依的資料。
- Q73 從任務可追查 Access Client、憑證識別、Manifest、申請、資源與配給版本、審核者、試跑、啟用者、有效政策與後續撤銷。心跳只保存短期觀測及必要變化。
- Q74 [AC01–AC18](acceptance.md) 全數必驗，另須完成空庫、契約、三語 SDK、範例、整合、瀏覽器與文件放行。
