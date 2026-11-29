CREATE INDEX gateway_tasks_admin_order ON gateway_tasks(created_at DESC, id ASC);
CREATE INDEX gateway_tasks_admin_project_order ON gateway_tasks(project_id, created_at DESC, id ASC);

-- The project pagination index also supports lookups by project and creation time.
DROP INDEX gateway_tasks_project;
