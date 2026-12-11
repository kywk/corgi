ALTER TABLE gateway_agent_resource_policy_versions
    ADD COLUMN platform_cases jsonb,
    ADD CONSTRAINT gateway_agent_resource_policy_versions_platform_cases_check
        CHECK (jsonb_typeof(platform_cases) = 'array' AND jsonb_array_length(platform_cases) BETWEEN 1 AND 10);
