import { getSettings, saveSettings, call, targets } from './shared.js';
const $ = id => document.getElementById(id);
let s = await getSettings(), run = 0;
const say = (t, bad) => { $('state').className = bad ? 'bad' : 'dim'; $('state').textContent = t; };
$('server').value = s.server;
for (const k of ['types', 'minMB', 'skip']) { $(k).value = s[k]; $(k).addEventListener('change', async () => { s = await saveSettings({ [k]: k === 'minMB' ? Math.max(0, Number($(k).value) || 0) : $(k).value }); }); }
$('httpCookies').checked = s.httpCookies;
$('httpCookies').addEventListener('change', async () => { s = await saveSettings({ httpCookies: $('httpCookies').checked }); });
const page = () => chrome.tabs.create({ url: s.server + '/#downloads' });
$('open').addEventListener('click', page);
$('off').addEventListener('click', async () => { run++; s = await saveSettings({ key: '', library: '', auto: [] }); state(); });

async function state() {
  $('code').hidden = $('open').hidden = true; $('off').hidden = !s.key;
  if (!s.key) { say('Not connected.'); return; }
  try { say('Connected as ' + (await targets(s)).user + '.'); } catch (e) { say(e.message, true); }
}
$('con').addEventListener('submit', async e => {
  e.preventDefault();
  const mine = ++run;
  let u = $('server').value.trim();
  if (!/^https?:\/\//i.test(u)) u = 'https://' + u;
  try { u = new URL(u).origin; } catch { say('That is not an address.', true); return; }
  $('server').value = u; $('off').hidden = true;
  s = await saveSettings({ server: u, key: '', library: '', auto: [] });
  say('Asking the server…');
  try {
    const ua = navigator.userAgent, name = (/Edg\//.test(ua) ? 'Edge' : 'Chrome') + (/Windows/.test(ua) ? ' on Windows' : /Mac/.test(ua) ? ' on Mac' : /Linux/.test(ua) ? ' on Linux' : '');
    const form = 'application/x-www-form-urlencoded', [secret, code] = (await call(s, 'POST', '/api/pair/start', new URLSearchParams({ kind: 'browser', name }).toString(), form)).text.split('\n');
    $('code').textContent = code; $('code').hidden = $('open').hidden = false;
    say('On the server\'s page, under Downloads, type this code. It lasts 10 minutes.');
    while (mine === run) {
      await new Promise(r => setTimeout(r, 2000));
      if (mine !== run) return;
      const r = await call(s, 'POST', '/api/pair/poll', 'secret=' + secret, form);
      if (r.status === 200) { s = await saveSettings({ key: r.text.trim() }); await state(); return; }
    }
  } catch (err) { $('code').hidden = $('open').hidden = true; say(err.status === 410 ? 'The code has expired. Press Connect again.' : err.message + (/^https:/.test(u) && !err.status ? '. With a certificate the server made itself, open its page once in this browser and accept it, or use http://' : ''), true); }
});
state();
