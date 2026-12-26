# Corgi 開發導覽

使用繁體中文與台灣用語。開發主線為 `main`，v2 指架構。範圍模型為 Workspace ⊃ Project，管理台採 A 專案工作台。Gateway 負責授權、路由與執行治理，模型與業務流程留在外部。

- 從[系統規格](SPEC.md)與[需求索引](docs/requirements/README.md)查相關任務。現行行為核對 handler、儲存層與測試。已有 `.codegraph/` 才先用 CodeGraph 查程式。
- RC1 起凍結 v1 契約，僅做相容新增。[OpenAPI](contracts/openapi-v1.json) 是 REST 唯一契約。已發布的 Flyway 版本檔不可修改，`contracts/baseline/` 只在發布新版本時更新。
- 依[開發與驗證規範](docs/guides/development.md)核對程式規模、資料庫遷移與測試。改變外部行為時，同批核對 Go、Java、Node.js SDK、範例、文件及整合驗收。
- 測試環境、產物與 Docker 暫存資料放在執行主機的 `~/workspace/`。交付時分列已驗證、未驗範圍與清理結果。
- 管理台介面先讀[產品線設計規範](DESIGN.md)與[工作台細節](ui/admin/DESIGN.md)，變更後附瀏覽器驗收結果。

## 本機資訊

- 跨庫派工、升級與回歸前，若有 `local/consumers/README.md`，先查閱並在核對後更新。實際消費端名稱、接點、版本、工作分配與驗收明細只放 Git 忽略的 `local/consumers/`。公開範例使用合成資料，套件識別與凍結契約維持原值。
- 本地部署、登入、查核或復原先讀 `local/AGENTS.md`，再讀指定環境的入口與必要指引。缺少入口時先核對環境再操作。主機、端點、設定、憑證與操作紀錄只存於 `local/<環境>/` 或其指定的私人位置。
- 提交前核對暫存差異與打包內容。禁止強制加入、打包或公開 `local/` 的資料。檔名、文件、程式與提交訊息中的部署範例使用中性名稱及佔位值。
