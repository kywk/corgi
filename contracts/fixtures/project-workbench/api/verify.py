"""Check the PW01 synthetic transcript against the local v1 contract."""

import json
import re
from pathlib import Path
from urllib.parse import parse_qs, urlsplit


def require(condition, detail):
    if not condition:
        raise ValueError(detail)


def resolve(spec, item):
    while "$ref" in item:
        target = spec
        for name in item["$ref"].removeprefix("#/").split("/"):
            target = target[name]
        item = target
    return item


def matches_shape(spec, schema, value):
    schema = resolve(spec, schema)
    if "properties" in schema:
        properties = schema["properties"]
        if not isinstance(value, dict) or not set(schema.get("required", ())) <= value.keys():
            return False
        if schema.get("additionalProperties") is False and not value.keys() <= properties.keys():
            return False
        return all(matches_shape(spec, properties[key], value[key]) for key in value.keys() & properties.keys())
    if "items" in schema:
        return isinstance(value, list) and all(matches_shape(spec, schema["items"], item) for item in value)
    return True


def check_http_step(spec, step_id, step):
    url = urlsplit(step["path"])
    require(not url.scheme and not url.netloc and url.path.startswith("/v1/"), step_id + " must use a relative v1 path")
    method = step["method"].lower()
    matches = [methods[method] for path, methods in spec["paths"].items()
               if method in methods and re.fullmatch(re.sub(r"\\\{[^{}]+\\\}", "[^/]+", re.escape(path)), url.path)]
    require(len(matches) == 1, step_id + " must match one OpenAPI operation")
    operation = matches[0]
    expected = step["expect"]
    status = str(expected["status"])
    require(status in operation["responses"], step_id + " has an undocumented response status")

    for param in operation.get("parameters", ()):
        param = resolve(spec, param)
        if param["in"] == "query" and param.get("required"):
            require(len(parse_qs(url.query).get(param["name"], ())) == 1, step_id + " is missing a required query parameter")
    if "requestBody" in operation:
        schema = operation["requestBody"]["content"]["application/json"]["schema"]
        valid = matches_shape(spec, schema, step.get("body"))
        require(valid == (expected.get("error_code") != "invalid_request"), step_id + " request shape disagrees with the expected result")
    response = resolve(spec, operation["responses"][status])
    schema = response["content"]["application/json"]["schema"]
    if "body" in expected:
        require(matches_shape(spec, schema, expected["body"]), step_id + " response shape disagrees with OpenAPI")
    else:
        for part in schema.get("allOf", [schema]):
            code = part.get("properties", {}).get("error", {}).get("properties", {}).get("code", {})
            allowed = code.get("enum", [code.get("const", expected["error_code"])])
            require(expected["error_code"] in allowed, step_id + " error code disagrees with OpenAPI")


def check_v1(spec, v1):
    steps = v1["steps"]
    for step_id, step in steps.items():
        require("as" not in step or step["as"] in v1["principals"], step_id + " has an unknown principal")
        check_http_step(spec, step_id, step)

    original = steps["submit-agent"]
    replay = steps["replay-agent"]
    changed = steps["change-input"]
    other = steps["reuse-key-other-project"]
    require(original == replay, "equivalent task input must replay with the same result")
    require(original["body"]["idempotency_key"] == changed["body"]["idempotency_key"]
            and original["body"]["input"] != changed["body"]["input"]
            and changed["expect"] == {"status": 409, "error_code": "idempotency_conflict"}, "changed input must conflict")
    require(original["body"] == other["body"] and original["expect"]["body"] != other["expect"]["body"]
            and v1["principals"][original["as"]]["project_id"] != v1["principals"][other["as"]]["project_id"],
            "another Project can use the same key for a different task")
    read = steps["read-other-project-task"]
    require(read["as"] == other["as"] and read["path"].endswith("/" + original["expect"]["body"]["task_id"])
            and read["expect"] == {"status": 404, "error_code": "not_found"}, "same-named Workspace must not expose another Project's task")

    publish = steps["publish-stale-draft"]
    retained = steps["read-retained-draft"]
    draft = retained["expect"]["body"]
    require(publish["path"] == retained["path"] + "/publish" and retained["path"].endswith("/" + draft["draft_id"])
            and publish["body"]["expected_draft_version"] < draft["draft_version"] and draft["state"] == "draft"
            and publish["expect"] == {"status": 409, "error_code": "version_conflict"}, "version conflict must retain the draft")


def check_timeout(v1):
    steps = v1["steps"]
    ledger = v1["timeout_ledger"]
    identity = ledger["identity"]
    call = steps["call-timeout"]
    reconcile = steps["reconcile-timeout"]
    require(call == steps["replay-model-timeout"] and call["expect"] == {"status": 502, "error_code": "model_provider_failed"}
            and call["body"]["request_id"] == identity["request_id"]
            and call["path"].endswith(f"/attempts/{identity['attempt_id']}/model")
            and steps["submit-agent"]["expect"]["body"]["task_id"] == identity["task_id"], "timeout must correlate to the original task and call")
    require(reconcile == steps["replay-reconciliation"]
            and all(reconcile["body"][field] == identity[field] for field in identity.keys() - {"task_id"}),
            "reconciliation must replay the original route receipt")
    price = ledger["price_snapshot"]
    usage = reconcile["body"]["usage"]
    rates = [int(price[f"{token}_micros_per_token"]) for token in ("input", "output")]
    held = str(price["input_token_limit"] * rates[0] + price["output_token_limit"] * rates[1])
    estimated = str(usage["input_tokens"] * rates[0] + usage["output_tokens"] * rates[1])
    require(ledger["after_timeout_and_replay"] == {"state": "pending", "outcome": "unknown", "reason_code": "outcome_unknown",
                                                    "held_micros": held, "estimated_cost_micros": None}, "unknown outcome must retain its hold")
    require(ledger["after_reconciliation_and_replay"] == {"state": "settled", "outcome": "failed", "reason_code": "estimated",
                                                          "held_micros": None, "estimated_cost_micros": estimated}, "settled usage must use the original price")
    conflict = steps["conflicting-reconciliation"]
    require(conflict["expect"] == {"status": 409, "error_code": "idempotency_conflict"}
            and all(conflict["body"][field] == reconcile["body"][field] for field in reconcile["body"].keys() - {"usage"})
            and conflict["body"]["usage"] != usage
            and ledger["provider_send_count"] == 1 and ledger["failed_task_fee_count"] == 0,
            "timeout replay must not cause a second dispatch or a success fee")


def eligible_models(providers, grants):
    return {workspace: sorted([provider, model] for provider in allowed if providers[provider]["enabled"]
                              for model, enabled in providers[provider]["models"].items() if enabled)
            for workspace, allowed in grants.items()}


def check_proposal(proposal, rejected_body):
    grants = proposal["grants"]
    providers = proposal["providers"]
    revoked = proposal["revoke"]
    workspace = revoked["workspace_id"]
    require(set(grants) == proposal["workspaces"].keys() and proposal["project_id"] in proposal["workspaces"][workspace],
            "the proposed Project must belong to the authorized Workspace")
    after = {**grants, workspace: [provider for provider in grants[workspace] if provider != revoked["provider_id"]]}
    require(proposal["eligible_models"] == {"before": eligible_models(providers, grants), "after": eligible_models(providers, after)},
            "the revocation must remove only the authorized Workspace's Provider binding")

    publication = proposal["publication"]
    cases = proposal["submissions"]
    direct = cases["direct-not-sent"]
    fallback = cases["group-fallback"]
    unknown = cases["group-unknown"]
    revoked_case = cases["group-after-revocation"]
    primary = direct["request"]["target"]["id"]
    chain = publication["groups"][fallback["request"]["target"]["id"]]
    first, backup = chain["agent_ids"]
    require(primary == first and primary in publication["direct_agent_ids"] and chain["strategy"] == "ordered"
            and sorted(group["strategy"] for group in publication["groups"].values()) == ["ordered", "round_robin"],
            "the publication must expose a direct Agent and two Groups")
    require(direct["request"]["target"]["type"] == "agent" and direct["attempts"] == [{"agent_id": primary, "outcome": "not_sent"}]
            and not direct["fallback"], "direct calls must remain on the selected Agent")
    require(rejected_body == fallback["request"] and fallback["request"]["target"]["type"] == "group"
            and fallback["attempts"] == direct["attempts"] + [{"agent_id": backup, "outcome": "succeeded"}] and fallback["fallback"],
            "the proposed Group can fall back after confirmed non-delivery")
    require(unknown["request"]["target"] == fallback["request"]["target"] and unknown["pending_reconciliation"]
            and unknown["attempts"] == [{"agent_id": first, "outcome": "unknown"}] and not unknown["fallback"],
            "unknown delivery must stay with the original attempt")
    binding = proposal["bindings"][backup]
    require(revoked_case["skipped_agent_ids"] == [first] and revoked_case["attempts"] == [{"agent_id": backup, "outcome": "succeeded"}]
            and proposal["bindings"][first]["provider_id"] == revoked["provider_id"]
            and [binding["provider_id"], binding["model_id"]] in proposal["eligible_models"]["after"][workspace],
            "the Group must skip the revoked Provider and use an authorized member")

def check_workbench(spec, fixture):
    steps = fixture["workbench_v1"]
    old = fixture["v1"]["steps"]
    proposed = fixture["proposal"]
    for step_id, step in steps.items():
        check_http_step(spec, step_id, step)
    catalog = steps["catalog"]["expect"]["body"]
    publication = proposed["publication"]
    require(catalog["publication_revision"] == publication["revision"]
            and [t["id"] for t in catalog["targets"] if t["type"] == "agent"] == publication["direct_agent_ids"]
            and {t["id"]: t["strategy"] for t in catalog["targets"] if t["type"] == "group"} ==
            {k: v["strategy"] for k, v in publication["groups"].items()}, "catalog must project the published fixture")
    submit = steps["submit-group"]
    require(submit["body"] == proposed["submissions"]["group-fallback"]["request"]
            and submit["body"] == old["reject-typed-target"]["body"], "typed Group fixture must use the new entry point")
    direct = steps["replay-legacy-direct"]
    legacy = old["submit-agent"]
    require(direct["expect"] == legacy["expect"]
            and direct["body"] == {"target": {"type": "agent", "id": legacy["body"]["agent_id"]},
                                   "input": legacy["body"]["input"], "idempotency_key": legacy["body"]["idempotency_key"]},
            "same direct intent must replay the v1 receipt")
    require(steps["read-other-project"]["path"].endswith("/" + submit["expect"]["body"]["task_id"]),
            "the scope rejection must read the real Group task ID")

if __name__ == "__main__":
    here = Path(__file__).resolve().parent
    spec = json.loads((here.parents[2] / "openapi-v1.json").read_text(encoding="utf-8"))
    fixture = json.loads((here / "dispatch.json").read_text(encoding="utf-8"))
    v1 = fixture["v1"]
    check_v1(spec, v1)
    check_timeout(v1)
    check_proposal(fixture["proposal"], v1["steps"]["reject-typed-target"]["body"])
    check_workbench(spec, fixture)
    print(f"API 離線驗證通過（{len(v1['steps'])} 筆既有 HTTP 樣本、"
          f"{len(fixture['workbench_v1'])} 筆 Workbench HTTP 樣本、{len(fixture['proposal']['submissions'])} 組調度情境）")
