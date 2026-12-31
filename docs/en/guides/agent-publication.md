# Publish an Agent or Group

English | [繁體中文](../../guides/agent-publication.md)

Confirm the Workspace and canonical Project ID by following [new project setup](new-project.md). After choosing a target, fix its alias and business contract within the project.

| Target | Check before review |
| --- | --- |
| outbound Agent | A credential has been issued, it is connected through [corgi-bridge](upstream-agent-integration.md), and its capabilities and capacity are available |
| direct Agent | The Agent Card and interfaces come from a trusted source, and the egress allowlist covers the required endpoints |
| group | Members meet the same business contract, and the priority order and disabling conditions are as intended |

After the version is submitted, another person checks the target, revision, impact and [mounted Skills and Harnesses](agent-resources.md). Once approved, discover again with a test key, check the status and Card, and submit a task that matches the input contract. If there are [subprojects](subproject-consumer.md), also check that the parent's publication is visible to them and whether any name is overridden.

Agents and Groups show their publication state in three fields:

| Field | Meaning |
| --- | --- |
| `published` | Whether clients can use this alias now |
| `publicationRevision` | The version clients use now. It is always 1 if nothing has ever been approved, so use `published` to tell whether the alias can be used |
| `publishableRevision` | A new version that can be submitted for review. Omitted when there is nothing to publish |

- To publish a new version, submit `publishableRevision` as `revision` with `publish` as `action`. To disable or enable again, use `publicationRevision`.
- If settings change after submission, the request is out of date. Approving it returns 409. It can only be returned and submitted again.
- A change in a group's members, their order or their contents creates a new group version. Until it is approved, clients keep the original members and order.
- When a published direct agent's connection address changes, its alias is paused (`status` is `paused` in discovery) until the new version is approved. Changing only the name or capacity does not affect service.
- If another Agent or Group in the project already uses the alias, creation returns 409.

`enabled` only controls whether new tasks are assigned. It is unrelated to the publication state.

## When an upstream Agent Card changes

After a direct agent with a Card URL is published, the Gateway [regularly compares](../contracts/remote-agents.md#agent-card-comparison) its current Card with the approved version. When the admin console shows **Card differs from approved version**:

1. Look at the differing fields under **Status** in the agent's details, and confirm with the upstream whether the change is expected.
2. If it is, go to **Settings**, select **Re-read the Agent Card when saving**, save, and submit for review. If the Card needs authentication, enter the upstream credential again.
3. If it is not, request that the agent be disabled. The comparison only alerts you and never stops dispatch.

After disabling it, verify again that tasks cannot be submitted, even by a consumer that still has the old Card.
