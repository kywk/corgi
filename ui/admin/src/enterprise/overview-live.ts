import { useEffect, useRef, useState } from 'react';
import { AdminError, describeAdminError } from '../api';

type Reader<T> = (signal: AbortSignal) => Promise<T>;
type State<T> = { read: Reader<T>; data?: T; updatedAt?: string; failure?: unknown; misses: number };
const interval = 15_000;

// One in-flight read per source. A hidden tab consumes no refresh cycles.
export function useLive<T>(read: Reader<T>, enabled: boolean, refresh: number, poll = true) {
  const [state, setState] = useState<State<T>>();
  const start = useRef(() => {});
  useEffect(() => {
    if (!enabled) return;
    let active: AbortController | undefined;
    let stopped = false;
    let timer: ReturnType<typeof setInterval> | undefined;
    async function load() {
      if (active || stopped || document.hidden) return;
      const controller = new AbortController();
      active = controller;
      const timeout = setTimeout(() => controller.abort(), interval - 500);
      try {
        const data = await read(controller.signal);
        controller.signal.throwIfAborted();
        if (active === controller) setState({ read, data, updatedAt: new Date().toISOString(), misses: 0 });
      } catch (failure) {
        if (active !== controller) return;
        const denied = failure instanceof AdminError && [401, 403, 404].includes(failure.status);
        if (denied) {
          stopped = true;
          clearInterval(timer);
        }
        setState(previous => {
          const last = !denied && previous?.read === read ? previous : undefined;
          return { read, failure, updatedAt: last?.updatedAt, misses: (last?.misses ?? 0) + 1 };
        });
      } finally {
        clearTimeout(timeout);
        if (active === controller) active = undefined;
      }
    }
    function pause() {
      clearInterval(timer);
      active?.abort();
      active = undefined;
    }
    function visibility() {
      pause();
      if (!document.hidden && !stopped) {
        void load();
        if (poll) timer = setInterval(load, interval);
      }
    }
    start.current = load;
    document.addEventListener('visibilitychange', visibility);
    visibility();
    return () => {
      stopped = true;
      pause();
      document.removeEventListener('visibilitychange', visibility);
    };
  }, [enabled, read, poll]);
  const previous = useRef(refresh);
  useEffect(() => {
    if (previous.current !== refresh) start.current();
    previous.current = refresh;
  }, [refresh]);
  const current = enabled && state?.read === read ? state : undefined;
  return {
    data: current?.data, updatedAt: current?.updatedAt, loading: enabled && !current,
    failure: current?.failure, error: current?.failure ? describeAdminError(current.failure) : undefined,
    stale: (current?.misses ?? 0) >= 2, reload: () => start.current(),
  };
}
