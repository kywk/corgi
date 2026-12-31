# Corgi 開發導覽

使用繁體中文與台灣用語。主線 `main`，v2 指架構。Gateway 管理 Workspace ⊃ Project 的授權、路由與執行，模型和業務流程留在外部。

- 先讀[系統規格](SPEC.md)的分工表與[對應需求](docs/requirements/README.md)，再核對程式與測試。`docs/history/` 只供追溯。
- [OpenAPI](contracts/openapi-v1.json) 是唯一 REST 契約。RC1 起 v1 僅相容新增，不改已發布的 Flyway 檔，僅發布新版時更新 `contracts/baseline/`。
- 依[開發規範](docs/guides/development.md)檢查規模、遷移與測試。外部行為變更同步核對三語 SDK、範例、文件與整合驗收。
- 管理台依序讀 DogStack、[設計](DESIGN.md)和[工作台細節](ui/admin/DESIGN.md)，改完執行 `ui/admin/scripts/alignment.cjs`。
- 測試環境、產物與 Docker 暫存放執行主機的 `~/workspace/`。交付分列通過、未驗與清理結果。

## 共用設計

> **共用設計以 [DogStack](https://github.com/kywk/DogStack) 為準。** 任何介面、版型或樣式工作開始前，必須先讀 DogStack 的 [DESIGN.md](https://github.com/kywk/DogStack/blob/main/DESIGN.md)（本機位於 `~/workspace/DogStack`）。嚴格共用層與本檔衝突時，以 DogStack 為準。本專案的 `ui/admin/src/styles/dogstack.css` 與 `ui/admin/public/theme.js` 由 DogStack 同步，禁止直接修改；共用元件的異動先改 DogStack，再同步回來。主色由本專案的 `--color-brand-*` 覆寫。

## 私有資料

- 跨庫派工、升級或回歸前若有 `local/consumers/README.md`，先讀並在核對後更新。實際消費端、接點、版本、分工與驗收只放該目錄。
- 本地部署、登入、查核或復原先讀 `local/AGENTS.md` 和指定環境入口，缺入口先核對環境。主機、端點、設定、憑證與紀錄只存於 `local/<環境>/` 或指定私人位置。
- 提交前檢查暫存差異與打包內容，禁止強制加入、打包或公開 `local/`。公開範例、檔名及提交訊息用合成資料與中性佔位值，保留套件識別與凍結契約。
