import { randomUUID } from "node:crypto";
import { CorgiApiError } from "./errors.js";
import { subprojectSchema, type AgentStatus } from "./registration.js";

const statuses = ["PENDING_CONFIGURATION", "SUSPENDED", "AVAILABLE", "PARTIALLY_AVAILABLE",
  "UNAVAILABLE", "ARCHIVED"] as const;
export type SubprojectStatus = typeof statuses[number];

export interface CreateSubprojectRequest {
  externalProjectId: string;
  name: string;
}
export interface SubprojectSummary extends CreateSubprojectRequest {
  id: string;
  parentProjectId: string;
  revision: number;
  status: SubprojectStatus;
  configured: number;
  available: number;
  total: number;
  permissions: { access: boolean; createSubproject: false; rename: boolean; archive: boolean };
}
export interface RenameSubprojectRequest { name: string; revision: number }
export interface ArchiveSubprojectRequest { reason: string; revision: number }
export type SubprojectStatusRow =
  | { index: number; subproject: SubprojectSummary; error?: never }
  | { index: number; error: { code: "project_inaccessible"; message: string }; subproject?: never };
export interface SubprojectStatuses { results: SubprojectStatusRow[] }
export interface SubprojectDetail extends SubprojectSummary {
  agents: AgentStatus[];
}
export interface SubprojectPage {
  subprojects: SubprojectSummary[];
  nextCursor: string | null;
}
export interface ListSubprojectsQuery {
  externalProjectId?: string;
  status?: SubprojectStatus;
  limit?: number;
  cursor?: string;
}
type Call = { signal?: AbortSignal };
export interface CreateSubprojectOptions extends Call {
  idempotencyKey?: string;
}
export type SubprojectRequest = (params: Call & { path: string; method?: "PATCH" | "POST"; body?: string; key?: string }) => Promise<Response>;

const create = subprojectSchema<CreateSubprojectRequest>("CreateSubprojectRequest");
const summary = subprojectSchema<SubprojectSummary>("SubprojectSummary");
const page = subprojectSchema<SubprojectPage>("SubprojectPage");
const detail = subprojectSchema<SubprojectDetail>("SubprojectDetail");
const projectId = subprojectSchema<string>("RegistrationProjectId");
const externalId = subprojectSchema<string>("ExternalProjectId");

function invalid(externalProjectId?: string): never {
  throw new CorgiApiError({ statusCode: 0, code: "invalid_request", message: "Invalid subproject request",
    externalProjectId, retryable: false, category: "ConfigurationError" });
}

const rename = subprojectSchema<RenameSubprojectRequest>("SubprojectRenameRequest");
const archive = subprojectSchema<ArchiveSubprojectRequest>("SubprojectArchiveRequest");
const batchResponse = subprojectSchema<SubprojectStatuses>("SubprojectStatusResult");
export type SubprojectObservation = { id?: string; externalProjectId?: string; summary?: SubprojectSummary };

export function subprojects(parent: () => string, request: SubprojectRequest,
  observe: (row: SubprojectObservation) => void) {
  // Track only concurrent reads. A later observation supersedes an older response for the same child.
  const pending = new Set<Set<string>>();
  function publish(rows: SubprojectObservation[], ticket: Set<string>) {
    if (rows.some(row => ticket.has("id:" + row.id) || ticket.has("external:" + row.externalProjectId)))
      throw new CorgiApiError({ code: "stale_snapshot", statusCode: 0, retryable: false, message: "Stale subproject" });
    for (const row of rows) {
      for (const older of pending) {
        if (older === ticket) break;
        if (row.id) older.add("id:" + row.id);
        if (row.externalProjectId) older.add("external:" + row.externalProjectId);
      }
      observe(row);
    }
  }

  async function read<T extends SubprojectSummary | SubprojectPage | SubprojectStatuses>(
    valid: (data: unknown) => data is T, params: Parameters<SubprojectRequest>[0],
    externalProjectId?: string, childId?: string, ids?: string[],
  ): Promise<T> {
    const ticket = new Set<string>();
    // A committed mutation must invalidate outstanding reads even if it started first.
    if (!params.body || ids) pending.add(ticket);
    try {
      return await receive(valid, params, ticket, externalProjectId, childId, ids);
    } finally {
      pending.delete(ticket);
    }
  }
  async function receive<T extends SubprojectSummary | SubprojectPage | SubprojectStatuses>(
    valid: (data: unknown) => data is T,
    params: Parameters<SubprojectRequest>[0], ticket: Set<string>,
    externalProjectId?: string,
    childId?: string, ids?: string[],
  ): Promise<T> {
    let response: Response;
    try {
      response = await request(params);
    } catch (error) {
      if (childId && !params.signal?.aborted && error instanceof CorgiApiError &&
          (error.code === "project_inaccessible" || !params.method && [403, 404].includes(error.statusCode)))
        publish([{ id: childId }], ticket);
      if (externalProjectId !== undefined && error instanceof CorgiApiError)
        throw new CorgiApiError({ ...error, message: error.message, cause: error.cause, externalProjectId });
      throw error;
    }
    try {
      const data: unknown = await response.json();
      if (!valid(data)) throw Error("Unexpected subproject schema");
      const ref = parent();
      params.signal?.throwIfAborted();
      const result: SubprojectSummary | SubprojectPage | SubprojectStatuses = data;
      const rows = "results" in result ? result.results.map(row => row.subproject) :
        "subprojects" in result ? result.subprojects : [result];
      if ("results" in result && (rows.length !== ids?.length || result.results.some((row, i) => row.index !== i)))
        throw Error("Unexpected result order or count");
      const observations = rows.map((row, i) => {
        const expected = ids?.[i] ?? externalProjectId;
        if (row && ((projectId(ref) && row.parentProjectId !== ref) ||
            (expected !== undefined && row.externalProjectId !== expected) ||
            (childId !== undefined && row.id !== childId))) throw Error("Subproject identity mismatch");
        return { id: row?.id, externalProjectId: row?.externalProjectId ?? expected, summary: row };
      });
      if (externalProjectId && !rows.length) publish([{ externalProjectId }], ticket);
      publish(observations, ticket);
      return data;
    } catch (cause) {
      if (cause instanceof CorgiApiError) throw cause;
      params.signal?.throwIfAborted();
      throw new CorgiApiError({ statusCode: response.status, code: "invalid_response",
        message: "Invalid subproject response", externalProjectId, retryable: false, cause });
    }
  }

  const path = () => "/v1/projects/" + parent() + "/subprojects";
  async function listSubprojects(query: ListSubprojectsQuery = {}, opts?: Call) {
    const { externalProjectId, status, limit, cursor } = query;
    const search = new URLSearchParams();
    if (externalProjectId !== undefined) {
      if (!externalId(externalProjectId)) invalid(externalProjectId);
      search.set("externalProjectId", externalProjectId);
    }
    if (status !== undefined) {
      if (!statuses.includes(status)) invalid();
      search.set("status", status);
    }
    if (limit !== undefined) {
      if (!Number.isInteger(limit) || limit < 1 || limit > 100) invalid();
      search.set("limit", String(limit));
    }
    if (cursor !== undefined) search.set("cursor", cursor);
    return read(page, { path: path() + (search.size ? "?" + search : ""),
      signal: opts?.signal }, externalProjectId);
  }

  return {
    async createSubproject(input: CreateSubprojectRequest, opts?: CreateSubprojectOptions) {
      if (!create(input) || Buffer.byteLength(input.name) > 256) invalid(input?.externalProjectId);
      const { externalProjectId, name } = input;
      const key = opts?.idempotencyKey === undefined ? randomUUID() : opts.idempotencyKey;
      if (typeof key !== "string" || !/^[!-~][ -~]*$/.test(key) || key.endsWith(" ")) invalid(externalProjectId);
      return read(summary, { path: path(), body: JSON.stringify({ externalProjectId, name }),
        key, signal: opts?.signal }, externalProjectId);
    },
    listSubprojects,
    async subprojectStatuses(externalProjectIds: readonly string[], opts?: Call) {
      if (!Array.isArray(externalProjectIds) || !externalProjectIds.length || externalProjectIds.length > 100)
        invalid();
      const ids = [...externalProjectIds];
      for (const id of ids) if (!externalId(id)) invalid(id);
      return read(batchResponse, { path: path() + "/status-query", method: "POST",
        body: JSON.stringify({ externalProjectIds: ids }), signal: opts?.signal }, undefined, undefined, ids);
    },
    async renameSubproject(childId: string, input: RenameSubprojectRequest, opts?: Call) {
      if (!projectId(childId) || !rename(input) || !Number.isSafeInteger(input.revision) ||
          Buffer.byteLength(input.name) > 256) invalid();
      return read(summary, { path: path() + "/" + childId, method: "PATCH",
        body: JSON.stringify({ name: input.name, revision: input.revision }), signal: opts?.signal }, undefined, childId);
    },
    async archiveSubproject(childId: string, input: ArchiveSubprojectRequest, opts?: Call) {
      if (!projectId(childId) || !archive(input) || !Number.isSafeInteger(input.revision)) invalid();
      return read(summary, { path: path() + "/" + childId + "/archive", method: "POST",
        body: JSON.stringify({ reason: input.reason, revision: input.revision }), signal: opts?.signal }, undefined, childId);
    },
    async subproject(externalProjectId: string, opts?: Call): Promise<SubprojectSummary | undefined> {
      if (!externalId(externalProjectId)) invalid(externalProjectId);
      const result = await listSubprojects({ externalProjectId }, opts);
      return result.subprojects[0];
    },
    async getSubproject(childId: string, opts?: Call) {
      if (!projectId(childId)) invalid();
      return read(detail, { path: path() + "/" + childId, signal: opts?.signal }, undefined, childId);
    },
  };
}
