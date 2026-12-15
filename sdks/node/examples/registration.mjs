import { Corgi, CorgiApiError } from "@whippet/corgi-sdk";

const options = {
  endpoint: process.env.CORGI_ENDPOINT,
  apiKey: process.env.CORGI_API_KEY,
  manifest: process.argv[2] ?? "./corgi.yaml",
};
try {
  const result = process.argv[3] === "--register"
    ? await Corgi.register(options)
    : await Corgi.plan(options);
  for (const project of result.projects) {
    for (const agent of project.agents)
      console.log(agent.name, agent.registration ?? agent.reason ?? agent.error?.code ?? "matched");
    for (const item of project.registration?.items ?? [])
      console.log(item.kind, item.name, item.status);
  }
  for (const error of result.errors) {
    console.error(error.index, error.code, error.traceId);
    process.exitCode = 1;
  }
} catch (error) {
  if (error instanceof CorgiApiError) console.error(error.category, error.code, error.traceId);
  else console.error("Registration failed");
  process.exitCode = 1;
}
