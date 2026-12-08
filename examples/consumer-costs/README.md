# 依 Key 譜系查詢成本

先登入管理台並選擇具成本讀取權限的 Project。以下使用合成的 `sample-project` 與 TWD 帳務資料。以已登入的同源 HTTP 客戶端送出查詢。

```http
GET /v1/admin/costs?project_id=sample-project&currency=TWD&group_by=key_lineage
```

`entries` 的 `key_id` 識別送件的 Key，`key_lineage_id` 識別輪替前後共用的譜系。從明細或彙總取出 `key_lineage_id` 再查詢，即可取得該譜系的明細和總額。

```http
GET /v1/admin/costs?project_id=sample-project&currency=TWD&key_lineage_id=key-sample-root
```

每個 `totals` 項目代表一組譜系與幣別。以同幣別加總，未歸屬的 `key_lineage_id: null` 組也計入 Project 總額。遷移前明細及由內嵌宿主身分送出的費用會出現在未歸屬組。成功任務費以最小貨幣單位計，模型估計成本與預留額以該單位的百萬分之一計。分頁時保留 `from`、`before`、原篩選及分組條件，將 `next_offset` 傳成下一頁的 `offset`。

管理台「成本與預算」可在「彙總方式」選擇「依 Key 譜系與幣別」。送出後選取彙總中的譜系，或把該 ID 填入「Key 譜系 ID」再查詢。 [HTTP v1](../../contracts/http-v1.md#key-譜系成本與流量) · [GA14 驗收](../../integration/README.md#消費端成本歸屬ga14)
