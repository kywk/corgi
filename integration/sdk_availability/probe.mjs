import { createInterface } from "node:readline";
import { Corgi, AgentUnavailableError, ProjectUnavailableError, CorgiApiError } from "./dist/esm/index.js";

const [endpoint, ...projects] = process.argv.slice(2);
const input = createInterface({ input: process.stdin })[Symbol.asyncIterator]();
const client = Corgi.connect({
  endpoint, projects, apiKey: (await input.next()).value,
  allowInsecureHttp: true, intervalMs: 200,
});
try {
  for await (const line of input) {
    const [op, ref, alias, messageId] = line.split(" ");
    const p = client.project(ref);
    const a = p.agent(alias);
    if (op === "status") {
      const s = a.status();
      console.log(!p.isAvailable() ? p.status().state :
        a.isAvailable() ? "ready" : s.reason + " " + s.enabled);
      continue;
    }
    try {
      const result = await a.sendMessage({
        message: { messageId, role: "ROLE_USER", parts: [{ data: { note_id: "welcome" } }] },
        configuration: { returnImmediately: true },
      });
      console.log("task", result.task.id);
    } catch (err) {
      if (err instanceof AgentUnavailableError) console.log("agent");
      else if (err instanceof ProjectUnavailableError) console.log("project");
      else if (err instanceof CorgiApiError) console.log(err.statusCode, err.code);
      else throw err;
    }
  }
} finally {
  await client.close();
}
