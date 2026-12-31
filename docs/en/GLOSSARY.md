# Corgi enterprise agent gateway

English | [繁體中文](../../GLOSSARY.md)

Corgi is an on-premises, highly available enterprise agent gateway. A compact **Control Plane** manages multi-tenant authorization, publications and managed agents. A **Data Plane** based on standard **A2A** and **MCP** lets microservices and external agents dispatch work.

## Architecture layers

**Data Plane**:
The standard interface layer for consumers to dispatch tasks and call tools. It uses **A2A v1.0** (with a few **A2A Extensions**) and **MCP** throughout, and holds no management state.
_Avoid_: private task API, native message interface

**Control Plane**:
The separate REST API layer for organizations, **Projects**, **Subprojects**, **Published Targets**, permissions, budgets, review and the consumers' read-only discovery catalog.

**A2A Extension**:
Enterprise data that follows the A2A v1.0 specification and is attached by URI namespace to the `metadata` of an AgentCard, Task or Artifact. Downstream it covers the **Execution Receipt**, resource snapshots and **Reported Usage**. Upstream it covers runtime capability (`agent-runtime/v1`), manager dispatch (`manager-dispatch/v1`) and optional usage reports (`usage/v1`).
_Avoid_: private endpoint extension

**Reported Usage**:
The model, token counts and estimated cost that an agent reports for one completed execution. The Gateway records it in the ledger and delivers it to the consumer, but does not verify it, and it is not covered by the **Execution Receipt** signature.
_Avoid_: bill, actual cost

## Organization and authorization

**Workspace**:
The top-level scope in which a team is granted upstream resources and manages its **Projects**.

**Project**:
Belongs to one **Workspace** and is the isolation boundary within which a **Consumer** is authorized and reaches **Published Targets**.

**Project Slug**:
An optional, changeable name, unique within the **Workspace**, that a **Consumer** can use to choose a **Project** during discovery.

**Parent Project**:
The **Project** whose **Published Targets** and shared budget limit are used by a **Subproject**.

**Subproject**:
A **Project** that uses its **Parent Project**'s targets and policies but has its own accounting and quotas. It maps to an external business tenant through the **External Project ID**. The API key used for creation is automatically given access to it, and execution uses the agent eligibility of the publication's source. A **Subproject** cannot be a **Parent Project**.

**External Project ID**:
A permanent business identifier chosen by the **Consumer** and unique under one **Parent Project**. It is separate from the system-generated project ID and the changeable **Project Slug**.

**Consumer**:
A downstream microservice or AI agent authorized by a **Project**. It discovers the catalog through the **Control Plane** and delegates tasks over **A2A** or **MCP**.

**Access Client**:
A **Consumer**'s lasting identity in one **Workspace**. It can be granted several **Projects** and is shared by all instances of one service.
_Avoid_: consumer account, service client

**Consumer API Key**:
The credential that represents an **Access Client** to Corgi. One **Access Client** can hold several keys at once, so that rotation is seamless.

**Project Access Grant**:
What an **Access Client** may do in a given **Project**: whether access is on, which actions are allowed, which **Published Targets** are available and whether it may create **Subprojects**.

**Dual Review** (two-person review):
A release control in which two different named administrators submit and approve. It covers publishing a **Published Target** and key policy changes.

## Publication and execution targets

**Published Target**:
An **Upstream Agent** or **Agent Group** that a **Project** publishes and that accepts tasks over **A2A** or **MCP**.

**Published Alias**:
The stable, unique logical name of a **Published Target** within its **Project**. A **Consumer** keeps the same address when the implementation or group members change.

**Upstream Agent**:
An executor that runs outside Corgi, accepts Corgi's dispatch over standard **A2A v1.0** and connects to an external LLM gateway itself. By connection direction it is a **Direct Agent** or an **Outbound Agent**.
_Avoid_: Provider, model vendor, hosted node

**Direct Agent**:
An **Upstream Agent** that exposes a standard **A2A v1.0** endpoint that Corgi can connect to.
_Avoid_: Remote Agent

**Agent Card Drift**:
The Agent Card a **Direct Agent** publishes now differs from the version that passed **Dual Review**. It only reminds administrators to review again and does not affect dispatch.

**Outbound Agent**:
An **Upstream Agent** on a private network or local machine that uses a credential issued by Corgi to open a reverse connection, and accepts dispatch over standard **A2A v1.0** or through the MCP / Skill of the **Corgi Bridge**. It can be an **AI Manager** or a **Worker Agent**.
_Avoid_: Managed Agent, Node, mcp_manager

**AI Manager**:
An **Upstream Agent** that takes high-level tasks, uses the `manager-dispatch/v1` **A2A Extension** to find **Worker Agents** available now in the same **Project** (with their Skills, models and slots), and delegates subtasks by condition.

**Worker Agent**:
An **Upstream Agent** that carries out tasks in a particular field and declares its Skills, external LLM model settings and concurrent slots through the `agent-runtime/v1` **A2A Extension**.

**Corgi Bridge**:
A lightweight bridge for open-source agent frameworks (such as OpenCode, Pi, Hermes and Freehand) or native A2A services behind a firewall. It maintains the token-authenticated reverse connection and converts standard **A2A v1.0** into standard MCP tools / Skill.

**Skill**:
A versioned plain-text description of a capability, managed by a **Project**. Once mounted, it is given to the **Upstream Agent** with each task.
_Avoid_: using the same word for the capability tags an agent declares itself. Call those "declared skills"

**Harness**:
Versioned plain-text rules and procedures, managed by a **Project**. Once mounted, they constrain how the **Upstream Agent** works.

**Resource Mount**:
The setting that assigns a version of a **Skill** or **Harness** to an **Upstream Agent**. It takes effect with the agent version after **Dual Review**.
_Avoid_: binding, injection

**Resource Revocation**:
Permanently disabling a version of a **Skill** or **Harness**. **Published Targets** that use it pause until they switch to another version. This differs from archiving, which only prevents new use.

**Agent Group**:
Several **Upstream Agents** in one **Project** with the same business contract. An executor is chosen by the routing policy, and the group appears as one **Published Target**. It leaves room for a future Agent Team / Workflow.

## Tasks and audit

**Context**:
The interaction that links several **Tasks** within one authorized scope. It corresponds to the A2A `contextId`.

**Task**:
A piece of delegated work with its own A2A lifecycle. Supplementary input in `input-required` continues the same **Task**. A follow-up question after a final state creates a new **Task**.

**Artifact**:
Text, structured data or a large file in shared object storage produced by a **Task**, delivered to the **Consumer** through an authorized download link.

**Attempt**:
The record and lease of one execution, created when the Corgi scheduler assigns a **Task** to a particular **Upstream Agent**. Reassignment creates a new **Attempt** that still belongs to the original **Task**.

**External Invocation**:
A root **Task** that a **Project** accepts from a **Consumer** through a **Published Target**. Supplementary input, retries, reassignment and internal delegation do not add to the count.

**Internal Delegation**:
A subtask that an **AI Manager** creates to carry out an existing **Task**. Each subtask has its own lifecycle and **Attempts**, and can be traced through its parent to the root task.

**Service Success Rate**:
The share of external invocations that a **Published Target** completes, from the **Consumer**'s point of view. Success after reassignment counts as one success.

**Agent Success Rate**:
An **Upstream Agent**'s successful **Attempts** as a share of its successful attempts plus the failed attempts attributable to it.

**Task Response Time**:
The time from accepting a **Task** to its final state, including queueing, execution, waiting for input and retries.

**Attempt Duration**:
The time from dispatch to an **Upstream Agent** to the end of that **Attempt**, including handing over the work. If the actual start of work can be confirmed, the actual execution time can be counted separately.

**Load Confirmation**:
The executor's statement that it received the full text of the **Skills** and **Harnesses** for that **Attempt** and that the digests match the dispatch record. It does not mean the model followed them.
_Avoid_: in effect, applied

**Project Policy Wait**:
The time during which a **Task** cannot start or continue because of an execution limit set by the **Project**. The interval between the limit being lifted and the actual dispatch counts as system overhead.

**Model Context**:
The instructions, business knowledge, conversation excerpts and current results needed for one inference. Several inferences can belong to one **Context**, and each may need different content.

**Execution Receipt**:
A JWS-signed proof attached to a completed **Task** through an **A2A Extension**. It links the **Task**, the executing **Upstream Agent**, the **Attempt** and the SHA-256 digest of the canonical JSON result, so that a **Consumer** can [verify it offline](contracts/a2a.md#verify-execution-receipts-offline).
