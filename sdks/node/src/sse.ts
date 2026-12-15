import { CorgiApiError, parseApiError } from "./errors.js";
import type {
  StreamEvent,
  Task,
  TaskArtifactUpdateEvent,
  TaskStatusUpdateEvent,
} from "./types.js";

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function decodeStreamEvent(dataText: string): StreamEvent {
  let parsed: unknown;
  try {
    parsed = JSON.parse(dataText);
  } catch (err) {
    throw new CorgiApiError({
      statusCode: 200,
      code: "invalid_stream_event",
      message: "SSE event data is not valid JSON",
      retryable: false,
      rawBody: dataText,
      cause: err,
    });
  }

  if (!isRecord(parsed)) {
    throw new CorgiApiError({
      statusCode: 200,
      code: "invalid_stream_event",
      message: "SSE event JSON payload must be an object",
      retryable: false,
      rawBody: dataText,
    });
  }

  if ("error" in parsed && parsed.error !== undefined) {
    throw parseApiError(500, dataText);
  }

  if (isRecord(parsed.task)) {
    return {
      kind: "task",
      task: parsed.task as unknown as Task,
      raw: parsed,
    };
  }

  if (isRecord(parsed.artifactUpdate)) {
    return {
      kind: "artifactUpdate",
      artifactUpdate: parsed.artifactUpdate as unknown as TaskArtifactUpdateEvent,
      raw: parsed,
    };
  }

  if (isRecord(parsed.statusUpdate)) {
    return {
      kind: "statusUpdate",
      statusUpdate: parsed.statusUpdate as unknown as TaskStatusUpdateEvent,
      raw: parsed,
    };
  }

  throw new CorgiApiError({
    statusCode: 200,
    code: "unknown_stream_event",
    message: "SSE event did not contain task, artifactUpdate, or statusUpdate",
    retryable: false,
    rawBody: dataText,
  });
}

/**
 * Parses an A2A 1.0 HTTP+JSON `text/event-stream` response into an `AsyncGenerator<StreamEvent>`.
 */
export async function* parseSseStream(
  response: Response,
  signal?: AbortSignal,
): AsyncGenerator<StreamEvent, void, undefined> {
  for await (const data of sseData(response, signal)) yield decodeStreamEvent(data);
}

export async function* sseData(response: Response, signal?: AbortSignal) {
  const body = response.body;
  if (!body) {
    return;
  }

  const reader = body.getReader();
  const decoder = new TextDecoder("utf-8");
  let buffer = "";
  let dataLines: string[] = [];

  const flushEvent = (): string | undefined => {
    if (dataLines.length === 0) {
      return undefined;
    }
    const payload = dataLines.join("\n");
    dataLines = [];
    if (payload.trim().length === 0) {
      return undefined;
    }
    return payload;
  };

  try {
    while (true) {
      if (signal?.aborted) {
        throw signal.reason ?? new DOMException("The operation was aborted.", "AbortError");
      }

      const { value, done } = await reader.read();
      if (done) {
        break;
      }

      buffer += decoder.decode(value, { stream: true });

      // Process complete lines (supports \r\n, \n, and \r)
      let lineStart = 0;
      for (let i = 0; i < buffer.length; i++) {
        const ch = buffer[i];
        if (ch === "\n" || ch === "\r") {
          // If \r is at the very end of the chunk, wait for the next chunk in case \n follows
          if (ch === "\r" && i === buffer.length - 1) {
            break;
          }
          const line = buffer.slice(lineStart, i);
          if (ch === "\r" && buffer[i + 1] === "\n") {
            i++;
          }
          lineStart = i + 1;

          if (line === "") {
            const event = flushEvent();
            if (event) {
              yield event;
            }
          } else if (line.startsWith(":")) {
            // SSE comment line; ignore
          } else {
            const colonIndex = line.indexOf(":");
            const field = colonIndex === -1 ? line : line.slice(0, colonIndex);
            let fieldValue = colonIndex === -1 ? "" : line.slice(colonIndex + 1);
            if (fieldValue.startsWith(" ")) {
              fieldValue = fieldValue.slice(1);
            }
            if (field === "data") {
              dataLines.push(fieldValue);
            }
          }
        }
      }

      buffer = buffer.slice(lineStart);
    }

    // Flush any remaining decoder bytes and trailing buffered line
    buffer += decoder.decode();
    if (buffer.length > 0) {
      const trailingLines = buffer.split(/\r\n|\n|\r/);
      for (const line of trailingLines) {
        if (line === "") {
          const event = flushEvent();
          if (event) {
            yield event;
          }
        } else if (!line.startsWith(":")) {
          const colonIndex = line.indexOf(":");
          const field = colonIndex === -1 ? line : line.slice(0, colonIndex);
          let fieldValue = colonIndex === -1 ? "" : line.slice(colonIndex + 1);
          if (fieldValue.startsWith(" ")) {
            fieldValue = fieldValue.slice(1);
          }
          if (field === "data") {
            dataLines.push(fieldValue);
          }
        }
      }
    }

    const finalEvent = flushEvent();
    if (finalEvent) {
      yield finalEvent;
    }
  } finally {
    try {
      await reader.cancel();
    } catch {
      // ignore cancel errors on already closed stream
    }
    reader.releaseLock();
  }
}
