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
  permissions: { access: boolean; createSubproject: false; rename: false; archive: false };
}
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
export type SubprojectRequest = (params: Call & { path: string; body?: string; key?: string }) => Promise<Response>;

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

export function subprojects(parent: () => string, request: SubprojectRequest) {
  async function read<T extends SubprojectSummary | SubprojectPage>(
    valid: (data: unknown) => data is T,
    params: Parameters<SubprojectRequest>[0],
    externalProjectId?: string,
    childId?: string,
  ): Promise<T> {
    let response: Response;
    try {
      response = await request(params);
    } catch (error) {
      if (externalProjectId !== undefined && error instanceof CorgiApiError)
        throw new CorgiApiError({ ...error, message: error.message, cause: error.cause, externalProjectId });
      throw error;
    }
    try {
      const data: unknown = await response.json();
      if (!valid(data)) throw Error("Unexpected subproject schema");
      const ref = parent();
      const result: SubprojectSummary | SubprojectPage = data;
      const rows = "subprojects" in result ? result.subprojects : [result];
      for (const row of rows) {
        if ((projectId(ref) && row.parentProjectId !== ref) ||
            (externalProjectId !== undefined && row.externalProjectId !== externalProjectId) ||
            (childId !== undefined && row.id !== childId)) throw Error("Subproject identity mismatch");
      }
      return data;
    } catch (cause) {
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
