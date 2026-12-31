# 管理 Skill 與 Harness

[English](../en/guides/agent-resources.md) | 繁體中文

Skill 是提供給 Agent 的一份能力說明，Harness 是它執行時必須遵守的規則與流程。兩者都是專案內的純文字資源，由管理者發布版本，再掛載到 Upstream Agent。設計見 [ADR-0020](../adr/0020-resource-mounts-belong-to-agent-version.md)。

## 發布與掛載

1. 建立資源並編輯草稿，發布成固定版本。發布本身不影響任何 Agent。
2. 在 Agent 設定選擇要掛載的資源與版本。每個 Agent 最多 16 項，文字合計 256 KiB。
3. 送審 Agent 的新版本。覆核者可看到前後掛載的差異，核准後新任務才會使用。

資源出新版時，已掛載的 Agent 不會自動更新，需要重做第 2、3 步。

直連 Agent 的 Card 必須宣告 `https://corgi.internal/ext/resource-mount/v1`，否則無法掛載。Agent 在連線時自行宣告的 skills 只用來挑選工班，與這裡的 Skill 無關。

## 確認實際使用的版本

每次執行都會記下送出的版本與摘要。執行端回報摘要相符時標記為已確認，`corgi-bridge` 會自動回報。

- 管理者在 Agent 頁面查看每項掛載最近一次送出與確認的時間。
- 消費端依[串接指南](consumer-integration.md)啟用 `resources/v1`，在任務的 metadata 讀取版本、摘要與 `confirmed`。

已確認表示執行端取得了完整內容，不代表模型遵守了它。

## 停用有問題的版本

撤銷前先查詢使用情形。撤銷無法恢復，效果如下：

- 掛有該版本的線上目標改為暫停，新任務與補件會被拒絕。群組改由沒有掛載該版本的成員執行。
- 進行中的執行不會中斷，需要時另行取消。
- 改掛其他版本並通過覆核後恢復服務。

不想再使用某個資源，但沒有急迫問題時，改用封存。封存後不能發布新版或新增掛載，既有掛載照常使用。
