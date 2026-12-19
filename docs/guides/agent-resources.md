# Harness 與 Skill

發布前以[資源政策](agent-resource-policy.md)限制專案與可用版本。測試時依[消費端指南](consumer-integration.md)要求 resources/v1，在任務 metadata 核對 skills、harnesses 各自的 resourceId 與 revision。調查已完成任務時使用該次快照，避免套用後續發布內容。

## 套件型 Skill

在受信任的宿主預先安裝核准套件，核對宿主類型、套件摘要與本機路徑，再允許對應節點領件。實際路徑只存於私有部署設定。摘要或宿主不符時停止執行，檢查派送版本與安裝紀錄。
