# 設定 Access Client

[English](../en/guides/consumer-registration.md) | 繁體中文

由 Workspace 管理員為後端服務建立 Access Client，記錄用途、責任人與必要專案。開發與正式環境分開授權。依[新專案指南](new-project.md)核發憑證，僅在確有佈建需求時加入子專案建立者清單。

服務啟動時直接使用 Bearer API Key [探索與呼叫](consumer-integration.md)。新增專案時先由管理員確認授權，清除舊目錄快取後重新探索。退役時依[金鑰治理流程](consumer-key-governance.md)撤權並確認所有副本停止使用。
