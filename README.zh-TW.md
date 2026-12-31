![Corgi 驗證請求權限，將任務分派給獲授權的 Agent，並提供執行回條。](docs/assets/brand/hero.png)

# Corgi

Corgi 是自行架設的 Agent Gateway。應用程式只需連到一個入口，就能使用獲准的 AI Agent，由 Corgi 負責授權、覆核、配額與執行紀錄。

[English](README.md) | 繁體中文

[![CI](https://github.com/kywk/corgi/actions/workflows/ci.yml/badge.svg)](https://github.com/kywk/corgi/actions/workflows/ci.yml)

## 為什麼需要

Agent 一多，每個應用程式都要自己處理連線、憑證、權限與紀錄。管理者很難回答誰能使用哪個 Agent、由誰核准，以及結果是否真的出自該次執行。

Corgi 適合需要在自己的環境管理多個團隊、多個 Agent 的組織。它不代理 LLM 請求，也不保存 LLM API Key，Agent 自行連到既有的 LLM Gateway。

## 如何解決

```text
應用程式 ── A2A 1.0 或 MCP ──▶ Corgi ──▶ 直連 Agent（由 Corgi 連入）
                               │    ◀── 外連 Agent（由 Agent 連出，可在防火牆後）
                               └─ 授權、覆核、配額、排程、執行回條
```

- **專案隔離**：API Key 只能探索與呼叫獲授權的專案和 Agent。子專案可為每個租戶分開任務與配額。
- **雙人覆核**：Agent 上線或換版，需要另一位管理者核准。
- **標準協定**：以 A2A 1.0 委派任務，或以 MCP 呼叫工具。提供 Go、Java、Node.js SDK。
- **內網 Agent**：`corgi-bridge` 由內部主動連出，不必開放連入埠。
- **可驗證的結果**：完成的任務附上簽章回條，可離線核對成果。
- **管理台**：管理專案、金鑰、Agent 與預算，並查看即時負載和任務歷程，支援繁體中文與英文。

## 快速開始

**先看管理台。** 需要 Node.js 22.12 以上與 Python 3。以下在本機建立官網與使用合成資料的 Demo，不需要資料庫。

```sh
npm ci --prefix ui
node scripts/build-site.mjs --out _site
python3 -m http.server 8000 --bind 127.0.0.1 -d _site
```

開啟 <http://127.0.0.1:8000/demo/>，選擇示範身分後登入，即可看到總覽、Agent 與任務紀錄。

**啟動 Gateway。** 只需要 Docker Compose v2。以下建置映像，並啟動一個 Gateway、PostgreSQL 與 Redis。

```sh
docker compose -f deploy/quickstart/docker-compose.yml up -d --build --wait
docker compose -f deploy/quickstart/docker-compose.yml exec gateway corgi-gateway create-admin --user admin --workspace main
docker compose -f deploy/quickstart/docker-compose.yml exec gateway cat /keys/admin-token
```

開啟 <http://localhost:8080/admin/>，以最後一個指令顯示的權杖登入，會看到空的總覽。接著依[新專案設定](docs/guides/new-project.md)接入第一個 Agent。

這份設定只供本機試用。停止、換埠號與正式部署見[部署指南](deploy/README.zh-TW.md)。

## 文件

| 想做的事 | 文件 |
| --- | --- |
| 部署、設定與更新 | [部署指南](deploy/README.zh-TW.md)、[Gateway 設定](cmd/corgi-gateway/README.zh-TW.md) |
| 建立第一個專案與金鑰 | [新專案設定](docs/guides/new-project.md) |
| 從應用程式呼叫 Agent | [串接指南](docs/guides/consumer-integration.md)、SDK：[Go](sdks/go/README.zh-TW.md)、[Java](sdks/java/README.zh-TW.md)、[Node.js](sdks/node/README.zh-TW.md) |
| 接入自己的 Agent | [上游整合指南](docs/guides/upstream-agent-integration.md) |
| 了解設計與行為 | [系統規格](SPEC.md)、[詞彙表](GLOSSARY.md) |
| 其他主題 | [文件索引](docs/README.zh-TW.md) |

## 狀態、參與與授權

`1.0.0-rc.1` 尚未發布，內容見[變更紀錄](CHANGELOG.md)。Go SDK 已發布 v0.1.0。v1 契約[已凍結](docs/adr/0021-freeze-v1-contract-at-rc1.md)，之後只做相容的新增。

歡迎提出 issue 或 pull request。修改前請讀[開發與驗證](docs/guides/development.md)，並附上執行過的測試。

採用 [Apache License 2.0](LICENSE)，著作權聲明見 [NOTICE](NOTICE)。
