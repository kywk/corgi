DROP TABLE gateway_oidc_transactions;
ALTER TABLE gateway_admin_actors RENAME COLUMN oidc_groups TO ldap_groups;
ALTER TABLE gateway_admin_actors RENAME COLUMN oidc_client_id TO ldap_config_id;
ALTER TABLE gateway_admin_actors RENAME COLUMN oidc_groups_issued_at TO ldap_groups_issued_at;
ALTER TABLE gateway_sessions DROP CONSTRAINT gateway_session_identity;
ALTER TABLE gateway_sessions RENAME COLUMN oidc_client_id TO ldap_config_id;
ALTER TABLE gateway_sessions ADD CONSTRAINT gateway_session_identity CHECK (
    (source = 'bootstrap' AND actor_id = '' AND bootstrap_hash IS NOT NULL) OR
    (source = 'emergency' AND actor_id <> '' AND bootstrap_hash IS NOT NULL) OR
    (source = 'ldap' AND actor_id <> '' AND ldap_config_id <> '' AND bootstrap_hash IS NULL)
);
ALTER TABLE gateway_agent_resource_drafts RENAME COLUMN review_oidc_client_id TO review_ldap_config_id;
ALTER TABLE gateway_agent_resource_drafts RENAME COLUMN review_oidc_groups TO review_ldap_groups;
ALTER TABLE gateway_release_reviews RENAME COLUMN oidc_client_id TO ldap_config_id;
ALTER TABLE gateway_release_reviews RENAME COLUMN oidc_groups TO ldap_groups;
