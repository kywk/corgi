# Manage Skills and Harnesses

English | [繁體中文](../../guides/agent-resources.md)

A Skill is a description of a capability given to an agent. A Harness is the set of rules and procedures it must follow while working. Both are plain-text resources in a project. Administrators publish versions and mount them on Upstream Agents. For the design, see [ADR-0020](../../adr/0020-resource-mounts-belong-to-agent-version.md) (Chinese).

## Publish and mount

1. Create a resource, edit its draft and publish it as a fixed version. Publishing alone affects no agent.
2. In the agent's settings, choose the resources and versions to mount. Each agent can have at most 16, with a combined 256 KiB of text.
3. Submit the agent's new version for review. The reviewer can see how the mounts differ, and new tasks use them only after approval.

When a resource gets a new version, agents that already mount it are not updated automatically. Repeat steps 2 and 3.

A direct agent's Card must declare `https://corgi.internal/ext/resource-mount/v1`, or nothing can be mounted. The skills an agent declares when it connects are only used to choose a Worker and are unrelated to the Skills here.

## Confirm which version was used

Every execution records the versions and digests sent. When the executor reports matching digests, it is marked as confirmed. `corgi-bridge` reports this automatically.

- Administrators can see when each mount was last sent and confirmed on the agent page.
- Consumers enable `resources/v1` as described in the [integration guide](consumer-integration.md), then read the version, digest and `confirmed` in the task's metadata.

Confirmed means the executor received the full content. It does not mean the model followed it.

## Stop using a faulty version

Check where it is used before revoking. Revocation cannot be undone and has these effects:

- Live targets that mount the version are paused, and new tasks and supplementary input are refused. Groups switch to members that do not mount it.
- Running executions are not interrupted. Cancel them separately if needed.
- Service resumes once another version is mounted and passes review.

If you no longer want a resource but there is no urgent problem, archive it. An archived resource cannot get new versions or new mounts, and existing mounts keep working.
