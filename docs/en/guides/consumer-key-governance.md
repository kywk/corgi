# Workspace API key lifecycle

English | [繁體中文](../../guides/consumer-key-governance.md)

Record the owner and grants in the [Access Client settings](consumer-registration.md). Check the api-keys operations and admin permissions against the [control plane contract](../../../contracts/openapi-v1.json).

The admin console checks write versions with the `revision` of the Access Client list and the API key list separately. On HTTP 409, reload the list and check the change. If `accessClient` is omitted when issuing, the system creates a dedicated Access Client. Only the responses to issuing and rotation contain the full token.

Rotation revokes the old key immediately by default. If you need time for a handover, use `overlapDays` to set how many days both keys are valid. Suspension and revocation apply to every key still valid in the same lineage.

When rotating, first check the lineage and the affected projects. Put the new key in a secret manager, and have all replicas load it and discover again. Confirm that the new key works with a minimal test task, and after the overlap ends, confirm that the old credential is refused. If you suspect a leak, suspend or revoke the affected keys first, check the audit records and usage of each project, then issue new ones. Do not write plaintext keys to events, logs or tickets.

## Key format

A key has 61 ASCII characters: the prefix `corgi_live_` (production) or `corgi_test_` (non-production), a 43-character base64url body, an underscore and a 6-character checksum. A scanner can match the format first and then verify the checksum to reduce false positives:

```text
^corgi_(?:live|test)_([A-Za-z0-9_-]{43})_([0-9A-Za-z]{6})$
```

Compute the CRC-32/IEEE of the 43 characters in group 1, convert the unsigned integer to base62 (character order `0-9A-Za-z`) and pad it on the left with `0` to 6 characters. It should equal group 2. The checksum only identifies the format. Authorization still depends on the Gateway's check. Outbound agent credentials start with `corgi_agt_` and do not use this format.
