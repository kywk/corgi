SELECT project_id, id AS key_id, suspended_at, suspended_reason_code
FROM gateway_keys
WHERE suspended_at IS NOT NULL
  AND revoked_at IS NULL
  AND (expires_at IS NULL OR expires_at > CURRENT_TIMESTAMP)
ORDER BY project_id, id;
