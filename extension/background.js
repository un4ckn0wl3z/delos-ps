// Takes over the browser's downloads. onDeterminingFilename fires once the answer is in, so the
// real name and size are known even for buttons, redirects and /download?id=… links. A download
// that is wanted is cancelled here and its final address goes to the server, with the page as
// Referer, the browser's name and the cookies of both sites.
import { getSettings, saveSettings, call, extOf, hostOf, nameOf, listOf, cookiesOK } from './shared.js';

const within = (url, hosts) => { const h = hostOf(url); return !!h && hosts.some(x => h === x || h.endsWith('.' + x)); };

async function wanted(item) {
  const s = await getSettings();
  if (!s.catching || !s.server || !s.key || item.byExtensionId || item.incognito) return null;
  const url = item.finalUrl || item.url;
  if (!/^https?:/i.test(url)) return null; // blob: and data: exist only in this browser
  if (new URL(url).origin === s.server) return null;
  const skip = listOf(s.skip);
  if (within(url, skip) || within(item.referrer, skip)) return null;
  const name = String(item.filename || '').split(/[\\/]/).pop() || nameOf(url), ext = extOf(name);
  // Going by the name, only take what the server can place; the rest stays a normal download.
  if (!listOf(s.types).includes(ext) || !s.library && !s.auto.includes(ext)) return null;
  if (s.minMB > 0 && item.totalBytes > 0 && item.totalBytes < s.minMB * 1e6) return null;
  return { url, name, page: item.referrer };
}

chrome.downloads.onDeterminingFilename.addListener((item, suggest) => {
  wanted(item).then(hit => {
    if (!hit) { suggest(); return; }
    chrome.downloads.cancel(item.id, () => {
      void chrome.runtime.lastError;
      chrome.downloads.erase({ id: item.id }, () => void chrome.runtime.lastError);
      try { suggest(); } catch { /* cancelled already */ }
    });
    send(hit);
  }, () => suggest());
  return true;
});

async function cookiesFor(urls) {
  const out = new Map();
  for (const url of new Set(urls.filter(u => /^https?:/i.test(u || '')))) {
    try { for (const c of await chrome.cookies.getAll({ url })) out.set([c.domain, c.path, c.name].join('|'), c); } catch { /* not allowed */ }
  }
  return [...out.values()].map(c => ({ name: c.name, value: c.value, domain: c.domain, hostOnly: c.hostOnly, path: c.path, secure: c.secure }));
}

// One at a time, so the list of recent ones isn't written over itself.
let chain = Promise.resolve();
const remember = r => (chain = chain.then(async () => {
  const { recent = [] } = await chrome.storage.local.get('recent');
  await chrome.storage.local.set({ recent: [r, ...recent.filter(x => x.id !== r.id)].slice(0, 30) });
}).catch(() => {}));

async function send({ url, name, page }) {
  const s = await getSettings(), id = crypto.randomUUID(), shown = name || nameOf(url) || hostOf(url);
  const r = { id, time: Date.now(), name: shown, url };
  try {
    const cookies = cookiesOK(s) && !url.startsWith('magnet:') ? await cookiesFor([url, page]) : [];
    const a = (await call(s, 'POST', '/api/downloads', JSON.stringify({ url, name: name || '', page: page || '', agent: navigator.userAgent, cookies, library: s.library, folder: s.library ? s.folder : '' }))).json;
    await remember({ ...r, ok: true, note: a.library + (a.folder ? '/' + a.folder : '') });
    note(id, 'To the server: ' + shown, a.library + (a.folder ? '/' + a.folder : ''));
    return { ok: true, note: a.library };
  } catch (e) {
    await remember({ ...r, ok: false, note: e.message });
    await chrome.storage.session.set({ ['f-' + id]: url });
    note('f-' + id, 'Not sent: ' + shown, e.message, /^https?:/i.test(url) ? [{ title: 'Download with the browser' }] : undefined);
    return { ok: false, note: e.message };
  }
}

function note(id, title, message, buttons) {
  chrome.notifications.create(id, { type: 'basic', iconUrl: 'icons/128.png', title: title.slice(0, 120), message: String(message).slice(0, 300), ...(buttons ? { buttons } : {}) }, () => void chrome.runtime.lastError);
}
chrome.notifications.onButtonClicked.addListener(async id => {
  const url = (await chrome.storage.session.get(id))[id];
  if (url) chrome.downloads.download({ url }); // started by an extension, so it isn't taken over again
  chrome.notifications.clear(id);
});

const menus = () => chrome.contextMenus.removeAll(() => {
  chrome.contextMenus.create({ id: 'send', title: 'Send to Delos PS', contexts: ['link'] });
  chrome.contextMenus.create({ id: 'browser', title: 'Download with the browser (skip Delos PS)', contexts: ['link'] });
});
chrome.contextMenus.onClicked.addListener((info, tab) => {
  const url = info.linkUrl || '';
  if (info.menuItemId === 'browser' && /^https?:/i.test(url)) chrome.downloads.download({ url });
  if (info.menuItemId === 'send' && /^(https?|magnet):/i.test(url)) send({ url, page: info.pageUrl || (tab && tab.url) });
});

async function badge() {
  const s = await getSettings(), off = !s.key || !s.catching;
  await chrome.action.setBadgeBackgroundColor({ color: '#6b7280' });
  await chrome.action.setBadgeText({ text: off ? 'off' : '' });
}
chrome.storage.onChanged.addListener(c => { if (c.settings) badge(); });
chrome.runtime.onInstalled.addListener(d => { menus(); badge(); if (d.reason === 'install') chrome.runtime.openOptionsPage(); });
chrome.runtime.onStartup.addListener(() => { menus(); badge(); });
chrome.runtime.onMessage.addListener((m, sender, reply) => {
  if (sender.id !== chrome.runtime.id || !m || m.type !== 'send' || !/^(https?|magnet):/i.test(m.url || '')) return false;
  send(m).then(reply);
  return true;
});
