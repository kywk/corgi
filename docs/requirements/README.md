# Corgi requirements

English | [繁體中文](README.zh-TW.md)

The linked documents track work in progress and are in Chinese only, except for the monitoring user guide.

| Topic | Status | Documents |
| --- | --- | --- |
| Agent execution monitoring and scheduling analysis | Local integration acceptance complete | [User guide, permissions and limits](../en/requirements/agent-monitoring/spec.md), [data model and API](agent-monitoring/architecture.md), [upgrade and rollback](agent-monitoring/plan.md), [acceptance results](agent-monitoring/acceptance.md) |
| RC1: Skill and Harness mounting, contract consolidation, release | Tasks complete, not released yet | [Specification](rc1/spec.md), [architecture and flow](rc1/architecture.md), [phased plan](rc1/plan.md), [tasks](rc1/tasks.md), [acceptance](rc1/acceptance.md) |
| AI task performance and high availability | [W6 partly passed, not approved for release](ai-performance/w6.md) | [Specification](ai-performance/spec.md), [architecture](ai-performance/architecture.md), [plan](ai-performance/plan.md), [tasks](ai-performance/tasks.md), [acceptance](ai-performance/acceptance.md), [joint decisions](consumer-performance.md) |
| Upstream agent standardization | Delivered | [Specification](upstream-a2a-standardization/spec.md), [architecture](upstream-a2a-standardization/architecture.md) |

For past plans and retired contracts, see the [history](../history/README.md) (Chinese).

Before development, check progress against the [system specification](../en/SPEC.md), [glossary](../en/GLOSSARY.md), [REST contract](../../contracts/openapi-v1.json) and the matching tests.
