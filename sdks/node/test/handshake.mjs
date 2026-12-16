export const id = "prj_019b4a2e-7c12-7000-8000-123456789ab0";
export function hello(ref = "demo-a") {
  const second = ref.endsWith("1");
  const denied = ref.endsWith("2");
  return {
    workspace: { id: "W", name: "Demo" }, apiKey: { name: "K", expiresAt: null },
    protocolVersion: "1.0", supported: ["agent_bindings", "incremental_sync"],
    negotiated: ["agent_bindings", "incremental_sync"],
    projects: denied ? [] : [{
      index: 0, accessClient: "ac_demo", id: second ? ref : id, slug: second ? "demo-b" : "demo-a",
      name: "Demo", parentProjectId: null,
      permissions: { access: true, createSubproject: false, actions: ["discover", "invoke"] },
      available: true, revision: 1, agents: [], missing: [],
    }],
    errors: denied ? [{ index: 0, code: "project_inaccessible", message: "Project inaccessible",
      retryable: false, actionRequired: "admin", traceId: "trace-demo" }] : [],
  };
}
