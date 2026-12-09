# 09: 正式環境申請單與雙人審核

**對應需求：** CG-09、CG-10

**What to build:** 正式環境 Key 必須先申請，由另一位有權限的管理者核准，申請人再自行領取一次性 token；測試環境照舊自助核發。

**Blocked by:** [05](05-key-metadata-settings.md)、[08](08-event-outlet.md)

**Status:** done（8dcd7ff、53c9511）

- [x] 直接核發 `prod` Key 回 403 `approval_required`。
- [x] 申請、核准、駁回、領取依介面設計運作；申請人自己核准或駁回回 403 `self_approval_forbidden`。
- [x] 非申請人領取回 404，重複領取回 409；token 只出現在領取回應。
- [x] 申請單 7 天未處理，或核准後 7 天未領取，轉為 `expired`。
- [x] 擴大範圍或環境改變須以新申請單建立新譜系；同範圍輪替免審。
- [x] 新增工作台動作 `key.approve`，workspace_admin 與 superadmin 預設擁有。
- [x] 發出 `key.pending_approval` 與 `key.request_decided` 事件。
- [x] 管理台提供申請表單、審核佇列與領取頁。
