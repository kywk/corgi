# 04 Key 期限與撤銷

**對應需求：** CG-04、CG-05

核發時驗證效期，並以契約測試區分過期、暫停與撤銷。

**Blocked by:** [02](02-key-lineage-visibility.md)

**Status:** done（af53d42）

- [x] 測試：Key 過期後執行中任務成功提交，新請求回 401。
- [x] 測試：Key 撤銷後執行中任務取消，原因碼 `policy_revoked`。
- [x] 契約寫明兩種語意的差異。
