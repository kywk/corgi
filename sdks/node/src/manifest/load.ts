import { closeSync, constants, fstatSync, openSync, readSync, realpathSync, statSync } from "node:fs";
import { dirname, isAbsolute, relative, resolve, sep } from "node:path";
import { isMap, isScalar, isSeq, parseDocument, type Node } from "yaml";
import { check, decimal, limit, parseJSON, scalar } from "./json.js";

function contained(root: string, path: string) {
  const rel = relative(root, path);
  check(rel && !isAbsolute(rel) && rel !== ".." && !rel.startsWith(".." + sep), "Outside resource root");
}

function read(path: string, max: number, root?: string) {
  const target = realpathSync.native(path);
  if (root) contained(root, target);
  const before = statSync(target, { bigint: true });
  check(before.isFile(), "Expected a regular file");
  limit(Number(before.size), max);
  // Darwin sys/fcntl.h exposes O_NOFOLLOW_ANY, which Node 20 does not
  // export. Open the resolved path so aliases inside the root still work.
  const noLinks = process.platform === "darwin" ? 0x20000000 : constants.O_NOFOLLOW;
  const fd = openSync(target, constants.O_RDONLY | noLinks | constants.O_NONBLOCK);
  try {
    const opened = fstatSync(fd, { bigint: true });
    check(opened.isFile() && opened.dev === before.dev && opened.ino === before.ino &&
      realpathSync.native(path) === target, "Resource replaced during open");
    if (root && process.platform === "linux") contained(root, realpathSync.native("/proc/self/fd/" + fd));
    const bytes = Buffer.allocUnsafe(max + 1);
    let size = 0;
    for (;;) {
      const n = readSync(fd, bytes, size, bytes.length - size, null);
      if (!n) break;
      size += n;
      limit(size, max);
    }
    return new TextDecoder("utf8", { fatal: true, ignoreBOM: true }).decode(bytes.subarray(0, size));
  } finally {
    closeSync(fd);
  }
}

export function content(file: string, directory?: string, resourceRoot = directory) {
  check(directory && resourceRoot, "Missing resource root");
  return read(resolve(directory, file), 32768, realpathSync.native(resourceRoot));
}

function yamlNode(node: Node | null): unknown {
  check(node && !node.tag && !("anchor" in node && node.anchor), "Unsupported YAML node");
  if (isSeq(node)) return node.items.map(v => yamlNode(v as Node));
  if (isMap(node)) {
    const result = Object.create(null);
    for (const pair of node.items) {
      const key = yamlNode(pair.key as Node);
      check(typeof key === "string" && key !== "<<" && !Object.hasOwn(result, key), "Invalid YAML key");
      result[key] = yamlNode(pair.value as Node);
    }
    return result;
  }
  check(isScalar(node), "Unsupported YAML alias");
  if (node.type === "PLAIN" && typeof node.value !== "string") {
    const raw = node.source ?? "";
    if (["true", "false", "null"].includes(raw)) return JSON.parse(raw);
    return decimal(raw);
  }
  check(typeof node.value === "string");
  return scalar(node.value);
}

export function load(path: string) {
  check(typeof path === "string" && path.length);
  const source = read(path, 2097152).replace(/^\uFEFF/, "");
  const directory = dirname(resolve(path));
  if (/\.json$/i.test(path)) return { data: parseJSON(source), directory };
  const doc = parseDocument(source, { version: "1.2", uniqueKeys: false, prettyErrors: false });
  check(!doc.errors.length && !doc.warnings.length && doc.directives?.yaml.version === "1.2", "Invalid YAML");
  return { data: yamlNode(doc.contents), directory };
}

// Accept data properties only. Clone per occurrence so shared subtrees cannot
// evade size limits or change a validated request after hashing.
export function copyData(value: unknown, active = new Set<object>(), budget = { used: 0 }): unknown {
  budget.used += 1 + (typeof value === "string" ? Buffer.byteLength(value) : 0);
  limit(budget.used);
  if (value === null || typeof value !== "object") {
    check(value === null || ["string", "boolean", "number"].includes(typeof value));
    return value;
  }
  const array = Array.isArray(value);
  const proto = Object.getPrototypeOf(value);
  check(!active.has(value) && (array || proto === Object.prototype || proto === null));
  active.add(value);
  const result = array ? [] : Object.create(null);
  for (const k of Reflect.ownKeys(value)) {
    if (array && k === "length") continue;
    const d = Object.getOwnPropertyDescriptor(value, k)!;
    check(typeof k === "string" && k !== "<<" && d.enumerable && "value" in d &&
      (!array || k === String(result.length)), "Invalid data property");
    budget.used += Buffer.byteLength(k);
    result[k] = copyData(d.value, active, budget);
  }
  check(!array || result.length === value.length);
  active.delete(value);
  return result;
}
