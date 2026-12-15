import type { TokenProvider } from "./auth.js";

/**
 * Custom fetch function compatible with the standard Fetch API.
 */
export type FetchLike = (
  input: string | URL,
  init?: RequestInit,
) => Promise<Response>;

/**
 * Per-request options supported by execution-plane methods.
 */
export interface RequestOptions {
  /**
   * Per-request Bearer token override (for example, an OAuth authorization_code
   * delegated user access token). Takes precedence over `tokenProvider`.
   */
  token?: string;
  /**
   * Per-request TokenProvider override. Takes precedence over client-level `tokenProvider`.
   */
  tokenProvider?: TokenProvider;
  /**
   * Optional AbortSignal to cancel the request or polling loop.
   */
  signal?: AbortSignal;
}

/**
 * Retry policy for safe/idempotent requests (`GET` and `sendMessage` with fixed `messageId`).
 */
export interface RetryPolicy {
  /**
   * Maximum number of retry attempts after the initial try. Default: 3.
   */
  maxRetries?: number;
  /**
   * Initial backoff delay in milliseconds when `Retry-After` is not provided. Default: 200.
   */
  initialBackoffMs?: number;
  /**
   * Maximum backoff delay in milliseconds. Default: 5000.
   */
  maxBackoffMs?: number;
  /**
   * Backoff multiplier per retry attempt. Default: 2.
   */
  backoffMultiplier?: number;
  /**
   * Whether to apply jitter to backoff delays (not applied to server `Retry-After`). Default: true.
   */
  jitter?: boolean;
}

/**
 * Configuration options for `A2AClient`.
 */
export interface A2AClientOptions {
  /**
   * Gateway public base URL (including any deployment prefix, e.g. `https://gateway.example.invalid/corgi`).
   * Optional if only using `fromCardUrl()` or `fromHttpBaseUrl()`.
   */
  baseUrl?: string;
  /**
   * Default Bearer token provider for execution-plane calls.
   */
  tokenProvider?: TokenProvider;
  /**
   * Custom fetch implementation. Defaults to global `fetch`.
   */
  fetch?: FetchLike;
  /**
   * Allow `http://` URLs (for local development or tests only). Default: `false` (HTTPS only).
   */
  allowInsecureHttp?: boolean;
  /**
   * Retry policy for retryable operations.
   */
  retryPolicy?: RetryPolicy;
  /**
   * Default initial polling interval in milliseconds for `sendAndWait()`. Default: 500.
   */
  pollIntervalMs?: number;
}

/**
 * Configuration options for `AgentClient`.
 */
export interface AgentClientOptions {
  /**
   * Full Agent Card URL (e.g. `https://gateway.example.invalid/agents/summary/.well-known/agent-card.json`).
   */
  cardUrl?: string;
  /**
   * Full A2A HTTP+JSON base URL (e.g. `https://gateway.example.invalid/agents/summary/http`).
   */
  httpBaseUrl?: string;
  /**
   * Optional Gateway base URL used as an additional same-origin reference for artifact downloads.
   */
  baseUrl?: string;
  /**
   * Default Bearer token provider.
   */
  tokenProvider?: TokenProvider;
  /**
   * Custom fetch implementation. Defaults to global `fetch`.
   */
  fetch?: FetchLike;
  /**
   * Allow `http://` URLs (for local development or tests only). Default: `false`.
   */
  allowInsecureHttp?: boolean;
  /**
   * Retry policy for retryable operations.
   */
  retryPolicy?: RetryPolicy;
  /**
   * Default initial polling interval in milliseconds for `sendAndWait()`. Default: 500.
   */
  pollIntervalMs?: number;
}

/**
 * Single item in `GET /v1/projects/{project}/agents`.
 */
export interface AgentCatalogItem {
  alias: string;
  cardUrl: string;
}

/**
 * Paginated response of `GET /v1/projects/{project}/agents`.
 */
export interface AgentCatalogPage {
  items: AgentCatalogItem[];
  nextCursor?: string;
}

/**
 * A2A 1.0 Agent Interface descriptor in `AgentCard.supportedInterfaces`.
 */
export interface AgentInterface {
  url: string;
  protocolBinding: string;
  protocolVersion: string;
  tenant?: string;
}

export interface AgentCapabilities {
  streaming?: boolean;
  pushNotifications?: boolean;
  stateTransitionHistory?: boolean;
  extendedAgentCard?: boolean;
}

export interface AgentSkill {
  id: string;
  name: string;
  description?: string;
  tags?: string[];
  examples?: string[];
  inputModes?: string[];
  outputModes?: string[];
}

export interface AgentCard {
  name: string;
  version: string;
  description?: string;
  supportedInterfaces: AgentInterface[];
  capabilities?: AgentCapabilities;
  defaultInputModes?: string[];
  defaultOutputModes?: string[];
  skills?: AgentSkill[];
  securitySchemes?: Record<string, unknown>;
  securityRequirements?: Array<Record<string, string[]>>;
  [key: string]: unknown;
}

export type TaskState =
  | "TASK_STATE_UNSPECIFIED"
  | "TASK_STATE_SUBMITTED"
  | "TASK_STATE_WORKING"
  | "TASK_STATE_INPUT_REQUIRED"
  | "TASK_STATE_AUTH_REQUIRED"
  | "TASK_STATE_COMPLETED"
  | "TASK_STATE_FAILED"
  | "TASK_STATE_CANCELED"
  | "TASK_STATE_REJECTED"
  | (string & {});

export const TERMINAL_TASK_STATES: ReadonlySet<string> = new Set([
  "TASK_STATE_COMPLETED",
  "TASK_STATE_FAILED",
  "TASK_STATE_CANCELED",
  "TASK_STATE_REJECTED",
]);

export const INTERRUPTED_TASK_STATES: ReadonlySet<string> = new Set([
  "TASK_STATE_INPUT_REQUIRED",
  "TASK_STATE_AUTH_REQUIRED",
]);

export function isTerminalTaskState(state: string): boolean {
  return TERMINAL_TASK_STATES.has(state);
}

export function isInterruptedTaskState(state: string): boolean {
  return INTERRUPTED_TASK_STATES.has(state);
}

export type MessageRole = "ROLE_USER" | "ROLE_AGENT" | (string & {});

export interface DataPart {
  data: Record<string, unknown>;
  mediaType?: string;
  metadata?: Record<string, unknown>;
}

export interface TextPart {
  text: string;
  mediaType?: string;
  metadata?: Record<string, unknown>;
}

export interface FilePart {
  url?: string;
  raw?: string;
  filename?: string;
  mediaType?: string;
  metadata?: Record<string, unknown>;
}

export type Part = DataPart | TextPart | FilePart;

export interface Message {
  messageId?: string;
  role?: MessageRole;
  parts: Part[];
  contextId?: string;
  taskId?: string;
  metadata?: Record<string, unknown>;
}

export interface Artifact {
  artifactId: string;
  name?: string;
  description?: string;
  parts: Part[];
  metadata?: Record<string, unknown>;
}

export interface TaskStatus {
  state: TaskState;
  message?: Message;
  timestamp?: string;
}

export interface Task {
  id: string;
  contextId: string;
  status: TaskStatus;
  artifacts?: Artifact[];
  history?: Message[];
  metadata?: Record<string, unknown>;
}

export interface SendMessageConfiguration {
  acceptedOutputModes?: string[];
  historyLength?: number;
  returnImmediately?: boolean;
  blocking?: boolean;
}

export interface SendMessageRequest {
  message: Message;
  configuration?: SendMessageConfiguration;
  metadata?: Record<string, unknown>;
}

export interface SendMessageResponse {
  task?: Task;
  message?: Message;
}

export interface SendAndWaitOptions extends RequestOptions {
  /**
   * Initial polling interval in milliseconds. Overrides `pollIntervalMs` on the client.
   */
  pollIntervalMs?: number;
  /**
   * Maximum polling interval in milliseconds during backoff. Default: 5000.
   */
  maxPollIntervalMs?: number;
  /**
   * Overall timeout in milliseconds for waiting. If exceeded, throws `CorgiApiError` with code `timeout`.
   */
  timeoutMs?: number;
}

export interface ResumeInputOptions extends RequestOptions {
  /**
   * Optional configuration passed along with the resume message.
   */
  configuration?: SendMessageConfiguration;
  /**
   * Optional explicit messageId. If omitted, a new UUID v4 is generated automatically.
   */
  messageId?: string;
}

export interface ListTasksQuery {
  contextId?: string;
  status?: TaskState;
  pageSize?: number;
  pageToken?: string;
  historyLength?: number;
  includeArtifacts?: boolean;
  statusTimestampAfter?: string;
}

export interface ListTasksResponse {
  tasks: Task[];
  nextPageToken?: string;
  pageSize?: number;
  totalSize?: number;
}

export interface TaskArtifactUpdateEvent {
  taskId: string;
  contextId: string;
  artifact: Artifact;
  append?: boolean;
  lastChunk?: boolean;
  metadata?: Record<string, unknown>;
}

export interface TaskStatusUpdateEvent {
  taskId: string;
  contextId: string;
  status: TaskStatus;
  final?: boolean;
  metadata?: Record<string, unknown>;
}

export type StreamEvent =
  | { kind: "task"; task: Task; raw: Record<string, unknown> }
  | {
      kind: "artifactUpdate";
      artifactUpdate: TaskArtifactUpdateEvent;
      raw: Record<string, unknown>;
    }
  | {
      kind: "statusUpdate";
      statusUpdate: TaskStatusUpdateEvent;
      raw: Record<string, unknown>;
    };

export interface DownloadedArtifact {
  data: Uint8Array;
  contentType?: string;
  contentDisposition?: string;
}
