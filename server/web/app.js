'use strict';
// Everything shown comes from files and torrents, so text goes in as text, never as HTML.
const $ = s => document.querySelector(s);
function el(tag, props, ...kids) {
  const e = document.createElement(tag);
  for (const [k, v] of Object.entries(props || {})) {
    if (k === 'class') e.className = v;
    else if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
    else if (k in e && k !== 'list') e[k] = v;
    else e.setAttribute(k, v);
  }
  for (const k of kids.flat()) if (k !== null && k !== undefined && k !== false) e.append(k);
  return e;
}
const size = n => { const u = ['B', 'KB', 'MB', 'GB', 'TB']; let i = 0; while (n >= 1000 && i < 4) { n /= 1000; i++; } return (i > 1 ? n.toFixed(1) : Math.round(n)) + ' ' + u[i]; };
const when = t => t ? new Date(t * 1000).toLocaleString([], { dateStyle: 'medium', timeStyle: 'short' }) : 'never';
let toastT;
function toast(m) { const t = $('#toast'); t.textContent = m; t.classList.add('on'); clearTimeout(toastT); toastT = setTimeout(() => t.classList.remove('on'), 4500); }

async function api(path, body, method) {
  const o = { method: method || (body === undefined ? 'GET' : 'POST') };
  if (body !== undefined) { o.body = JSON.stringify(body); o.headers = { 'Content-Type': 'application/json' }; }
  let r;
  try { r = await fetch(path, o); } catch (e) { throw new Error('The server can\'t be reached.'); }
  const j = await r.json().catch(() => ({}));
  if (r.status === 401 && path !== 'api/login') { me = null; login(); throw new Error('Please sign in.'); }
  if (!r.ok) throw new Error(j.error || 'HTTP ' + r.status);
  return j;
}
// Runs an action from a button: busy while it lasts, its error in a toast.
const act = (fn, done) => async ev => {
  const b = ev.currentTarget instanceof HTMLFormElement ? ev.currentTarget.querySelector('button[type=submit]') : ev.currentTarget;
  if (ev.type === 'submit') ev.preventDefault();
  b.disabled = true;
  try { const r = await fn(ev); if (done) toast(typeof done === 'function' ? done(r) : done); } catch (e) { toast(e.message); }
  b.disabled = false;
};

let me = null, page = '', timer = 0, run = 0;
const pages = {
  library: ['Library', libraryPage], consoles: ['Consoles', consolesPage], activity: ['Activity', activityPage],
  torrents: ['Torrents', torrentsPage, () => me.downloader], admin: ['Admin', adminPage, () => me.admin], logs: ['Logs', logsPage, () => me.admin],
};

function login() {
  clearInterval(timer);
  $('#nav').replaceChildren(); $('#who').replaceChildren();
  const u = el('input', { autocomplete: 'username', required: true }), p = el('input', { type: 'password', autocomplete: 'current-password', required: true });
  $('#main').replaceChildren(el('form', { class: 'login', onsubmit: act(async () => { await api('api/login', { username: u.value, password: p.value }); start(); }) },
    el('h2', {}, 'Sign in'), el('label', { class: 'f' }, 'Username', u), el('label', { class: 'f' }, 'Password', p), el('button', { type: 'submit', class: 'primary' }, 'Sign in')));
  u.focus();
}

async function start() {
  try { me = await api('api/me'); } catch (e) { if (me !== null) toast(e.message); return; }
  $('#who').replaceChildren(el('button', { onclick: () => go('account') }, me.user));
  go(location.hash.slice(1) || 'library');
}
async function go(p) {
  if (!me) return;
  if (p !== 'account' && (!pages[p] || (pages[p][2] && !pages[p][2]()))) p = 'library';
  page = p; clearInterval(timer); const mine = ++run;
  if (location.hash.slice(1) !== p) history.replaceState(null, '', '#' + p);
  $('#nav').replaceChildren(...Object.entries(pages).filter(([, v]) => !v[2] || v[2]()).map(([k, v]) => el('button', { class: k === p ? 'on' : '', 'aria-current': k === p ? 'page' : 'false', onclick: () => go(k) }, v[0])));
  const box = el('div');
  $('#main').replaceChildren(box);
  try { await (p === 'account' ? accountPage : pages[p][1])(box); } catch (e) { if (mine === run && me) box.append(el('p', { class: 'bad' }, e.message)); }
}
window.addEventListener('hashchange', () => go(location.hash.slice(1)));
const every = (ms, f) => { const mine = run; timer = setInterval(() => { if (mine === run && !document.hidden) f().catch(() => {}); }, ms); };

const warnings = { incomplete: 'incomplete', sparse: 'may still be downloading', downloading: 'still downloading' };
const kinds = { game: 'Game', patch: 'Update', dlc: 'Add-on', other: 'Other', app: 'App folder', payload: 'Payload', rom: 'ROM' };
function group(items) {
  const m = new Map();
  for (const it of items) { const k = it.kind === 'rom' ? it.id : it.platform + (it.kind === 'app' || it.homebrew ? it.library + it.title : '') + (it.title_id || it.id); if (!m.has(k)) m.set(k, []); m.get(k).push(it); }
  return [...m.values()].map(list => ({ list, main: list.find(x => x.kind === 'game') || list[0], icon: list.find(x => x.has_icon) }));
}
const cover = g => g.icon ? el('img', { class: 'cover', loading: 'lazy', alt: '', src: 'api/icon/' + g.icon.id }) : el('div', { class: 'cover' });

async function libraryPage(box) {
  const d = await api('api/library');
  const q = el('input', { type: 'search', placeholder: 'Search by name or title ID', 'aria-label': 'Search' });
  const plats = [...new Set(d.items.map(i => i.platform).filter(Boolean))].sort();
  const plat = el('select', { 'aria-label': 'Platform' }, el('option', { value: '' }, 'All systems'), plats.map(t => el('option', { value: t }, t)));
  const sortOf = i => i.kind === 'rom' ? 'r' : i.homebrew ? 'h' : 'g';
  const sort = el('select', { 'aria-label': 'Kind' }, [['', 'Everything'], ['g', 'Games'], ['h', 'Homebrew'], ['r', 'ROMs']].map(([v, t]) => el('option', { value: v }, t)));
  const lib = el('select', { 'aria-label': 'Library' }, el('option', { value: '' }, 'All libraries'), d.libraries.map(l => el('option', { value: l.id }, l.name)));
  const out = el('div'), detail = el('div', { style: 'scroll-margin-top:70px' });
  let shown = 120;
  const draw = () => {
    const s = q.value.trim().toLowerCase();
    const gs = group(d.items.filter(i => (!plat.value || i.platform === plat.value) && (!lib.value || i.library === lib.value) && (!sort.value || sort.value === sortOf(i))))
      .filter(g => !s || g.list.some(i => (i.title + ' ' + i.title_id + ' ' + i.file).toLowerCase().includes(s)));
    out.replaceChildren(gs.length ? el('div', { class: 'games' }, gs.slice(0, shown).map(g => el('button', { class: 'game', onclick: () => open(g) }, cover(g),
      el('div', { class: 't' }, el('b', {}, g.main.title), el('div', { class: 'small dim' }, g.main.platform && el('span', { class: 'badge' }, g.main.platform), g.main.homebrew && el('span', { class: 'badge h' }, g.main.kind === 'payload' ? 'Payload' : 'Homebrew'), size(g.list.reduce((a, i) => a + i.size, 0))),
        g.list.some(i => i.warning) && el('div', { class: 'small warn' }, warnings[g.list.find(i => i.warning).warning])))))
      : el('p', { class: 'empty' }, d.items.length ? 'Nothing matches.' : me.admin ? 'Nothing here yet. Add a folder under Admin.' : 'Nothing here yet.'));
    if (gs.length > shown) out.append(el('p', {}, el('button', { onclick: () => { shown += 240; draw(); } }, 'Show more (' + (gs.length - shown) + ' left)')));
  };
  const open = g => {
    const pic = g.main.has_pic ? g.main : g.list.find(i => i.has_pic);
    detail.replaceChildren(el('section', { class: 'panel' }, el('div', { class: 'hero' + (pic ? ' pic' : '') }, pic && el('img', { class: 'back', alt: '', src: 'api/pic/' + pic.id, onerror: ev => { ev.target.parentNode.classList.remove('pic'); ev.target.remove(); } }),
      el('div', { class: 'grow' }, el('h2', {}, g.main.title), el('div', { class: 'small' }, [g.main.platform, g.main.homebrew && 'Homebrew', g.main.kind !== 'app' && g.main.kind !== 'rom' && g.main.title_id, g.main.year].filter(Boolean).join(' · '))), el('button', { onclick: () => detail.replaceChildren() }, 'Close')),
      aboutBox(g.main, () => go('library')),
      el('div', { class: 'list' }, g.list.map(i => el('div', {}, el('div', { class: 'grow' }, el('span', { class: 'badge' }, kinds[i.kind]), (i.kind === 'dlc' ? i.title + ' ' : '') + (i.version || ''),
        el('div', { class: 'small dim' }, i.file)), i.warning && el('span', { class: 'small warn' }, warnings[i.warning]), el('span', { class: 'dim' }, size(i.size))))),
      el('p', { class: 'small dim' }, ({ payload: 'To run it, open', app: 'To copy it to /data/homebrew, open', rom: 'To download it and choose the folder, open' }[g.main.kind] || 'To install, open') + ' the Delos PS page of your console.')));
    detail.scrollIntoView({ block: 'start' });
  };
  [q, plat, sort, lib].forEach(x => x.addEventListener('input', () => { shown = 120; draw(); }));
  box.append(el('div', { class: 'row' }, el('div', { class: 'grow' }, Object.assign(q, { style: 'width:100%' })), plat, d.items.some(i => sortOf(i) !== 'g') && sort, d.libraries.length > 1 && lib), el('div', { style: 'margin-top:14px' }, detail), out);
  draw();
}

// Story, year and the rest, and for admins a way to correct a wrong match.
function aboutBox(it, again) {
  const box = el('div');
  if (it.kind !== 'rom' && (it.kind !== 'game' || it.homebrew)) return box;
  const load = async () => {
    const m = await api('api/meta/' + it.id);
    const facts = [m.year, m.maker, (m.genres || []).join(', '), m.score && m.score + '/100'].filter(Boolean).join(' · ');
    const fix = el('div');
    const choose = async () => {
      const q = el('input', { type: 'search', value: m.name || it.title, 'aria-label': 'Name on IGDB' }), res = el('div', { style: 'margin-top:10px' });
      const use = b => act(async () => { await api('api/admin/meta/' + it.id, b); again(); });
      fix.replaceChildren(el('form', { class: 'row', onsubmit: act(async () => {
        const r = await api('api/admin/meta/search?id=' + it.id + '&q=' + encodeURIComponent(q.value));
        res.replaceChildren(r.games.length ? el('div', { class: 'list' }, r.games.map(g => el('div', {}, el('div', { class: 'grow' }, g.name + (g.year ? ' (' + g.year + ')' : '')), el('button', { type: 'button', onclick: use({ igdb: g.igdb }) }, 'Use')))) : el('p', { class: 'dim' }, 'IGDB has nothing by that name.'));
      }) }, el('div', { class: 'grow' }, q), el('button', { type: 'submit' }, 'Search IGDB'), el('button', { type: 'button', onclick: use({ auto: true }) }, 'Look again by itself'), el('button', { type: 'button', onclick: use({ igdb: 0 }) }, 'None of them')), res);
      q.focus();
    };
    box.replaceChildren(...[facts && el('p', { class: 'dim', style: 'margin:0 0 8px' }, facts), m.summary && el('p', { style: 'margin:0 0 8px;max-width:75ch;white-space:pre-line' }, m.summary),
      m.url && el('p', { class: 'small', style: 'margin:0 0 8px' }, el('a', { href: m.url, target: '_blank', rel: 'noopener noreferrer' }, 'From IGDB')),
      me.admin && m.can && el('p', { style: 'margin:0' }, el('button', { onclick: choose }, m.igdb ? 'Wrong game?' : 'Find it on IGDB')), fix].filter(Boolean));
  };
  load().catch(() => {});
  return box;
}

async function consolesPage(box) {
  const code = el('input', { class: 'code', inputMode: 'numeric', autocomplete: 'one-time-code', maxLength: 7, required: true, 'aria-label': 'Code from the console' }), list = el('div');
  const load = async () => {
    const d = (await api('api/devices')).devices;
    list.replaceChildren(d.length ? el('div', { class: 'list' }, d.map(x => el('div', {}, el('div', { class: 'grow' }, x.name, el('div', { class: 'small dim' }, 'Paired ' + when(x.created) + ' · last seen ' + when(x.lastSeen))),
      el('button', { class: 'danger', onclick: act(async () => { if (!confirm('Remove ' + x.name + '? It has to pair again to use the library.')) return; await api('api/devices/' + x.id, undefined, 'DELETE'); await load(); }) }, 'Remove')))) : el('p', { class: 'empty' }, 'No console yet.'));
  };
  box.append(el('section', {}, el('h2', {}, 'Pair a console'), el('p', { class: 'dim' }, 'Send the delos-ps payload to the console, open its page, enter this server\'s address and press Pair. Type the code it shows here.'),
    el('form', { class: 'row', onsubmit: act(async () => { const r = await api('api/devices', { code: code.value }); code.value = ''; await load(); return r; }, r => r.name + ' is paired.') }, code, el('button', { type: 'submit', class: 'primary' }, 'Pair'))),
    el('section', {}, el('h2', {}, 'Your consoles'), list));
  await load();
}

async function activityPage(box) {
  const now = el('div'), past = el('div');
  const load = async () => {
    const [t, h] = await Promise.all([api('api/transfers'), api('api/history')]);
    const live = t.transfers.filter(x => x.open || (x.got < x.size && Date.now() / 1000 - x.active < 600));
    now.replaceChildren(live.length ? el('div', { class: 'list' }, live.map(x => el('div', {}, el('div', { class: 'grow' }, x.title, el('div', { class: 'small dim' }, (me.admin ? x.user + ' · ' : '') + 'by ' + x.route + ' · ' + size(x.got) + ' of ' + size(x.size) + ' · ' + size(x.speed) + '/s · ' + x.requests + ' requests' + (x.open ? '' : ' · waiting for the console')),
      el('div', { class: 'bar' }, el('i', { style: 'width:' + (100 * x.got / x.size).toFixed(1) + '%' }))),
      el('button', { class: 'danger', onclick: act(async () => { if (!confirm('Cancel ' + x.title + '? The console may keep a failed entry under Downloads; delete it there.')) return; await api('api/transfers/' + x.key + '/cancel', {}); await load(); }) }, 'Cancel')))) : el('p', { class: 'empty' }, 'Nothing is downloading.'));
    past.replaceChildren(h.history.length ? el('div', { class: 'list' }, h.history.slice(0, 100).map(x => el('div', {}, el('div', { class: 'grow' }, x.title + ' ', el('span', { class: 'badge' }, kinds[x.kind] + ' ' + x.version), el('div', { class: 'small dim' }, when(x.t) + ' · ' + (me.admin ? x.user + ' · ' : '') + (x.console || 'console') + ' · by ' + x.route)),
      x.finished ? el('span', { class: 'good small' }, 'all sent') : x.cancelled ? el('span', { class: 'dim small' }, 'cancelled') : el('span', { class: 'dim small' }, 'not finished')))) : el('p', { class: 'empty' }, 'No installs yet.'));
  };
  box.append(el('section', {}, el('h2', {}, 'Downloading now'), now), el('section', {}, el('h2', {}, 'Installs'), past));
  await load(); every(3000, load);
}

async function torrentsPage(box) {
  const libs = (await api('api/library')).libraries, list = el('div');
  const lib = el('select', {}, libs.map(l => el('option', { value: l.id }, l.name))), mag = el('input', { placeholder: 'magnet:?…' }), file = el('input', { type: 'file', accept: '.torrent' });
  const load = async () => {
    const d = await api('api/torrents');
    list.replaceChildren(d.error ? el('p', { class: 'warn' }, d.error) : d.torrents.length ? el('div', { class: 'list' }, d.torrents.map(t => el('div', {}, el('div', { class: 'grow' }, t.name,
      el('div', { class: 'small dim' }, t.status + ' · ' + size(t.done) + ' of ' + size(t.size) + ' · ↓ ' + size(t.down) + '/s ↑ ' + size(t.up) + '/s · ratio ' + t.ratio.toFixed(2)), t.message && el('div', { class: 'small warn' }, t.message),
      t.done < t.size && el('div', { class: 'bar' }, el('i', { style: 'width:' + (100 * t.done / t.size).toFixed(1) + '%' }))),
      me.admin && [[t.status === 'stopped' || t.status === 'finished' ? 'start' : 'stop'], ['remove', 'Take “' + t.name + '” off rtorrent\'s list? Its files stay on the disk, but it stops seeding.']].map(([a, ask]) =>
        el('button', { class: a === 'remove' ? 'danger' : '', onclick: act(async () => { if (ask && !confirm(ask)) return; await api('api/admin/torrents/' + t.hash, { action: a }); await load(); }) }, a[0].toUpperCase() + a.slice(1)))))) : el('p', { class: 'empty' }, 'No torrents in your libraries.'));
  };
  const b64 = f => new Promise((ok, no) => { const r = new FileReader(); r.onload = () => ok(r.result.split(',')[1]); r.onerror = () => no(new Error('The file can\'t be read.')); r.readAsDataURL(f); });
  box.append(el('section', {}, el('h2', {}, 'Add a torrent'), el('form', { class: 'row', onsubmit: act(async () => {
    await api('api/torrents', { library: lib.value, magnet: mag.value, file: !mag.value && file.files[0] ? await b64(file.files[0]) : '' }); mag.value = ''; file.value = ''; await load();
  }, 'Added.') }, el('label', { class: 'f' }, 'Into', lib), el('label', { class: 'f grow' }, 'Magnet link', mag), el('label', { class: 'f' }, 'or a .torrent file', file), el('button', { type: 'submit', class: 'primary' }, 'Add'))),
    el('section', {}, el('h2', {}, 'Torrents in the libraries'), list));
  await load(); every(5000, load);
}

async function accountPage(box) {
  const a = el('input', { type: 'password', autocomplete: 'current-password', required: true }), b = el('input', { type: 'password', autocomplete: 'new-password', minLength: 6, required: true });
  box.append(el('section', {}, el('h2', {}, me.user), el('form', { class: 'row', onsubmit: act(async () => { await api('api/me/password', { old: a.value, new: b.value }); a.value = b.value = ''; }, 'Password changed. Other browsers were signed out.') },
    el('label', { class: 'f' }, 'Current password', a), el('label', { class: 'f' }, 'New password', b), el('button', { type: 'submit' }, 'Change')),
    el('p', {}, el('button', { onclick: act(async () => { await api('api/logout', {}); me = null; login(); }) }, 'Sign out')), el('p', { class: 'small dim' }, 'Delos PS ' + me.version)));
}

async function adminPage(box) {
  const parts = await Promise.all([api('api/admin/overview'), api('api/admin/libraries'), api('api/admin/users'), api('api/admin/settings'), api('api/admin/tls'), api('api/admin/meta')]);
  const [o, L, U, S, T, M] = parts, again = () => go('admin');
  const card = (k, v, s) => el('div', { class: 'card' }, el('span', { class: 'small dim' }, k), el('b', {}, v), s && el('span', { class: 'small dim' }, s));
  box.append(el('div', { class: 'cards' }, card('Items', o.packages, size(o.bytes)), card('Consoles', o.consoles), card('Users', o.users), ...o.disks.map(d => card('Free, ' + d.name, size(d.free), 'of ' + size(d.total))), card('Version', o.version, 'up since ' + when(o.started))));

  const up = o.update;
  box.append(el('section', {}, el('h2', {}, 'Updates'), el('div', { class: 'row' }, el('div', { class: 'grow' }, up.available ? 'Version ' + up.latest.version + ' is out.' : up.error ? 'Last check failed: ' + up.error : up.lastCheck ? 'Up to date, checked ' + when(up.lastCheck) + '.' : 'Not checked yet.'),
    el('button', { onclick: act(async () => { await api('api/admin/update/check', {}); again(); }) }, 'Check now'), up.available && el('button', { class: 'primary', onclick: act(async () => { await api('api/admin/update/install', {}); }, 'Installing. The server restarts by itself.') }, 'Install'),
    el('button', { onclick: act(async () => { if (confirm('Restart the server? Installs running now resume by themselves only on the proxy route.')) await api('api/admin/restart', {}); }) }, 'Restart'))));

  const lh = el('select', {}, el('option', { value: '' }, 'Games'), el('option', { value: 'homebrew' }, 'Homebrew'), el('option', { value: 'roms' }, 'ROMs'));
  const ln = el('input', { required: true, placeholder: 'Games' }), lp = el('input', { required: true, placeholder: '/home/you/torrents/rtorrent' });
  box.append(el('section', {}, el('h2', {}, 'Libraries'), L.libraries.length ? el('div', { class: 'list' }, L.libraries.map(l => el('div', {}, el('div', { class: 'grow' }, l.name, el('div', { class: 'small dim' }, l.path)),
    el('select', { 'aria-label': 'What ' + l.name + ' holds', onchange: act(async ev => { const t = ev.target.value; if (t === 'homebrew' && !confirm('Mark ' + l.name + ' as homebrew? Payloads and app folders in it can then be run on every console that sees this library.')) { again(); return; } await api('api/admin/libraries/' + l.id, { type: t }); again(); }) }, [['', 'Games'], ['homebrew', 'Homebrew'], ['roms', 'ROMs']].map(([v, t]) => el('option', { value: v, selected: v === l.type }, t))),
    el('button', { class: 'danger', onclick: act(async () => { if (!confirm('Take ' + l.name + ' off the list? The files stay.')) return; await api('api/admin/libraries/' + l.id, undefined, 'DELETE'); again(); }) }, 'Remove')))) : el('p', { class: 'empty' }, 'No folder yet.'),
    el('form', { class: 'row', style: 'margin-top:12px', onsubmit: act(async () => { await api('api/admin/libraries', { name: ln.value, path: lp.value, type: lh.value }); again(); }) }, el('label', { class: 'f' }, 'Name', ln), el('label', { class: 'f' }, 'Holds', lh), el('label', { class: 'f grow' }, 'Folder on the server', lp), el('button', { type: 'submit', class: 'primary' }, 'Add'),
      el('button', { type: 'button', onclick: act(async () => { await api('api/admin/rescan', {}); again(); }) }, 'Scan again')),
    L.skipped.length > 0 && el('details', { style: 'margin-top:12px' }, el('summary', {}, L.skipped.length + ' files could not be read'), el('div', { class: 'small dim' }, L.skipped.map(s => el('div', {}, s.file + ': ' + s.reason))))));

  const un = el('input', { required: true, autocomplete: 'off' }), upw = el('input', { type: 'password', autocomplete: 'new-password', placeholder: 'empty = made up for you' });
  const shown = el('p', { class: 'good' });
  const user = u => {
    const set = b => act(async () => { const r = await api('api/admin/users/' + encodeURIComponent(u.name), b()); if (r.password) { shown.textContent = 'New password for ' + u.name + ': ' + r.password; return; } again(); });
    const boxes = L.libraries.map(l => el('label', { class: 'c' }, el('input', { type: 'checkbox', value: l.id, checked: !u.libraries || u.libraries.includes(l.id) }), l.name));
    return el('div', {}, el('div', { class: 'grow' }, u.name + ' ', u.admin && el('span', { class: 'badge' }, 'admin'), u.downloader && !u.admin && el('span', { class: 'badge' }, 'may add torrents'), el('div', { class: 'small dim' }, 'last seen ' + when(u.lastSeen) + ' · ' + U.devices.filter(d => d.user === u.name).length + (U.devices.filter(d => d.user === u.name).length === 1 ? ' console' : ' consoles')),
      !u.admin && L.libraries.length > 1 && el('details', {}, el('summary', { class: 'small' }, 'Libraries'), boxes, el('button', { onclick: set(() => { const ids = boxes.map(b => b.firstChild).filter(b => b.checked).map(b => b.value); return ids.length === boxes.length ? { allLibraries: true } : { libraries: ids }; }) }, 'Save'))),
      !u.admin && el('button', { onclick: set(() => ({ downloader: !u.downloader })) }, u.downloader ? 'No torrents' : 'Allow torrents'),
      el('button', { onclick: set(() => ({ admin: !u.admin })) }, u.admin ? 'Not admin' : 'Make admin'),
      el('button', { onclick: ev => { if (confirm('Make a new password for ' + u.name + '? They are signed out everywhere; consoles stay paired.')) set(() => ({ password: '' }))(ev); } }, 'New password'),
      u.name !== me.user && el('button', { class: 'danger', onclick: act(async () => { if (!confirm('Delete ' + u.name + ' and their consoles?')) return; await api('api/admin/users/' + encodeURIComponent(u.name), undefined, 'DELETE'); again(); }) }, 'Delete'));
  };
  box.append(el('section', {}, el('h2', {}, 'Users'), shown, el('div', { class: 'list' }, U.users.map(user)), el('form', { class: 'row', style: 'margin-top:12px', onsubmit: act(async () => {
    const n = un.value, r = await api('api/admin/users', { name: n, password: upw.value }); if (r.password) alert('Password for ' + n + ' (shown once): ' + r.password); again();
  }) }, el('label', { class: 'f' }, 'New user', un), el('label', { class: 'f' }, 'Password', upw), el('button', { type: 'submit', class: 'primary' }, 'Add'))));

  const num = (k, t) => { const i = el('input', { type: 'number', value: S[k], style: 'width:8em' }); i.dataset.k = k; return el('label', { class: 'f' }, t, i); };
  const chk = (k, t) => { const i = el('input', { type: 'checkbox', checked: S[k] }); i.dataset.k = k; return el('label', { class: 'c' }, i, t); };
  const rt = el('input', { value: S.rtorrent, placeholder: 'empty = find it, off = none' }); rt.dataset.k = 'rtorrent';
  box.append(el('section', {}, el('h2', {}, 'Settings'), el('form', { onsubmit: act(async ev => {
    const v = {}; for (const i of ev.target.querySelectorAll('[data-k]')) v[i.dataset.k] = i.type === 'checkbox' ? i.checked : i.type === 'number' ? Number(i.value) : i.value;
    await api('api/admin/settings', v);
  }, 'Saved.') }, el('div', { class: 'row' }, num('rescanMins', 'Scan every (minutes, 0 = by hand)'), num('linkHours', 'Install links last (hours)'), num('logKeepDays', 'Keep logs (days)'), el('label', { class: 'f grow' }, 'rtorrent address', rt)),
    el('p', {}, chk('autoUpdate', 'Install updates by itself when nothing is downloading'), chk('backgrounds', 'Show the packages\' large background pictures'), chk('logRequests', 'Log each download request a console makes')), el('button', { type: 'submit', class: 'primary' }, 'Save'))));

  const gi = el('input', { value: S.igdbId, autocomplete: 'off', spellcheck: false }), gs = el('input', { type: 'password', autocomplete: 'off', placeholder: S.igdbSet ? 'saved' : '' }), ra = el('input', { type: 'checkbox', checked: S.romArt });
  box.append(el('section', {}, el('h2', {}, 'Game information'), el('p', { class: 'dim' }, 'Story, year, genres, score and pictures come from IGDB, with a free key: at dev.twitch.tv/console, register an application (any name, OAuth redirect http://localhost, type Confidential) and copy its Client ID and a new secret here. What is found is kept on this server.'),
    el('form', { onsubmit: act(async () => { await api('api/admin/settings', { igdbId: gi.value, igdbSecret: gs.value, romArt: ra.checked }); again(); }, 'Saved. Looking games up in the background.') }, el('div', { class: 'row' }, el('label', { class: 'f grow' }, 'Client ID', gi), el('label', { class: 'f grow' }, 'Client secret', gs)),
      el('p', {}, el('label', { class: 'c' }, ra, 'Box art for ROMs from libretro-thumbnails on GitHub (no key; sends the game\'s file name)')), el('button', { type: 'submit', class: 'primary' }, 'Save')),
    el('p', { class: M.error ? 'bad' : 'dim small' }, M.found + ' games found' + (M.left ? ', ' + M.left + ' still to look up' : '') + (M.error ? '. Last problem: ' + M.error : '.'))));

  const ac = T.acme || {}, dom = el('input', { value: (ac.domains || []).join(', '), placeholder: 'ps.example.com' }), em = el('input', { type: 'email', value: ac.email || '' }), tok = el('input', { type: 'password', autocomplete: 'off', placeholder: ac.hasToken ? 'saved' : 'Cloudflare API token' });
  box.append(el('section', {}, el('h2', {}, 'HTTPS'), el('p', { class: 'dim' }, { off: 'HTTPS is off.', custom: 'Using your own certificate files, valid until ' + (T.expires || '').slice(0, 10) + '.', builtin: 'http and https answer on the same port. Without a Let\'s Encrypt certificate, browsers warn and consoles can\'t check who they talk to.' }[T.mode]),
    T.mode === 'builtin' && el('form', { class: 'row', onsubmit: act(async () => { await api('api/admin/tls/acme', { domains: dom.value.split(/[\s,]+/).filter(Boolean), email: em.value, token: tok.value }); again(); }, 'Saved. Getting the certificate takes a few minutes.') },
      el('label', { class: 'f grow' }, 'Let\'s Encrypt for', dom), el('label', { class: 'f' }, 'Email', em), el('label', { class: 'f' }, 'Cloudflare API token (Edit zone DNS)', tok), el('button', { type: 'submit', class: 'primary' }, 'Save')),
    T.mode === 'builtin' && el('p', { class: ac.error ? 'bad' : 'dim' }, ac.busy ? 'Working: ' + (ac.step || 'starting') + '…' : ac.error ? 'Last try failed: ' + ac.error : ac.expires ? 'Certificate for ' + (ac.names || []).join(', ') + ', valid until ' + when(Date.parse(ac.expires) / 1000) + '.' : 'No Let\'s Encrypt certificate yet.')));
}

async function logsPage(box) {
  let seq = 0;
  const pre = el('pre'), q = el('input', { type: 'search', placeholder: 'Only lines with…', 'aria-label': 'Filter' });
  let lines = [];
  const load = async () => {
    const d = await api('api/admin/logs?after=' + seq); seq = d.seq;
    lines = lines.concat(d.lines.map(l => l.text)).slice(-3000); if (d.lines.length) draw();
  };
  const draw = () => { const low = pre.scrollHeight - pre.scrollTop - pre.clientHeight < 40, s = q.value.toLowerCase(); pre.textContent = lines.filter(l => l.toLowerCase().includes(s)).join('\n'); if (low) pre.scrollTop = pre.scrollHeight; };
  q.addEventListener('input', draw);
  box.append(el('div', { class: 'row', style: 'margin-bottom:12px' }, q, el('a', { href: 'api/admin/logs/download?all=1' }, 'Download all')), pre);
  await load(); pre.scrollTop = pre.scrollHeight; every(2000, load);
}

start().then(() => { if (!me) login(); });
