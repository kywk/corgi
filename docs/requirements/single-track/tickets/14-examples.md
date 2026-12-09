# 14: examples 改寫

**對應需求：** ST-13

**What to build:** `examples/` 全部改用單軌 API 與 Project Key；刪除用途已消失的範例。

**Blocked by:** [05](05-project-keys-governance.md)、[06](06-consumer-api.md)、[07](07-models-costs.md)、[08](08-agents-publication.md)、[10](10-nodes-runtime.md)、[11](11-rudy.md)

**Status:** done（單軌範例改寫及本機驗證完成，外部派工與完整整合情境待環境驗證）

- [x] `embedded`、`consumer-costs`、`consumer-rate-limit`、`event-receiver`、`key-scanner`、`rudy-*`、`worker-*`、`workflow-pilot`、`stem-demo` 改用新路徑與 `/v1/targets`、`/v1/tasks`。
- [x] `key-scanner` 只辨識 v2 token 格式。
- [x] 每個保留的範例有可執行的驗證方式並實際執行；無法本機執行者記為尚待環境驗證。
