# Node.js 子專案範例

使用 Node.js 20 以上與 npm。從服務端環境安全注入 `CORGI_API_KEY`，母案需有 `discover`，來源 Access Client 需已取得該母案的建立權。請選用測試母案和未使用的外部 ID，執行後會保留子案。

```bash
export CORGI_ENDPOINT=https://gateway.example.invalid
export CORGI_PARENT=testing
export CORGI_EXTERNAL_ID=WS-001
bash examples/subproject/node/run.sh
```

在儲存庫根目錄執行，腳本會先建置 [Node SDK](../../../sdks/node/README.md)，缺少編譯器時用 npm ci 安裝套件。僅 loopback 測試允許 HTTP。程式以同一冪等鍵建立並重送「結帳流程測試」，再以外部 ID 精確查詢及讀取詳情。四次結果須為同一子案且均為 `PENDING_CONFIGURATION`。成功只輸出正式子案 ID，失敗以非零狀態結束，不記錄 Key 或回應本文。

## 雙案送件

額外設定 `CORGI_SP2_LIVE=1`。同一把 Key 還需有 `invoke`，母案已核准 writer、reviewer，外部 ID 最長 126 字元並保留另一個未使用的 `-B` 尾碼 ID。兩案都會保留，成功時各建立一筆任務。管理員另用管理會話操作，範例程序只使用消費端 Key。

1. 看到 `SP2_CREATED <A正式ID> <B正式ID>` 後，管理員在兩案各自配給並啟用可接受 `{"note_id":"welcome"}` 的 writer，保留 reviewer 未配給。確認 writer 可用後，在標準輸入送一行 `ENABLED`。
2. 程式開啟兩案，確認詳情為 `PARTIALLY_AVAILABLE`、reviewer 收到 `agent_not_configured`，各送一次 writer。看到 `SP2_SENT <A任務ID> <B任務ID>` 表示已受理。此時兩案持續心跳，可在 Gateway 觀察正式子案 ID 的 availability 請求。
3. 輸入 `CLOSE`，看到 `SP2_CLOSED` 後確認兩案都停止心跳。最後輸入 `EXIT` 以關閉母案連線並結束。

## SP3 雙案治理

在隔離的測試環境預建兩個修訂為 1 的待配置子案，外部 ID 分別為 `CORGI_EXTERNAL_ID` 和加上 `-B` 的值。兩案使用相同建立者，`missing` 必須不可見。母案已核准 writer，管理員可讀寫子案授權、管理配給。這個流程會**永久封存 A**，並保留 B 的 writer 配給。重跑請換一對新案。

沿用上述消費端環境變數，另由測試環境注入以下值，請勿把憑證放進指令列或版本庫。

- `CORGI_ADMIN_ENDPOINT` 為 loopback 管理端根網址，可用 HTTP。`CORGI_ADMIN_TOKEN` 為具名管理員 Bearer token 原值。`CORGI_WORKSPACE` 為兩案所在工作區 ID。
- `CORGI_PUBLICATION_A`、`CORGI_PUBLICATION_B` 為各案的 writer 發布 ID，`CORGI_REVISION_A`、`CORGI_REVISION_B` 為對應的正整數發布修訂。

```bash
CORGI_SP3_LIVE=1 bash examples/subproject/node/run.sh
```

程式不啟動握手或心跳。先驗證 A、隱藏列、B、A 的批查結果，用獨立管理端對 A 的衍生授權開啟更名和封存權，再用消費端將 A 更名為 Reviewed。管理端預覽並套用兩案的 writer，消費端以修訂 3 封存 A，再批查確認 B 沒有封存。成功只印出 `SP3_OK <A正式ID> <B正式ID>`，失敗回傳非零結束碼。

## SP4 原連線跨工作區移轉

設定 `CORGI_SP4_LIVE=1`，沿用前述端點、母案、外部 ID 與具備 discover、invoke 的原母案 Key。外部 ID 必須已對應 A 的現有子案，writer 部分啟用，reviewer 未配給。程式不建立子案，也不需要管理憑證。請在隔離環境執行，整個流程會建立三筆任務。

```bash
CORGI_SP4_LIVE=1 bash examples/subproject/node/run.sh
```

每看到一行輸出後，再由外部管理員完成下一步並輸入一行指令。全程沿用同一個 Client 和子案參照。

| 操作 | 標準輸入 | 預期輸出 |
| --- | --- | --- |
| 啟動，查 A1 並送 writer | 無 | `SP4_A1 <childId> <taskId>` |
| A 申請移轉至 B，維持待決 | `PENDING` | `SP4_PENDING` |
| B 接受，查待配置並驗證拒送 | `B2` | `SP4_B2` |
| B 重新配給並啟用 writer | `ENABLE` | `SP4_SENT <taskId>` |
| B 移回 A 且 A 接受，再次驗證待配置與拒送 | `A3` | `SP4_A3` |
| A 重新配給並啟用 writer | `ENABLE` | `SP4_RETURN <taskId>` |
| 釋放子案並結束 | `CLOSE` | `SP4_CLOSED` |

每次送件都使用 `{ "note_id": "welcome" }`。輸入順序、狀態或送件結果不符時以非零狀態結束，不印出憑證或回應本文。

## SP5 單案完整流程（AC17）

沿用 `CORGI_ENDPOINT`、`CORGI_API_KEY`、`CORGI_PARENT` 與全新的 `CORGI_EXTERNAL_ID`。母案須已核准 writer、reviewer，來源 Access Client 有建立權，原母案 Key 具備 `discover`、`invoke`、`read`。兩地的 writer 都要能處理 `{"note_id":"welcome"}`。請勿同時開啟其他 LIVE 模式。

```bash
CORGI_SP5_LIVE=1 bash examples/subproject/node/run.sh
```

本流程建立一個子案，送出兩筆任務，最後會**永久封存子案並撤銷歷史讀權**。程式全程使用同一個 Client、子案參照與原 Key。PM 在獨立具名管理會話完成各列操作後，才從標準輸入送出該列指令，每行一個。

| 操作 | 標準輸入 | 預期輸出 |
| --- | --- | --- |
| 啟動並建立待配置子案 | 無 | `SP5_CREATED <childId>` |
| A 僅配給並啟用 writer，保留 reviewer 未配給 | `ENABLED` | `SP5_A1 <taskId>` |
| A 申請移轉，B 接受並保持待配置 | `MOVED` | `SP5_PENDING` |
| B 重配並啟用 writer | `RECONFIGURED` | `SP5_B2 <taskId>` |
| B 封存子案，保留原呼叫者讀權 | `ARCHIVED` | `SP5_ARCHIVED` |
| 明確拒絕來源身分的子案授權，保留原 Key 有效 | `REVOKED` | `SP5_OK` |

A1、B2 的 ID 表示任務已受理，供 PM 核對稽核與實際執行次數。程式驗證部分可用時 reviewer、移轉待配置時 writer 都在本機收到 `agent_not_configured`，封存後 writer 在本機收到 `archived`。封存後以原 Key 直接查詢子案 writer 的 A2A 任務，兩筆都須回 200 且 ID 各自相符，撤權後都須回 404。關閉子案與 Client 後才輸出 `SP5_OK`。指令錯序、輸入中斷或驗證失敗時以非零狀態結束，僅輸出通用錯誤訊息。

## 獨立程序讀回與取消（SP7）

沿用原主體的 Key、端點、母案與已建立子案的外部 ID，需有 discover、read 和 cancel。由測試程序先送出兩筆 writer 任務，第一筆完成並取得回條，第二筆留在 queued。另開程序執行下列指令，勿同時啟用其他 SP 模式。

```bash
CORGI_SP7_TASK_ID="$completed_id" CORGI_SP7_CANCEL_ID="$queued_id" bash examples/subproject/node/run.sh
```

此模式不建立子案、不重新送件。程式先以 writer 和第一筆 ID 確認 completed、output.summary 等於 `fixture result`，再交由 Gateway 查核回條。通過後會**取消第二筆任務**並確認 canceled。成功只輸出 `SP7_OK`，驗證失敗以非零狀態結束。
