// Settings and the way to the server, shared by the worker, the popup and the options page.
export const TYPES = 'pkg elf zip 7z rar chd iso cso rvz pbp cue gdi cdi m3u nes unf fds sfc smc z64 n64 v64 gb gbc gba nds gg sms pce 32x torrent';
export const DEFAULTS = {
  server: '', key: '', catching: true,
  library: '', folder: '',   // '' = the server goes by the file's name
  auto: [],                  // the kinds of files it can place by name
  types: TYPES, minMB: 0, skip: '', httpCookies: false,
};
export const getSettings = async () => ({ ...DEFAULTS, ...(await chrome.storage.local.get('settings')).settings });
export const saveSettings = async patch => { const settings = { ...await getSettings(), ...patch }; await chrome.storage.local.set({ settings }); return settings; };
export const extOf = n => (/\.([a-z0-9]{1,8})$/i.exec(n || '') || ['', ''])[1].toLowerCase();
export const hostOf = u => { try { return new URL(u).hostname.toLowerCase(); } catch { return ''; } };
export const nameOf = u => {
  try {
    const p = new URL(u);
    if (p.protocol === 'magnet:') return p.searchParams.get('dn') || 'magnet link';
    const n = p.pathname.split('/').pop();
    try { return decodeURIComponent(n); } catch { return n; }
  } catch { return ''; }
};
export const listOf = t => String(t || '').toLowerCase().split(/[\s,;]+/).map(x => x.replace(/^\*?\./, '')).filter(Boolean);
// Over plain http anyone on the way could read them, so cookies stay here unless told otherwise.
export const cookiesOK = s => /^https:/.test(s.server) || s.httpCookies;

export async function call(s, method, path, body, type = 'application/json') {
  if (!s.server) throw new Error('Set the server\'s address in the options first.');
  let r;
  try {
    r = await fetch(s.server + path, { method, body, credentials: 'omit', cache: 'no-store', signal: AbortSignal.timeout(30000),
      headers: { ...(body === undefined ? {} : { 'Content-Type': type }), ...(s.key ? { Authorization: 'Bearer ' + s.key } : {}) } });
  } catch (e) {
    throw new Error(e.name === 'TimeoutError' ? 'The server doesn\'t answer.' : 'The server can\'t be reached: ' + s.server);
  }
  const text = await r.text();
  let json = null;
  try { json = JSON.parse(text); } catch { /* plain text */ }
  if (r.status === 401) throw Object.assign(new Error('This browser is not connected. Connect it in the options.'), { status: 401 });
  if (!r.ok) throw Object.assign(new Error((json && json.error) || text.slice(0, 200) || 'HTTP ' + r.status), { status: r.status });
  return { status: r.status, json, text };
}

export async function targets(s) {
  const t = (await call(s, 'GET', '/api/downloads/targets')).json;
  await saveSettings({ auto: t.auto });
  return t;
}

export function el(tag, props, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) if (k.startsWith('on')) e.addEventListener(k.slice(2), v); else if (k === 'list') e.setAttribute(k, v); else e[k] = v;
  e.append(...kids.flat().filter(k => k !== null && k !== undefined && k !== false));
  return e;
}
