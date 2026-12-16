import { createInterface } from "node:readline";
import { Corgi, AgentUnavailableError } from "./dist/esm/index.js";

const [endpoint, manifest] = process.argv.slice(2);
const input = createInterface({ input: process.stdin })[Symbol.asyncIterator]();
const client = Corgi.connect({
  endpoint, manifest, apiKey: (await input.next()).value, registration: "verify-only",
});
let recovered = false;
const off = client.on("connectionChanged", ({ previous, current }) => {
  if (previous?.connection === "Degraded" && current.connection === "Connected") recovered = true;
});
try {
  for await (const line of input) {
    const [op, name, messageId] = line.split(" ");
    const agent = client.agent(name);
    if (op === "status") {
      const s = agent.status();
      console.log(s.connection.toUpperCase(), !!s.enabled, s.online, !!s.available, !!s.ready,
        `${s.bindingId ?? ""}@${s.bindingRevision ?? 0}`, s.registration);
    } else if (op === "recovered") {
      console.log(recovered);
    } else if (op === "send") {
      try {
        const result = await agent.send({ note_id: "welcome" }, { messageId });
        console.log("task", result.task.taskId);
      } catch (err) {
        if (err instanceof AgentUnavailableError) console.log("blocked");
        else throw err;
      }
    }
  }
} finally {
  off();
  await client.close();
}
