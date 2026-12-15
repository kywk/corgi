"""瀏覽器驗收用的正式發布設定與合成後端委派。"""


def publication_settings(alias, assignment):
    agent = assignment["agent"]
    contract = {
        "contract_id": "summary", "version": 1, "semantics": {"capability": agent["capability"]},
        "input_schema": {"type": "object"}, "output_schema": {"type": "object"},
        "capabilities": {"streaming": False, "multi_turn": False, "input_required": False, "cancel": True},
        "side_effects": "none", "idempotency": "required", "timeout_seconds": 3600,
        "retention": {"mode": "metadata_only"},
    }
    return {
        "direct_agent_ids": [agent["id"]], "groups": {},
        "agents": {agent["id"]: {"company_revision": agent["revision"], "assignment_revision": assignment["revision"],
                                 "contract": contract}},
        "aliases": [{"target": {"type": "agent", "id": agent["id"]}, "alias": alias,
                     "tool_name": alias, "contract": contract}],
    }


def issue_key(admin, workspace, project, name, alias):
    path = f"/admin/workspaces/{workspace}/api-keys"
    return admin("POST", path, {
        "name": name, "environment": "non_prod", "owner": "fixture-owner", "owningTeam": "fixture",
        "description": "驗證任務範圍", "revision": admin("GET", path)["revision"],
        "grants": [{"projectId": project, "enabled": True, "actions": ["discover", "invoke", "read"],
                    "targets": [alias], "createSubproject": False}],
    }, status=201)


def delegate(browser, base, alias, issued, message_id, text):
    grant, = issued["key"]["grants"]
    project = grant["projectId"]
    assert grant["enabled"] and ("*" in grant["targets"] or alias in grant["targets"])
    # 使用獨立 context，避免帶入管理台 cookie。
    with browser.new_context() as consumer:
        response = consumer.request.post(
            f"{base.rstrip('/')}/v1/projects/{project}/agents/{alias}/http/message:send",
            headers={"Authorization": "Bearer " + issued["token"], "A2A-Version": "1.0",
                     "Content-Type": "application/a2a+json", "Accept": "application/a2a+json"},
            data={"message": {"messageId": message_id, "role": "ROLE_USER", "parts": [{"data": {"text": text}}]},
                  "configuration": {"returnImmediately": True}},
        )
        assert response.status == 200, (alias, response.status)
        return response.json()["task"]["id"]
