// ==UserScript==
// @name         Delos PS
// @namespace    delos-ps.un4ckn0wl3z
// @version      __VERSION__
// @description  Send the packages, ROMs and torrents you click to your Delos PS server instead of this computer.
// @match        *://*/*
// @run-at       document-start
// @noframes
// @icon         __SERVER__/icon.svg
// @downloadURL  __SERVER__/delos-ps.user.js
// @updateURL    __SERVER__/delos-ps.user.js
// @connect      __HOST__
// @grant        GM_xmlhttpRequest
// @grant        GM_getValue
// @grant        GM_setValue
// @grant        GM_registerMenuCommand
// @grant        GM_openInTab
// @grant        GM_cookie
// ==/UserScript==
/*
 * A click on a link to a package, ROM, archive, .torrent or magnet asks where on the server
 * it should go. Alt+click leaves it to the browser. The link goes to the server with this
 * page as Referer, the browser's name and the cookies of the link's site, so files behind
 * a sign-in work. Nothing is sent before you press Send, and only to the server below.
 */
(() => {
  'use strict';
  const SERVER = '__SERVER__';
  const TYPES = 'pkg elf zip 7z rar chd iso cso rvz pbp cue gdi cdi m3u nes unf fds sfc smc z64 n64 v64 gb gbc gba nds gg sms pce 32x torrent'.split(' ');
  if (location.origin === SERVER) return;
  const get = (k, d) => GM_getValue(k, d), set = (k, v) => GM_setValue(k, v);
  const parse = u => { try { return new URL(u, location.href); } catch (e) { return null; } };
  const nameOf = u => { const p = parse(u); if (!p) return ''; if (p.protocol === 'magnet:') return p.searchParams.get('dn') || 'magnet link'; const n = p.pathname.split('/').pop(); try { return decodeURIComponent(n); } catch (e) { return n; } };
  const extOf = n => (/\.([a-z0-9]{1,8})$/i.exec(n) || ['', ''])[1].toLowerCase();
  const wanted = a => { const p = parse(a.href); return !!p && (p.protocol === 'magnet:' || /^https?:$/.test(p.protocol) && (TYPES.includes(extOf(nameOf(a.href))) || TYPES.includes(extOf(a.download || '')))); };

  // ---- the server ----
  const call = (method, path, body, type) => new Promise((ok, no) => GM_xmlhttpRequest({
    method, url: SERVER + path, data: body, anonymous: true, timeout: 30000,
    headers: Object.assign(body === undefined ? {} : { 'Content-Type': type || 'application/json' }, get('key') ? { Authorization: 'Bearer ' + get('key') } : {}),
    onload: r => {
      let j = null; try { j = JSON.parse(r.responseText); } catch (e) { /* plain text */ }
      if (r.status === 401) { set('key', ''); no(new Error('This browser is not connected any more.')); return; }
      if (r.status >= 400) no(Object.assign(new Error((j && j.error) || r.responseText.slice(0, 200) || 'HTTP ' + r.status), { status: r.status }));
      else ok({ status: r.status, json: j, text: r.responseText });
    },
    onerror: () => no(new Error('The server can\'t be reached: ' + SERVER)), ontimeout: () => no(new Error('The server doesn\'t answer.')),
  }));
  // Over plain http anyone on the way could read them, so the cookies stay here unless told otherwise.
  const cookiesOK = () => /^https:/.test(SERVER) || get('httpCookies', false);
  const cookiesFor = url => new Promise(done => {
    if (!cookiesOK() || !/^https?:/.test(url)) { done([]); return; }
    const own = () => parse(url).hostname === location.hostname ? document.cookie.split('; ').filter(Boolean).map(c => { const i = c.indexOf('='); return { name: c.slice(0, i), value: c.slice(i + 1), domain: location.hostname, hostOnly: true, path: '/' }; }) : [];
    const t = setTimeout(() => done(own()), 3000);
    try {
      GM_cookie.list({ url }, (list, err) => { clearTimeout(t); done(err || !list ? own() : list.map(c => ({ name: c.name, value: c.value, domain: c.domain, hostOnly: !!c.hostOnly, path: c.path, secure: !!c.secure }))); });
    } catch (e) { clearTimeout(t); done(own()); }
  });

  // ---- what is drawn: in a closed shadow root, styled without <style>, so any site's rules allow it ----
  let root = null;
  const CSS = {
    back: 'position:fixed;inset:0;background:#0009;z-index:2147483647;display:grid;place-items:center;padding:14px', card: 'background:#151920;color:#d4d9e1;border:1px solid #2c3440;border-radius:12px;padding:18px;width:min(480px,100%);max-height:86vh;overflow:auto;font:15px/1.5 system-ui,sans-serif;box-sizing:border-box;display:grid;gap:12px;text-align:left',
    h: 'font-weight:600;color:#fff;font-size:16px', dim: 'color:#8b94a4;font-size:13px', bad: 'color:#ff7a7a;font-size:14px', row: 'display:flex;gap:9px;flex-wrap:wrap', list: 'display:grid;gap:5px;max-height:38vh;overflow:auto', line: 'display:flex;gap:8px;align-items:baseline;overflow-wrap:anywhere',
    in: 'background:#0b0d11;color:#fff;border:1px solid #2c3440;border-radius:7px;padding:8px 10px;font:inherit;width:100%;box-sizing:border-box', b: 'background:#1d232d;color:#d4d9e1;border:1px solid #2c3440;border-radius:7px;padding:8px 13px;font:inherit;cursor:pointer', p: 'background:#2b6fd6;color:#fff;border:1px solid #2b6fd6;border-radius:7px;padding:8px 13px;font:inherit;cursor:pointer',
    code: 'font-size:32px;letter-spacing:7px;color:#fff;text-align:center;font-weight:600', label: 'display:grid;gap:4px;color:#8b94a4;font-size:13px', pill: 'position:fixed;right:16px;bottom:16px;z-index:2147483646;background:#2b6fd6;color:#fff;border:0;border-radius:20px;padding:9px 15px;font:600 14px system-ui,sans-serif;cursor:pointer;box-shadow:0 2px 10px #0007',
    toast: 'position:fixed;left:50%;bottom:24px;transform:translateX(-50%);z-index:2147483647;background:#262d39;color:#fff;border:1px solid #3a4454;border-radius:9px;padding:10px 16px;font:14px system-ui,sans-serif;max-width:90vw',
  };
  const el = (tag, css, props, ...kids) => {
    const e = document.createElement(tag); e.style.cssText = CSS[css] || css || '';
    for (const [k, v] of Object.entries(props || {})) if (k.startsWith('on')) e.addEventListener(k.slice(2), ev => { if (ev.isTrusted) v(ev); }); else e[k] = v; // a page can't press our buttons
    e.append(...kids.flat().filter(k => k !== null && k !== undefined && k !== false)); return e;
  };
  const shadow = () => { if (!root || !root.host.isConnected) { const h = document.createElement('div'); root = h.attachShadow({ mode: 'closed' }); document.documentElement.append(h); } return root; };
  let open = null, stopPair = null;
  const close = () => { if (open) open.remove(); open = null; if (stopPair) stopPair(); };
  const show = (...kids) => { close(); open = el('div', 'back', { onclick: ev => { if (ev.target === open) close(); }, onkeydown: ev => { ev.stopPropagation(); if (ev.key === 'Escape') close(); } }, el('div', 'card', { role: 'dialog' }, ...kids)); shadow().append(open); return open; };
  const toast = text => { const t = el('div', 'toast', {}, text); shadow().append(t); setTimeout(() => t.remove(), 5000); };

  // ---- connecting: the script shows a code, you type it on the server's page ----
  async function connect(then) {
    const msg = el('div', 'dim', {}, 'Asking the server…'), code = el('div', 'code');
    show(el('div', 'h', {}, 'Connect to Delos PS'), msg, code, el('div', 'row', {}, el('button', 'p', { onclick: () => GM_openInTab(SERVER + '/#downloads', { active: true }) }, 'Open the server\'s page'), el('button', 'b', { onclick: close }, 'Cancel')));
    let on = true; stopPair = () => { on = false; stopPair = null; };
    try {
      const ua = navigator.userAgent, name = (/Edg\//.test(ua) ? 'Edge' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : 'Browser') + ' userscript';
      const [secret, c] = (await call('POST', '/api/pair/start', 'kind=browser&name=' + encodeURIComponent(name), 'application/x-www-form-urlencoded')).text.split('\n');
      if (!on) return;
      code.textContent = c; msg.textContent = 'On ' + SERVER.replace(/^https?:\/\//, '') + ', under Downloads, type this code. It lasts 10 minutes.';
      while (on) {
        await new Promise(r => setTimeout(r, 2000)); if (!on) return;
        const r = await call('POST', '/api/pair/poll', 'secret=' + secret, 'application/x-www-form-urlencoded');
        if (r.status === 200) { set('key', r.text.trim()); close(); toast('Connected to Delos PS.'); if (then) then(); return; }
      }
    } catch (e) { msg.style.cssText = CSS.bad; msg.textContent = e.status === 410 ? 'The code has expired. Connect again from the Tampermonkey menu.' : e.message; code.textContent = ''; }
  }

  // ---- sending ----
  async function ask(items, inBrowser) {
    if (!get('key')) { connect(() => ask(items, inBrowser)); return; }
    let T;
    try { T = (await call('GET', '/api/downloads/targets')).json; } catch (e) { if (!get('key')) connect(() => ask(items, inBrowser)); else toast(e.message); return; }
    const lib = el('select', 'in', {}, el('option', '', { value: '' }, 'By the file\'s name'), T.libraries.map(l => el('option', '', { value: l.id }, l.name)));
    lib.value = get('library', ''); if (lib.selectedIndex < 0) lib.value = '';
    const folder = el('input', 'in', { value: get('folder', ''), placeholder: 'optional, e.g. snes', autocomplete: 'off' });
    const fl = el('label', 'label', {}, 'Folder in it', folder), sync = () => { fl.style.display = lib.value ? 'grid' : 'none'; }; lib.addEventListener('change', sync); sync();
    const boxes = items.map(i => { const b = el('input', '', { type: 'checkbox', checked: items.length === 1 }); return { i, b, line: el('label', 'line', {}, items.length > 1 && b, i.name) }; });
    const err = el('div', 'bad');
    const go = el('button', 'p', { onclick: async () => {
      const list = boxes.filter(x => x.b.checked && !x.sent); err.textContent = ''; if (!list.length) { err.textContent = 'Tick at least one.'; return; }
      go.disabled = true; set('library', lib.value); set('folder', folder.value);
      let last = null;
      try {
        for (const x of list) {
          go.textContent = 'Sending ' + (list.indexOf(x) + 1) + ' of ' + list.length;
          last = (await call('POST', '/api/downloads', JSON.stringify({ url: x.i.url, name: x.i.file || '', library: lib.value, folder: lib.value ? folder.value : '', page: location.href, agent: navigator.userAgent, cookies: await cookiesFor(x.i.url) }))).json;
          x.sent = true; x.line.style.opacity = .5;
        }
        close(); toast((list.length > 1 ? list.length + ' links' : list[0].i.name) + ' → ' + last.library + (last.folder ? '/' + last.folder : ''));
      } catch (e) { err.textContent = e.message; go.disabled = false; go.textContent = 'Send'; }
    } }, 'Send');
    show(el('div', 'h', {}, 'Send to Delos PS'), el('div', 'list', {}, boxes.map(x => x.line)),
      items.length > 1 && el('div', 'row', {}, el('button', 'b', { onclick: () => { const on = !boxes.every(x => x.b.checked); boxes.forEach(x => { x.b.checked = on; }); } }, 'Tick all / none')),
      el('label', 'label', {}, 'Library', lib), fl, !cookiesOK() && el('div', 'dim', {}, 'The site\'s cookies are not sent, because the server\'s address is not https. Files behind a sign-in may fail.'), err,
      el('div', 'row', {}, go, inBrowser && el('button', 'b', { onclick: () => { close(); inBrowser(); } }, 'Let the browser do it'), el('button', 'b', { onclick: close }, 'Cancel')));
    go.focus();
  }
  const itemOf = a => ({ url: a.href, name: (a.download || nameOf(a.href) || a.textContent.trim() || a.href).slice(0, 200), file: a.download && /\.[a-z0-9]{1,8}$/i.test(a.download) ? a.download : '' });

  let armed = false, letGo = null;
  window.addEventListener('click', ev => {
    if (!ev.isTrusted || ev.button !== 0 || ev.altKey || ev.ctrlKey || ev.metaKey || ev.shiftKey) return;
    const a = ev.composedPath().find(n => n instanceof HTMLAnchorElement && n.href);
    if (!a || a === letGo || !(armed ? /^(https?|magnet):/.test(a.href) : get('catch', true) && get('key') && wanted(a))) return;
    armed = false; ev.preventDefault(); ev.stopImmediatePropagation();
    ask([itemOf(a)], () => { letGo = a; a.click(); letGo = null; });
  }, true);

  const linksHere = () => { const seen = new Set(), out = []; for (const a of [...document.querySelectorAll('a[href]')].slice(0, 5000)) if (!seen.has(a.href) && wanted(a)) { seen.add(a.href); out.push(itemOf(a)); } return out; };
  const page = () => { const l = linksHere(); if (l.length) ask(l); else toast('No links to packages, ROMs or torrents on this page.'); };
  let pill = null;
  const look = () => {
    const n = get('key') && get('pill', true) && !document.hidden ? linksHere().length : 0;
    if (pill) { pill.remove(); pill = null; }
    if (n) shadow().append(pill = el('button', 'pill', { onclick: page, title: 'Send links from this page to Delos PS' }, '↓ ' + n));
  };
  document.addEventListener('DOMContentLoaded', () => { look(); setTimeout(look, 2500); });

  const flip = (k, d, on, off) => () => { set(k, !get(k, d)); toast(get(k, d) ? on : off); look(); };
  GM_registerMenuCommand('Send links from this page…', page);
  GM_registerMenuCommand('Send the next link I click', () => { armed = true; toast('Click the link to send.'); });
  GM_registerMenuCommand('Ask when I click a file: on / off', flip('catch', true, 'Clicks on files ask where to send them.', 'Clicks go to the browser.'));
  GM_registerMenuCommand('Button on pages with files: on / off', flip('pill', true, 'The button is shown.', 'The button is hidden.'));
  if (/^http:/.test(SERVER)) GM_registerMenuCommand('Send cookies without https: on / off', flip('httpCookies', false, 'Cookies are sent, unencrypted.', 'Cookies stay in this browser.'));
  GM_registerMenuCommand('Connect to the server', () => connect(look));
})();
