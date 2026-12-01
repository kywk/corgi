ALTER TABLE gateway_company_agents
    ADD COLUMN agent_resources jsonb CHECK (jsonb_typeof(agent_resources) = 'object');

ALTER TABLE gateway_workspace_agents
    ADD COLUMN agent_resources jsonb CHECK (jsonb_typeof(agent_resources) = 'object'),
    ADD COLUMN agent_resource_delegation jsonb CHECK (jsonb_typeof(agent_resource_delegation) = 'object'),
    ADD CHECK (allow_project_customization OR (agent_resources IS NULL AND (
        agent_resource_delegation IS NULL OR agent_resource_delegation =
        '{"harness_supplement":false,"select_approved_skills":false,"use_project_skills":false,"write_manual_skills":false}'::jsonb
    )));

CREATE INDEX gateway_company_agents_resources ON gateway_company_agents
    USING gin (agent_resources jsonb_path_ops) WHERE agent_resources IS NOT NULL AND deleted_at IS NULL;
CREATE INDEX gateway_workspace_agents_resources ON gateway_workspace_agents
    USING gin (agent_resources jsonb_path_ops) WHERE agent_resources IS NOT NULL;

CREATE OR REPLACE FUNCTION gateway_release_agent_settings(a gateway_company_agents) RETURNS jsonb
    LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN a.deleted_at IS NULL THEN jsonb_build_object(
        'name', a.name, 'enabled', a.enabled, 'capability', a.capability, 'model_id', a.model_id,
        'model_route', a.model_route, 'model_requests', a.model_requests, 'tools', a.tools,
        'harness', a.harness, 'skills', a.skills, 'pricing', jsonb_build_object(
            'kind', a.pricing_kind, 'amount_minor', a.price_amount_minor, 'currency', a.price_currency))
        || CASE WHEN a.agent_resources IS NULL THEN '{}'::jsonb
            ELSE jsonb_build_object('agent_resources', a.agent_resources) END
    END
$$;

CREATE OR REPLACE FUNCTION gateway_release_assignment_settings(s gateway_workspace_agents) RETURNS jsonb
    LANGUAGE sql STABLE AS $$
    SELECT jsonb_build_object('allow_project_customization', s.allow_project_customization,
        'customization', jsonb_build_object('domain_instructions', s.domain_instructions, 'skills', s.skills)
        || CASE WHEN s.agent_resources IS NULL THEN '{}'::jsonb
            ELSE jsonb_build_object('agent_resources', s.agent_resources) END)
        || CASE WHEN s.agent_resource_delegation IS NULL THEN '{}'::jsonb
            ELSE jsonb_build_object('agent_resource_delegation', s.agent_resource_delegation) END
$$;
