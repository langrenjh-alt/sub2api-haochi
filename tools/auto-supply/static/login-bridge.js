// Loaded on Sub2's native /login HTML. Only an explicit workbench return starts this bridge.
(() => {
  'use strict';
  if (new URLSearchParams(location.search).get('auto_supply') !== '1') return;
  let lastToken = '', running = false, failures = 0;
  const timer = setInterval(connect, 500);
  async function connect() {
    if (running) return;
    const token = localStorage.getItem('auth_token');
    if (!token || token === lastToken) return;
    running = true;
    lastToken = token;
    try {
      const r = await fetch('/auto-supply/api/session', {
        method: 'POST', credentials: 'same-origin',
        headers: {'Authorization':'Bearer '+token,'Content-Type':'application/json','X-Panel-Request':'1'},
        body: '{}'
      });
      if (r.ok) {
        clearInterval(timer);
        location.replace('/auto-supply/');
      } else if (r.status === 403) {
        clearInterval(timer);
        location.replace('/auto-supply/forbidden');
      } else if (r.status >= 500 && failures++ < 2) {
        setTimeout(() => { lastToken = ''; }, 3000);
      }
    } catch {
      if (failures++ < 2) setTimeout(() => { lastToken = ''; }, 3000);
    } finally {
      running = false;
    }
  }
  connect();
})();
