# 模組化 Gateway 與 PostgreSQL 交易邊界

單一 Gateway 執行檔以啟動模式分配 HTTP 與背景工作。領域模組透過明確介面協作，任務更新與事件寫入使用 PostgreSQL 交易，對外投遞在交易之外執行。跨實例狀態與成果儲存依[地端 HA 決策](0016-on-prem-ha-modular-monolith.md)配置。
