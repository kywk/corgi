import { Corgi, ManifestError } from "@whippet/corgi-sdk";

try {
  const manifest = Corgi.validate(process.argv[2] ?? {
    manifestVersion: "1.0",
    project: "accounting",
    namespace: "erp",
    skills: [{ name: "check", content: "檢查必填欄位。" }],
    agents: [{ name: "invoice-reader", requiredSkills: ["erp.check"] }],
  });
  const { normalization, manifestHash, agents, resources } = manifest;
  console.log(JSON.stringify({
    normalization, manifestHash, resources,
    agents: agents.map(({ name, requirementHash }) => ({ name, requirementHash })),
  }));
} catch (error) {
  if (!(error instanceof ManifestError)) throw error;
  console.error(error.code, error.message);
  process.exitCode = 2;
}
