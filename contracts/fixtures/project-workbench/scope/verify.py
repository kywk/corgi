"""Replay the PW01 scope fixture without starting Gateway or a database."""

from collections import defaultdict
from copy import deepcopy
from datetime import datetime, timezone
import json
from pathlib import Path
import unittest


HERE = Path(__file__).resolve().parent


def unique_index(rows, identity):
    indexed = {identity(row): row for row in rows}
    if len(indexed) != len(rows):
        raise ValueError("duplicate source identity")
    return indexed


def instant(value):
    return datetime.strptime(value, "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc)


def key_is_active(key, as_of):
    return not key.get("revoked_at") and (not key.get("expires_at") or instant(key["expires_at"]) > as_of)


def legacy_key_scopes(key):
    return {(key["project_id"], workspace) for workspace in key["workspace_ids"]}


def sum_known(values):
    known = [int(value) for value in values if value is not None]
    return sum(known) if known else None


class ScopeReplay(unittest.TestCase):
    def setUp(self):
        self.fixture = json.loads((HERE / "scope.json").read_text(encoding="utf-8"))
        self.as_of = instant(self.fixture["as_of"])
        mapping_rows = unique_index(self.fixture["mappings"], lambda row: tuple(row["legacy_scope"]))
        self.mappings = {legacy: tuple(row["scope"]) for legacy, row in mapping_rows.items()}
        self.legacy_keys = unique_index(self.fixture["legacy_keys"], lambda key: key["id"])
        self.planned_keys = unique_index(self.fixture["planned_keys"], lambda key: key["id"])
        self.tasks = unique_index(self.fixture["tasks"], lambda task: task["task_id"])

    def test_scope_and_keys(self):
        self.assertEqual(len(self.mappings), len(set(self.mappings.values())))
        self.assertEqual(len(self.mappings), len({scope[1] for scope in self.mappings.values()}))
        self.assertNotEqual(self.mappings[("pw01-alpha", "qa")][0], self.mappings[("pw01-beta", "qa")][0])
        unresolved = tuple(self.fixture["unresolved_scope"])
        self.assertEqual({"key-alpha-unclaimed"}, {
            key["id"] for key in self.legacy_keys.values() if unresolved in legacy_key_scopes(key)
        })

        actual_grants = defaultdict(list)
        for key in self.planned_keys.values():
            actual_grants[key["source_key_id"]].append(tuple(key["scope"]))
        for key_id, key in self.legacy_keys.items():
            old_grants = legacy_key_scopes(key)
            self.assertTrue(old_grants <= self.mappings.keys() | {unresolved})
            expected_grants = []
            if key_is_active(key, self.as_of) and old_grants <= self.mappings.keys():
                expected_grants = sorted(self.mappings[scope] for scope in old_grants)
            self.assertEqual(sorted(actual_grants.pop(key_id, [])), expected_grants, key_id)
        self.assertFalse(actual_grants, "replacement Key without a legacy source")
        self.assertEqual(len(self.planned_keys), 4)

        for case in self.fixture["legacy_task_reads"]:
            task = self.tasks[case["task_id"]]
            key = self.legacy_keys[case["key_id"]]
            status = 401
            if key_is_active(key, self.as_of):
                owns_task = task["user_id"] == case["user_id"]
                scope_allowed = tuple(task["legacy_scope"]) in legacy_key_scopes(key)
                status = 200 if owns_task and scope_allowed else 404
            self.assertEqual(status, case["expect"], case)

        for case in self.fixture["proposed_task_reads"]:
            task = self.tasks[case["task_id"]]
            granted_scope = tuple(self.planned_keys[case["key_id"]]["scope"])
            task_scope = self.mappings.get(tuple(task["legacy_scope"]))
            status = 200 if granted_scope == task_scope and task["user_id"] == case["user_id"] else 404
            self.assertEqual(status, case["expect"], case)

    def test_history_projection_replays(self):
        fixture = self.fixture
        legacy_baseline = deepcopy(fixture)
        attempts = unique_index([task for task in self.tasks.values() if "attempt" in task],
                                lambda task: task["attempt"]["attempt_id"])
        for task in self.tasks.values():
            self.assertIn(tuple(task["legacy_scope"]), legacy_key_scopes(self.legacy_keys[task["key_id"]]))
        for fee in fixture["task_fees"]:
            task = self.tasks[fee["task_id"]]
            self.assertEqual(task["status"], "succeeded")
            pricing = task["snapshot"]["pricing"]
            self.assertEqual((pricing["currency"], pricing["amount_minor"]), (fee["currency"], fee["amount_minor"]))
        for event in fixture["audit"]:
            if "credential_id" in event:
                self.assertEqual(self.legacy_keys[event["credential_id"]]["project_id"], event["legacy_scope"][0])
            if "task_id" in event:
                task = self.tasks[event["task_id"]]
                self.assertEqual(event["legacy_scope"], task["legacy_scope"])
                self.assertEqual(event["policy_version"], task["snapshot"]["policy_version"])
            if "attempt_id" in event:
                self.assertEqual(attempts[event["attempt_id"]]["task_id"], event["task_id"])
                self.assertIn((event["attempt_id"], event["request_id"]), {
                    (row["attempt_id"], row["request_id"]) for row in fixture["model_receipts"]
                })

        records = {
            "assignments": [(row["legacy_scope"], row["agent_id"], row) for row in fixture["assignments"]],
            "tasks": [(row["legacy_scope"], row["task_id"], row) for row in fixture["tasks"]],
            "task_fees": [(self.tasks[row["task_id"]]["legacy_scope"], row["task_id"], row)
                          for row in fixture["task_fees"]],
            "model_receipts": [(attempts[row["attempt_id"]]["legacy_scope"],
                                (row["attempt_id"], row["request_id"], row.get("route_attempt")), row)
                               for row in fixture["model_receipts"]],
            "audit_events": [(row["legacy_scope"], row["id"], row) for row in fixture["audit"]],
        }
        projection = {}
        for row_type, rows in records.items():
            self.assertEqual(len(rows), len({(tuple(scope), row_id) for scope, row_id, _ in rows}), row_type)

        def replay():
            for row_type, rows in records.items():
                for legacy_scope, row_id, row in rows:
                    scope = self.mappings.get(tuple(legacy_scope))
                    if scope is not None:
                        projection[row_type, scope, row_id] = deepcopy(row)

        replay()
        before_retry = deepcopy(projection)
        replay()
        self.assertEqual(projection, before_retry)
        self.assertEqual(fixture, legacy_baseline)
        self.assertEqual({row_id for row_type, _, row_id in projection if row_type == "audit_events"}, {101, 102, 103})
        self.assertNotIn("task-unclaimed", {row_id for row_type, _, row_id in projection if row_type == "tasks"})

        for scope in self.mappings.values():
            projected = defaultdict(list)
            for (row_type, project_scope, _), row in projection.items():
                if project_scope == scope:
                    projected[row_type].append(row)
            summary = {row_type: len(projected[row_type]) for row_type in records}
            summary["attempts"] = sum("attempt" in task for task in projected["tasks"])
            summary["key_grants"] = sum(tuple(key["scope"]) == scope for key in self.planned_keys.values())
            summary["targets"] = sorted(row["agent_id"] for row in projected["assignments"] if row["discoverable"])
            money_rows = defaultdict(list)
            for row in projected["model_receipts"] + projected["task_fees"]:
                money_rows[row["currency"] or "unknown"].append(row)
            summary["money"] = {
                currency: {
                    "held_micros": sum_known(row.get("held_micros") for row in rows),
                    "estimated_cost_micros": sum_known(row.get("estimated_cost_micros") for row in rows),
                    "task_fee_minor": sum_known(row.get("amount_minor") for row in rows),
                }
                for currency, rows in money_rows.items()
            }
            self.assertEqual(summary, fixture["expected_projects"][scope[1]], scope)

        in_flight = projection["tasks", self.mappings[("pw01-alpha", "qa")], "task-alpha-running"]
        self.assertEqual(in_flight, self.tasks["task-alpha-running"])
        self.assertGreater(instant(in_flight["attempt"]["expires_at"]), self.as_of)
        self.assertEqual(in_flight["status"], "running")
        active = projection["assignments", self.mappings[("pw01-alpha", "qa")], "agent-summary"]
        for field in ("agent_revision", "assignment_revision"):
            self.assertLess(in_flight["snapshot"][field], active[field])
        self.assertNotEqual(in_flight["snapshot"]["skill_version_id"], active["skill_version_id"])
        self.assertIsNone(projection["tasks", self.mappings[("pw01-alpha", "review")], "task-alpha-historical"]["snapshot"])

    def test_submission_contract_and_version_conflict_examples(self):
        legacy = self.fixture["legacy_submit"]
        body = legacy["body"]
        key = self.legacy_keys[legacy["key_id"]]
        legacy_scope = (key["project_id"], body["workspace_id"])
        dispatches = unique_index(self.fixture["tasks"], lambda task: (task["legacy_scope"][0], task["idempotency_key"]))
        existing = dispatches[legacy_scope[0], body["idempotency_key"]]
        self.assertNotEqual(existing["key_id"], key["id"], "replay uses a second authorized Key")
        self.assertNotEqual(dispatches["pw01-beta", body["idempotency_key"]]["task_id"], existing["task_id"])
        conflict = self.fixture["legacy_submit_conflict"]
        for request in (legacy, legacy, conflict):
            request_key = self.legacy_keys[request["key_id"]]
            payload = request["body"]
            scope = (request_key["project_id"], payload["workspace_id"])
            self.assertTrue(key_is_active(request_key, self.as_of))
            self.assertIn(scope, legacy_key_scopes(request_key))
            original = dispatches[scope[0], payload["idempotency_key"]]
            submitted = (tuple(original["legacy_scope"]), original["user_id"],
                         original["snapshot"]["agent_id"], original["input"])
            retry = (scope, request["user_id"], payload["agent_id"], payload["input"])
            result = {"status": 409, "code": "idempotency_conflict"}
            if retry == submitted:
                result = {"status": 202, "task_id": original["task_id"]}
            self.assertEqual(result, request["expect"])

        direct = self.fixture["proposed_submits"]["direct"]
        direct_scope = tuple(self.planned_keys[direct["key_id"]]["scope"])
        self.assertEqual(direct_scope, self.mappings[legacy_scope])
        self.assertEqual(direct["body"], {"target": {"type": "agent", "id": body["agent_id"]},
                                          "input": body["input"], "idempotency_key": body["idempotency_key"]})
        self.assertEqual((direct["user_id"], direct["expect_task_id"]), (legacy["user_id"], existing["task_id"]))
        group = self.fixture["proposed_submits"]["group"]
        self.assertEqual(group["body"]["target"]["type"], "group")
        self.assertEqual(group["key_id"], direct["key_id"])
        self.assertNotEqual(group["body"]["idempotency_key"], body["idempotency_key"])

        openapi = json.loads((HERE.parents[2] / "openapi-v1.json").read_text(encoding="utf-8"))
        create = openapi["components"]["schemas"]["CreateTaskRequest"]
        self.assertFalse(create["additionalProperties"])
        self.assertEqual(set(body), set(create["required"]))
        create_status = openapi["paths"]["/v1/tasks"]["post"]["responses"]
        self.assertTrue({str(case["expect"]["status"]) for case in (legacy, conflict)} <= create_status.keys())
        cases = self.fixture["legacy_task_reads"]
        statuses = openapi["paths"]["/v1/tasks/{id}"]["get"]["responses"]
        self.assertTrue({str(case["expect"]) for case in cases} <= statuses.keys())
        conflict = self.fixture["policy_version_conflict"]
        self.assertLess(conflict["body"]["expected_version"], conflict["current_version"])
        response = openapi["paths"]["/v1/admin/projects/{project_id}/policy"]["put"]["responses"][str(conflict["expect"]["status"])]
        schema = openapi["components"]["responses"][response["$ref"].rsplit("/", 1)[1]]["content"]["application/json"]["schema"]
        code = schema["allOf"][1]["properties"]["error"]["properties"]["code"]["const"]
        self.assertEqual(code, conflict["expect"]["code"])


if __name__ == "__main__":
    unittest.main()
