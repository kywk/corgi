# 10: 外洩通報與新 token 格式

**對應需求：** CG-14、CG-15

**What to build:** 資安人員提交外洩的原始 token，系統立即撤銷對應 Key 並發出事件；新核發的 Key 帶有檢查碼，secret scanning 幾乎不會誤報。

**Blocked by:** [02](02-key-lineage-visibility.md)、[08](08-event-outlet.md)

**Status:** done（d0be6d7）

- [x] 具 `key.leak.report` 權限者通報命中時，Key 撤銷（原因碼 `leaked`），執行中任務取消，並發出 `key.leaked`。
- [x] 不符的 token 回 `matched:false`；沒有權限回 403。
- [x] 請求、稽核、日誌與事件都不保存原始 token。
- [x] 新 Key 使用帶檢查碼的格式並記錄格式版本；舊格式繼續有效。
- [x] 契約附錄提供檢查碼驗證的規則與範例，測試能離線驗證新 token。
