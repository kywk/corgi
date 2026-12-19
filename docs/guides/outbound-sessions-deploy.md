# 節點主動連線

依[接入範例](../../examples/managed-node/README.md)選擇內建節點或外部宿主。確認節點信任 Gateway 的 TLS 憑證，代理允許連至控制面的 WebSocket 與長輪詢。各 Gateway 使用相同 Redis HA 服務，確保不同實例能找到持有連線的節點。

註冊後測試一筆領件、續租、取消與結果回報。若發生重連，依序檢查節點 ID 是否重複、憑證、代理閒置逾時與 Redis 可達性。最後按[故障驗收](../architecture/execution.md)驗證多副本切換。
