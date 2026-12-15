# 三語 SDK 與 CLI 交付契約

[開發者指南](../../guides/consumer-registration.md) · [心跳](heartbeat.md) · [需求清單](manifest.md)

## 使用順序

| 語意 | Go | Java | Node.js |
| --- | --- | --- | --- |
| 建立 | corgi.Connect(ctx, options) | Corgi.connect(options) | Corgi.connect(options) |
| 選取 | client.Project(ref).Agent(name) | client.project(ref).agent(name) | client.project(ref).agent(name) |
| 等待送件 | WaitUntilAvailable(ctx) | waitUntilAvailable(timeout) | waitUntilAvailable({timeout, signal}) |
| 等待立即執行 | WaitUntilReady(ctx) | waitUntilReady(timeout) | waitUntilReady({timeout, signal}) |
| 事件 | 訂閱與取消函式 | 可關閉的訂閱 | on 與解除訂閱 |
| 釋放 | Close() | try-with-resources | close() |

以下為 CR00 凍結的目標契約，尚未上線。現行用法請查 [Go](../../../sdks/go/README.md)、[Java](../../../sdks/java/README.md)、[Node](../../../sdks/node/README.md)。消費端及 admin 分開打包。

1. 本地驗證先於網路請求。專案數、路徑、名稱、檔案、Manifest 結構不合法立即回報。端點與 Key 外部注入。單 Project 可省略選取，多 Project 一律指定，不依可用數量改路由。
2. 按 Project 啟動握手，ID 與 Slug 合併為正式 ID。不同 Client 不共用可見狀態。來源 discover、manifest、hybrid 與策略 auto、verify-only 正交。沒有 discover 權限時只能確認自己的已知需求。未配給需求保留位置與原因。
3. Client 等待集合為必要需求；無必要需求時仍先完成對應 Project 的身分及需求比對。未知或待審不當作成功。逾時只取消本次等待，結果附尚未達標項目。不可恢復錯誤明確結束等待。
4. 每個需求維護 active、desired 及核准進度。reload 驗證失敗保留原設定。when-approved 保留有效 active 並揭露差異，immediate 立刻改驗 desired。單次送件原子擷取配給版。遲到的舊回應不可覆蓋新世代。
5. 依 [Q59](spec.md) 統一 code、retryable、retryAfter 與追蹤資料。對相同 messageId 的安全重送保持相同內容、主體與配給版本。三語對 Retry-After 取較長等待，關閉重試提供明確選項。無自動跨版本重送。
6. 原生 SDK 使用 API Key。獨立標準 A2A Client 保留對外直連能力。呼叫 Corgi 仍由 Gateway 逐次驗證預指定配給，無隱式註冊。

## 公開簽章

以下列出呼叫端型別。Go 方法回傳值中附帶的 error、Java 的例外與 Node.js 的拒絕原因都須保留 Q59 類別。Client 可選單一 Manifest 或 projects 清單。清單中各項可指定自己的 Manifest、來源、註冊模式及心跳 profile。ManifestInput 接受路徑或有型別的物件，程式化 file 參照必須另設資源根目錄。未提供 Manifest 預設 discover，有提供預設 manifest。混合模式遇同名異版回 version_conflict。

| 操作 | Go | Java 17 | Node.js 20 / TypeScript |
| --- | --- | --- | --- |
| 連線 | `Connect(context.Context, Options) (*Connection, error)` | `static CorgiClient Corgi.connect(Corgi.Options opts)` | `Corgi.connect(opts: Options): CorgiClient` |
| 離線驗證 | `Validate(ManifestInput) (Manifest, error)` | `static Manifest Corgi.validate(ManifestInput input)` | `Corgi.validate(input: ManifestInput): Manifest` |
| 唯讀計畫 | `Plan(context.Context, Options) (PlanResult, error)` | `static PlanResult Corgi.plan(Corgi.Options opts)` | `Corgi.plan(opts: Options, signal?: AbortSignal): Promise<PlanResult>` |
| 明確申請 | `Register(context.Context, Options) (RegistrationResult, error)` | `static RegistrationResult Corgi.register(Corgi.Options opts)` | `Corgi.register(opts: Options, signal?: AbortSignal): Promise<RegistrationResult>` |
| 單一需求 | `Agent(string) *AgentClient` | `AgentClient agent(String name)` | `agent(name: string): AgentClient` |
| 本地快照 | `Status() Status` | `Status status()` | `status(): Status` |
| 等待 | `WaitUntilReady(context.Context) error` | `boolean waitUntilReady(Duration timeout) throws InterruptedException` | `waitUntilReady(opts: Wait): Promise<boolean>` |
| 更新 | `Refresh(context.Context) error` | `void refresh() throws InterruptedException` | `refresh(signal?: AbortSignal): Promise<void>` |
| 換版 | `ReloadManifest(context.Context, ManifestInput, ReloadMode) (Diff, error)` | `Diff reloadManifest(ManifestInput input, ReloadMode mode)` | `reloadManifest(input: ManifestInput, mode?: ReloadMode, signal?: AbortSignal): Promise<Diff>` |
| 訂閱 | `Subscribe(func(StatusEvent)) func()` | `AutoCloseable subscribe(Consumer<StatusEvent> fn)` | `on(type: EventType, fn: (e: StatusEvent) => void): () => void` |
| 送件 | `SendMessage(context.Context, SendMessageRequest, ...CallOption) (*Task, error)` | `SendMessageResponse send(String text)` | `send(input: string \| Record<string, unknown>): Promise<SendMessageResponse>` |
| 串流 | `StreamMessage(context.Context, SendMessageRequest, ...CallOption) (*EventStream, error)` | `EventStream streamMessage(SendMessageRequest req)` | `streamMessage(req: SendMessageRequest): AsyncIterable<StreamEvent>` |
| 關閉 | `Close()` | `void close()` | `close(): Promise<void>` |

- Client、Project 和 Agent 都提供相同等待簽章，Available 取代 Ready 即為等待可送件。Wait 為 `{timeout: number, signal?: AbortSignal}`，毫秒正整數。逾時 Go 回 context.DeadlineExceeded，Java、Node 回 false，從 status 取得未達標清單。主動取消分別為 context.Canceled、InterruptedException、AbortError。取消網路操作停止後續重試，無法回收已建立的申請。取消等待不改連線。
- Agent 的 isOnline、isAvailable、isReady 回布林，info 與 capabilities 回 AgentInfo 及 Capabilities 唯讀副本，Go 名稱首字母大寫。reload 在 Project 上執行，單一 Project 可從 Client 直接呼叫。Ready 不代替執行時驗權。
- Go 以 errors.As 取得 SDKError，Java 以 CorgiApiException，Node 以 CorgiApiError 取得 category、code、message、reasons、actionRequired、traceId、retryable、retryAfter（秒）。等待審核以狀態表示。verify-only 禁止 register 寫入，回 ConfigurationError。顯式 plan 不啟動心跳。
- 控制面單次 plan 和 register 最多 3 次嘗試，可設 maxAttempts=1。僅重試相同宣告與身分的冪等請求，遵循[退避](heartbeat.md)，逾時或取消優先。業務送件、串流不因心跳、版號衝突或換版自動重播。
- JSON 與 SHA-256 分別使用 Go 標準庫、Java Jackson 與 JDK、Node 內建模組。YAML 選用 go.yaml.in/yaml/v3、SnakeYAML Engine 2、yaml 2，讀取節點後拒絕重複鍵、自訂標籤、錨點、別名及合併鍵，僅允許 JSON 相容純量。先核對字面數值精度再轉換。禁止透過解析器存取網路。SDK 實作批次鎖定套件版本。

## CLI 契約

預設讀取工作目錄 corgi.yaml，可用 --file 覆寫。連線只從 CORGI_ENDPOINT 及 CORGI_API_KEY 讀入，拒絕 --api-key。--json 時 stdout 僅一行 UTF-8 JSON，固定欄位 command、ok、code、items，選填 registrationId、traceId、retryAfter。每筆 item 至少包含 name、status。文字模式每行一項，依輸入順序列名稱、狀態及可見原因。診斷只送 stderr，兩種模式都不印正文、路徑或憑證。

| 命令 | 成功與輸出 |
| --- | --- |
| manifest validate | 離線解析所有輸入，逐項 valid，無需環境變數 |
| manifest plan | 唯讀比對，列 missing、pending_review、enabled 等差異，成功完成比對即 0 |
| manifest register | 先比對再補送，201 與冪等 200 均為成功，待審仍回 0，列 registrationId |
| manifest status | 依目前清單取得申請及配給進度，必要項目尚未啟用回 4 |
| agent list | 限探索授權範圍，空清單成功 |
| agent status NAME | 精查一項，顯示四維狀態與原因，暫不可用回 4 |
| agent wait NAME | 預設等 available，--ready 改等 ready，--timeout 預設 60s，逾時回 4 |

結束碼 0 成功、2 設定或用法錯誤、3 身分或授權失敗、4 待處理或等待逾時、5 拒絕、撤銷或版本衝突、6 限流或暫時傳輸失敗、130 使用者中斷。部分成功保留全部項目，先判整體錯誤，再按必需項目 3、5、6、4 順序決定。中斷時取消等待和背景工作。以下為同一申請的兩次輸出。

```json
{"command":"manifest register","ok":true,"code":"submitted","registrationId":"reg_demo","items":[{"name":"invoice-reader","status":"pending_review"}]}
```

```json
{"command":"agent wait","ok":false,"code":"timeout","items":[{"name":"invoice-reader","status":"pending_review"}]}
```
