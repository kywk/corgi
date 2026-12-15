import { check, digest, limit, ManifestError, serialize, sha256 } from "./json.js";
import { structure, contract } from "./contract.js";
import { content, copyData, load } from "./load.js";

type Ref = string | { name: string; version?: string; revision?: number };
interface Dependencies {
  requiredSkills?: Ref[];
  harnesses?: Ref[];
  requiredTools?: string[];
  requiredCapabilities?: string[];
}
interface Resource extends Dependencies {
  name: string;
  version?: string;
  parameters?: Record<string, unknown>;
}
type Definition = Resource & ({ file: string; content?: never } | { content: string; file?: never });
interface Agent extends Dependencies {
  name: string;
  required?: boolean;
  bindingId?: string;
  bindingRevision?: number;
  preferredAgent?: string;
  optionalSkills?: Ref[];
  inputSchema?: Record<string, unknown>;
  outputSchema?: Record<string, unknown>;
}
export interface ManifestDocument {
  manifestVersion: "1.0";
  project: string | { id: string; slug?: string };
  accessClient?: string;
  namespace?: string;
  agents?: Agent[];
  skills?: Definition[];
  harnesses?: Definition[];
}
export type ManifestInput = string | ManifestDocument |
  { path: string; resourceRoot?: string } | { manifest: ManifestDocument; resourceRoot?: string };

export interface ResourceIndex {
  kind: "skill" | "harness";
  name: string;
  contentHash: string;
}
export interface Manifest {
  readonly normalization: "cr-json-1";
  readonly manifestHash: string;
  readonly canonical: string;
  readonly agents: readonly (Agent & { required: boolean; requirementHash: string })[];
  readonly resources: readonly ResourceIndex[];
  readonly project: ManifestDocument["project"];
  readonly accessClient?: string;
  readonly manifestVersion: "1.0";
  handshake(source?: "manifest" | "hybrid"): string;
  register(missing: readonly ResourceIndex[]): string;
}

function freeze<T>(value: T): T {
  if (value && typeof value === "object") {
    for (const child of Object.values(value)) freeze(child);
    Object.freeze(value);
  }
  return value;
}

function dependencies(item: Dependencies & { optionalSkills?: Ref[] }) {
  const seen = new Set<string>();
  function refs(kind: ResourceIndex["kind"], list: Ref[]) {
    return list.map(ref => {
      const name = typeof ref === "string" ? ref : ref.name;
      const id = kind + ":" + name;
      check(!seen.has(id), "Duplicate resource reference");
      seen.add(id);
      return typeof ref === "string" || ref.version || ref.revision ? ref : name;
    });
  }
  if (item.requiredSkills) item.requiredSkills = refs("skill", item.requiredSkills);
  if (item.optionalSkills) item.optionalSkills = refs("skill", item.optionalSkills);
  if (item.harnesses) item.harnesses = refs("harness", item.harnesses);
  return seen;
}

function acyclic(edges: Map<string, Set<string>>) {
  const visiting = new Set<string>();
  function visit(id: string) {
    check(!visiting.has(id), "Cyclic manifest dependency");
    const children = edges.get(id);
    if (!children) return; // External references are resolved by the Gateway.
    visiting.add(id);
    children.forEach(visit);
    visiting.delete(id);
    edges.delete(id);
  }
  for (const id of edges.keys()) visit(id);
}

function parse(input: ManifestInput) {
  if (typeof input === "string") return load(input);
  const obj = copyData(input) as Exclude<ManifestInput, string>;
  if ("path" in obj || "manifest" in obj) {
    const key = "path" in obj ? "path" : "manifest";
    check(Object.keys(obj).every(k => k === key || k === "resourceRoot"));
    check(obj.resourceRoot === undefined || (typeof obj.resourceRoot === "string" && obj.resourceRoot));
    return "path" in obj ? { ...load(obj.path), resourceRoot: obj.resourceRoot } :
      { data: obj.manifest, directory: obj.resourceRoot, resourceRoot: obj.resourceRoot };
  }
  return { data: obj, directory: undefined };
}

function build(input: ManifestInput): Manifest {
  const parsed = parse(input);
  const m = parsed.data as ManifestDocument;
  structure(m);
  const resources: ResourceIndex[] = [];
  const bodies = new Map<string, Resource & { content: string }>();
  const edges = new Map<string, Set<string>>();
  for (const list of [m.skills, m.harnesses]) {
    for (const def of list ?? []) {
      if (def.file !== undefined) {
        const text = content(def.file, parsed.directory, "resourceRoot" in parsed ? parsed.resourceRoot : undefined);
        check(text, "Empty resource");
        Object.assign(def, { content: text });
        Reflect.deleteProperty(def, "file");
      }
      const body = def.content!;
      limit(Buffer.byteLength(body), 32768);
      // Obvious executable payloads, inline credentials and private endpoints
      // must not enter the registration body. Review still applies to free text.
      check(!/^\s*(?:#!|<script\b|PK\x03\x04|\x7fELF)/i.test(body) &&
        !/-----BEGIN [A-Z ]*PRIVATE KEY-----|(?:api[_-]?key|password|client_secret)\s*[:=]\s*\S|authorization:\s*bearer\s+\S/i.test(body) &&
        !/https?:\/\/(?:localhost\b|\[::1\]|(?:127|10)\.|192\.168\.|172\.(?:1[6-9]|2\d|3[01])\.)/i.test(body),
        "Forbidden resource content");
    }
  }
  limit(Buffer.byteLength(serialize(m, false)));
  const names = new Set<string>();
  const agents = (m.agents ?? []).map(agent => {
    check(!names.has(agent.name), "Duplicate agent");
    names.add(agent.name);
    if (agent.inputSchema) contract(agent.inputSchema);
    if (agent.outputSchema) contract(agent.outputSchema);
    dependencies(agent);
    return Object.assign(agent, { required: agent.required ?? true });
  });
  for (const [kind, list] of [["skill", m.skills], ["harness", m.harnesses]] as const) {
    for (const def of list ?? []) {
      const name = m.namespace + "." + def.name;
      const id = kind + ":" + name;
      check(!edges.has(id), "Duplicate resource");
      edges.set(id, dependencies(def));
      if (def.parameters) contract(def.parameters);
      const { name: local, version, ...behavior } = def;
      resources.push({ kind, name, contentHash: digest(behavior) });
      bodies.set(id, { ...def, name, content: def.content! });
    }
  }
  acyclic(edges);
  limit(Buffer.byteLength(serialize(m)));
  const { project, manifestVersion, accessClient } = m;
  const canonical = serialize({ project, manifestVersion, agents, resources });
  const manifestHash = "sha256:" + sha256(canonical);
  const demands = agents.map(agent => ({ ...agent, requirementHash: digest(agent) }));
  const common = { manifestVersion, manifestHash, agents: demands, ...(accessClient && { accessClient }) };
  return freeze({
    ...common, project, resources, canonical, normalization: "cr-json-1",
    handshake(source: "manifest" | "hybrid" = "manifest") {
      check(source === "manifest" || source === "hybrid");
      return serialize({ ...common, ref: project, source, resources }, false);
    },
    register(missing: readonly ResourceIndex[]) {
      check(Array.isArray(missing) && (resources.length || agents.length));
      const requested = new Set(missing.map(r => serialize(r)));
      check(requested.size === missing.length);
      const submissions = resources.map(r => requested.delete(serialize(r))
        ? { ...r, ...bodies.get(r.kind + ":" + r.name) } : r);
      check(!requested.size, "Unknown missing resource");
      return serialize({ ...common, project, resources: submissions }, false);
    },
  } satisfies Manifest);
}

export function validate(input: ManifestInput): Manifest {
  try {
    return build(input);
  } catch (error) {
    if (error instanceof ManifestError) throw error;
    // Native parser and filesystem errors may disclose paths or source lines.
    throw new ManifestError("Cannot read or parse manifest");
  }
}
