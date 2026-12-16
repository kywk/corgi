# 必要驗收與證據

**CR6 結果**　AC01–AC18 於隔離環境通過。[分批紀錄與環境限制](../../handoff/consumer-registration.md)。以[空專案範例](fixtures/first.yaml)為共同資料，加第二個 Project、不同 Client 與同 Client 的兩把不同權限 Key。下表為驗收條件，後附各案測試與觀察。

| 案例 | 主要批次 | 操作與必要斷言 |
| --- | --- | --- |
| AC01 | CR2、5 | 空專案首次提交三需求五 Skill。只建一單，Namespace 待核准。核准 read、check 及 reader 組合後僅 reader 可用 |
| AC02 | CR5 | 管理者先配給並匯出，SDK 載入不重送正文，送件命中指定版；交換 Client 確認拒絕 |
| AC03 | CR4 | 宣告四項僅配三項，回四筆且前三可用。第四項核准後不重啟即可使用 |
| AC04 | CR3、5 | 候選缺一必要 Skill 或版本不符不得直接配給。僅一個合格建議也不能執行，核准啟用後才接受 |
| AC05 | CR3 | 同標籤修改一個換行或工具需求，重算摘要並重新送審；僅改顯示欄位不重審。偽造摘要遭拒 |
| AC06 | CR4 | 兩執行個體並行。v1 可用、v2 待審或拒絕不可用。核准後兩者各自使用固定版 |
| AC07 | CR2、4 | 同時 20 次握手及補送，僅一筆相同申請與一份額度。重送已拒項目不重開 |
| AC08 | CR4 | 模擬忙碌、離線、恢復與滿佇列，兩政策及 Group 混合成員逐一驗四維狀態與送件 |
| AC09 | CR4 | 中斷網路，驗 10／30／90 秒邊界、提前過期、304、遲到回應與恢復事件，無業務自動重送 |
| AC10 | CR1、4 | 輪替保留身分與配給，舊 Key 失效；獨立 Key 不繼承任務、流量或成本範圍 |
| AC11 | CR1、3 | 跨 Workspace、Project、Client、Namespace、主體、無 discover、猜測摘要與 ID 均不得取得未授權資料 |
| AC12 | CR3 | Group 加入未核准成員，重複派工不得選中。移除全部原成員後停用派工，重審後才允許新增者 |
| AC13 | CR3、5 | 撤銷被共用 Skill，拒新件、取消排隊、中止執行、阻擋工具與重試。中止失敗可查。另測一般停用及退役 |
| AC14 | CR3 | 原生 HTTP 缺版、別名直呼、A2A 兩種傳輸、OAuth 與 MCP 無配給或多義均拒絕，唯一有效對應可用 |
| AC15 | CR4 | 三語載入 YAML、JSON、程式宣告與本機正文，驗相同向量、順序、空白、Unicode、越界檔案及必要未知欄位 |
| AC16 | CR5 | 後臺由空專案走完試跑與部分核准。失敗案例、作者自審、過期證據與越權匯出均阻擋。驗稽核鏈 |
| AC17 | CR6 | CI Key 用 CLI validate、plan、register；正式 Key verify-only 不寫申請，測 JSON、結束碼與機密遮蔽 |
| AC18 | CR4 | reload 兩策略、舊回應競態、明確切換、在途任務與補件固定版本；不相容 Context 拒絕 |

## CR6 驗收對照

以下依上表操作與預期列出觀察。程式基準 0ab5ec4，含匯出索引與試跑過期修正 0b8c0de。套件代號 G 為 internal/gateway，I 為 integration，C 為 contracts，S 為 sdks/go、sdks/java、sdks/node。各列合併同一案例的單元、契約與實連結果，測試入口見[跨元件驗收](../../../integration/README.md#消費端註冊與生命週期)。

| 案例 | 證據與觀察 |
| --- | --- |
| AC01 | I TestRegistrationConcurrentFirstContact、TestRegistrationPartialActivation、TestRegistrationBrowser。首次一單九項，僅已啟用 reader 組合可用。 |
| AC02 | I TestSDKAvailabilityExport。修正匯出缺索引造成的 404 後，三語以唯讀 Key 直接送到匯出版本，換 Client 零新增任務。 |
| AC03 | I TestSDKAvailability。前三項可用，第四項核准後原程序可送件。 |
| AC04 | G TestCR30Candidates、TestCR30Closure，I TestRegistrationBrowser。相依缺漏或版本不合阻擋，建議不授權。 |
| AC05 | G TestCR20Manifest、TestCR21Vectors、TestCR31ReviewDiff，C 與 S 共用摘要向量。正文及工具變更影響行為摘要，顯示欄位不影響，偽造遭拒。 |
| AC06 | G TestCR31ConcurrentVersions，I TestSDKAvailabilityReview、TestSDKAvailability。待審新版無法借用舊版，啟用後兩版並行。 |
| AC07 | I TestRegistrationConcurrentFirstContact、TestRegistrationRejectedRetry，G TestCR20LastQuota。20 路並行僅一單，拒絕後重送不重開。 |
| AC08 | G TestCR40AC08、TestCR40ActualSubmission、TestCR40QueueDeadline、TestCR40RunDispatchPolicy。混合成員、離線、忙碌、容量與佇列時限依政策判定。 |
| AC09 | C TestRegistrationClock、TestRegistrationConditionalRead，I TestSDKAvailability、agent-gateway/interop 的 TestPA41。驗 10、30、90 秒、提前失效、304、遲到回應及斷線恢復，沒有重送業務。 |
| AC10 | G TestCR11Replacement、TestCR11SharedClient、TestPostgresConsumerLineageGA1、TestPostgresConsumerLineageD7。輪替沿用配給，獨立譜系保持隔離。 |
| AC11 | G TestCR11RegistrationNamespace、TestCR31RejectionAndScope、TestAT24InvokeWithoutDiscover、TestRegistrationHTTPBoundary，I TestRegistrationAccessClient。跨範圍及未授權查詢無法讀取其他主體資料。 |
| AC12 | G TestCR32ApprovedMembers、TestCR32RunGroup。派工只選核准成員，交集為空停止派工。 |
| AC13 | G TestCR32bSharedSkill、TestCR32bManagedLease、TestCR31Lifecycle，I TestRegistrationBrowser。共用資源撤銷後拒新件及重試、取消排隊、阻止工具使用，中止結果可追蹤。 |
| AC14 | G TestCR32Native、TestCR32OAuth、TestPostgresAgentGatewayInterop。原生缺版與別名繞行遭拒，A2A、OAuth 與 MCP 驗唯一配給。 |
| AC15 | S 離線驗證及 integration/sdk_registration/run.sh。三語 YAML、JSON、程式宣告、本機檔案與負例以相同規則驗證，四組資料各兩種投影一致。 |
| AC16 | I TestRegistrationBrowser，G TestCR31SelfReview、TestCR31ExpiredEvidence、TestCR31DualReview、TestCR31MixedTrialHistory。部分核准、試跑歷程、越權與自審阻擋。過期由資料庫建立同內容、已逾期的不可變證據驗證。 |
| AC17 | I TestRegistrationCLI。CI 重送仍一單，正式 Key 唯讀零寫入，驗 JSON、遮蔽與結束碼 0、2、3、4。 |
| AC18 | S 重載測試含 Go TestReloadVersions，I TestSDKAvailability、TestSDKAvailabilityExport，G TestCR32Native。兩種切換策略、舊回應、原任務固定版本與跨配給 Context 拒絕。 |

## 放行紀錄格式

每案填版本、套件及測試名稱、操作、觀察、預期、實際、結果及證據。另記空庫 migrate／validate、OpenAPI 對照、三語 SDK、CLI、examples、integration、瀏覽器與文件連結檢查。失敗、略過、待環境驗證分列，不得計入通過。實際部署與驗測紀錄依根規範留在私人入口。
