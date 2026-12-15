import { CorgiApiError } from "./errors.js";

export interface Timing {
  intervalMs: number;
  timeoutMs: number;
  ttlMs: number;
  backoffMs: number;
  maxBackoffMs: number;
}

export function timing(options: Partial<Timing>): Timing {
  const result = {
    intervalMs: options.intervalMs ?? 30000,
    timeoutMs: options.timeoutMs ?? 5000,
    ttlMs: options.ttlMs ?? 90000,
    backoffMs: options.backoffMs ?? 5000,
    maxBackoffMs: options.maxBackoffMs ?? 60000,
  };
  for (const [name, value] of Object.entries(result)) {
    if (!Number.isFinite(value) || value <= 0 || value > 2147483647) throw RangeError(name);
  }
  return result;
}

// One in-flight request per lane. Race the deadline even for injected transports
// that ignore AbortSignal. Only the current lane may apply a completed response.
export class Poll<T> {
  private timer?: ReturnType<typeof setTimeout>;
  private active?: AbortController;
  private stopped = false;
  private failures = 0;

  constructor(
    private config: Timing,
    private read: (signal: AbortSignal) => Promise<T>,
    private apply: (value: T) => void,
    private failed: (err: unknown) => void,
  ) {}

  stop() {
    this.stopped = true;
    clearTimeout(this.timer);
    this.active?.abort();
  }

  async run() {
    if (this.stopped || this.active) return;
    const ctrl = (this.active = new AbortController());
    const deadline = setTimeout(() => ctrl.abort(), this.config.timeoutMs);
    let delay = this.config.intervalMs;
    let onAbort: () => void = () => {};
    try {
      const aborted = new Promise<never>((_, reject) => {
        onAbort = () => reject(ctrl.signal.reason);
        ctrl.signal.addEventListener("abort", onAbort, { once: true });
      });
      const result = await Promise.race([this.read(ctrl.signal), aborted]);
      if (this.stopped || ctrl.signal.aborted) return;
      this.apply(result);
      this.failures = 0;
    } catch (err) {
      if (this.stopped) return;
      this.failed(err);
      const retry = err instanceof CorgiApiError ? (err.retryAfterSeconds ?? 0) : 0;
      delay = Math.max(
        retry * 1000,
        Math.min(this.config.maxBackoffMs, this.config.backoffMs * 2 ** this.failures++),
      );
    } finally {
      ctrl.signal.removeEventListener("abort", onAbort);
      clearTimeout(deadline);
      this.active = undefined;
      if (!this.stopped) this.schedule(delay);
    }
  }

  private schedule(ms: number) {
    const chunk = Math.min(ms, 2147483647);
    this.timer = setTimeout(() => {
      if (ms > chunk) this.schedule(ms - chunk);
      else void this.run();
    }, chunk);
    this.timer.unref?.();
  }
}
