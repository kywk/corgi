import { createHash } from "node:crypto";
import { CorgiApiError } from "../errors.js";

export class ManifestError extends CorgiApiError {
  readonly category = "ConfigurationError";
  readonly reasons: string[] = [];
  readonly actionRequired = "Check the local manifest";
  readonly traceId?: string;
  readonly retryAfter?: number;

  constructor(message: string, code = "invalid_request") {
    super({ statusCode: 0, code, message, retryable: false });
    this.name = "ManifestError";
  }
}

export function check(ok: unknown, message = "Invalid manifest"): asserts ok {
  if (!ok) throw new ManifestError(message);
}

export function limit(bytes: number, max = 2097152) {
  if (bytes > max) throw new ManifestError("Manifest limit exceeded", "payload_too_large");
}

// Numbers whose decimal representation would change on a JS round trip stay
// opaque until serialization. Never pass a rounded number to the hash function.
export class Decimal {
  constructor(readonly text: string) {}
  toJSON(): never { throw new ManifestError("Use the lossless wire serializer"); }
}

export function decimal(raw: string): number | Decimal {
  const m = /^(-?)(0|[1-9]\d*)(?:\.(\d+))?(?:[eE]([+-]?\d+))?$/.exec(raw);
  check(m, "Invalid decimal");
  const fraction = m[3] ?? "";
  const digits = (m[2] + fraction).replace(/^0+/, "");
  if (!digits) return 0;
  let end = digits.length;
  while (digits[end - 1] === "0") end--;
  const point = digits.length + Number(m[4] ?? 0) - fraction.length;
  check(point <= 16 && end - point <= 6, "Invalid decimal precision");
  const integer = point <= 0 ? "0" : digits.slice(0, point).padEnd(point, "0");
  check(integer.length < 16 || integer < "9007199254740991" ||
    (integer === "9007199254740991" && point >= end), "Decimal outside safe range");
  const tail = point < end ? "." + "0".repeat(Math.max(0, -point)) + digits.slice(Math.max(point, 0), end) : "";
  const text = m[1] + integer + tail;
  return String(Number(text)) === text ? Number(text) : new Decimal(text);
}

export function scalar(text: string) {
  check(!/[\uD800-\uDFFF]/u.test(text), "Invalid Unicode");
  return text;
}

// JSON.parse alone loses duplicate keys and rounds decimals on Node 20.
// Decode only individual strings with it, retaining number tokens verbatim.
export function parseJSON(source: string): unknown {
  const token = /[ \t\r\n]*("(?:[^"\\\x00-\x1f]|\\.)*"|true|false|null|[-+0-9.eE]+|[{}\[\],:])/y;
  let pos = 0;
  function next() {
    token.lastIndex = pos;
    const match = token.exec(source);
    check(match, "Invalid JSON");
    pos = token.lastIndex;
    return match[1]!;
  }
  function value(t: string): unknown {
    if (t === "{") {
      const result = Object.create(null);
      let key = next();
      if (key === "}") return result;
      for (;;) {
        check(key.startsWith('"'));
        const name = scalar(JSON.parse(key));
        check(name !== "<<" && !Object.hasOwn(result, name), "Duplicate or merge key");
        check(next() === ":");
        result[name] = value(next());
        const sep = next();
        if (sep === "}") return result;
        check(sep === ",");
        key = next();
      }
    }
    if (t === "[") {
      const result: unknown[] = [];
      let item = next();
      if (item === "]") return result;
      for (;;) {
        result.push(value(item));
        const sep = next();
        if (sep === "]") return result;
        check(sep === ",");
        item = next();
      }
    }
    if (t.startsWith('"')) return scalar(JSON.parse(t));
    if (t === "true" || t === "false" || t === "null") return JSON.parse(t);
    return decimal(t);
  }
  const result = value(next());
  check(/^[ \t\r\n]*$/.test(source.slice(pos)));
  return result;
}

const sets = new Set(["agents", "resources", "requiredSkills", "optionalSkills",
  "requiredTools", "requiredCapabilities", "skills", "members"]);
const schemas = new Set(["inputSchema", "outputSchema", "parameters"]);
const utf8 = (a: string, b: string) => Buffer.compare(Buffer.from(a), Buffer.from(b));

export function serialize(value: unknown, normalize = true, key = "", schema = false): string {
  schema ||= schemas.has(key);
  if (value === null) {
    check(schema, "Unexpected null");
    return "null";
  }
  if (value instanceof Decimal) return value.text;
  if (typeof value === "number") return String(decimal(String(value)));
  if (typeof value === "string") return JSON.stringify(scalar(value));
  if (typeof value === "boolean") return String(value);
  check(typeof value === "object", "Expected JSON data");
  if (Array.isArray(value)) {
    const items = value.map(v => serialize(v, normalize, "", schema));
    if (normalize && !schema && sets.has(key)) items.sort(utf8);
    return "[" + items.join(",") + "]";
  }
  const keys = Object.keys(value);
  if (normalize) keys.sort(utf8);
  return "{" + keys.map(k => JSON.stringify(scalar(k)) + ":" +
    serialize((value as Record<string, unknown>)[k], normalize, k, schema)).join(",") + "}";
}

export function sha256(text: string) {
  return createHash("sha256").update(scalar(text)).digest("hex");
}

export function digest(value: unknown) {
  return "sha256:" + sha256(serialize(value));
}
