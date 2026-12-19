# 專案資源政策

先列出 Workspace、Project、適用 Agent 與所需能力。依[控制面契約](../../contracts/openapi-v1.json)的 agent-resources 操作核對可選或強制資源、固定版本與執行限制。分開審查內容版本和政策修訂，避免把草稿當成生效設定。

發布前比較各專案新增、移除及衝突的資源。核對 node 與宿主能載入指定版本，再由不同人覆核。發布後以有權與無權的專案各測一次，並從[任務快照](agent-resources.md)確認實際生效版本。若部署尚未提供政策操作，先查[控制面接線](../../internal/controlplane/README.md)。
