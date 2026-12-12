import { useLayoutEffect } from 'react';

let dirtyForms = 0;

export function confirmLeave() {
  return !dirtyForms || window.confirm('尚有未儲存的變更。確定要放棄並離開嗎？按「取消」留在原頁。');
}

function beforeUnload(event: BeforeUnloadEvent) {
  event.preventDefault();
  event.returnValue = true;
}

// Hash changes also cover browser history, scope pickers and programmatic navigation.
// Restore the address before any useRoute subscriber can mount the new page.
function guardRoute(event: HashChangeEvent) {
  if (confirmLeave()) return;
  window.history.replaceState(window.history.state, '', event.oldURL);
  event.stopImmediatePropagation();
}

export function useUnsavedChanges(dirty: boolean) {
  useLayoutEffect(() => {
    if (!dirty) return;
    if (++dirtyForms === 1) {
      window.addEventListener('beforeunload', beforeUnload);
      window.addEventListener('hashchange', guardRoute, true);
    }
    return () => {
      if (--dirtyForms === 0) {
        window.removeEventListener('beforeunload', beforeUnload);
        window.removeEventListener('hashchange', guardRoute, true);
      }
    };
  }, [dirty]);
}
