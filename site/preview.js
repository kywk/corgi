// The synthetic Demo reads its role from sessionStorage. Keep that state
// in this iframe only, even when the full Demo is open in the same tab.
(() => {
  const values = new Map([['corgi.demo.role', 'superadmin']]);
  Object.defineProperty(window, 'sessionStorage', {
    value: {
      getItem: (key) => values.get(key) ?? null,
      setItem: (key, value) => values.set(key, String(value)),
      removeItem: (key) => values.delete(key),
    },
  });
})();
