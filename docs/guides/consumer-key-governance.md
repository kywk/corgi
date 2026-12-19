# Workspace API Key 生命週期

在 [Access Client 設定](consumer-registration.md)記錄負責人與授權清單。依[控制面契約](../../contracts/openapi-v1.json)核對 api-keys 操作與管理權限。

輪替時先核對 lineage 和受影響專案。將新金鑰放進秘密管理工具，讓所有副本載入並重新探索。以最小測試任務確認新金鑰可用，撤銷舊金鑰後確認舊憑證遭拒。若疑似外洩，先暫停或撤銷受影響的金鑰，查核稽核紀錄及各案用量，再補發。避免將明文寫入事件、日誌或工單。
