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

## 時間軸驗收

以可控制時鐘測試。t=0 完整快照，t=10 更新失敗轉 Degraded。若未再收到證據，t=30 在線過期，require-online 阻擋，允許排隊者仍可嘗試。t=90 快照過期全部阻擋。重新驗權後恢復。若 t=12 底層證據先到期，則 t=12 先轉 unknown。明確撤銷不等超時。連線超時建議採最後成功通訊後 30 秒，與底層 Agent 證據分開計時，CR0 另驗 background 模式抖動避免誤報。

- 每 5／10／30 秒依 profile 更新，±10% 抖動不得早於服務端限制。失敗採 5、10、20、40、60 秒退避，取 Retry-After 較長者。每次最多 5 秒，背景請求不疊加業務重試。
- 以服務端時間換算剩餘期限，在本機用單調時鐘倒數。快照遞減、舊 Manifest 或已關閉世代的回應不得覆蓋新狀態。相同配置 Revision 仍可有新的健康觀測。
- ETag 綁定可見範圍、需求與狀態。304 僅能沿用未過期證據。健康期限或狀態變更須提供新值。快取鍵不得跨憑證或執行個體誤用。
- 心跳附選填的匿名執行個體 ID、版本及摘要。GET 使用受控標頭，禁止將機密放入 URL。未回報個體 ID 時顯示無觀測資料。後臺統計以未到期的不同 ID 去重，區分最後觀測與實際送件。
- 收到明確拒絕立即失效並通知。Unknown 發 statusChanged，不冒充 offline。佇列已滿時就算 allow-queue 也不可用。恢復檢查永不重送業務。
