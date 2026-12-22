import { useCallback, useEffect, useState } from 'react';
import { flushSync } from 'react-dom';

let dirtyForms = 0;
const blocked = new Set<() => void>();

/** 有未儲存內容時擋下離開，並通知開啟中的表單顯示確認。 */
export function leaveBlocked(): boolean {
  if (!dirtyForms) return false;
  blocked.forEach((notify) => notify());
  return true;
}

function warn(event: BeforeUnloadEvent) {
  event.preventDefault();
}

/** 先解除保護再離開；狀態更新是非同步的，直接導覽仍會被擋下。 */
export function leaveAfter(clear: () => void, leave: () => void) {
  flushSync(clear);
  leave();
}

export function useUnsavedChanges(dirty: boolean, onBlocked: () => void) {
  useEffect(() => {
    if (!dirty) return;
    dirtyForms++;
    blocked.add(onBlocked);
    window.addEventListener('beforeunload', warn);
    return () => {
      dirtyForms--;
      blocked.delete(onBlocked);
      if (!dirtyForms) window.removeEventListener('beforeunload', warn);
    };
  }, [dirty, onBlocked]);
}

export interface LeaveGuard {
  leaving: boolean;
  setDirty: (dirty: boolean) => void;
  dismiss: () => void;
  stay: () => void;
}

/** 對話框內的表單共用：有未儲存內容時先確認，處理中不關閉。 */
export function useLeaveGuard(busy: boolean, onClose: () => void): LeaveGuard {
  const [dirty, setDirty] = useState(false);
  const [leaving, setLeaving] = useState(false);
  const ask = useCallback(() => setLeaving(true), []);
  useUnsavedChanges(dirty, ask);
  return {
    leaving,
    setDirty,
    stay: () => setLeaving(false),
    dismiss() {
      if (busy) return;
      if (dirty) setLeaving(true);
      else onClose();
    },
  };
}
