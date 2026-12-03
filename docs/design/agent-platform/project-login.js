// Prototype session only. No directory requests or passwords are retained.
const ProjectLogin = (() => {
  const key = 'corgi.prototype.session.v1';
  const loginPage = location.pathname.endsWith('/login.html');
  function getSession() {
    try { return sessionStorage.getItem(key) === 'demo'; } catch { return false; }
  }
  function setSession(on) {
    try {
      if (on) sessionStorage.setItem(key, 'demo');
      else sessionStorage.removeItem(key);
    } catch { /* File previews can disable browser storage. */ }
  }
  function enter() {
    setSession(true);
    location.replace(location.protocol === 'file:' ? 'project.html#local-demo' : 'project.html');
  }
  function logout() {
    setSession(false);
    location.replace('login.html');
  }
  const localEntry = location.protocol === 'file:' && location.hash === '#local-demo';
  if (localEntry && !loginPage) {
    setSession(true);
    if (getSession()) history.replaceState(null, '', location.pathname);
  }
  function requireLogin() {
    if (!loginPage && !getSession() && !localEntry) location.replace('login.html');
  }
  requireLogin();
  window.addEventListener('pageshow', requireLogin);
  return { enter, logout };
})();
