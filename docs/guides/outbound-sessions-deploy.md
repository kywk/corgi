# 節點主動連線

節點信任 Gateway 的 TLS 憑證後，透過 HTTPS 主動呼叫控制面。代理須保留 Authorization、JSON 本文與路徑。按[節點契約](../../contracts/agent-nodes-v1.md)報到後每 10 秒送心跳，存活期限為 30 秒。控制面沒有掛載節點 WebSocket 或長輪詢 session 端點。

用[領件範例](../../examples/managed-node/README.md#領取任務)確認空佇列回 204，再送一筆任務，比對專案、別名與輸入。依工作耗時選擇租約，預設 180 秒。切換控制面副本後持續送心跳並在原租約內回報結果，依[故障驗收](../architecture/execution.md)確認過期提交會遭拒。
