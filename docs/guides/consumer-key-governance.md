# Workspace API Key 生命週期

[English](../en/guides/consumer-key-governance.md) | 繁體中文

在 [Access Client 設定](consumer-registration.md)記錄負責人與授權清單。依[控制面契約](../../contracts/openapi-v1.json)核對 api-keys 操作與管理權限。

管理台分別以 Access Client 和 API Key 清單的 `revision` 檢查寫入版本。收到 HTTP 409 時重新載入清單並核對變更。核發時若省略 `accessClient`，系統會建立專用的 Access Client。只有核發與輪替回應包含完整 token。

輪替預設立即撤銷舊金鑰。需要交接時間時，請用 `overlapDays` 指定新舊金鑰並存的天數。暫停與撤銷會套用到同一譜系內仍有效的金鑰。

輪替時先核對 lineage 和受影響專案。將新金鑰放進秘密管理工具，讓所有副本載入並重新探索。以最小測試任務確認新金鑰可用，並在交接期結束後確認舊憑證遭拒。若疑似外洩，先暫停或撤銷受影響的金鑰，查核稽核紀錄及各案用量，再補發。避免將明文寫入事件、日誌或工單。

## 金鑰格式

金鑰共 61 個 ASCII 字元：前綴 `corgi_live_`（正式）或 `corgi_test_`（非正式）、43 字元的 base64url 本體、一個底線、6 字元檢查碼。掃描工具可以先比對格式，再驗證檢查碼，減少誤報：

```text
^corgi_(?:live|test)_([A-Za-z0-9_-]{43})_([0-9A-Za-z]{6})$
```

對第 1 組的 43 個字元計算 CRC-32/IEEE，將無號整數轉為 base62（字元順序為 `0-9A-Za-z`），左側補 `0` 至 6 字元，應等於第 2 組。檢查碼只用來辨識格式，授權仍以 Gateway 的查驗為準。Outbound Agent 憑證以 `corgi_agt_` 開頭，不使用這個格式。
