import { Corgi, CorgiApiError } from "@whippet/corgi-sdk";

const [, , manifest, name, mode = "send"] = process.argv;
if (!manifest || !name || !["send", "stream", "stream-cancel"].includes(mode)) {
  console.error("node examples/messages.mjs <manifest> <agent> [send|stream|stream-cancel]");
  process.exitCode = 2;
} else {
  let client;
  try {
    client = Corgi.connect({
      endpoint: process.env.CORGI_ENDPOINT,
      apiKey: process.env.CORGI_API_KEY,
      manifest,
      registration: "verify-only",
    });
    const agent = client.agent(name);
    if (!await agent.waitUntilAvailable({ timeout: 15000 })) {
      console.error(name, agent.status().reason);
      process.exitCode = 1;
    } else {
      const signal = AbortSignal.timeout(60000);
      const input = { invoice: "範例發票" };
      let task;
      if (mode !== "send") {
        for await (const event of agent.streamMessage({ input }, { signal })) {
          task = event.task;
          console.log(task.taskId, task.status);
          if (mode === "stream-cancel") {
            const current = await agent.getTask(task.taskId, { signal });
            console.log(current.id, current.status.state);
            const result = await agent.cancelTask(current.id, { signal });
            console.log(result.id, result.status.state);
            break;
          }
        }
      } else {
        ({ task } = await agent.send(input, { signal }));
        console.log(task.taskId, task.status);
      }
      // 依該 Agent 的補件契約調整狀態值和欄位。
      if (mode !== "stream-cancel" && task?.status === "input_required") {
        const result = await agent.resumeInput(task.taskId, task.contextId, { currency: "TWD" }, { signal });
        console.log(result.task.taskId, result.task.status);
      }
    }
  } catch (error) {
    if (error instanceof CorgiApiError) console.error(error.category, error.code, error.traceId);
    else console.error("送件失敗");
    process.exitCode = 1;
  } finally {
    await client?.close();
  }
}
