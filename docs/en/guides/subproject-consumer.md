# Provision and maintain subprojects

English | [繁體中文](../../guides/subproject-consumer.md)

The parent project's canonical ID determines the REST base `/v1/projects/{projectId}/subprojects`. Use a workspace API key that may create subprojects, and send an Idempotency-Key, externalProjectId and name with the POST. The first creation returns 201, and resending the same request may return 200. Filter the list by externalProjectId, and keep the returned id as the project identifier for the data plane.

Before a change, GET the subproject to read its revision. Rename it by sending name and revision with PATCH. Before archiving, confirm permissions and impact, then POST reason and revision to `/{subprojectId}/archive`. On a 409, read the current state again and check the change.

When a subproject is created, the Gateway also grants access to the creator's Access Client and adds the subproject to the scope of the API key used. Other keys gain nothing automatically, and a subproject cannot create subprojects. A subproject can directly use the parent's approved, enabled and visible published targets. If names match, the subproject's own publication wins. Managed tasks check agent eligibility by where the publication comes from, and tasks and receipts still belong to the subproject.

Use the [two-tenant example](../../../examples/subproject-provisioning/README.md) to verify that even the same key cannot read tasks across projects.
