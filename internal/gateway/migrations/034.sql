ALTER TABLE gateway_workbench_providers
    ADD COLUMN max_workers bigint,
    ADD COLUMN busy_workers bigint;
