import { randomUUID } from "node:crypto";
import { failure, validMessage, validTask } from "./registration.js";
import { sseData } from "./sse.js";
import type { SendMessageRequest } from "./types.js";

export type MessageInput = string | Record<string, unknown>;
export interface ConsumerTool { name: string; execution: "consumer" }
export interface ToolCall { toolCallId: string; name: string; arguments: Record<string, unknown> }
export interface ToolResult {
  toolCallId: string;
  messageId: string;
  status: "completed" | "failed";
  output: MessageInput;
}
export interface ExecutionReceipt {
  receiptId: string;
  taskId: string;
  nodeId: string;
  attemptId: string;
  leaseVersion: number;
  resultDigest: string;
  issuedAt: string;
  expiresAt: string;
}
export interface TaskResources {
  skills: {
    name: string;
    version: string;
    manifestSha256: string;
    files: { path: string; sha256: string }[];
    loaded: true;
  }[];
}
export interface NativeMessage {
  consumerTools?: readonly ConsumerTool[];
  input: MessageInput;
  messageId?: string;
  contextId?: string;
  taskId?: string;
}
export interface NativeTask {
  taskId: string;
  contextId: string;
  status: string;
  output?: MessageInput;
  executionReceipt?: ExecutionReceipt;
  toolCall?: ToolCall;
}
export interface SendMessageResponse { task: NativeTask }
export type MessageRequest = NativeMessage | SendMessageRequest;
export interface NativeStreamEvent {
  kind: "task";
  task: NativeTask;
  raw: NativeTask;
}

interface Pin {
  name: string;
  bindingId: string;
  bindingRevision: number;
}
type Original = Pin & { contextId: string; manifestHash?: string };

function invalid(): never {
  throw failure("invalid_request", "ConfigurationError");
}

// Accept the SDK's single user part, without forwarding A2A-only fields.
export function message(req: MessageRequest): NativeMessage {
  if (!req || typeof req !== "object") invalid();
  if ("input" in req) {
    if (Object.keys(req).some(k => !["consumerTools", "input", "messageId", "contextId", "taskId"].includes(k))) invalid();
    const { input, messageId, taskId, contextId, consumerTools } = req;
    return { input, messageId, taskId, contextId, consumerTools };
  }
  const m = req.message;
  const part = m?.parts?.[0];
  if (Object.keys(req).some(k => k !== "message") ||
      !part || !Array.isArray(m.parts) || m.parts.length !== 1 || (m.role !== undefined && m.role !== "ROLE_USER") ||
      Object.keys(m).some(k => !["role", "parts", "messageId", "contextId", "taskId"].includes(k)) ||
      typeof part !== "object" || Object.keys(part).length !== 1) invalid();
  const input = "text" in part ? part.text : "data" in part ? part.data : invalid();
  return { input, messageId: m.messageId, contextId: m.contextId, taskId: m.taskId };
}

export class Messages {
  // Project-local, shared by handles obtained by slug, ID or client.agent().
  private readonly originals = new Map<string, Original>();

  original(taskId: string, contextId: string | undefined, name: string) {
    const original = this.originals.get(taskId);
    if (!original) return;
    if (!contextId) invalid();
    if (original.name !== name || original.contextId !== contextId)
      throw failure("version_mismatch", "VersionConflictError");
    return original;
  }

  clear() {
    this.originals.clear();
  }

  prepare(pin: Pin, req: NativeMessage, manifestHash?: string) {
    const { input, messageId = randomUUID(), contextId, taskId } = req;
    if ([messageId, taskId, contextId].some(id => id !== undefined && typeof id !== "string")) invalid();
    let body: string;
    try {
      body = JSON.stringify({ ...pin, messageId, input, contextId, taskId, manifestHash, consumerTools: req.consumerTools });
    } catch {
      invalid();
    }
    if (!validMessage(JSON.parse(body))) invalid();
    const matches = (original: Original) => original.name === pin.name &&
      original.bindingId === pin.bindingId && original.bindingRevision === pin.bindingRevision;
    if (taskId !== undefined) {
      const original = this.originals.get(taskId);
      if (!original || !matches(original) || original.contextId !== contextId)
        throw failure("version_mismatch", "VersionConflictError");
    }
    if (!taskId && contextId) {
      for (const original of this.originals.values())
        if (original.contextId === contextId && !matches(original))
          throw failure("version_mismatch", "VersionConflictError");
    }
    let expectedTask = taskId;
    let expectedContext = contextId;
    const decode = (data: string) => {
      let task: unknown;
      try { task = JSON.parse(data); }
      catch { throw failure("invalid_task", "ExecutionError"); }
      if (!validTask(task) || expectedTask !== undefined && task.taskId !== expectedTask ||
          expectedContext !== undefined && task.contextId !== expectedContext)
        throw failure("invalid_task", "ExecutionError");
      const previous = this.originals.get(task.taskId);
      if (previous && (!matches(previous) || previous.contextId !== task.contextId))
        throw failure("version_mismatch", "VersionConflictError");
      expectedTask = task.taskId;
      expectedContext = task.contextId;
      // Terminal tasks cannot be resumed. Keep unknown states pinned.
      if (/^(?:task_state_)?(?:completed|failed|canceled|cancelled|rejected)$/i.test(task.status))
        this.originals.delete(task.taskId);
      else this.originals.set(task.taskId, { ...pin, contextId: task.contextId, manifestHash });
      return task;
    };
    return { body, decode };
  }
}

export async function* events(response: Response, decode: (data: string) => NativeTask,
  signal?: AbortSignal): AsyncGenerator<NativeStreamEvent> {
  if (response.headers.get("content-type")?.split(";")[0]?.trim().toLowerCase() !== "text/event-stream") {
    await response.body?.cancel();
    throw failure("invalid_stream", "ExecutionError");
  }
  let seen = false;
  for await (const data of sseData(response, signal)) {
    signal?.throwIfAborted();
    const task = decode(data);
    seen = true;
    yield { kind: "task", task, raw: task };
  }
  if (!seen) throw failure("empty_stream", "ExecutionError");
}
