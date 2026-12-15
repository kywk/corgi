# Corgi SDK 連線時必須驗證專案存取權

一把消費端 API Key 可存取多個專案，僅驗證憑證有效無法確認呼叫端設定的每個專案都在授權範圍內。為了在送出任務前發現設定錯誤，Go、Java、Node.js SDK 連線至 Corgi 時，必須提供 API Key，並透過 Corgi 專屬的握手流程逐一確認設定中的專案存取權。

若等到所有專案通過才啟用，單一專案逾時就會阻塞其他專案。SDK 因此並行初始化，逐一驗證、啟用並維護各專案的可用性。單一專案握手失敗只影響該專案。共用 Key 失效則影響所有使用該 Key 的專案。

握手是 SDK 的必要步驟。Gateway 不建立握手工作階段，直接使用 HTTP 的消費端可持有效 API Key 呼叫，Gateway 逐次驗證授權。這項決策調整了 [ADR-0007](0007-web-consumer-sdks.md) 的 Corgi 連線前提，代價是連線時需要額外與 Corgi 通訊。OAuth 無法單獨取代 API Key，獨立的標準 A2A 用戶端仍保留通用連線能力。

詳見[目標規格](../requirements/project-availability/spec.md)。現行 SDK 尚未實作此流程。
