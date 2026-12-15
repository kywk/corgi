# 審核、配給與撤銷

[操作設計](admin-ux.md) · [既有資源治理](../../../contracts/agent-resources-v1.md) · [試跑證據](../../../contracts/rudy-apply-v1.md)

## 申請與版本分開記錄

```mermaid
stateDiagram-v2
    [*] --> Submitted
    Submitted --> Pending
    Pending --> Reviewing
    Reviewing --> Testing
    Reviewing --> ChangesRequested
    Reviewing --> Rejected
    Testing --> Rejected
    Testing --> Approved: 證據有效且人員核准
    Approved --> Enabled: 管理者啟用
    Enabled --> Disabled
    Disabled --> Enabled: 重新驗證
    Enabled --> Retired
    Disabled --> Retired
    Enabled --> Revoked
    Disabled --> Revoked
    Retired --> Revoked: 中止剩餘任務
```

提交狀態止於審核決策，啟用後為版本生命週期。要求修改產生相連的新申請，拒絕後相同內容只可由具權者重開，保留原決策。退役後緊急中止既有工作不得重新啟用。整單進度由項目彙總，不能替代逐項授權。

## 判定順序

1. 驗證範圍、動作、Namespace 權限及資源格式。新名稱競爭列入同一管理者決策，申請期間不得自行取得寫入權。
2. 解析相依閉包及固定版本。先排除禁止使用的候選。必要條件逐員全滿足，額外工具須可隔離。優先已有配給、Project、Workspace、可申請的公司目錄，再按額外權限、配置成本與穩定 ID 排序。缺條件者只能列補配置草稿。
3. 產生資源差異與有效配給快照。相同正文換工具、順序、政策或成員上限仍要審查實際組合。依[角色與能力](../../../ui/admin/PRODUCT.md)驗證指派，平台級權限不得由專案自行擴張。
4. 試跑綁定候選、正式資源版本、有效政策及必要案例版本。待審資源可在隔離草稿組合試跑，不能供業務使用。任何相關版本不同須重驗舊證據是否仍適用。
5. 一般 SDK 原文由具名有權者檢視並確認試跑。受管衍生版需消費端明確接受。修改者不得自行核准。高風險工具、擴權、套件及強制治理需雙人覆核，啟用時重新檢查覆核者指派。
6. 批次依相依順序執行。每個可獨立啟用的組合以交易檢查必要資源與證據，衝突時受影響項目停下，其他項目可成功。記錄操作者、時間、差異、理由及結果。

## 收回與追查

以資源版反查配給，再找實際使用它的任務。立即先撤銷新執行與下次領件／續租／工具授權，再依 [Q27](spec.md) 取消及中止。即使個別節點失聯，保留未確認紀錄。一般停用與退役不得繞過其他仍有效的緊急封鎖。透過 taskId 可回查憑證識別、主體、版本、政策與試跑，禁止記錄明文 Key。
