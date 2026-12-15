import { AgentClient } from "./agent-client.js";
import { validateUrl } from "./http.js";
import type { A2AClientOptions } from "./types.js";

/** Standalone standard A2A transport. No Corgi handshake or directory. */
export class A2AClient {
  readonly #options: A2AClientOptions;

  constructor(options: A2AClientOptions = {}) {
    const { baseUrl, tokenProvider, fetch, allowInsecureHttp, retryPolicy, pollIntervalMs } =
      options;
    if (baseUrl !== undefined) validateUrl(baseUrl, !!allowInsecureHttp);
    this.#options = {
      baseUrl,
      tokenProvider,
      fetch,
      allowInsecureHttp,
      retryPolicy,
      pollIntervalMs,
    };
  }

  fromCardUrl(cardUrl: string): AgentClient {
    return new AgentClient({ ...this.#options, cardUrl });
  }

  fromHttpBaseUrl(httpBaseUrl: string): AgentClient {
    return new AgentClient({ ...this.#options, httpBaseUrl });
  }
}
