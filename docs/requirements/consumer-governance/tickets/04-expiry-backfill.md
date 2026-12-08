# 04: 舊 Key 補期限與過期／撤銷語意

**對應需求：** CG-04、CG-05

**What to build:** 消除永久有效的舊 Key，並以契約測試鎖定「過期與暫停讓執行中任務跑完、撤銷立即中止」的語意，讓宿主能據以設計重試。

**Blocked by:** [02](02-key-lineage-visibility.md)

**Status:** ready-for-agent

- [ ] 遷移把有效且沒有期限的 Key 設為部署後的設定天數（預設 90 天），每支寫入稽核原因碼 `expiry_backfilled`；重跑遷移不改變已補的期限。
- [ ] 部署說明列出如何產出受影響 Key 清單交給 credential custodian（清單不入 git）。
- [ ] 測試：Key 過期後執行中任務成功提交，新請求回 401。
- [ ] 測試：Key 撤銷後執行中任務取消，原因碼 `policy_revoked`。
- [ ] 契約寫明兩種語意的差異。
