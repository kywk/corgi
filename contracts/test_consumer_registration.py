"""CR00 offline OpenAPI contract checks. See consumer-registration/interfaces.md."""
import hashlib
import json
import re
import unittest
from pathlib import Path

from jsonschema import Draft202012Validator, FormatChecker
from openapi_spec_validator import validate

ROOT = Path(__file__).resolve().parent
DOCS = ROOT.parent / "docs/requirements/consumer-registration"
DOC = (DOCS / "interfaces.md").read_text()
API = json.loads((ROOT / "openapi-consumer-registration.json").read_text())
EXAMPLES = list(map(json.loads, re.findall(r"```json\n(.*?)\n```", DOC, re.S)))
SCHEMAS = API["components"]["schemas"]
P = "/v1/projects/{projectId}/"
ADMIN = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}/"
EXPORT = json.loads((DOCS / "fixtures/export.json").read_text())
PIN = dict(bindingId="bind_review", bindingRevision=7)
HASH = "sha256:" + "0" * 64


def validator(name):
    return Draft202012Validator({"components": API["components"],
                                 "$ref": "#/components/schemas/" + name},
                                format_checker=FormatChecker())


def digest(value):
    data = json.dumps(value, sort_keys=True, ensure_ascii=False, separators=(",", ":"))
    return "sha256:" + hashlib.sha256(data.encode()).hexdigest()


class RegistrationTest(unittest.TestCase):
    def reject(self, name, *values):
        for value in values:
            self.assertFalse(validator(name).is_valid(value), (name, str(value)[:120]))

    def test_active_gateway_contract(self):
        """Compare operations and every referenced schema, including nested resources."""
        gateway = json.loads((ROOT / "openapi-v1.json").read_text())
        names = {"Handshake": "HandshakeRequest", "HandshakeResult": "HandshakeResponse",
                 "ProjectResult": "HandshakeProject"}
        checked = set()

        def project(value):
            if isinstance(value, list):
                return [project(v) for v in value]
            if not isinstance(value, dict):
                return value
            if "$ref" not in value:
                return {k: project(v) for k, v in value.items()}
            _, _, section, name = value["$ref"].split("/")
            schema = API["components"][section][name]
            if section != "schemas":
                return project(schema)
            dest = names.get(name, "Registration" + name)
            if name not in checked:
                checked.add(name)
                self.assertEqual(gateway["components"]["schemas"][dest], project(schema), dest)
            return {"$ref": "#/components/schemas/" + dest}

        for route, operations in API["paths"].items():
            # CR40 owns the heartbeat and instance projections.
            if route in {P + "availability", P + "availability/query", ADMIN + "access-clients/{accessClient}/instances"}:
                continue
            path = route.replace("{projectId}", "{project}")
            for verb, source in operations.items():
                op = project(source)
                for param in op.get("parameters", []):
                    if param["name"] == "projectId":
                        param["name"] = "project"
                for response in op["responses"].values():
                    response.setdefault("headers", {})["Cache-Control"] = {"$ref": "#/components/headers/CacheControl"}
                if route.startswith(ADMIN):
                    op["x-corgi-action"] = source["x-permission"]
                self.assertEqual(gateway["paths"][path][verb], op, path)

    def test_openapi_matrix(self):
        validate(API)
        rows = re.findall(r"^\| (GET|POST) (\S+) \| ([^|]+) \|", DOC.split("## 既有入口")[0], re.M)
        self.assertEqual(len(rows), 19)
        expected = {(path.replace("P/", P).replace("A/", ADMIN), method.lower()):
                    permission.replace(" / ", " | ") for method, path, permission in rows}
        actual = {}
        for path, methods in API["paths"].items():
            for method, op in methods.items():
                actual[path, method] = op["x-permission"]
                auth = "AdminSessionCookie" if path.startswith(ADMIN) else "WorkspaceBearer"
                self.assertEqual(op["security"], [{auth: []}])
                self.assertTrue({"400", "401", "403", "404", "409", "429"} <= op["responses"].keys())
                self.assertEqual("requestBody" in op, method == "post")
        self.assertEqual(expected, actual)

    def test_manifest_drift(self):
        schema = json.loads((ROOT / "consumer-manifest.schema.json").read_text().replace(
            "#/$defs/", "#/components/schemas/"))
        for name, definition in schema["$defs"].items():
            self.assertEqual(definition, SCHEMAS[name], name)
        validator("ExportResult").validate(EXPORT)
        self.reject("ExportResult", EXPORT | dict(project="accounting"),
                    EXPORT | dict(agents=[{"name": "reader"}]),
                    EXPORT | dict(namespace="erp", skills=[dict(name="read", file="a")]))

    def test_handshake(self):
        request, response = EXAMPLES[:2]
        validator("Handshake").validate(request)
        validator("HandshakeResult").validate(response)
        project = request["projects"][0]
        for value in ("accounting", project | dict(agents=[]), project | dict(source="hybrid"),
                      project | dict(source="unknown"), project | dict(manifestVersion=1)):
            self.reject("Handshake", request | dict(projects=[value]))
        agent = dict(name="reader", required=True)
        demand = agent | dict(requirementHash=digest(agent))
        index = dict(project="accounting", manifestVersion="1.0", resources=[], agents=[agent])
        declared = project | dict(source="manifest", agents=[demand], resources=[],
                                  manifestHash=digest(index))
        validator("Handshake").validate(request | dict(projects=[declared]))
        self.reject("Handshake", request | dict(projects=[declared | dict(agents=[agent])]))

    def test_supplement(self):
        body = {"content": "檢查必填欄位。"}
        resource = dict(kind="skill", name="erp.check", contentHash=digest(body))
        index = dict(project="accounting", manifestVersion="1.0", resources=[resource], agents=[])
        request = index | dict(manifestHash=digest(index))
        validator("Register").validate(request)
        self.assertEqual(EXAMPLES[2], request | dict(resources=[resource | body]))
        validator("Register").validate(EXAMPLES[2])
        validator("Registration").validate(EXAMPLES[3])
        self.reject("Registration", EXAMPLES[3] | dict(reviewer="admin"))
        for bad in (dict(file="a"), dict(contentHash=HASH.upper()), dict(contentHash="sha256:ab"),
                    dict(kind="script"), dict(name="check"), dict(requiredTools=["a"])):
            self.reject("Register", request | dict(resources=[resource | bad]))
        self.reject("Register", request | dict(resources=[]), request | dict(resources=[
            resource | dict(name=f"erp.a{i}", kind="harness") for i in range(51)]))

    def test_poll(self):
        get = API["paths"][P + "availability"]["get"]
        post = API["paths"][P + "availability/query"]["post"]
        self.assertNotIn("content", get["responses"]["304"])
        self.assertNotIn("304", post["responses"])
        for status in ("200", "304"):
            self.assertEqual(set(get["responses"][status]["headers"]), {"ETag", "Date", "Cache-Control"})
        for op in (get, post):
            params = [p.get("name") or p["$ref"].split("/")[-1] for p in op["parameters"]]
            self.assertEqual("If-None-Match" in params, op is get)
            self.assertEqual({k for k in params if k.startswith("Corgi-")}, {
                "Corgi-Instance-Id", "Corgi-App-Name", "Corgi-App-Version", "Corgi-Sdk-Language",
                "Corgi-Sdk-Version", "Corgi-Manifest-Hash"})
        agents = [dict(name=f"agent-{i}", requirementHash=HASH) for i in range(100)]
        validator("Query").validate(dict(manifestHash=HASH, agents=agents))
        for invalid in ([], agents + [dict(name="extra", requirementHash=HASH)],
                        [dict(name="probe")], [agents[0] | dict(bindingId="bind_a")]):
            self.reject("Query", dict(manifestHash=HASH, agents=invalid))

    def test_status_and_execution(self):
        at = "2026-12-16T02:00:00Z"
        status = dict(name="reader", enabled=True, ready=True, online="online", available=True,
                      observedAt=at, onlineValidUntil="2026-12-16T02:00:30Z",
                      statusValidUntil="2026-12-16T02:01:30Z", **PIN)
        validator("AgentStatus").validate(status)
        error = dict(code="unassigned", message="尚未配給", retryable=False,
                     actionRequired="admin", traceId="trace-a")
        denied = dict(name="unknown", enabled=False, ready=False, online="unknown",
                      available=False, observedAt=at, onlineValidUntil=at, statusValidUntil=at)
        validator("AgentStatus").validate(denied | dict(error=error))
        self.reject("AgentStatus", denied, status | dict(members=[]), status | dict(enabled=False),
                    status | dict(online="offline"), status | dict(node="private"))
        message = dict(name="reader", messageId="m-1", input="查詢")
        validator("Message").validate(message | PIN)
        self.reject("Message", message, message | dict(bindingId="bind_a"),
                    message | PIN | dict(taskId="other"), message | PIN | dict(bindingRevision=0))

    def test_review(self):
        decision = dict(itemId="item_a", expectedRevision=2, reason="已確認", action="approve")
        validator("Decision").validate(decision | dict(evidenceId="ev_a"))
        self.reject("Decision", decision, decision | dict(action="assign_namespace"),
                    decision | dict(action="force"), decision | dict(action="reject", expectedRevision=0))
        action = dict(operationId="op1", expectedRevision=1, reason="停止", action="revoke")
        validator("Action").validate(action)
        self.reject("Action", action | dict(action="enable"), action | dict(action="restore"))


if __name__ == "__main__":
    unittest.main()
