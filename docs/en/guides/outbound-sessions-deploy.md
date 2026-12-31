# Network and proxy settings for Outbound Agents

English | [繁體中文](../../guides/outbound-sessions-deploy.md)

An Outbound Agent connects to the Gateway from inside a private network, so no inbound port has to be opened. The connection is usually made with [corgi-bridge](upstream-agent-integration.md#4-corgi-bridge-and-the-standard-skillmd).

| Endpoint | Purpose |
| --- | --- |
| `GET /v1/upstream/outbound/connect` | Long-lived WebSocket, preferred |
| `POST /v1/upstream/outbound/poll` | Long polling when WebSocket is not available |
| `POST /v1/upstream/outbound/send` | Sends events and responses alongside long polling |

All three are served by the `control-plane` and `all` modes and authenticated with `Authorization: Bearer <agent credential>`. For the frame format, see [OpenAPI](../../../contracts/openapi-v1.json).

- The proxy must keep `Authorization`, allow WebSocket upgrades and use an idle timeout longer than the long poll wait.
- Sticky connections are not needed with several control plane replicas. Sessions and slots are kept in shared Redis.
- Reconnecting after a disconnection is enough to continue. Running tasks are checked by `attemptId`, and expired reports are refused. See [failure acceptance](../architecture/execution.md).
- After an agent is disabled or its credential revoked, existing connections can no longer take work.

The [cancellation and exit process of managed hosts](upstream-agent-integration.md#cancellation-and-exit-of-managed-hosts) needs all replicas on the same version with shared Redis. Drain work running on the old version first. Protect Redis's persistent data and avoid evicting hold records. If Redis data is lost, stop dispatch and check the claims in PostgreSQL, stop records and host processes one by one before resuming service. Reconnection only redelivers cancellations of the original generation. It cannot rebuild the state of a Bridge process that has ended.
