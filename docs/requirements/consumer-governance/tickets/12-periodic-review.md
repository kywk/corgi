# 12: 定期複核

**對應需求：** CG-12

**What to build:** 每個有效譜系依環境定期產生複核項目，由所屬團隊管理者確認仍需要；未確認者在寬限期後自動暫停，複核紀錄可匯出供稽核使用。

**Blocked by:** [06](06-key-suspend.md)、[08](08-event-outlet.md)

**Status:** done（a64a4d9、bee6ac3）

- [x] 依環境產生複核項目（預設 `prod` 90 天、`non_prod` 180 天，未指定視為 `prod`）。
- [x] 到期前發出 `review.due`；逾期寬限後暫停（原因碼 `review_overdue`）並發出 `review.overdue`。
- [x] 確認 `keep` 後重算下次到期；確認 `revoke` 撤銷整個譜系。
- [x] 新增工作台動作 `key.review`；跨範圍確認回 404。
- [x] 稽核匯出包含複核紀錄。
- [x] 管理台提供複核清單（到期、逾期、已完成）與確認操作。
