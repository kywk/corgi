import assert from "node:assert/strict"
import { randomUUID } from "node:crypto"

const input = { text: "hello" }
const output = { result: "hello" }
const version = "2026-07-28"
const a2a = { "A2A-Version": "1.0" }
const rest = { ...a2a, "Content-Type": "application/a2a+json", Accept: "application/a2a+json" }

async function request(url: string, token: string, body?: object, headers: Record<string, string> = rest, status = 200) {
  const res = await fetch(url, {
    method: body ? "POST" : "GET", redirect: "error", signal: AbortSignal.timeout(60000),
    headers: { Authorization: "Bearer " + token, "Content-Type": "application/json", Accept: "application/json", ...headers },
    body: JSON.stringify(body),
  })
  assert.equal(res.status, status)
  const text = await res.text()
  if (status === 404) return
  if (res.headers.get("content-type")?.startsWith("text/event-stream")) {
    for (const event of text.replaceAll("\r\n", "\n").split("\n\n")) {
      const data = event.split("\n").filter(s => s.startsWith("data:")).map(s => s.slice(5)).join("\n").trim()
      if (data) {
        const msg = JSON.parse(data)
        if (msg.id === 1) return msg
      }
    }
    throw Error("missing SSE response")
  }
  return JSON.parse(text)
}

async function rpc(url: string, token: string, method: string, params: Record<string, unknown>, code?: number) {
  let headers: Record<string, string> = a2a
  if (method.startsWith("tools/")) {
    headers = { "Mcp-Method": method, "MCP-Protocol-Version": version, Accept: "application/json, text/event-stream" }
    if (params.name) headers["Mcp-Name"] = String(params.name)
    params._meta = {
      "io.modelcontextprotocol/protocolVersion": version,
      "io.modelcontextprotocol/clientInfo": { name: "interop", version: "1" },
      "io.modelcontextprotocol/clientCapabilities": {},
    }
  }
  const reply = await request(url, token, { jsonrpc: "2.0", method, id: 1, params }, headers, code === -32602 ? 400 : 200)
  assert.equal(reply.jsonrpc, "2.0")
  assert.equal(reply.id, 1)
  if (code !== undefined) {
    assert(!("result" in reply))
    assert.equal(reply.error.code, code)
    return
  }
  assert(!("error" in reply), method)
  return reply.result
}

function send() {
  return { message: { messageId: randomUUID(), role: "ROLE_USER", parts: [{ data: input }] } }
}

type Task = { id: string, status: { state: string }, artifacts: { parts: { data: unknown }[] }[] }
function verify(task: Task, id: string) {
  assert(id && task.id === id)
  assert.equal(task.status.state, "TASK_STATE_COMPLETED")
  assert.equal(task.artifacts.length, 1)
  assert.equal(task.artifacts[0].parts.length, 1)
  assert.deepEqual(task.artifacts[0].parts[0].data, output)
}

const base = process.env.HTTP_URL!.replace(/\/+$/, "")
const card = process.env.CARD_URL!
const mcp = process.env.MCP_URL!
const web = process.env.WEB_TOKEN!
const webId = (await request(base + "/message:send", web, send())).task.id
verify(await request(base + "/tasks/" + encodeURIComponent(webId), web), webId)
console.log("PASS typescript web HTTP+JSON")

for (const role of ["SERVICE_TOKEN", "DELEGATED_TOKEN"]) {
  const token = process.env[role]!
  const cardBody = await request(card, token, undefined, {})
  const endpoint = cardBody.supportedInterfaces.find((i: {protocolBinding: string, protocolVersion: string}) =>
    i.protocolBinding === "JSONRPC" && i.protocolVersion === "1.0").url
  assert(new URL(endpoint).origin === new URL(card).origin, "untrusted card endpoint")
  const id = (await rpc(endpoint, token, "SendMessage", send())).task.id
  verify(await rpc(endpoint, token, "GetTask", { id }), id)
  await rpc(endpoint, token, "GetTask", { id: webId }, -32001)
  await request(base + "/tasks/" + encodeURIComponent(id), web, undefined, rest, 404)
  console.log("PASS typescript", role, "JSONRPC + isolation")
  const { tools } = await rpc(mcp, token, "tools/list", {})
  assert(tools.some((tool: {name: string}) => tool.name === "echo"))
  const result = await rpc(mcp, token, "tools/call", { name: "echo", arguments: input })
  assert(!result.isError)
  assert.deepEqual(result.structuredContent, output)
  await rpc(mcp, token, "tools/call", { name: "absent", arguments: input }, -32602)
  console.log("PASS typescript", role, "MCP + unknown tool")
}
