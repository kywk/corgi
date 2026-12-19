# 由 Gateway 驗證服務身分，發布位置與內部配置分離

要求下游傳送自訂使用者標頭或先查詢私有目錄，會使標準用戶端依賴 Corgi。目前消費端採用 Bearer API Key，Gateway 依可信身分核對 Project 授權。發布別名提供穩定的 Agent Card 與呼叫位置，取得網址不代表取得使用權。
