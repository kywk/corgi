-- Run with the Gateway database and search path. Expect zero rows.
SELECT name AS missing_relation
FROM (VALUES
  ('gateway_subprojects'), ('gateway_subproject_epochs'),
  ('gateway_subproject_transfers'), ('gateway_subproject_access'),
  ('gateway_subproject_idempotency'), ('gateway_subproject_mappings'),
  ('gateway_inherited_requirements'), ('gateway_subproject_bindings'),
  ('gateway_task_budgets'), ('gateway_task_budget_subjects'),
  ('gateway_task_fee_exposure')
) AS required(name)
WHERE to_regclass(name) IS NULL;
