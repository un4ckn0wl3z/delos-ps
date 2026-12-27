import { getSettings, saveSettings, targets, listOf, extOf, nameOf, el } from './shared.js';
const $ = id => document.getElementById(id);
const [tab] = await chrome.tabs.query({ active: true, currentWindow: true });
let s = await getSettings();
const options = e => { if (e) e.preventDefault(); chrome.runtime.openOptionsPage(); };
$('options').addEventListener('click', options);
$('server').addEventListener('click', e => { e.preventDefault(); if (s.server) chrome.tabs.create({ url: s.server + '/#downloads' }); else options(); });
const send = m => chrome.runtime.sendMessage({ type: 'send', page: (tab && tab.url) || '', ...m });

if (!s.key) $('state').replaceChildren('Not connected yet. ', el('a', { href: '#', onclick: options }, 'Connect to your server'));
else {
  try {
    const t = await targets(s);
    $('library').append(el('option', { value: '' }, 'By the file\'s name'), ...t.libraries.map(l => el('option', { value: l.id }, l.name)));
    $('library').value = s.library;
    if ($('library').selectedIndex < 0) { $('library').value = ''; s = await saveSettings({ library: '' }); }
    $('state').textContent = 'Connected to ' + s.server.replace(/^https?:\/\//, '') + ' as ' + t.user;
    $('on').hidden = false;
  } catch (e) { $('state').className = 'bad'; $('state').textContent = e.message; }
}
$('catching').checked = s.catching; $('folder').value = s.folder;
const sync = () => { $('fl').hidden = !$('library').value; }; sync();
$('catching').addEventListener('change', async () => { s = await saveSettings({ catching: $('catching').checked }); });
$('library').addEventListener('change', async () => { sync(); s = await saveSettings({ library: $('library').value }); });
$('folder').addEventListener('input', async () => { s = await saveSettings({ folder: $('folder').value.trim() }); });
$('one').addEventListener('submit', async e => {
  e.preventDefault(); const url = $('link').value.trim();
  if (/^(https?|magnet):/i.test(url) && (await send({ url })).ok) $('link').value = '';
});

$('find').addEventListener('click', async () => {
  let found = [];
  try { found = (await chrome.scripting.executeScript({ target: { tabId: tab.id }, func: () => [...document.querySelectorAll('a[href]')].slice(0, 5000).map(a => ({ url: a.href, file: a.download || '' })) }))[0].result; } catch { /* the browser's own pages */ }
  const types = listOf(s.types), seen = new Set();
  found = found.filter(l => /^magnet:/i.test(l.url) || /^https?:/i.test(l.url) && (types.includes(extOf(nameOf(l.url))) || types.includes(extOf(l.file)))).filter(l => !seen.has(l.url) && seen.add(l.url));
  $('links').replaceChildren(...(found.length ? found.map(l => el('label', { className: 'c' }, Object.assign(el('input', { type: 'checkbox' }), { link: l }), l.file || nameOf(l.url))) : [el('div', { className: 'dim' }, 'None of the file types you send.')]));
  $('many').hidden = !found.length;
});
$('many').addEventListener('click', async () => {
  $('many').disabled = true;
  for (const b of $('links').querySelectorAll('input:checked')) if ((await send({ url: b.link.url, name: extOf(b.link.file) ? b.link.file : '' })).ok) b.closest('label').remove();
  $('many').disabled = false;
});

async function recent() {
  const { recent = [] } = await chrome.storage.local.get('recent');
  $('recent').replaceChildren(...(recent.length ? recent.slice(0, 12).map(r => el('div', {}, r.name, el('div', { className: r.ok ? 'dim' : 'bad' }, (r.ok ? '→ ' : 'Not sent: ') + r.note))) : [el('div', { className: 'dim' }, 'Nothing yet.')]));
}
recent();
chrome.storage.onChanged.addListener(c => { if (c.recent) recent(); });
