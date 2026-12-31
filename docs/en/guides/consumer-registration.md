# Set up an Access Client

English | [繁體中文](../../guides/consumer-registration.md)

A workspace administrator creates an Access Client for each backend service and records its purpose, owner and required projects. Authorize development and production separately. Issue credentials as described in the [new project guide](new-project.md), and add the client to the subproject creators only if it really needs to provision them.

At startup, the service uses its Bearer API key directly to [discover and call](consumer-integration.md). When adding a project, an administrator confirms the grant first, then the old catalog cache is cleared and discovery runs again. When retiring a service, revoke its access as described in [key governance](consumer-key-governance.md) and confirm that every replica has stopped using it.
