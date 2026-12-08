# 06: Key 暫停與恢復

**對應需求：** CG-07

**What to build:** 管理者能暫停一支不確定是否仍在使用的 Key，之後再恢復。暫停是後續治理自動化（交接、複核、閒置）共用的處置方式。

**Blocked by:** [05](05-key-metadata-settings.md)

**Status:** ready-for-agent

- [ ] 暫停與恢復需要 `key.suspend` 權限並填寫原因，寫入稽核。
- [ ] 暫停中的 Key 送件回 401 `credential_suspended`；執行中任務照常完成。
- [ ] 恢復後可再使用；對未暫停的 Key 恢復回 409。
- [ ] Key 狀態依「撤銷、過期、暫停、有效」的順序推導，列表與單筆回應一致。
- [ ] 跨範圍暫停回 404。
- [ ] 管理台提供暫停與恢復按鈕及原因輸入，並顯示暫停原因。
- [ ] examples 示範宿主如何處理 `credential_suspended`。
