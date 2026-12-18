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


WIRE = json.loads((ROOT.parent / "integration/testdata/subproject/cases.json").read_text())["wire"]
SP = "/v1/projects/{project}/subprojects"
RATE = "/v1/admin/workspaces/{workspace_id}/access-clients/{id}/subproject-policy"
BINDINGS = "/v1/admin/workspaces/{workspace_id}/subproject-bindings/"
TRANSFERS = "/v1/admin/workspaces/{workspace_id}/transfers"
TASK = P + "requirements/{name}/tasks/{taskId}"
SUBPROJECT_OPS = {
    (TASK, "get"): "read",
    (TASK + ":cancel", "post"): "cancel",
    (TASK + "/tool-results", "post"): "resume",
    (TASK + "/receipt:verify", "post"): "read",
    (TASK + "/resources", "get"): "read",
    (TRANSFERS, "get"): "project.write",
    (ADMIN + "transfers", "get"): "project.write",
    (ADMIN + "transfers", "post"): "project.write",
    **{(TRANSFERS + "/{transferId}/" + action, "post"): "project.write"
       for action in ("accept", "reject", "cancel")},
    (BINDINGS + "preview", "post"): "binding.manage",
    (BINDINGS + "apply", "post"): "binding.manage",
    (SP, "post"): "discover + createSubproject",
    (SP, "get"): "discover",
    (SP + "/{childId}", "get"): "discover",
    (SP + "/status-query", "post"): "discover",
    (SP + "/{childId}", "patch"): "discover + rename",
    (SP + "/{childId}/archive", "post"): "discover + archive",
    (ADMIN + "subproject", "patch"): "project.write",
    (ADMIN + "subproject/archive", "post"): "project.write",
    (ADMIN + "subproject-access", "get"): "settings.read",
    (ADMIN + "subproject-access", "post"): "project.write",
    (ADMIN + "subproject-access/{grantId}", "patch"): "project.write",
    (ADMIN + "subproject-access/impact", "get"): "settings.read",
    (ADMIN + "subprojects", "get"): "settings.read",
    (ADMIN + "subproject-policy", "patch"): "project.write",
    (RATE, "patch"): "project.write",
}


class RegistrationTest(unittest.TestCase):
    def reject(self, name, *values):
        for value in values:
            self.assertFalse(validator(name).is_valid(value), (name, str(value)[:120]))

    def test_active_gateway_contract(self):
        """Compare operations and every referenced schema, including nested resources."""
        gateway = json.loads((ROOT / "openapi-v1.json").read_text())
        names = {"Handshake": "HandshakeRequest", "HandshakeResult": "HandshakeResponse",
                 "ProjectResult": "HandshakeProject", "Label": "Label", "Identifier": "Identifier",
                 **{k: k for k in SCHEMAS if "Subproject" in k or k == "ExternalProjectId"}}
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
            path = route.replace("{projectId}", "{project}")
            for verb, source in operations.items():
                op = project(source)
                for param in op.get("parameters", []):
                    if param["name"] == "projectId":
                        param["name"] = "project"
                for response in op["responses"].values():
                    response.setdefault("headers", {})["Cache-Control"] = {"$ref": "#/components/headers/CacheControl"}
                if route.startswith("/v1/admin/"):
                    op["x-corgi-action"] = source["x-permission"]
                self.assertEqual(gateway["paths"][path][verb], op, path)

    def test_openapi_matrix(self):
        validate(API)
        rows = re.findall(r"^\| (GET|POST) (\S+) \| ([^|]+) \|", DOC.split("## 既有入口")[0], re.M)
        self.assertEqual(len(rows), 19)
        expected = {(path.replace("P/", P).replace("A/", ADMIN), method.lower()):
                    permission.replace(" / ", " | ") for method, path, permission in rows}
        expected.update(SUBPROJECT_OPS)
        actual = {}
        for path, methods in API["paths"].items():
            for method, op in methods.items():
                actual[path, method] = op["x-permission"]
                auth = "AdminSessionCookie" if path.startswith("/v1/admin/") else "WorkspaceBearer"
                self.assertEqual(op["security"], [{auth: []}])
                required = {"400", "401", "403", "404"}
                if (path, method) not in SUBPROJECT_OPS or method != "get":
                    required.add("409")
                if (path, method) not in SUBPROJECT_OPS or path.startswith(SP):
                    required.add("429")
                self.assertTrue(required <= op["responses"].keys())
                self.assertEqual("requestBody" in op, method in ("post", "patch"))
        self.assertEqual(expected, actual)

    def test_requirement_task_routes(self):
        for suffix, method, body, result in [
            ("", "get", None, "Task"),
            (":cancel", "post", {}, "Task"),
            ("/tool-results", "post", "ToolResult", "Task"),
            ("/receipt:verify", "post", "ExecutionReceipt", "ReceiptVerification"),
            ("/resources", "get", None, "TaskResources"),
        ]:
            op = API["paths"][TASK + suffix][method]
            self.assertEqual([p["name"] for p in op["parameters"]], ["projectId", "name", "taskId"])
            if body is not None:
                self.assertTrue(op["requestBody"]["required"])
                schema = op["requestBody"]["content"]["application/json"]["schema"]
                if body:
                    self.assertEqual(schema, {"$ref": "#/components/schemas/" + body})
                else:
                    check = Draft202012Validator(schema)
                    check.validate({})
                    self.assertFalse(check.is_valid({"alias": "other"}))
            responses = op["responses"]
            self.assertEqual(responses["200"]["content"]["application/json"]["schema"],
                             {"$ref": "#/components/schemas/" + result})
            errors = {"403": ["project_inaccessible", "task_action_denied"], "404": ["task_not_found"],
                      "409": ["task_project_transferred", "task_binding_changed"]}
            if body == "ToolResult":
                errors["403"].append("tool_not_allowed")
                errors["409"].append("tool_result_conflict")
            if body == "ExecutionReceipt":
                errors["403"].append("receipt_invalid")
                errors["410"] = ["receipt_expired"]
            if result == "TaskResources":
                errors["409"].extend(["resource_load_unverified", "resource_digest_mismatch"])
            for status, codes in errors.items():
                self.assertEqual(set(responses[status]["description"].split("、")), set(codes))
                self.assertEqual(responses[status]["content"]["application/json"]["schema"],
                                 {"$ref": "#/components/schemas/Failure"})

    def test_consumer_tools(self):
        tool = dict(name="lookup", execution="consumer")
        message = dict(**PIN, name="review", messageId="m1", input="query", consumerTools=[tool])
        validator("Message").validate(message)
        self.reject("Message", message | {"consumerTools": [tool | {"execution": "gateway"}]})
        call = dict(toolCallId="c1", name="lookup", arguments={"id": 42})
        task = dict(taskId="t1", contextId="ctx", status="input_required", toolCall=call)
        validator("Task").validate(task)
        self.reject("Task", task | {"status": "completed"}, task | {"toolCall": {"name": "lookup"}})
        result = dict(toolCallId="c1", messageId="m2", status="completed", output={"found": True})
        validator("ToolResult").validate(result)
        validator("ToolResult").validate(result | {"status": "failed", "output": "unavailable"})
        self.reject("ToolResult", result | {"status": "working"}, result | {"attemptId": "a1"})

    def test_sp7_sdk_evidence(self):
        wire = json.loads((ROOT.parent / "integration/testdata/subproject/sp7.json").read_text())["wire"]
        task, verify = wire["completed"]["response"], wire["verify"]
        validator("Task").validate(task)
        validator("ExecutionReceipt").validate(verify["body"])
        validator("ReceiptVerification").validate(verify["response"])
        self.assertEqual(task["executionReceipt"], verify["body"])
        answer = json.dumps(task["output"], separators=(",", ":")).encode()
        self.assertEqual(hashlib.sha256(answer).hexdigest(), verify["body"]["resultDigest"])

    def test_task_evidence(self):
        receipt = dict(receiptId="r1", taskId="t1", nodeId="n1", attemptId="a1", leaseVersion=2,
                       resultDigest="a" * 64, issuedAt="2026-12-18T00:00:00Z", expiresAt="2026-12-18T01:00:00Z")
        task = dict(taskId="t1", contextId="ctx", status="completed")
        validator("Task").validate(task)
        validator("Task").validate(task | {"executionReceipt": receipt})
        self.reject("ExecutionReceipt", {"executionReceipt": receipt}, receipt | {"issuedAt": "today"},
                    receipt | {"leaseVersion": "2"}, receipt | {"resultDigest": "A" * 64})
        validator("ReceiptVerification").validate({"valid": True})
        self.reject("ReceiptVerification", {"valid": False})
        file = dict(path="references/readme.md", sha256="b" * 64)
        skill = dict(name="review", version="v1", manifestSha256="c" * 64, files=[file], loaded=True)
        validator("TaskResources").validate({"skills": [skill]})
        for change in [{"loaded": False}, {"content": "text"}, {"manifestSha256": HASH},
                       {"files": [file | {"path": "../private"}]}, {"files": [file | {"sha256": "abc"}]}]:
            self.reject("TaskResources", {"skills": [skill | change]})

    def test_subproject_execution(self):
        wire = json.loads((ROOT.parent / "integration/testdata/subproject/sp2.json").read_text())["wire"]
        for name in ("mixedSelector", "agent_not_configured", "target_disabled", "project_suspended"):
            wire[name] = WIRE[name]
        for name, case in wire.items():
            with self.subTest(name=name):
                path = re.sub(r"^/v1/projects/[^/]+/", P, case["path"])
                if "/subprojects/" in path:
                    path = SP + "/{childId}"
                op = API["paths"][path.replace("/demo/", "/{workspace_id}/")][case["method"].lower()]
                if "requestBody" in op and name != "mixedSelector":
                    schema = op["requestBody"]["content"]["application/json"]["schema"]
                    validator(schema["$ref"].split("/")[-1]).validate(case["body"])
                response = op["responses"][str(case["http"])]
                if "$ref" in response:
                    response = API["components"]["responses"][response["$ref"].split("/")[-1]]
                schema = response["content"]["application/json"]["schema"]
                validator(schema["$ref"].split("/")[-1]).validate(case["response"])

        preview, apply = wire["preview"], wire["apply"]
        self.assertEqual(apply["body"], preview["body"] | dict(previewHash=preview["response"]["previewHash"]))
        body = apply["body"]
        self.assertEqual(body["previewHash"], apply["response"]["previewHash"])
        mixed = wire["mixedVisibility"]["response"]
        self.assertEqual([p["index"] for p in mixed["projects"]], [0])
        denied, = mixed["errors"]
        self.assertEqual((denied["index"], denied["code"]), (1, "project_inaccessible"))
        validator("SubprojectBindingsPreviewRequest").validate(preview["body"] | dict(bindings=[]))
        self.reject("SubprojectBindingsApplyRequest", preview["body"], body | dict(bindings=[]),
                    body | dict(previewHash="stale"), body | dict(bindings=body["bindings"] * 101),
                    body | dict(bindings=[{k: v for k, v in body["bindings"][0].items() if k != "enabled"}]))
        self.reject("SubprojectBindingsApplyResult", preview["response"])
        detail = wire["partialDetail"]["response"]
        self.assertEqual((detail["status"], detail["available"], detail["total"]), ("PARTIALLY_AVAILABLE", 1, 2))
        self.assertEqual(wire["partialAvailability"]["response"]["agents"], detail["agents"])
        writer, = [a for a in detail["agents"] if a["available"]]
        pin, = [b for b in apply["response"]["bindings"] if b["enabled"]]
        self.reject("SubprojectBindingState", {k: v for k, v in pin.items() if k != "bindingRevision"})
        for key in ("name", "bindingId", "bindingRevision"):
            self.assertEqual(pin[key], writer[key])
            self.assertEqual(writer[key], wire["send"]["body"][key])
        self.assertEqual(wire["send"]["path"], f"/v1/projects/{detail['id']}/messages:send")

    def test_subproject_wire(self):
        def check(schema, value):
            return Draft202012Validator(dict(schema, components=API["components"]),
                                        format_checker=FormatChecker()).is_valid(value)

        hello = WIRE["childHello"]
        validator("Handshake").validate(hello["body"])
        validator("HandshakeResult").validate(hello["response"])
        self.reject("Handshake", WIRE["mixedSelector"]["body"])
        selector = hello["body"]["projects"][0]
        child = hello["response"]["projects"][0]
        parent_id = child["parentProjectId"]
        validator("ProjectRequest").validate(selector | dict(subproject=dict(parent=parent_id, externalProjectId="..")))
        manifest = dict(source="manifest", agents=[], resources=[], manifestHash=HASH)
        self.reject("ProjectRequest", dict(source="discover", manifestVersion="1.0"),
                    selector | manifest, selector | manifest | dict(ref="testing"), selector | dict(agents=[]),
                    selector | dict(subproject=dict(parent={"id": parent_id}, externalProjectId="x")),
                    selector | dict(subproject=dict(parent="testing", externalProjectId="/")),
                    selector | dict(subproject=selector["subproject"] | dict(workspace="other")))
        self.reject("ProjectResult", child | dict(parentProjectId="testing"),
                    child | dict(permissions=child["permissions"] | dict(createSubproject=True)))
        validator("HandshakeResult").validate(WIRE["parentHello"]["response"])
        parent = WIRE["parentHello"]["response"]["projects"][0]
        self.reject("ProjectResult", parent | dict(permissions=parent["permissions"] | dict(createSubproject=1)))

        ops = API["paths"][SP]
        header = next(p for p in ops["post"]["parameters"] if p["in"] == "header")
        self.assertEqual((header["name"], header["required"]), ("Idempotency-Key", True))
        retry = ops["post"]["responses"]["429"]["headers"]["Retry-After"]
        self.assertTrue(retry["required"])
        self.assertEqual(retry["schema"]["type"], "integer")
        filters = {p["name"]: p["schema"] for p in ops["get"]["parameters"] if p["in"] == "query"}
        self.assertEqual(set(filters), {"externalProjectId", "status", "limit", "cursor"})
        self.assertEqual(filters["limit"], dict(type="integer", minimum=1, maximum=100, default=50))
        self.assertTrue(check(filters["externalProjectId"], ".."))
        self.assertFalse(check(filters["externalProjectId"], "a/b"))
        detail = API["paths"][SP + "/{childId}"]["get"]
        child = next(p for p in detail["parameters"] if p["name"] == "childId")
        self.assertFalse(check(child["schema"], "testing"))

        for name, case in WIRE.items():
            path = case["path"].split("?")[0]
            if not re.fullmatch(r"/v1/projects/[^/]+/subprojects(?:/prj_[^/]+)?", path):
                continue
            if case["method"] not in ("GET", "POST"):
                continue
            with self.subTest(name=name):
                op = detail if "/subprojects/" in path else ops[case["method"].lower()]
                if case["method"] == "POST":
                    schema = op["requestBody"]["content"]["application/json"]["schema"]
                    valid = check(schema, case["body"]) and check(
                        header["schema"], case.get("headers", {}).get(header["name"]))
                    self.assertEqual(valid, case["http"] != 400)
                response = op["responses"][str(case["http"])]
                self.assertTrue(check(response["content"]["application/json"]["schema"], case["response"]))

    def check_subproject_wire(self, wire):
        for name, case in wire.items():
            with self.subTest(name=name):
                path, _, query = case["path"].partition("?")
                method = case["method"].lower()
                matches = []
                for route, verb in SUBPROJECT_OPS:
                    pattern = re.sub(r"\{(\w+)\}", r"(?P<\1>[^/]+)", route)
                    match = re.fullmatch(pattern, path)
                    if match and method == verb:
                        matches.append((API["paths"][route][verb], match.groupdict()))
                (op, params), = matches
                if query:
                    key, value = query.split("=")
                    params[key] = value
                params.update(case.get("headers", {}))
                for param in op["parameters"]:
                    if name == "missingKey" and param["in"] == "header":
                        self.assertNotIn(param["name"], params)
                        continue
                    self.assertTrue(param["required"])
                    Draft202012Validator({"components": API["components"], **param["schema"]},
                                         format_checker=FormatChecker()).validate(params.pop(param["name"]))
                self.assertFalse(params)
                if "requestBody" in op:
                    schema = op["requestBody"]["content"]["application/json"]["schema"]
                    request = validator(schema["$ref"].split("/")[-1])
                    if case["http"] == 400 and name != "missingKey":
                        self.assertFalse(request.is_valid(case["body"]))
                    else:
                        request.validate(case["body"])
                response = op["responses"][str(case["http"])]["content"]["application/json"]["schema"]
                validator(response["$ref"].split("/")[-1]).validate(case["response"])
                if case["http"] == 404:
                    self.assertEqual(case["response"], WIRE["missing"]["response"])

    def test_subproject_transfers(self):
        data = json.loads((ROOT.parent / "integration/testdata/subproject/sp4.json").read_text())
        wire = data["wire"]
        self.check_subproject_wire(wire)
        key = API["paths"][ADMIN + "transfers"]["post"]["parameters"][-1]
        self.assertEqual(key, API["paths"][SP]["post"]["parameters"][-1])
        self.assertTrue(key["required"])
        for value in ("", "  ", "a\x00b"):
            self.assertFalse(Draft202012Validator(key["schema"]).is_valid(value))
        for name, suffix in (("request", "Request"), ("accept", "Decision")):
            schema = "SubprojectTransfer" + suffix
            body = wire[name]["body"]
            validator(schema).validate(body | dict(reason="字" * 500))
            self.reject(schema, body | dict(reason="字" * 501), body | dict(reason="  "),
                        body | dict(epoch=0), body | dict(revision=1.5), body | dict(extra=True),
                        *({k: v for k, v in body.items() if k != field} for field in body))
        self.reject("SubprojectTransferRequest", wire["request"]["body"] | dict(acceptImmediately=1))
        preview = wire["preview"]["response"]
        self.assertLessEqual(set(preview["canAcceptImmediately"]), set(preview["targets"]))
        pending = wire["request"]["response"]
        self.assertEqual(wire["inbox"]["response"]["transfers"], [pending])
        self.assertEqual(wire["acceptedList"]["response"]["transfers"], [wire["accept"]["response"]])
        self.assertEqual(pending["status"], "pending")
        for action, status in (("accept", "accepted"), ("reject", "rejected"),
                               ("cancel", "cancelled"), ("immediate", "accepted")):
            case = wire[action]
            self.assertEqual(case["response"], pending | dict(status=status, decisionReason=case["body"]["reason"]))
            for field in ("epoch", "revision"):
                self.assertEqual(case["body"][field], preview[field])
                self.assertEqual(pending[field], preview[field])
        self.reject("SubprojectTransfer", pending | dict(decisionReason="提前決定"),
                    pending | dict(status="accepted"), pending | dict(status="unknown"),
                    pending | dict(requirements=[]), pending | dict(runningTasks=-1))
        for name, code in (("staleEpoch", "revision_conflict"), ("staleRevision", "revision_conflict"),
                           ("alreadyPending", "invalid_state"), ("keyConflict", "idempotency_conflict")):
            self.assertEqual(wire[name]["response"]["error"]["code"], code)
        history = data["ownership"]
        self.assertEqual([(x["workspaceId"], x["epoch"]) for x in history],
                         [("alpha", 1), ("beta", 2), ("alpha", 3)])
        for old, new in zip(history, history[1:]):
            self.assertGreater(new["revision"], old["revision"])
            self.assertEqual(new["grantRevision"], old["grantRevision"] + 1)
            self.assertEqual((new["configured"], new["rename"], new["archive"]), (0, False, False))
        charged, tasks = {}, {}
        for receipt in data["receipts"]:
            task = receipt["taskId"]
            if task in tasks:
                self.assertEqual(receipt, tasks[task])
                continue
            tasks[task] = receipt
            owner = history[receipt["epoch"] - 1]["workspaceId"]
            charged[owner] = charged.get(owner, 0) + receipt["units"]
        self.assertEqual(charged, data["charged"])
        self.assertEqual(charged, {"alpha": 1000, "beta": 500})

    def test_subproject_governance(self):
        wire = json.loads((ROOT.parent / "integration/testdata/subproject/sp3.json").read_text())["wire"]
        for name in ("batch", "rename", "archive", "stale", "independent", "denied"):
            self.assertEqual(wire[name], WIRE[name])
        self.check_subproject_wire(wire)
        for action in ("rename", "archive"):
            self.assertEqual(wire["admin" + action.title()]["response"], wire[action]["response"])
        summary = wire["rename"]["response"]
        for schema in ("SubprojectSummary", "SubprojectDetail", "AdminSubproject"):
            permissions = SCHEMAS[schema]["properties"]["permissions"]
            check = Draft202012Validator(permissions)
            check.validate(summary["permissions"])
            for field in ("rename", "archive"):
                self.assertFalse(check.is_valid(summary["permissions"] | {field: 1}))
            self.assertFalse(check.is_valid(summary["permissions"] | dict(createSubproject=True)))
        self.reject("SubprojectStatusQuery", dict(externalProjectIds=["x"] * 101), dict(externalProjectIds=["/"]))
        validator("SubprojectStatusQuery").validate(dict(externalProjectIds=["x"] * 100))
        hidden = WIRE["missing"]["response"]
        self.reject("SubprojectStatusRow", dict(index=0), dict(index=0, subproject=summary, **hidden))
        grant = wire["grantCreate"]["response"]
        self.assertEqual(wire["grantList"]["response"]["grants"], [grant])
        self.assertEqual(wire["grantRevoke"]["body"]["revision"], grant["revision"])
        self.assertEqual(wire["grantRevoke"]["response"], grant | dict(independent=False, revision=2))
        for name, schema in (("grantCreate", "SubprojectGrantCreate"), ("grantRevoke", "SubprojectGrantUpdate"),
                             ("rename", "SubprojectRenameRequest"), ("archive", "SubprojectArchiveRequest")):
            body = wire[name]["body"]
            self.reject(schema, body | dict(derived=True), body | dict(revision=0),
                        *({k: v for k, v in body.items() if k != field} for field in body))

    def test_subproject_binding_batch(self):
        wire = json.loads((ROOT.parent / "integration/testdata/subproject/sp3.json").read_text())["wire"]
        preview, apply = wire["batchPreview"], wire["batchApply"]
        batch = preview["response"]["batchId"]
        self.assertEqual(batch, apply["body"]["batchId"])
        self.assertEqual(batch, apply["response"]["batchId"])
        rows = apply["response"]["results"]
        for i, (item, before, change, after) in enumerate(zip(
                preview["body"]["items"], preview["response"]["results"], apply["body"]["items"], rows,
                strict=True)):
            result = before["result"]
            self.assertEqual(result["revision"], item["revision"])
            self.assertEqual(change, item | dict(previewHash=result["previewHash"]))
            for row in (before, after):
                self.assertEqual((row["index"], row["projectId"]), (i, item["projectId"]))
                if "result" in row:
                    self.assertEqual(row["result"]["projectId"], item["projectId"])
        self.assertTrue(rows[0]["result"]["activated"])
        self.assertEqual(rows[0]["result"]["revision"], apply["body"]["items"][0]["revision"] + 1)
        self.assertEqual(rows[1]["error"], WIRE["missing"]["response"]["error"])
        self.assertEqual(rows[2]["error"], WIRE["stale"]["response"]["error"])
        self.assertEqual(wire["applyReplay"]["response"]["results"][0]["error"], rows[2]["error"])
        self.reject("SubprojectBatchApplyRow", rows[0] | WIRE["missing"]["response"],
                    dict(index=0, projectId=rows[0]["projectId"]))
        for name, case in (("Preview", preview), ("Apply", apply)):
            body = case["body"]
            schema = "SubprojectBindings" + name + "RequestBody"
            item = body["items"][0]
            items = [item | dict(projectId=item["projectId"][:-4] + f"{i:04x}") for i in range(101)]
            validator(schema).validate(body | dict(items=items[:100]))
            self.reject(schema, body | dict(items=items), body | dict(items=[]), body | item,
                        body | dict(items=[item | dict(activate=1)]),
                        body | dict(items=[{k: v for k, v in item.items() if k != "activate"}]))
        self.reject("SubprojectBatchApplyRequest", apply["body"] | dict(batchId="stale"),
                    preview["body"] | dict(batchId=batch))

    def test_subproject_admin(self):
        overview = API["paths"][ADMIN + "subprojects"]["get"]
        self.assertFalse(any(p["in"] == "query" for p in overview["parameters"]))
        client = dict(accessClient="ac_erp", name="ERP", createSubproject=True, rateLimit=10, revision=1)
        row = WIRE["createWorkspace"]["response"] | dict(
            workspaceId="demo", accessClient="ac_erp", createdAt="2026-01-01T00:00:00Z", lastUsedAt=None)
        page = dict(revision=1, limit=100, activeCount=1, pendingCount=1, clients=[client], subprojects=[row])
        validator("SubprojectOverview").validate(page)
        validator("SubprojectOverview").validate(page | dict(latestRejection={"at": "2026-01-01T00:00:00Z", "code": "forbidden"}))
        self.reject("SubprojectOverview", page | dict(latestRejection={"code": "forbidden"}))
        self.reject("SubprojectOverview", page | dict(nextCursor=None),
                    page | dict(subprojects=[{k: v for k, v in row.items() if k != "lastUsedAt"}]))
        self.assertEqual(SCHEMAS["SubprojectOverview"]["properties"]["limit"]["default"], 100)
        self.assertEqual(SCHEMAS["SubprojectClient"]["properties"]["rateLimit"]["default"], 10)
        for path, request in [(ADMIN + "subproject-policy", "SubprojectPolicyRequest"),
                              (RATE, "SubprojectRateRequest")]:
            op = API["paths"][path]["patch"]
            self.assertEqual(op["requestBody"]["content"]["application/json"]["schema"]["$ref"],
                             "#/components/schemas/" + request)
            self.assertEqual(op["responses"]["200"]["content"]["application/json"]["schema"]["$ref"],
                             "#/components/schemas/SubprojectPolicyResult")
        update = dict(revision=1, accessClient="ac_erp", createSubproject=False)
        for body in [dict(revision=1, limit=2), update, update | dict(limit=2)]:
            validator("SubprojectPolicyRequest").validate(body)
        self.reject("SubprojectPolicyRequest", dict(revision=1), dict(limit=1), update | dict(limit=0),
                    dict(revision=1, accessClient="ac_erp"), dict(revision=1, limit=1, createSubproject=True))
        validator("SubprojectRateRequest").validate(dict(revision=1, rateLimit=10))
        self.reject("SubprojectRateRequest", dict(revision=0, rateLimit=10), dict(revision=1, rateLimit=0),
                    dict(revision=1, rateLimit=1.5), dict(revision=1))
        validator("SubprojectPolicyResult").validate(dict(revision=2, auditId="audit_1"))
        self.reject("SubprojectPolicyResult", dict(revision=2, auditId=1), dict(revision=2))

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
