# Create subprojects for two tenants and verify A2A isolation

English | [繁體中文](README.zh-TW.md)

Use Node.js 20+. Grant the Access Client permission to create subprojects as described in the [new project guide](../../docs/en/guides/new-project.md). Set the [shared variables](../../docs/en/guides/consumer-integration.md), with the parent project's canonical ID in CORGI_PROJECT. Make sure the parent can still hold at least two more subprojects (the default limit is 100 unarchived ones). Run the commands below in this directory.

```sh
node main.mjs create tenant-a tenant-b
```

The program calls POST subprojects with two different externalProjectId values, uses a fixed Idempotency-Key per tenant and prints the canonical subproject IDs. Resending the same request can reuse the original key. Both subprojects are kept, so use a test project.

In the parent project, approve and enable an agent that accepts the JSON object `{"text":"tenant-a"}`, and set CORGI_ALIAS to its alias. The API key used for creation can verify both subprojects without separate grants or publications. Managed targets use the parent's agent eligibility, but `assignment.projectId` at claim time must still be the matching subproject ID. Other keys do not gain access to the subprojects.

```sh
node main.mjs verify tenant-a tenant-b
```

The program looks up both subprojects, checks their Card paths and sends one task to each. It confirms that the original project can read its task, then queries the same taskId from the other. Both directions must return 403 or 404 before you see "cross-project read denied" twice. It exits with a non-zero status on failure. This case tests project isolation under one credential. Permissions across workspaces need separate verification.
