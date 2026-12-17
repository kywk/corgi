"""Check the published budget examples and the two consumer API descriptions."""
import json
from pathlib import Path
import re
import unittest

from jsonschema import Draft202012Validator, FormatChecker

ROOT = Path(__file__).parent
API = json.loads((ROOT / "openapi-v1.json").read_text())
REGISTRATION = json.loads((ROOT / "openapi-consumer-registration.json").read_text())
ROUTE = API["paths"]["/v1/admin/workspaces/{workspace_id}/task-budgets"]


class TaskBudgetContract(unittest.TestCase):
    def test_http_examples(self):
        section = (ROOT / "http-v1.md").read_text().split("### 任務成功費預算與彙總\n", 1)[1]
        examples = re.findall(r"```json\n(.*?)\n```", section.split("\n### ", 1)[0], re.S)
        self.assertEqual(len(examples), 2)
        request = ROUTE["put"]["requestBody"]
        response = ROUTE["get"]["responses"]["200"]
        self.assertEqual(response["content"], ROUTE["put"]["responses"]["200"]["content"])
        for body, example in zip((request, response), examples):
            schema = body["content"]["application/json"]["schema"]
            validator = Draft202012Validator(
                {"components": API["components"], **schema}, format_checker=FormatChecker()
            )
            data = json.loads(example)
            validator.validate(data)
            self.assertFalse(validator.is_valid({**data, "limit_minor": 10000}))
            self.assertFalse(validator.is_valid({**data, "subject_id": "p+1"}))

    def test_subject_and_query(self):
        query = {p["name"]: p for p in ROUTE["get"]["parameters"] if "name" in p}
        self.assertEqual({k for k, v in query.items() if v.get("required")},
                         {"scope", "subject_id", "period", "currency"})
        self.assertIn("at", query)
        for name in ("TaskBudgetChange", "TaskBudgetReport"):
            fields = API["components"]["schemas"][name]["properties"]
            for key in ("scope", "period", "subject_id", "currency"):
                self.assertEqual(query[key]["schema"], fields[key])

    def test_native_denials(self):
        for api, project in ((API, "{project}"), (REGISTRATION, "{projectId}")):
            for action in ("send", "stream"):
                op = api["paths"][f"/v1/projects/{project}/messages:{action}"]["post"]
                for status, code in (("403", "task_price_unavailable"), ("409", "task_budget_exhausted")):
                    self.assertIn(status, op["responses"])
                    self.assertIn(f"{status} {code}", op["description"])
