//! The window.
use crate::core as delos;
use delos::{api::{self, Api, Console, Item}, conf::{self, Mode}, queue::{Core, FOR_GAME, Job, State, View}, shelf::{self, Title}, size};
use dioxus::{desktop::{Config, LogicalSize, WindowBuilder, WindowCloseBehaviour, use_window}, core::spawn_forever, prelude::*};
use std::{collections::HashMap, future::Future, sync::{Arc, LazyLock, Mutex, OnceLock}, time::Duration};

static RT: LazyLock<tokio::runtime::Runtime> = LazyLock::new(|| tokio::runtime::Runtime::new().expect("threads"));
static CORE: OnceLock<Arc<Core>> = OnceLock::new();
fn app() -> &'static Arc<Core> { CORE.get().expect("started") }

/// Runs it beside the window, on the app's own threads.
async fn off<T: Send + 'static>(f: impl Future<Output = anyhow::Result<T>> + Send + 'static) -> Result<T, String> {
    match RT.spawn(f).await { Ok(r) => r.map_err(|e| e.to_string()), Err(e) => Err(e.to_string()) }
}

pub fn run() {
    let _ = std::fs::create_dir_all(conf::data_dir());
    let lock = std::fs::File::create(conf::data_dir().join("lock"));
    if let Ok(f) = &lock && !matches!(fs4::fs_std::FileExt::try_lock_exclusive(f), Ok(true)) {
        rfd::MessageDialog::new().set_title("Delos PS").set_description("Delos PS is already running. Look for its icon beside the clock.").show();
        return;
    }
    let _in = RT.enter();
    let core = Core::new();
    core.start();
    let _ = CORE.set(core);
    let window = WindowBuilder::new().with_title("Delos PS").with_inner_size(LogicalSize::new(1080.0, 720.0)).with_min_inner_size(LogicalSize::new(620.0, 440.0));
    let mut cfg = Config::new().with_window(window).with_menu(None).with_data_directory(conf::data_dir().join("webview")).with_background_color((13, 15, 19, 255)).with_tray_icon_show_window_on_click(true).with_custom_head(format!("<style>{}</style>", include_str!("ui.css")));
    if let Ok(i) = dioxus::desktop::tao::window::Icon::from_rgba(include_bytes!("../icon.rgba").to_vec(), 64, 64) { cfg = cfg.with_icon(i); }
    if !cfg!(debug_assertions) { cfg = cfg.with_disable_context_menu(true); }
    LaunchBuilder::desktop().with_cfg(cfg).launch(App);
    drop(lock);
}

#[derive(Clone, Copy, PartialEq)]
enum Page { Library, Queue, Settings }

#[derive(Clone, Default, PartialEq)]
struct Shelf { titles: Vec<Title>, error: String, loading: bool, read: bool, newer: String }

#[derive(Clone, Copy)]
struct Ctx { view: Signal<View>, shelf: Signal<Shelf>, page: Signal<Page>, say: Signal<String>, conf: Signal<conf::Conf>, pairing: Signal<Pairing>, why: Signal<String> }

fn change(mut c: Ctx, f: impl FnOnce(&mut conf::Conf)) {
    if let Err(e) = app().set_conf(f) { c.say.set(e.to_string()); }
    c.conf.set(app().conf.lock().unwrap().clone());
}

fn read_library(mut c: Ctx) {
    if c.conf.peek().key.is_empty() || c.shelf.peek().loading { return; }
    c.shelf.write().loading = true;
    spawn_forever( // not tied to the page it was asked for on
        async move {
        let r = off(async { app().api()?.library().await }).await;
        let mut s = c.shelf.write();
        s.loading = false;
        match r {
            Ok((items, server)) => {
                s.titles = shelf::titles(&items);
                s.error.clear();
                s.read = true;
                s.newer = if delos::VERSION != "dev" && delos::newer(&server, delos::VERSION) { server } else { String::new() };
            }
            Err(e) => s.error = e,
        }
    });
}

/// The console packages go to; none = only to this PC.
fn chosen(c: &Ctx) -> Option<Console> {
    let id = c.conf.read().console.clone();
    c.view.read().consoles.iter().find(|x| x.id == id).cloned()
}

fn tray(c: Ctx) {
    #[cfg(windows)]
    {
        use dioxus::desktop::{trayicon::{Icon, init_tray_icon, menu::{Menu, MenuItem, PredefinedMenuItem}}, use_tray_menu_event_handler};
        let w = use_window();
        use_hook(|| {
            let m = Menu::new();
            let _ = m.append_items(&[&MenuItem::with_id("open", "Open Delos PS", true, None), &PredefinedMenuItem::separator(), &MenuItem::with_id("quit", "Quit", true, None)]);
            init_tray_icon(m, Icon::from_rgba(include_bytes!("../icon.rgba").to_vec(), 64, 64).ok())
        });
        use_tray_menu_event_handler(move |e| match e.id().0.as_str() {
            "open" => { w.set_visible(true); w.set_focus(); }
            "quit" => std::process::exit(0), // the queue is on the disk already
            _ => {}
        });
    }
    let _ = c;
}

fn announce(title: &str, text: &str) {
    #[cfg(windows)]
    {
        use tauri_winrt_notification::Toast;
        let _ = Toast::new(Toast::POWERSHELL_APP_ID).title(&format!("Delos PS: {title}")).text1(text).show();
    }
    let _ = (title, text);
}

#[component]
fn App() -> Element {
    let first = app().conf.lock().unwrap().clone();
    let start = if first.key.is_empty() { Page::Settings } else { Page::Library };
    let mut c = use_context_provider(|| Ctx { view: Signal::new(app().view()), shelf: Signal::new(Shelf::default()), page: Signal::new(start), say: Signal::new(String::new()), conf: Signal::new(first), pairing: Signal::new(Pairing::No), why: Signal::new(String::new()) });
    tray(c);
    let w = use_window();
    use_hook(|| read_library(c));
    use_future(move || {
        let w = w.clone();
        async move {
            let mut were: HashMap<String, State> = HashMap::new();
            let mut hides = None;
            loop {
                let v = app().view();
                for j in &v.jobs {
                    let old = were.insert(j.id.clone(), j.state);
                    if old.is_some_and(|o| o != j.state) {
                        match j.state {
                            State::Done => announce("sent", &format!("{} is on its way into {}; the console shows the rest", j.item.title, j.console_name)),
                            State::Here if j.console.is_empty() => announce("downloaded", &j.item.title),
                            State::Failed => announce("stopped", &format!("{}: {}", j.item.title, j.note)),
                            _ => {}
                        }
                    }
                }
                // With work left, closing the window only puts it beside the clock.
                let busy = cfg!(windows) && v.jobs.iter().any(busy);
                if hides != Some(busy) {
                    hides = Some(busy);
                    w.set_close_behavior(if busy { WindowCloseBehaviour::WindowHides } else { WindowCloseBehaviour::WindowCloses });
                }
                if *c.view.peek() != v { c.view.set(v); }
                RT.spawn(tokio::time::sleep(Duration::from_millis(500))).await.ok();
            }
        }
    });
    // tests/window.py: clicks through the page and writes down what it says.
    use_future(|| async {
        let Some(to) = std::env::var_os("DELOSPS_PC_PROBE") else { return };
        let js = r#"const nap = () => new Promise(r => setTimeout(r, 1500)), out = [getComputedStyle(document.body).backgroundColor];
            await nap(); out.push(document.body.innerText);
            for (const n of ["Queue", "Library"]) { [...document.querySelectorAll("nav button")].find(b => b.textContent.startsWith(n)).click(); await nap(); out.push(document.body.innerText); }
            return out.join("\n----\n");"#;
        let r = document::eval(js).await.map(|v| v.as_str().unwrap_or_default().to_string()).unwrap_or_else(|e| format!("eval: {e:?}"));
        let _ = std::fs::write(to, r);
    });
    let v = c.view.read();
    let left = v.jobs.iter().filter(|j| busy(j) || j.state == State::Failed).count();
    let page = *c.page.read();
    let sum = |f: fn(&Job) -> u64| v.jobs.iter().map(f).sum::<u64>();
    let (down, out) = (sum(|j| if j.state == State::Loading { j.speed } else { 0 }), sum(|j| if j.active() { j.out_speed } else { 0 }));
    let consoles: Vec<(String, String, &str)> = v.consoles.iter().map(|x| (x.name.clone(), x.trouble().unwrap_or_else(|| format!("ready{}", x.state.as_ref().filter(|s| s.free > 0).map(|s| format!(", {} free", size(s.free as u64))).unwrap_or_default())), if x.ready() { "ok" } else { "dim" })).collect();
    let tab = |p: Page, name: &'static str| rsx! { button { class: if page == p { "on" }, onclick: move |_| c.page.set(p), "{name}", if p == Page::Queue && left > 0 { span { class: "n", "{left}" } } } };
    rsx! {
        div { class: "app",
            header {
                h1 { "Delos PS" }
                nav { {tab(Page::Library, "Library")} {tab(Page::Queue, "Queue")} {tab(Page::Settings, "Settings")} }
            }
            main {
                if !c.say.read().is_empty() { div { class: "note err", div { class: "sel", style: "flex:1", "{c.say}" } button { class: "small", onclick: move |_| c.say.set(String::new()), "Close" } } }
                if !v.trouble.is_empty() && !c.conf.read().key.is_empty() { div { class: "note", "{v.trouble}" } }
                match page { Page::Library => rsx! { Library {} }, Page::Queue => rsx! { Queue {} }, Page::Settings => rsx! { Settings {} } }
            }
            footer {
                for (name, state, class) in consoles { span { class: "cut", "{name}: " span { class, "{state}" } } }
                span { style: "flex:1" }
                if down > 0 { span { "↓ {size(down)}/s" } }
                if out > 0 { span { "→ PS5 {size(out)}/s" } }
                span { "{delos::VERSION}" }
            }
        }
    }
}

fn busy(j: &Job) -> bool { matches!(j.state, State::Waiting | State::Loading | State::Sending) || j.state == State::Here && !j.console.is_empty() }

#[component]
fn Cover(id: Option<String>, platform: String) -> Element {
    static SEEN: LazyLock<Mutex<HashMap<String, String>>> = LazyLock::new(Default::default);
    static FEW: tokio::sync::Semaphore = tokio::sync::Semaphore::const_new(6);
    let pic = use_resource(use_reactive!(|id| async move {
        let id = id?;
        if let Some(s) = SEEN.lock().unwrap().get(&id) { return Some(s.clone()); }
        off(async move {
            let _one = FEW.acquire().await?;
            let s = app().api()?.icon(&id).await?;
            SEEN.lock().unwrap().insert(id, s.clone());
            Ok(s)
        }).await.ok()
    }));
    match &*pic.read() {
        Some(Some(s)) => rsx! { img { class: "cover", src: "{s}", alt: "" } },
        _ => rsx! { div { class: "cover", "{platform}" } },
    }
}

fn kind(i: &Item) -> &'static str { match i.kind.as_str() { "game" => "Game", "patch" => "Update", "dlc" => "Add-on", _ => "Package" } }

fn add(mut c: Ctx, items: Vec<Item>) {
    let console = chosen(&c);
    let mode = if console.is_none() { Mode::First } else { c.conf.peek().mode };
    if items.is_empty() { return c.say.set("There is nothing new to add; open the title to pick a part of it.".into()); }
    match app().add(items, mode, console.as_ref()) {
        Ok(_) => { c.say.set(String::new()); c.view.set(app().view()); }
        Err(e) => c.say.set(e.to_string()),
    }
}

#[component]
fn Library() -> Element {
    let mut c = use_context::<Ctx>();
    let mut find = use_signal(String::new);
    let mut shown = use_signal(|| 60usize);
    let mut open = use_signal(String::new);
    let s = c.shelf.read();
    let v = c.view.read();
    let conf = c.conf.read().clone();
    if conf.key.is_empty() {
        return rsx! { div { class: "empty", h2 { "Not connected yet" } p { "Connect this PC to your Delos PS server first." } button { class: "primary", onclick: move |_| c.page.set(Page::Settings), "Connect" } } };
    }
    let console = chosen(&c);
    let have = console.as_ref().and_then(|x| x.state.as_ref()).map(|s| s.have.clone());
    let words = find.read().to_lowercase();
    let list: Vec<Title> = s.titles.iter().filter(|t| words.split_whitespace().all(|w| t.name.to_lowercase().contains(w) || t.id.to_lowercase().contains(w))).cloned().collect();
    let total = list.len();
    let queued = |i: &Item| v.jobs.iter().any(|j| j.item.id == i.id && !matches!(j.state, State::Done | State::Failed));
    let all: Vec<Item> = list.iter().flat_map(|t| t.wanted(have.as_ref())).collect();
    let live = conf.mode == Mode::Live;
    rsx! {
        div { class: "bar",
            input { class: "grow", placeholder: "Search {s.titles.len()} titles", initial_value: "{find}", oninput: move |e| { find.set(e.value()); shown.set(60); } }
            select { aria_label: "Where to", onchange: move |e| change(c, |x| x.console = e.value()),
                option { value: "", selected: console.is_none(), "Only to this PC" }
                for x in v.consoles.iter() { option { value: "{x.id}", selected: console.as_ref().is_some_and(|c| c.id == x.id), "Install on {x.name}" } }
            }
            div { class: "seg", title: "Live: the console starts at once and gets the file as it comes in. Download first: everything to this PC, then over your network.",
                button { class: if live && console.is_some() { "on" }, disabled: console.is_none(), onclick: move |_| change(c, |x| x.mode = Mode::Live), "Live" }
                button { class: if !live || console.is_none() { "on" }, onclick: move |_| change(c, |x| x.mode = Mode::First), "Download first" }
            }
            button { disabled: s.loading, onclick: move |_| read_library(c), if s.loading { "Reading…" } else { "Refresh" } }
        }
        if !s.newer.is_empty() { div { class: "note", span { style: "flex:1", "Version {s.newer} of this app is out." } button { class: "small", onclick: move |_| { let _ = opener::open("https://github.com/un4ckn0wl3z/delos-ps/releases/latest"); }, "Get it" } } }
        if !s.error.is_empty() { div { class: "note err", "{s.error}" } }
        if v.consoles.is_empty() { p { class: "dim sm", "No PS5 is paired with your server under this user yet, so files can only be kept on this PC." } }
        if total == 0 && s.read { div { class: "empty", if words.is_empty() { "There are no packages in the library." } else { "Nothing is called that." } } }
        if !words.is_empty() && total > 1 { div { class: "bar", span { class: "dim", "{total} titles" } button { class: "small", onclick: move |_| add(c, all.clone()), "Add all {total}" } } }
        for t in list.into_iter().take(shown()) {
            {
                let on = have.as_ref().and_then(|h| h.get(&t.id)).cloned();
                let want = t.wanted(have.as_ref());
                let bytes: u64 = t.items.iter().map(|i| i.size).sum();
                let count = |k: &str| t.items.iter().filter(|i| i.kind == k).count();
                let mut has: Vec<String> = Vec::new();
                for (k, one, many) in [("game", "game", "games"), ("patch", "update", "updates"), ("dlc", "add-on", "add-ons"), ("other", "package", "packages")] {
                    match count(k) { 0 => {}, 1 => has.push(one.into()), n => has.push(format!("{n} {many}")) }
                }
                let in_queue = !want.is_empty() && want.iter().all(&queued);
                let broken = t.items.iter().any(|i| !i.warning.is_empty());
                let (id, is_open) = (t.id.clone(), *open.read() == t.id);
                rsx! {
                    div { key: "{t.id}", class: "row",
                        Cover { id: t.icon.clone(), platform: t.platform.clone() }
                        div { class: "grow",
                            div { class: "cut", b { "{t.name}" } }
                            div { class: "dim sm cut", "{t.platform} · {t.id} · {has.join(\", \")} · {size(bytes)}" }
                            if let Some(x) = &on { div { class: "ok sm", "On the console" if !x.is_empty() { ", {x}" } } }
                            if broken { div { class: "warn sm", "Not all of it is whole on the server" } }
                        }
                        div { class: "acts",
                            button { onclick: move |_| { let same = *open.peek() == id; open.set(if same { String::new() } else { id.clone() }) }, if is_open { "Close" } else { "Parts" } }
                            button { class: "primary", disabled: in_queue || want.is_empty(), onclick: move |_| add(c, want.clone()), if in_queue { "In the queue" } else if on.is_some() && want.iter().any(|i| i.kind == "patch") { "Update" } else if console.is_some() { "Install" } else { "Download" } }
                        }
                    }
                    if is_open {
                        div { class: "parts",
                            for i in t.items.iter().cloned() {
                                div { key: "{i.id}",
                                    div { class: "grow cut", title: "{i.file}", "{kind(&i)} {i.version} " span { class: "dim sm", "{size(i.size)} · {i.file}" } if !i.warning.is_empty() { span { class: "warn sm", " · {i.warning}" } } }
                                    button { class: "small", disabled: !i.warning.is_empty() || queued(&i), onclick: move |_| add(c, vec![i.clone()]), "Add" }
                                }
                            }
                        }
                    }
                }
            }
        }
        if total > shown() { div { class: "empty", style: "padding:14px", button { onclick: move |_| shown += 60, "Show more ({total - shown()})" } } }
    }
}

#[component]
fn Meter(name: String, done: u64, of: u64, speed: u64, out: bool) -> Element {
    let p = if of > 0 { done as f64 * 100.0 / of as f64 } else { 0.0 };
    let left = if speed > 0 && done < of { let s = (of - done) / speed; format!(" · {}", if s >= 3600 { format!("{} h {} min", s / 3600, s % 3600 / 60) } else if s >= 60 { format!("{} min", s / 60) } else { format!("{s} s") }) } else { String::new() };
    let rate = if speed > 0 { format!(" · {}/s", size(speed)) } else { String::new() };
    rsx! { div { class: "meter", span { class: "dim", "{name}" } i { class: if out { "out" }, span { style: "width:{p:.1}%" } } span { class: "sm", "{p:.0}%{rate}{left}" } } }
}

#[component]
fn Queue() -> Element {
    let mut c = use_context::<Ctx>();
    let mut sure = use_signal(String::new);
    let v = c.view.read();
    if v.jobs.is_empty() {
        return rsx! { div { class: "empty", h2 { "The queue is empty" } p { "What you add in the library comes in here, one after the other. The PS5 can stay off until it is time to install." } } };
    }
    let target = chosen(&c);
    let finished: Vec<String> = v.jobs.iter().filter(|j| j.state == State::Done).map(|j| j.id.clone()).collect();
    rsx! {
        div { class: "bar", span { class: "dim grow", "Files are in {c.conf.read().folder.display()}" }
            button { class: "small", onclick: move |_| { let f = c.conf.peek().folder.clone(); let _ = std::fs::create_dir_all(&f); if let Err(e) = opener::open(&f) { c.say.set(e.to_string()); } }, "Open the folder" }
            if !finished.is_empty() { button { class: "small", title: "Their files stay in the folder", onclick: move |_| { for id in &finished { app().remove(id, false); } }, "Clear what is sent" } }
        }
        for j in v.jobs.iter().cloned() {
            {
                let to = if j.console.is_empty() { "only to this PC".to_string() } else { format!("{} · {}", if j.mode == Mode::Live { "Live" } else { "Download first" }, j.console_name) };
                let (class, state) = match j.state {
                    State::Waiting => ("dim", "Waiting"), State::Loading => ("", if j.order.is_empty() { "Downloading" } else { "Downloading and installing" }),
                    State::Here => if j.console.is_empty() { ("ok", "On this PC") } else { ("dim", "Ready") },
                    State::Sending => ("", if j.taken { "Installing" } else { "Asking the console" }), State::Done => ("ok", "Sent"), State::Paused => ("warn", "Paused"), State::Failed => ("bad", "Stopped"),
                };
                let id = j.id.clone();
                let (a, b, d, e, f, g, h) = (id.clone(), id.clone(), id.clone(), id.clone(), id.clone(), id.clone(), id.clone());
                let to_console = target.clone().or_else(|| v.consoles.iter().find(|x| x.id == j.console).cloned());
                let asked = *sure.read() == id;
                rsx! {
                    div { key: "{id}", class: "row",
                        Cover { id: j.item.has_icon.then(|| j.item.id.clone()), platform: j.item.platform.clone() }
                        div { class: "grow",
                            div { class: "cut", b { "{j.item.title}" } span { class: "dim", " {kind(&j.item)} {j.item.version}" } }
                            div { class: "sm cut", span { class, "{state}" } span { class: "dim", " · {size(j.item.size)} · {to}" } }
                            if !j.note.is_empty() { div { class: if j.state == State::Failed { "bad sm sel" } else { "warn sm sel" }, "{j.note}" } }
                            if !j.whole && (j.got > 0 || j.state == State::Loading) { Meter { name: "To this PC", done: j.got, of: j.item.size, speed: if j.state == State::Loading { j.speed } else { 0 }, out: false } }
                            if !j.order.is_empty() && j.state != State::Done { Meter { name: "To the PS5", done: j.sent, of: j.item.size, speed: j.out_speed, out: true } }
                        }
                        div { class: "acts",
                            if asked {
                                button { class: "small bad", onclick: move |_| { app().remove(&a, true); sure.set(String::new()); }, "Delete the file" }
                                if j.whole { button { class: "small", onclick: move |_| { app().remove(&g, false); sure.set(String::new()); }, "Keep the file" } }
                                button { class: "small", onclick: move |_| sure.set(String::new()), "Back" }
                            } else {
                                if j.note == FOR_GAME { button { class: "small", title: "When the game is on the console already", onclick: move |_| app().hurry(&h), "Don't wait" } }
                                if matches!(j.state, State::Waiting | State::Loading) { button { class: "small", onclick: move |_| app().pause(&b), "Pause" } }
                                if j.state == State::Paused || j.state == State::Failed { button { class: "small", onclick: move |_| app().resume(&d), if j.state == State::Paused { "Go on" } else { "Try again" } } }
                                if let Some(x) = to_console.filter(|_| j.whole && (matches!(j.state, State::Done | State::Sending) || j.state == State::Here && j.console.is_empty())) { button { class: "small", title: "To {x.name}", onclick: move |_| app().send(&e, &x), if j.console.is_empty() { "Install" } else { "Send again" } } }
                                button { class: "small", onclick: move |_| sure.set(f.clone()), "Remove" }
                            }
                        }
                    }
                }
            }
        }
    }
}

#[derive(Clone, PartialEq)]
enum Pairing { No, Asking, Trust(String), Code(String) }

fn connect(mut c: Ctx, server: String, pin: String) {
    let (mut state, mut why) = (c.pairing, c.why);
    why.set(String::new());
    let server = match api::clean_address(&server) { Ok(s) => s, Err(e) => return why.set(e.to_string()) };
    state.set(Pairing::Asking);
    spawn_forever(async move {
        let want = conf::Conf { server: server.clone(), pin: pin.clone(), key: String::new(), ..app().conf.lock().unwrap().clone() };
        let w = want.clone();
        let name = std::env::var("COMPUTERNAME").ok().filter(|n| !n.is_empty()).unwrap_or("Windows PC".into());
        let r = off(async move {
            match Api::new(&w)?.pair_start(&name).await {
                Err(e) if e.is::<api::UnknownCert>() => Ok(Err(e.downcast::<api::UnknownCert>()?.0)),
                r => Ok(Ok(r?)),
            }
        }).await;
        let (secret, code) = match r {
            Err(e) => { why.set(e); return state.set(Pairing::No); }
            Ok(Err(cert)) => return state.set(Pairing::Trust(cert)),
            Ok(Ok(x)) => x,
        };
        state.set(Pairing::Code(code.clone()));
        loop {
            RT.spawn(tokio::time::sleep(Duration::from_secs(2))).await.ok();
            if *state.peek() != Pairing::Code(code.clone()) { return; }
            let (w, s) = (want.clone(), secret.clone());
            match off(async move { Api::new(&w)?.pair_poll(&s).await }).await {
                Ok(None) => {}
                Ok(Some(key)) => {
                    let w = conf::Conf { key: key.clone(), ..want.clone() };
                    let user = off(async move { Api::new(&w)?.me().await }).await.unwrap_or_default();
                    change(c, |x| { x.server = server; x.pin = pin; x.key = key; x.user = user; });
                    state.set(Pairing::No);
                    c.shelf.set(Shelf::default());
                    read_library(c);
                    c.page.set(Page::Library);
                    // The one console there is, is the one that is meant.
                    if let Ok(l) = off(async { app().api()?.consoles().await }).await && l.len() == 1 { change(c, |x| x.console = l[0].id.clone()); }
                    return;
                }
                Err(e) => { why.set(e); return state.set(Pairing::No); }
            }
        }
    });
}

#[component]
fn Settings() -> Element {
    let mut c = use_context::<Ctx>();
    let (mut state, why) = (c.pairing, c.why);
    let conf = c.conf.read().clone();
    let mut server = use_signal(|| conf.server.clone());
    let on = !conf.key.is_empty();
    let fp = |s: &str| s.as_bytes().chunks(4).map(|b| String::from_utf8_lossy(b).into_owned()).collect::<Vec<_>>().join(" ");
    rsx! {
        div { class: "card",
            h2 { "Your server" }
            if on {
                p { "Connected to " b { class: "sel", "{conf.server}" } if !conf.user.is_empty() { " as {conf.user}" } "." }
                button { class: "bad", onclick: move |_| { change(c, |x| { x.key.clear(); x.pin.clear(); }); c.shelf.set(Shelf::default()); }, "Disconnect" }
                p { class: "dim sm", "To take its key away for good, remove this PC on the server's Consoles page." }
            } else {
                match &*state.read() {
                    Pairing::No | Pairing::Asking => rsx! {
                        p { class: "dim", "The address you open your Delos PS server with, such as https://ps.example.com:26490" }
                        form { class: "bar", onsubmit: move |e| { e.prevent_default(); connect(c, server(), String::new()) },
                            input { class: "grow", autofocus: true, placeholder: "https://…", initial_value: "{server}", oninput: move |e| server.set(e.value()) }
                            button { class: "primary", r#type: "submit", disabled: *state.read() == Pairing::Asking, if *state.read() == Pairing::Asking { "Connecting…" } else { "Connect" } }
                        }
                    },
                    Pairing::Trust(cert) => {
                        let pin = cert.clone();
                        rsx! {
                            p { "Windows can't check this server's certificate. That is normal when the server made its own. If this is your server, trust exactly this one; another one will be refused from then on." }
                            p { class: "sm sel dim", "SHA-256 of its key: {fp(cert)}" }
                            div { class: "bar", button { class: "primary", onclick: move |_| connect(c, server(), pin.clone()), "Trust this server" } button { onclick: move |_| state.set(Pairing::No), "Back" } }
                        }
                    }
                    Pairing::Code(code) => rsx! {
                        p { "Open your server's page in a browser, go to " b { "Consoles" } " and type this code:" }
                        div { class: "code sel", "{code}" }
                        div { class: "bar", button { class: "primary", onclick: move |_| { let _ = opener::open(api::clean_address(&server()).unwrap_or_default()); }, "Open the server's page" } button { onclick: move |_| state.set(Pairing::No), "Back" } }
                        p { class: "dim sm", "Waiting for the code…" }
                    },
                }
                if !why.read().is_empty() { p { class: "bad", "{why}" } }
            }
        }
        div { class: "card",
            h2 { "Downloads" }
            div { class: "form",
                span { "Folder" }
                div { class: "bar", style: "margin:0", span { class: "grow cut sel", "{conf.folder.display()}" }
                    button { class: "small", onclick: move |_| async move {
                        if let Some(f) = rfd::AsyncFileDialog::new().set_directory(c.conf.peek().folder.clone()).pick_folder().await { let p = f.path().to_path_buf(); change(c, |x| x.folder = p); }
                    }, "Change" } }
                span { class: "dim sm hint", "For what you add from now on." }
                label { r#for: "lines", "Connections per file" }
                input { id: "lines", r#type: "number", min: "1", max: "32", style: "width:90px", value: "{conf.lines}", onchange: move |e| if let Ok(n) = e.value().parse::<usize>() { change(c, |x| x.lines = n.clamp(1, 32)) } }
                span { class: "dim sm hint", "16 is fast on most lines. More helps when the server is far away." }
                label { r#for: "drop", "After a live install" }
                label { class: "bar", style: "margin:0", input { id: "drop", r#type: "checkbox", checked: conf.drop_live, onchange: move |e| change(c, |x| x.drop_live = e.checked()) } "Delete the file from this PC once the console has the title" }
            }
        }
        div { class: "card",
            h2 { "Home network" }
            p { class: "dim sm", "The PS5 fetches the files from this PC. If Windows asks about the firewall, allow private networks. Port in use now: {c.view.read().port}" }
            div { class: "form",
                label { r#for: "ip", "This PC's address" }
                input { id: "ip", placeholder: "found by itself", value: "{conf.lan_ip}", onchange: move |e| { let v = e.value().trim().to_string(); if v.is_empty() || v.parse::<std::net::Ipv4Addr>().is_ok_and(|i| i.is_private()) { change(c, |x| x.lan_ip = v) } else { c.say.set("That is not an address on a home network, such as 192.168.1.20".into()) } } }
                span { class: "dim sm hint", "Only needed when a VPN or a second network card gets in the way." }
                label { r#for: "port", "Port" }
                input { id: "port", r#type: "number", min: "1024", max: "65535", style: "width:110px", value: "{conf.port}", onchange: move |e| if let Some(n) = e.value().parse::<u16>().ok().filter(|n| *n >= 1024) { change(c, |x| x.port = n) } }
                span { class: "dim sm hint", "Used from the next start on." }
            }
        }
    }
}
