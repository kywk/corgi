import { resolveBearerToken, type TokenProvider } from "./auth.js";
import { CorgiApiError } from "./errors.js";
import {
  assertSameOrigin,
  executeHttpRequest,
  joinUrlPath,
  normalizeRetryPolicy,
  sleepWithSignal,
  validateUrl,
  type NormalizedRetryPolicy,
} from "./http.js";
import { parseSseStream } from "./sse.js";
import {
  isInterruptedTaskState,
  isTerminalTaskState,
  type AgentCard,
  type AgentClientOptions,
  type DownloadedArtifact,
  type FetchLike,
  type ListTasksQuery,
  type ListTasksResponse,
  type RequestOptions,
  type ResumeInputOptions,
  type SendAndWaitOptions,
  type SendMessageRequest,
  type SendMessageResponse,
  type StreamEvent,
  type Task,
} from "./types.js";

const A2A_VERSION = "1.0";
const A2A_CONTENT_TYPE = "application/a2a+json";

const ACTIVE_POLL_STATES = new Set(["TASK_STATE_SUBMITTED", "TASK_STATE_WORKING"]);

/**
 * Execution-plane client bound to a single published A2A 1.0 Agent.
 * Supports discovery via Agent Card URL or direct binding to an HTTP+JSON base URL.
 */
export class AgentClient {
  readonly #cardUrl?: string;
  #httpBaseUrl?: string;
  readonly #baseUrl?: string;
  readonly #tokenProvider?: TokenProvider;
  readonly #fetch: FetchLike;
  readonly #allowInsecureHttp: boolean;
  readonly #retryPolicy: NormalizedRetryPolicy;
  readonly #pollIntervalMs: number;

  constructor(options: AgentClientOptions) {
    this.#allowInsecureHttp = options.allowInsecureHttp ?? false;

    if (!options.cardUrl && !options.httpBaseUrl) {
      throw new Error("AgentClient requires at least one of cardUrl or httpBaseUrl");
    }

    if (options.cardUrl) {
      this.#cardUrl = validateUrl(options.cardUrl, this.#allowInsecureHttp).toString();
    }
    if (options.httpBaseUrl) {
      const parsed = validateUrl(options.httpBaseUrl, this.#allowInsecureHttp);
      this.#httpBaseUrl = parsed.toString().replace(/\/+$/, "");
    }
    if (options.baseUrl) {
      this.#baseUrl = validateUrl(options.baseUrl, this.#allowInsecureHttp)
        .toString()
        .replace(/\/+$/, "");
    }

    this.#tokenProvider = options.tokenProvider;
    this.#fetch = options.fetch ?? globalThis.fetch.bind(globalThis);
    this.#retryPolicy = normalizeRetryPolicy(options.retryPolicy);
    this.#pollIntervalMs = options.pollIntervalMs ?? 500;
  }

  /**
   * Returns the configured Agent Card URL, if any.
   */
  get cardUrl(): string | undefined {
    return this.#cardUrl;
  }

  /**
   * Returns the currently known A2A HTTP+JSON base URL (either configured or discovered).
   */
  get httpBaseUrl(): string | undefined {
    return this.#httpBaseUrl;
  }

  /**
   * Fetches the Agent Card (`GET <cardUrl>`) using Bearer auth and `Accept: application/json`
   * (without `A2A-Version`). Validates that `supportedInterfaces` contains an A2A 1.0
   * `HTTP+JSON` interface with the exact same origin as `cardUrl` and caches its URL.
   */
  async discoverCard(opts?: RequestOptions): Promise<AgentCard> {
    if (!this.#cardUrl) {
      throw new CorgiApiError({
        statusCode: 0,
        code: "missing_card_url",
        message: "Cannot discover Agent Card because cardUrl is not configured",
        retryable: false,
      });
    }

    const token = await resolveBearerToken(this.#tokenProvider, opts);
    const response = await executeHttpRequest({
      fetch: this.#fetch,
      url: this.#cardUrl,
      method: "GET",
      headers: {
        Authorization: `Bearer ${token}`,
        Accept: "application/json",
      },
      signal: opts?.signal,
      allowInsecureHttp: this.#allowInsecureHttp,
      allowRetry: true,
      retryPolicy: this.#retryPolicy,
    });

    const card = (await response.json()) as AgentCard;
    if (!card || !Array.isArray(card.supportedInterfaces)) {
      throw new CorgiApiError({
        statusCode: response.status,
        code: "invalid_agent_card",
        message: "Agent Card is missing supportedInterfaces array",
        retryable: false,
      });
    }

    const httpInterface = card.supportedInterfaces.find(
      (iface) =>
        iface &&
        iface.protocolVersion === A2A_VERSION &&
        iface.protocolBinding === "HTTP+JSON" &&
        typeof iface.url === "string" &&
        iface.url.length > 0,
    );

    if (!httpInterface) {
      throw new CorgiApiError({
        statusCode: response.status,
        code: "unsupported_interface",
        message: 'Agent Card does not advertise a protocolVersion "1.0" HTTP+JSON interface',
        retryable: false,
      });
    }

    const validatedUrl = assertSameOrigin(
      httpInterface.url,
      this.#cardUrl,
      this.#allowInsecureHttp,
    );
    this.#httpBaseUrl = validatedUrl.toString().replace(/\/+$/, "");
    return card;
  }

  /**
   * Sends a message via `POST <httpBase>/message:send`.
   * Automatically generates a UUID v4 `messageId` when omitted and reuses that exact
   * `messageId` across any retry attempts of this call.
   */
  async sendMessage(
    req: SendMessageRequest,
    opts?: RequestOptions,
  ): Promise<SendMessageResponse> {
    const httpBase = await this.#ensureHttpBaseUrl(opts);
    const token = await resolveBearerToken(this.#tokenProvider, opts);
    const payload = this.#normalizeSendRequest(req);

    const response = await executeHttpRequest({
      fetch: this.#fetch,
      url: joinUrlPath(httpBase, "/message:send"),
      method: "POST",
      headers: {
        Authorization: `Bearer ${token}`,
        "A2A-Version": A2A_VERSION,
        "Content-Type": A2A_CONTENT_TYPE,
        Accept: A2A_CONTENT_TYPE,
      },
      body: JSON.stringify(payload),
      signal: opts?.signal,
      allowInsecureHttp: this.#allowInsecureHttp,
      allowRetry: true,
      retryPolicy: this.#retryPolicy,
    });

    return (await response.json()) as SendMessageResponse;
  }

  /**
   * Sends a message and polls `getTask()` with exponential backoff while the task is in
   * `TASK_STATE_SUBMITTED` or `TASK_STATE_WORKING`, stopping upon `TASK_STATE_INPUT_REQUIRED`,
   * `TASK_STATE_AUTH_REQUIRED`, or any terminal state.
   */
  async sendAndWait(
    req: SendMessageRequest,
    opts?: SendAndWaitOptions,
  ): Promise<Task> {
    const deadlineMs =
      opts?.timeoutMs !== undefined ? Date.now() + opts.timeoutMs : undefined;

    const sent = await this.sendMessage(req, opts);
    if (!sent.task) {
      throw new CorgiApiError({
        statusCode: 200,
        code: "missing_task",
        message: "sendMessage response did not include a task object",
        retryable: false,
      });
    }

    let current = sent.task;
    let intervalMs = Math.max(10, opts?.pollIntervalMs ?? this.#pollIntervalMs);
    const maxIntervalMs = Math.max(intervalMs, opts?.maxPollIntervalMs ?? 5000);

    while (ACTIVE_POLL_STATES.has(current.status.state)) {
      if (isInterruptedTaskState(current.status.state) || isTerminalTaskState(current.status.state)) {
        break;
      }

      if (deadlineMs !== undefined) {
        const remainingMs = deadlineMs - Date.now();
        if (remainingMs <= 0) {
          throw new CorgiApiError({
            statusCode: 0,
            code: "timeout",
            message: `Timed out waiting for task ${current.id} (last state: ${current.status.state})`,
            retryable: false,
          });
        }
        await sleepWithSignal(Math.min(intervalMs, remainingMs), opts?.signal);
      } else {
        await sleepWithSignal(intervalMs, opts?.signal);
      }

      current = await this.getTask(current.id, opts);
      intervalMs = Math.min(maxIntervalMs, Math.round(intervalMs * 1.5));
    }

    return current;
  }

  /**
   * Sends a streaming message via `POST <httpBase>/message:stream` (`Accept: text/event-stream`).
   * Never automatically retries `message:stream` on failure.
   */
  async *streamMessage(
    req: SendMessageRequest,
    opts?: RequestOptions,
  ): AsyncIterable<StreamEvent> {
    const httpBase = await this.#ensureHttpBaseUrl(opts);
    const token = await resolveBearerToken(this.#tokenProvider, opts);
    const payload = this.#normalizeSendRequest(req);

    const response = await executeHttpRequest({
      fetch: this.#fetch,
      url: joinUrlPath(httpBase, "/message:stream"),
      method: "POST",
      headers: {
        Authorization: `Bearer ${token}`,
        "A2A-Version": A2A_VERSION,
        "Content-Type": A2A_CONTENT_TYPE,
        Accept: "text/event-stream",
      },
      body: JSON.stringify(payload),
      signal: opts?.signal,
      allowInsecureHttp: this.#allowInsecureHttp,
      allowRetry: false,
      retryPolicy: this.#retryPolicy,
    });

    yield* parseSseStream(response, opts?.signal);
  }

  /**
   * Fetches a single task via `GET <httpBase>/tasks/{id}`.
   */
  async getTask(taskId: string, opts?: RequestOptions): Promise<Task> {
    if (!taskId) {
      throw new Error("taskId is required");
    }
    const httpBase = await this.#ensureHttpBaseUrl(opts);
    const token = await resolveBearerToken(this.#tokenProvider, opts);

    const response = await executeHttpRequest({
      fetch: this.#fetch,
      url: joinUrlPath(httpBase, `/tasks/${encodeURIComponent(taskId)}`),
      method: "GET",
      headers: {
        Authorization: `Bearer ${token}`,
        "A2A-Version": A2A_VERSION,
        Accept: A2A_CONTENT_TYPE,
      },
      signal: opts?.signal,
      allowInsecureHttp: this.#allowInsecureHttp,
      allowRetry: true,
      retryPolicy: this.#retryPolicy,
    });

    return (await response.json()) as Task;
  }

  /**
   * Lists authorized tasks via `GET <httpBase>/tasks`.
   */
  async listTasks(
    query?: ListTasksQuery,
    opts?: RequestOptions,
  ): Promise<ListTasksResponse> {
    const httpBase = await this.#ensureHttpBaseUrl(opts);
    const token = await resolveBearerToken(this.#tokenProvider, opts);

    const url = new URL(joinUrlPath(httpBase, "/tasks"));
    if (query?.contextId !== undefined) {
      url.searchParams.set("contextId", query.contextId);
    }
    if (query?.status !== undefined) {
      url.searchParams.set("status", query.status);
    }
    if (query?.pageSize !== undefined) {
      url.searchParams.set("pageSize", String(query.pageSize));
    }
    if (query?.pageToken !== undefined) {
      url.searchParams.set("pageToken", query.pageToken);
    }
    if (query?.historyLength !== undefined) {
      url.searchParams.set("historyLength", String(query.historyLength));
    }
    if (query?.includeArtifacts !== undefined) {
      url.searchParams.set("includeArtifacts", String(query.includeArtifacts));
    }
    if (query?.statusTimestampAfter !== undefined) {
      url.searchParams.set("statusTimestampAfter", query.statusTimestampAfter);
    }

    const response = await executeHttpRequest({
      fetch: this.#fetch,
      url: url.toString(),
      method: "GET",
      headers: {
        Authorization: `Bearer ${token}`,
        "A2A-Version": A2A_VERSION,
        Accept: A2A_CONTENT_TYPE,
      },
      signal: opts?.signal,
      allowInsecureHttp: this.#allowInsecureHttp,
      allowRetry: true,
      retryPolicy: this.#retryPolicy,
    });

    const body = (await response.json()) as Partial<ListTasksResponse>;
    return {
      tasks: Array.isArray(body.tasks) ? body.tasks : [],
      nextPageToken: body.nextPageToken,
      pageSize: body.pageSize,
      totalSize: body.totalSize,
    };
  }

  /**
   * Resumes a task in `TASK_STATE_INPUT_REQUIRED` by reusing the original `taskId` and
   * `contextId`, generating a brand-new `messageId` (UUID v4) and sending a single `data` part.
   */
  async resumeInput(
    taskId: string,
    contextId: string,
    data: Record<string, unknown>,
    opts?: ResumeInputOptions,
  ): Promise<SendMessageResponse> {
    if (!taskId) {
      throw new Error("taskId is required");
    }
    if (!contextId) {
      throw new Error("contextId is required");
    }
    return await this.sendMessage(
      {
        message: {
          taskId,
          contextId,
          messageId: opts?.messageId ?? globalThis.crypto.randomUUID(),
          role: "ROLE_USER",
          parts: [{ data }],
        },
        configuration: opts?.configuration,
      },
      opts,
    );
  }

  /**
   * Requests task cancellation via `POST <httpBase>/tasks/{id}:cancel` with `{}` body.
   */
  async cancelTask(taskId: string, opts?: RequestOptions): Promise<Task> {
    if (!taskId) {
      throw new Error("taskId is required");
    }
    const httpBase = await this.#ensureHttpBaseUrl(opts);
    const token = await resolveBearerToken(this.#tokenProvider, opts);

    const response = await executeHttpRequest({
      fetch: this.#fetch,
      url: joinUrlPath(httpBase, `/tasks/${encodeURIComponent(taskId)}:cancel`),
      method: "POST",
      headers: {
        Authorization: `Bearer ${token}`,
        "A2A-Version": A2A_VERSION,
        "Content-Type": A2A_CONTENT_TYPE,
        Accept: A2A_CONTENT_TYPE,
      },
      body: "{}",
      signal: opts?.signal,
      allowInsecureHttp: this.#allowInsecureHttp,
      allowRetry: false,
      retryPolicy: this.#retryPolicy,
    });

    return (await response.json()) as Task;
  }

  /**
   * Subscribes to an existing non-terminal task via `POST <httpBase>/tasks/{id}:subscribe`.
   */
  async *subscribeTask(
    taskId: string,
    opts?: RequestOptions,
  ): AsyncIterable<StreamEvent> {
    if (!taskId) {
      throw new Error("taskId is required");
    }
    const httpBase = await this.#ensureHttpBaseUrl(opts);
    const token = await resolveBearerToken(this.#tokenProvider, opts);

    const response = await executeHttpRequest({
      fetch: this.#fetch,
      url: joinUrlPath(httpBase, `/tasks/${encodeURIComponent(taskId)}:subscribe`),
      method: "POST",
      headers: {
        Authorization: `Bearer ${token}`,
        "A2A-Version": A2A_VERSION,
        "Content-Type": A2A_CONTENT_TYPE,
        Accept: "text/event-stream",
      },
      body: "{}",
      signal: opts?.signal,
      allowInsecureHttp: this.#allowInsecureHttp,
      allowRetry: false,
      retryPolicy: this.#retryPolicy,
    });

    yield* parseSseStream(response, opts?.signal);
  }

  /**
   * Downloads a protected artifact from `downloadUrl`.
   * Enforces same-origin against `httpBaseUrl`/`cardUrl`/`baseUrl` and HTTPS (unless
   * `allowInsecureHttp: true`), preserves all signed query parameters, and sends a single
   * `Authorization: Bearer` header without following redirects.
   */
  async downloadArtifact(
    downloadUrl: string,
    opts?: RequestOptions,
  ): Promise<DownloadedArtifact> {
    const referenceUrl = this.#httpBaseUrl ?? this.#baseUrl ?? this.#cardUrl;
    if (!referenceUrl) {
      throw new CorgiApiError({
        statusCode: 0,
        code: "missing_origin_reference",
        message: "No trusted base URL available to verify artifact download origin",
        retryable: false,
      });
    }

    // Validate same-origin and HTTPS, preserving exact query string untouched
    assertSameOrigin(downloadUrl, referenceUrl, this.#allowInsecureHttp);

    const token = await resolveBearerToken(this.#tokenProvider, opts);
    const response = await executeHttpRequest({
      fetch: this.#fetch,
      url: downloadUrl,
      method: "GET",
      headers: {
        Authorization: `Bearer ${token}`,
      },
      signal: opts?.signal,
      allowInsecureHttp: this.#allowInsecureHttp,
      allowRetry: true,
      retryPolicy: this.#retryPolicy,
    });

    const buffer = await response.arrayBuffer();
    return {
      data: new Uint8Array(buffer),
      contentType: response.headers.get("content-type") ?? undefined,
      contentDisposition: response.headers.get("content-disposition") ?? undefined,
    };
  }

  async #ensureHttpBaseUrl(opts?: RequestOptions): Promise<string> {
    if (this.#httpBaseUrl) {
      return this.#httpBaseUrl;
    }
    await this.discoverCard(opts);
    if (!this.#httpBaseUrl) {
      throw new CorgiApiError({
        statusCode: 0,
        code: "missing_http_base_url",
        message: "Failed to resolve A2A HTTP+JSON base URL",
        retryable: false,
      });
    }
    return this.#httpBaseUrl;
  }

  #normalizeSendRequest(req: SendMessageRequest): SendMessageRequest {
    const messageId =
      req.message.messageId && req.message.messageId.length > 0
        ? req.message.messageId
        : globalThis.crypto.randomUUID();

    return {
      ...req,
      message: {
        ...req.message,
        messageId,
        role: req.message.role ?? "ROLE_USER",
      },
    };
  }
}
