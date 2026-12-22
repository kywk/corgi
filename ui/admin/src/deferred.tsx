import { lazy, useState, type ComponentType } from 'react';

/**
 * 延遲載入的畫面。預先載入完成後直接顯示，不經過 Suspense；
 * React 會延後 Suspense 內容約 300 毫秒，使用者會以為沒有反應。
 */
export function deferred<P extends object>(load: () => Promise<{ default: ComponentType<P> }>) {
  let ready: ComponentType<P> | undefined;
  const preload = async () => {
    const module = await load();
    ready = module.default;
    return module;
  };
  const Lazy = lazy(preload) as unknown as ComponentType<P>;
  function Deferred(props: P) {
    // 同一次開啟期間固定使用同一個元件，避免重新掛載而遺失輸入內容。
    const [Component] = useState<ComponentType<P>>(() => ready ?? Lazy);
    return <Component {...props} />;
  }
  return Object.assign(Deferred, { preload });
}

/** 畫面就緒後才載入，不與首頁資料競爭頻寬。 */
export function whenIdle(task: () => void): () => void {
  if ('requestIdleCallback' in window) {
    const id = requestIdleCallback(task, { timeout: 3_000 });
    return () => cancelIdleCallback(id);
  }
  const id = setTimeout(task, 500);
  return () => clearTimeout(id);
}
