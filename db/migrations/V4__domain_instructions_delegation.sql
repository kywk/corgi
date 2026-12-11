ALTER TABLE gateway_project_agents
    DROP CONSTRAINT gateway_project_agents_check1,
    ADD CONSTRAINT gateway_project_agents_check1 CHECK (
        allow_project_customization OR (
            agent_resources IS NULL AND (
                agent_resource_delegation IS NULL OR
                agent_resource_delegation <@ '{
                    "harness_supplement": false,
                    "select_approved_skills": false,
                    "use_project_skills": false,
                    "write_domain_instructions": false,
                    "write_manual_skills": false
                }'::jsonb
            )
        )
    ),
    ADD CONSTRAINT gateway_project_agents_domain_instructions_delegation_check CHECK (
        domain_instructions = '' OR COALESCE(agent_resource_delegation->'write_domain_instructions' = 'true'::jsonb, false)
    );
