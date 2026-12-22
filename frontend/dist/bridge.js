// Connects the page to the Go side of the app (Wails bindings and events).
// Loaded before app.js. In a plain browser GV.native is false.
window.GV = (() => {
  const app = () => (window.go && window.go.main && window.go.main.App) || null;
  const rt = () => window.runtime || null;
  const call = (name) => (...a) => {
    const A = app();
    return A ? A[name](...a) : Promise.reject(new Error('Not running in the desktop app'));
  };
  const toB64 = async (data) => {
    let bytes;
    if (typeof data === 'string') bytes = new TextEncoder().encode(data);
    else if (data instanceof Blob) bytes = new Uint8Array(await data.arrayBuffer());
    else bytes = new Uint8Array(data);
    let s = '';
    for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode.apply(null, bytes.subarray(i, i + 0x8000));
    return btoa(s);
  };
  const GV = {
    get native() { return !!app(); },
    toB64,
    app: new Proxy({}, { get: (_, name) => call(name) }),
    on(event, fn) { const r = rt(); if (r) r.EventsOn(event, fn); },
    // Save dialog, logged to the case given; rejects when the user cancels.
    async save({ caseId, filename, data }) {
      const path = await call('SaveFile')(caseId, filename, await toB64(data));
      if (!path) throw new Error('Cancelled');
      return path;
    },
  };
  // Links meant for a new tab open in the system browser instead.
  document.addEventListener('click', (ev) => {
    const a = ev.target.closest && ev.target.closest('a[href^="http"]');
    if (!a || !rt()) return;
    ev.preventDefault();
    rt().BrowserOpenURL(a.href);
  }, true);
  return GV;
})();
