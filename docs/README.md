# Corgi documentation

English | [繁體中文](README.zh-TW.md)

English versions of the guides, specification and contract documents are in [docs/en](en), at the same paths as the Chinese ones. For READMEs, `README.md` is English and `README.zh-TW.md` is Chinese. Decision records, requirements and history are in Chinese only.

## Use and integrate

| Document | Contents |
| --- | --- |
| [Integration guide](en/guides/consumer-integration.md) | Discovery, sending tasks, streaming, retries and verification |
| [Go](../sdks/go/README.md), [Java](../sdks/java/README.md) and [Node.js](../sdks/node/README.md) SDKs | Installation, methods and error handling |
| [Consumer CLI](../cmd/corgi/README.md) | Discover agents, send tasks and verify receipts from a terminal |
| [A2A example](../examples/consumer-a2a/README.md), [MCP example](../examples/consumer-mcp/README.md) | Runnable programs |
| [Subproject provisioning](en/guides/subproject-consumer.md), [tenant isolation example](../examples/subproject-provisioning/README.md) | Separate tasks for each tenant |

## Manage projects and agents

| Document | Contents |
| --- | --- |
| [Set up a new project](en/guides/new-project.md) | From a workspace to a callable agent |
| [Publish an Agent or Group](en/guides/agent-publication.md) | Submit, approve and disable |
| [Skills and Harnesses](en/guides/agent-resources.md) | Mount, confirm and revoke |
| [Access Clients](en/guides/consumer-registration.md), [API key lifecycle](en/guides/consumer-key-governance.md) | Create identities, rotate and revoke keys |
| [Execution monitoring](en/requirements/agent-monitoring/spec.md) | Live load, performance comparison and task history |

## Connect agents

| Document | Contents |
| --- | --- |
| [Upstream integration guide](en/guides/upstream-agent-integration.md) | Connection modes, `corgi-bridge` and manager dispatch |
| [Network setup for outbound agents](en/guides/outbound-sessions-deploy.md) | Proxies, reconnection and multiple replicas |
| [OpenCode](../examples/upstream-opencode/README.md), [Pi](../examples/upstream-pi/README.md), [Hermes](../examples/upstream-hermes/README.md), [Freehand](../examples/upstream-freehand/README.md) | Framework examples |
| [Single-task host](../examples/upstream-structured/README.md) | A separate process for each task |

## Deploy and operate

| Document | Contents |
| --- | --- |
| [Deployment guide](../deploy/README.md) | Local trial, build, database, startup, acceptance and rollback |
| [Gateway configuration](../cmd/corgi-gateway/README.md) | Modes, required settings and routing |
| [Update a container site](../deploy/container/README.md) | Upgrade and roll back a single-host Compose site |
| [Local HA](../deploy/ha/README.md) | Two-instance verification and a local cluster |
| [Database schema](../db/README.md) | Flyway migrations |
| [Execution architecture and failure acceptance](en/architecture/execution.md) | Routing, leases, recovery and failure scenarios |

## Specification and contracts

| Document | Contents |
| --- | --- |
| [System specification](en/SPEC.md), [glossary](en/GLOSSARY.md) | Behavior, states and terms |
| [OpenAPI](../contracts/openapi-v1.json) | The only REST contract |
| [A2A and MCP](en/contracts/a2a.md) | Interfaces, extensions and receipt verification |
| [Event notifications](en/contracts/consumer-events-v1.md) | Webhook envelope, signature and retries |
| [Direct agents](en/contracts/remote-agents.md) | Registration, Card comparison and network limits |

## Contribute

| Document | Contents |
| --- | --- |
| [Development and verification](en/guides/development.md) | Compatibility rules, code size and tests |
| [Frontend](../ui/README.md), [shared components](../ui/packages/design-system/README.md) | Admin console and UI package |
| [Control plane HTTP](../internal/controlplane/README.md) | How handlers are assembled |
| [Integration tests](../integration/README.md), [cross-language interop](../integration/agent-gateway/interop/README.md), [offline measurements](../integration/performance/README.md) | Test entry points |
| [Design](../DESIGN.md), [requirements and plans](requirements/README.md), [architecture decisions](adr) | Chinese documents |
