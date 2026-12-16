# 心跳、狀態與恢復

[需求 Q41–Q50](spec.md) · [既有節點連線](../outbound-sessions/interfaces.md)

## 取樣與狀態判定

一個長生命週期 Client 對每個正式 Project 維持一個排程。首次握手已附完整快照時直接套用。定時與主動更新共用進行中的請求。不同 Project 獨立失敗，Key 失效例外。關閉時取消請求、計時器、等待及訂閱，忽略遲到回應。

```mermaid
stateDiagram-v2
    [*] --> Initializing
    Initializing --> Connected: 授權與握手成功
    Connected --> Degraded: 暫時失敗
    Degraded --> Disconnected: 連線證據過期
    Degraded --> Connected: 同步成功
    Disconnected --> Connected: 重驗成功
    Connected --> Unauthorized: 憑證失效
    Degraded --> Unauthorized: 憑證失效
    Unauthorized --> Closed: 關閉
    Connected --> Closed: 關閉
```

每次先檢查身分與範圍，再查配給、必要資源、政策與派工限制。無合格成員時不可送件。合格成員中任一在線即 online，全部確認離線才 offline，其餘 unknown。受管節點按相容能力和租約判定，忙碌仍在線，排空節點不接新件。遠端使用專用低成本健康訊號，不能把最近一次能力探索當持續在線。立即執行需同一條合格路徑同時具備健康依賴、可用容量及授權。

```json
{"revision":42,"agents":[{"name":"invoice-reviewer","bindingId":"bind_review","bindingRevision":7,"enabled":true,"online":"online","available":true,"ready":false,"reason":"capacity_busy","registration":"enabled","observedAt":"2026-12-16T02:00:00Z","lastOnlineAt":"2026-12-16T02:00:00Z","onlineValidUntil":"2026-12-16T02:00:30Z","statusValidUntil":"2026-12-16T02:01:30Z"}]}
```

## 執行與觀測設定

每個 Project 的排隊上限採目前政策的 max_concurrency。每次接收新訊息以前重新檢查佇列，滿額時拒收。已接受的相同訊息可查回原任務，不能用重送延長期限。等待時間採固定發布契約的 timeout_seconds，自當次訊息首次接受時起算。未開始派工且超時的任務以 queue_timeout 結束。推論、工具與計費仍受 Project、Key 和配給的個別限制。

- 受管節點需有相容的能力、模型和資源載入環境。node_direct 使用節點回報的模型，external 使用指定的 Worker 席位。gateway 路徑另查推論服務 session 的心跳及剩餘席位。僅同步模型目錄的服務無法提供在線證據，需使用 outbound session，或由管理者明確核准可離線排隊的配給。
- 遠端每 10 秒獨立取樣，對核准的 REST 或 RPC 端點送 HEAD。服務以 200 回傳原 Corgi-Health-Nonce、Corgi-Health（ready、busy 或 offline）及正整數秒的 Corgi-Health-Ttl。期限從送出前計，最長 30 秒。未支援此介面時為 unknown。隔離網段依 [Connector 說明](../../../deploy/outbound-sessions/connector.md) 設定。
- Gateway Config.InstanceRetention 預設 24 小時，最短 90 秒。管理端 instance.read 只可查授權範圍。最後一次心跳時間不能用來推論最後送件，請按任務配給紀錄確認。

## 時間軸驗收

以可控制時鐘測試。t=0 完整快照，t=10 更新失敗轉 Degraded。若未再收到證據，t=30 在線過期，require-online 阻擋，允許排隊者仍可嘗試。t=90 快照過期全部阻擋。重新驗權後恢復。若 t=12 底層證據先到期，則 t=12 先轉 unknown。明確撤銷不等超時。連線、在線與可送件各用獨立期限，時間線見下方 CR00 向量。

- 每 5／10／30 秒依 profile 更新，±10% 抖動不得早於服務端限制。失敗採 5、10、20、40、60 秒退避，取 Retry-After 較長者。每次最多 5 秒，背景請求不疊加業務重試。
- 以服務端時間換算剩餘期限，在本機用單調時鐘倒數。快照遞減、舊 Manifest 或已關閉世代的回應不得覆蓋新狀態。相同配置 Revision 仍可有新的健康觀測。
- ETag 綁定可見範圍、需求與狀態。304 僅能沿用未過期證據。健康期限或狀態變更須提供新值。快取鍵不得跨憑證或執行個體誤用。
- 心跳附選填的匿名執行個體 ID、版本及摘要。GET 使用受控標頭，禁止將機密放入 URL。未回報個體 ID 時顯示無觀測資料。後臺統計以未到期的不同 ID 去重，區分最後觀測與實際送件。
- 收到明確拒絕立即失效並通知。Unknown 發 statusChanged，不冒充 offline。佇列已滿時就算 allow-queue 也不可用。恢復檢查永不重送業務。

## CR00 凍結的期限與條件請求

由最後成功回應起算，連線期限為 `max(30s, max(profile × 1.1, serverMinInterval) + 5s + 1s)`。多留一秒給排程與完成通知。background 最晚在第 33 秒發出，第 38 秒成功仍為 Connected。到第 39 秒仍無成功才 Disconnected。收到失敗立即 Degraded，失聯期間再次失敗維持 Disconnected。首次連線未成功沒有可用快照。失敗退避以抖動後最多 60 秒為本地上限，再取服務端最短間隔及 Retry-After 的最大值。限流不延展連線或健康期限。

以回應 Date 為基準，將各期限減去 Date 與整次往返耗時，負值視為零。以單調時鐘判定 `now >= deadline` 即到期。在線上限從底層取樣起算，狀態上限從快照產生起算。失聯期間只允許仍有效的派工政策，allow-queue 也須快照明示可排隊。已知撤銷、失權或關閉優先清空授權。世代由 Client、憑證、Project、Manifest 與重載序號決定，先比世代再比 Revision 和觀測順序。

- GET 每次先重新驗權並重算可見投影。ETag 綁定憑證識別、有效權限、正式範圍、查詢、配給版本、投影、證據與期限。只在 If-None-Match 相符且所有沿用期限有效時回 304，無正文，附 Date、ETag、Cache-Control: private, no-cache。304 只更新通訊時間，不能把 30 或 90 秒歸零。無本機對應快照時下次無條件取得。
- 有任何期限到期、投影或證據變動就回完整 200 或授權錯誤。POST availability/query 每次回完整投影，不用 304。未保存或無探索權的精查只帶該程序已知的需求，未知與不可見的項目同形，保留本地順序。GET 與 POST 每週期只選一種。
- 觀測標頭為 Corgi-Instance-Id（每程序隨機 UUID）、Corgi-App-Name、Corgi-App-Version、Corgi-Sdk-Language、Corgi-Sdk-Version、Corgi-Manifest-Hash。版本與應用名稱限 1–64 個 ASCII 英數、點、底線、連字號，語言限 go、java、node。不得從主機名稱或路徑推導。沒有 ID 就不寫個體列。成功的 200 與 304 均可更新，不保留逐次心跳事件。
- 以 Workspace、Client、Project、instanceId 唯一定位，最後一次成功後 90 秒移出在線統計，預設 24 小時後到期，清理每小時執行。過期資料查詢立即排除。保留時間可調但不可短於在線統計窗口。此窗口只供後臺觀測，無法給予送件權限。

[可執行時間線](../../../contracts/registration_clock_test.go) 用毫秒表示，涵蓋正常抖動、逾期、304、權限變動及回應競態。CR4 須用相同時間線驗證三語實作。
