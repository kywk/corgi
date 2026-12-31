# 子專案佈建與維護

[English](../en/guides/subproject-consumer.md) | 繁體中文

母專案的正式 ID 決定 REST 基底 `/v1/projects/{projectId}/subprojects`。使用有建立權的 Workspace API Key，POST 時帶 Idempotency-Key、externalProjectId 與 name。首次建立回 201，重送同一建立請求可回 200。以 externalProjectId 篩選清單，保留回傳的 id 作為資料面專案識別。

修改前 GET 單一子專案取得 revision。改名用 PATCH 傳 name 與 revision。封存前確認權限與影響，再 POST 到 `/{subprojectId}/archive` 傳 reason 與 revision。若遇 409，重新讀取現況並核對變更。

新建子案時，Gateway 同步授權建立者的 Access Client，並將子案加入本次使用的 API Key 範圍。其他 Key 不會自動取得權限，子案也不能再建子案。子案可直接使用母案已核准、啟用且可見的發布目標，同名時優先採用子案發布。受管任務依發布來源核對節點資格，任務與回條仍歸子案。

用[雙租戶範例](../../examples/subproject-provisioning/README.zh-TW.md)驗證同一把 Key 也不能跨案讀取任務。
