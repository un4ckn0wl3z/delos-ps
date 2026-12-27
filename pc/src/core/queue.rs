//! The queue: one package comes in at a time, over all lines, and goes to the console
//! when its turn has come: the game first, then its updates, then its add-ons.
use super::{api::{Api, Console, Item}, conf::{self, Conf, Mode}, serve::Server, store::{self, Store}};
use anyhow::{Result, anyhow, bail};
use serde::{Deserialize, Serialize};
use std::{collections::HashMap, net::{IpAddr, UdpSocket}, path::PathBuf, sync::{Arc, Mutex, atomic::Ordering::Relaxed}, time::{Duration, Instant}};
use tokio::sync::Notify;

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize)]
pub enum State { Waiting, Loading, Here, Sending, Done, Paused, Failed }

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
pub struct Job {
    /// Also the secret in the address the console gets, so an install survives a restart here.
    pub id: String,
    pub item: Item,
    pub mode: Mode,
    /// Empty = only to this PC.
    pub console: String,
    pub console_name: String,
    pub path: PathBuf,
    pub state: State,
    #[serde(default)]
    pub note: String,
    #[serde(default)]
    pub order: String,
    /// The console took the order.
    #[serde(default)]
    pub taken: bool,
    #[serde(default)]
    pub whole: bool,
    /// The user said not to wait until the console reports the game.
    #[serde(default)]
    pub force: bool,
    #[serde(skip)]
    pub got: u64,
    #[serde(skip)]
    pub sent: u64,
    #[serde(skip)]
    pub speed: u64,
    #[serde(skip)]
    pub out_speed: u64,
}

pub const FOR_GAME: &str = "waiting for the console to install the game";

impl Job {
    pub fn active(&self) -> bool { matches!(self.state, State::Loading | State::Sending) }
}

#[derive(Clone, Default, PartialEq)]
pub struct View { pub jobs: Vec<Job>, pub consoles: Vec<Console>, pub trouble: String, pub port: u16 }

#[derive(Default)]
struct Meter { at: Option<Instant>, was: u64, speed: u64 }
impl Meter {
    fn see(&mut self, now: u64) -> u64 {
        let t = Instant::now();
        match self.at {
            Some(a) if t - a < Duration::from_secs(1) => {}
            Some(a) => {
                let v = (now.saturating_sub(self.was) as f64 / (t - a).as_secs_f64()) as u64;
                self.speed = if self.speed == 0 || v == 0 { v } else { (self.speed + v) / 2 };
                (self.at, self.was) = (Some(t), now);
            }
            None => (self.at, self.was) = (Some(t), now),
        }
        self.speed
    }
}

pub struct Core {
    pub conf: Mutex<Conf>,
    api: Mutex<Option<Api>>,
    jobs: Mutex<Vec<Job>>,
    stores: Mutex<HashMap<String, Arc<Store>>>,
    meters: Mutex<HashMap<String, (Meter, Meter)>>,
    consoles: Mutex<Vec<Console>>,
    trouble: Mutex<String>,
    pub server: Arc<Server>,
    wake: Notify,
}

impl Core {
    pub fn new() -> Arc<Core> {
        let conf: Conf = conf::load("app.json");
        let mut jobs: Vec<Job> = conf::load("jobs.json");
        for j in &mut jobs {
            if j.state == State::Loading { j.state = State::Waiting; }
        }
        Arc::new(Core { api: Mutex::new(Api::new(&conf).ok().filter(|_| !conf.key.is_empty())), conf: Mutex::new(conf), jobs: Mutex::new(jobs), stores: Default::default(), meters: Default::default(), consoles: Default::default(), trouble: Default::default(), server: Default::default(), wake: Notify::new() })
    }

    pub fn api(&self) -> Result<Api> { self.api.lock().unwrap().clone().ok_or_else(|| anyhow!("connect to your server first, under Settings")) }

    pub fn set_conf(&self, f: impl FnOnce(&mut Conf)) -> Result<()> {
        let mut c = self.conf.lock().unwrap();
        f(&mut c);
        conf::save("app.json", &*c);
        *self.api.lock().unwrap() = if c.key.is_empty() { None } else { Some(Api::new(&c)?) };
        Ok(())
    }

    fn save(&self) { conf::save("jobs.json", &*self.jobs.lock().unwrap()); }

    fn edit(&self, id: &str, f: impl FnOnce(&mut Job)) {
        if let Some(j) = self.jobs.lock().unwrap().iter_mut().find(|j| j.id == id) { f(j); }
        self.save();
        self.wake.notify_one();
    }

    pub fn start(self: &Arc<Self>) {
        let port = self.conf.lock().unwrap().port;
        let (s, me) = (self.server.clone(), self.clone());
        tokio::spawn(async move {
            if let Err(e) = s.clone().run(port).await { *s.error.lock().unwrap() = format!("no port could be opened: {e}"); }
            drop(me);
        });
        let me = self.clone();
        tokio::spawn(async move { me.watch().await });
        let me = self.clone();
        tokio::spawn(async move { me.load_loop().await });
        let me = self.clone();
        tokio::spawn(async move { me.send_loop().await });
    }

    pub fn view(&self) -> View {
        let mut jobs = self.jobs.lock().unwrap().clone();
        let stores = self.stores.lock().unwrap();
        let mut meters = self.meters.lock().unwrap();
        for j in &mut jobs {
            let m = meters.entry(j.id.clone()).or_default();
            if let Some(s) = stores.get(&j.id) { j.got = s.got.load(Relaxed); } else if j.whole { j.got = j.item.size; }
            if j.state == State::Loading { j.speed = m.0.see(j.got); }
            if let Some(o) = self.server.get(&j.id) { j.sent = o.sent(); }
            if j.state == State::Sending || j.taken { j.out_speed = m.1.see(j.sent); }
            if j.state == State::Done && j.order != String::new() { j.sent = j.item.size; }
        }
        let trouble = [self.trouble.lock().unwrap().clone(), self.server.error.lock().unwrap().clone()].into_iter().find(|t| !t.is_empty()).unwrap_or_default();
        View { jobs, consoles: self.consoles.lock().unwrap().clone(), trouble, port: *self.server.port.lock().unwrap() }
    }

    // ---- what people do ----

    pub fn add(&self, mut items: Vec<Item>, mode: Mode, console: Option<&Console>) -> Result<usize> {
        self.api()?;
        let folder = self.conf.lock().unwrap().folder.clone();
        items.sort_by(|a, b| (a.rank(), &a.title).cmp(&(b.rank(), &b.title)));
        let mut n = 0;
        let mut jobs = self.jobs.lock().unwrap();
        for item in items {
            if jobs.iter().any(|j| j.item.id == item.id && !matches!(j.state, State::Done | State::Failed)) { continue; }
            jobs.retain(|j| j.item.id != item.id || !matches!(j.state, State::Failed));
            let path = folder.join(super::file_name(&item.content_id, &item.id));
            let whole = std::fs::metadata(&path).is_ok_and(|m| m.len() == item.size); // here from before
            jobs.push(Job { id: super::token(), mode, console: console.map(|c| c.id.clone()).unwrap_or_default(), console_name: console.map(|c| c.name.clone()).unwrap_or_default(), path, state: State::Waiting, note: String::new(), order: String::new(), taken: false, whole, force: false, got: 0, sent: 0, speed: 0, out_speed: 0, item });
            n += 1;
        }
        drop(jobs);
        self.save();
        self.wake.notify_one();
        Ok(n)
    }

    pub fn pause(&self, id: &str) {
        self.edit(id, |j| if matches!(j.state, State::Waiting | State::Loading) { j.state = State::Paused; });
        if let Some(s) = self.stores.lock().unwrap().get(id).filter(|s| !s.complete()) { s.stop.store(true, Relaxed); }
    }

    pub fn resume(&self, id: &str) {
        self.edit(id, |j| if matches!(j.state, State::Paused | State::Failed) { j.state = State::Waiting; j.note.clear(); if !j.taken { j.order.clear(); } });
    }

    pub fn hurry(&self, id: &str) { self.edit(id, |j| { j.force = true; j.note.clear(); }); }

    /// To a console, or once more.
    pub fn send(&self, id: &str, c: &Console) {
        self.edit(id, |j| if matches!(j.state, State::Here | State::Done | State::Failed | State::Sending) && j.whole {
            (j.console, j.console_name) = (c.id.clone(), c.name.clone());
            j.order.clear(); j.note.clear(); j.taken = false; j.state = State::Here;
        });
        self.server.withdraw(id);
    }

    pub fn remove(&self, id: &str, files: bool) {
        if let Some(s) = self.stores.lock().unwrap().remove(id) { s.stop.store(true, Relaxed); }
        self.server.withdraw(id);
        let mut jobs = self.jobs.lock().unwrap();
        if let Some(i) = jobs.iter().position(|j| j.id == id) {
            let j = jobs.remove(i);
            if files || !j.whole { // half a file is of no use without its place in the queue
                let path = j.path;
                std::thread::spawn(move || for _ in 0..20 { // Windows holds on to open files
                    store::forget(&path);
                    if !path.exists() && !store::part(&path).exists() { break; }
                    std::thread::sleep(Duration::from_millis(500));
                });
            }
        }
        drop(jobs);
        self.save();
        self.wake.notify_one();
    }

    // ---- what goes on by itself ----

    /// The consoles, and how the orders went.
    async fn watch(&self) {
        loop {
            if let Ok(api) = self.api() {
                match api.consoles().await {
                    Ok(l) => {
                        self.trouble.lock().unwrap().clear();
                        let orders: HashMap<_, _> = l.iter().filter_map(|c| c.state.as_ref()).flat_map(|s| &s.orders).map(|o| (o.id.clone(), o.clone())).collect();
                        let mut changed = false;
                        for j in self.jobs.lock().unwrap().iter_mut().filter(|j| !j.order.is_empty() && !j.taken && !matches!(j.state, State::Done | State::Failed)) {
                            match orders.get(&j.order) {
                                Some(o) if o.state == "done" => { j.taken = true; changed = true; }
                                Some(o) if o.state == "failed" || o.state == "expired" => {
                                    j.note = if o.note.is_empty() { "the console didn't take it".into() } else { o.note.clone() };
                                    j.order.clear();
                                    j.state = if j.whole { State::Failed } else { State::Paused };
                                    if let Some(s) = self.stores.lock().unwrap().get(&j.id).filter(|s| !s.complete()) { s.stop.store(true, Relaxed); }
                                    changed = true;
                                }
                                _ => {}
                            }
                        }
                        *self.consoles.lock().unwrap() = l;
                        if changed { self.save(); }
                        self.wake.notify_one();
                    }
                    Err(e) => *self.trouble.lock().unwrap() = e.to_string(),
                }
            }
            tokio::time::sleep(Duration::from_secs(3)).await;
        }
    }

    /// Brings in one after the other.
    async fn load_loop(self: Arc<Self>) {
        loop {
            let waiting: Vec<Job> = self.jobs.lock().unwrap().iter().filter(|j| j.state == State::Waiting).cloned().collect();
            let mut next = None;
            for j in waiting {
                // A live one can only begin when the console can.
                match self.held(&j).filter(|_| j.mode == Mode::Live && !j.whole) {
                    None => { next = Some(j); break; }
                    Some(why) => if j.note != why { self.edit(&j.id, |x| x.note = why); },
                }
            }
            let Some(j) = next else { tokio::time::sleep(Duration::from_millis(500)).await; continue };
            awake(true);
            let r = self.load(&j).await;
            awake(false);
            let whole = r.as_ref().is_ok_and(|&w| w);
            self.edit(&j.id, |j| match r {
                Ok(true) => { j.whole = true; j.note.clear(); j.state = if j.order.is_empty() { State::Here } else { State::Sending }; }
                Ok(false) => if j.state == State::Loading { j.state = State::Paused },
                Err(e) => if j.state != State::Paused { j.state = State::Failed; j.note = e.to_string(); },
            });
            if whole { // from now on it is read from the finished file
                if let Some(o) = self.server.get(&j.id) { o.store.moved.notify_waiters(); }
            } else if self.jobs.lock().unwrap().iter().all(|x| x.id != j.id) {
                store::forget(&j.path); // removed meanwhile
            }
        }
    }

    async fn load(&self, j: &Job) -> Result<bool> {
        if j.whole || std::fs::metadata(&j.path).is_ok_and(|m| m.len() == j.item.size) { return Ok(true); }
        self.edit(&j.id, |j| { j.state = State::Loading; j.note.clear(); });
        let api = self.api()?;
        let link = api.link(&j.item.id).await?;
        let (size, modified) = api.head(&link).await?;
        if size != j.item.size { bail!("the file changed on the server; read the library again"); }
        let s = Store::open(&j.path, &j.item.id, size, &modified)?;
        self.stores.lock().unwrap().insert(j.id.clone(), s.clone());
        if self.state(&j.id) != Some(State::Loading) { return Ok(false); } // paused or removed meanwhile
        if j.mode == Mode::Live && !j.console.is_empty() {
            self.server.offer(&j.id, &name_of(j), s.clone());
            if j.order.is_empty() { self.order(j).await?; }
        } else if !j.order.is_empty() { // it was live and is still wanted
            self.server.offer(&j.id, &name_of(j), s.clone());
        }
        let lines = self.conf.lock().unwrap().lines;
        s.fetch(&api, &j.item.id, link, lines).await?;
        Ok(s.complete())
    }

    fn state(&self, id: &str) -> Option<State> { self.jobs.lock().unwrap().iter().find(|j| j.id == id).map(|j| j.state) }

    /// Hands over what is here, and sees to its end.
    async fn send_loop(self: Arc<Self>) {
        loop {
            tokio::select! { _ = self.wake.notified() => {}, _ = tokio::time::sleep(Duration::from_secs(1)) => {} }
            let jobs = self.jobs.lock().unwrap().clone();
            for j in &jobs {
                match j.state {
                    State::Here if !j.console.is_empty() => {
                        if let Some(why) = self.held(j) {
                            if j.note != why { self.edit(&j.id, |x| x.note = why); }
                            continue;
                        }
                        let r = match self.whole(j) { Ok(()) => self.order(j).await, Err(e) => Err(e) };
                        self.edit(&j.id, |x| match r {
                            Ok(()) => { x.state = State::Sending; x.note.clear(); }
                            Err(e) => { x.state = State::Failed; x.note = e.to_string(); }
                        });
                    }
                    State::Sending => {
                        if self.server.get(&j.id).is_none() && let Err(e) = self.whole(j) { // after a restart
                            self.edit(&j.id, |x| { x.state = State::Failed; x.note = e.to_string(); });
                            continue;
                        }
                        let o = self.server.get(&j.id);
                        if o.as_ref().is_some_and(|o| o.sent() >= j.item.size) && j.taken { self.edit(&j.id, |x| x.state = State::Done); }
                    }
                    State::Done if !j.order.is_empty() && self.server.get(&j.id).is_none() && j.path.exists() => { let _ = self.whole(j); }
                    // The console may come back for a part, so the file stays a while.
                    State::Done if j.mode == Mode::Live && self.conf.lock().unwrap().drop_live => {
                        let idle = self.server.get(&j.id).is_none_or(|o| o.last.lock().unwrap().is_none_or(|t| t.elapsed() > Duration::from_secs(600)));
                        if idle && !j.order.is_empty() && self.on_console(j) { self.remove(&j.id, true); }
                    }
                    _ => {}
                }
            }
        }
    }

    /// Offers the finished file.
    fn whole(&self, j: &Job) -> Result<()> {
        let s = Store::whole(&j.path, j.item.size)?;
        self.server.offer(&j.id, &name_of(j), s);
        Ok(())
    }

    fn on_console(&self, j: &Job) -> bool {
        self.consoles.lock().unwrap().iter().any(|c| c.id == j.console && c.state.as_ref().is_some_and(|s| s.have.contains_key(&j.item.title_id)))
    }

    /// Why a package has to wait for the console, if it does.
    fn held(&self, j: &Job) -> Option<String> {
        if j.console.is_empty() { return None; }
        let jobs = self.jobs.lock().unwrap();
        let before = |k: &&Job| k.id != j.id && k.console == j.console && !k.console.is_empty();
        if j.item.rank() > 0 && let Some(g) = jobs.iter().filter(before).find(|k| k.item.title_id == j.item.title_id && k.item.rank() < j.item.rank() && !matches!(k.state, State::Done)) {
            return Some(format!("waiting for “{}”{} to go first", g.item.title, match g.item.kind.as_str() { "patch" => " (the update)", _ => "" }));
        }
        let game_went = jobs.iter().filter(before).any(|k| k.item.kind == "game" && k.item.title_id == j.item.title_id && k.state == State::Done);
        drop(jobs);
        if j.item.rank() > 0 && game_went && !j.force && !self.on_console(j) { return Some(FOR_GAME.into()); }
        let l = self.consoles.lock().unwrap();
        match l.iter().find(|c| c.id == j.console) {
            None => Some(format!("waiting for {}", j.console_name)),
            Some(c) => c.trouble(),
        }
    }

    async fn order(&self, j: &Job) -> Result<()> {
        let lan = self.consoles.lock().unwrap().iter().find(|c| c.id == j.console).and_then(|c| c.state.as_ref()).map(|s| s.lan.clone()).unwrap_or_default();
        let mine = self.conf.lock().unwrap().lan_ip.clone();
        let ip = if mine.is_empty() { address_towards(&lan)? } else { mine };
        let port = *self.server.port.lock().unwrap();
        let id = self.api()?.order(&j.console, &j.item.id, &format!("http://{ip}:{port}/f/{}/{}", j.id, name_of(j))).await?;
        self.edit(&j.id, |x| { x.order = id; x.taken = false; });
        Ok(())
    }
}

fn name_of(j: &Job) -> String { j.path.file_name().map(|n| n.to_string_lossy().into_owned()).unwrap_or_default() }

/// The address of this PC on the network the console is on.
fn address_towards(console: &str) -> Result<String> {
    let ip: IpAddr = console.parse().map_err(|_| anyhow!("the console didn't say where it is on the network"))?;
    let s = UdpSocket::bind("0.0.0.0:0")?;
    s.connect((ip, 9))?; // sends nothing, only picks the way
    match s.local_addr()?.ip() {
        IpAddr::V4(v) if v.is_private() || v.is_loopback() => Ok(v.to_string()),
        v => bail!("this PC's address towards the console ({console}) is {v}, which isn't a home network; is a VPN on? You can enter the right one under Settings"),
    }
}

/// Keeps Windows from going to sleep during a download. Counted per thread by the system, so
/// one thread does it all.
fn awake(on: bool) {
    #[cfg(windows)]
    {
        use std::sync::{OnceLock, mpsc};
        use windows_sys::Win32::System::Power::{ES_CONTINUOUS, ES_SYSTEM_REQUIRED, SetThreadExecutionState};
        static TX: OnceLock<Mutex<mpsc::Sender<bool>>> = OnceLock::new();
        let tx = TX.get_or_init(|| {
            let (tx, rx) = mpsc::channel::<bool>();
            std::thread::spawn(move || for on in rx { unsafe { SetThreadExecutionState(if on { ES_CONTINUOUS | ES_SYSTEM_REQUIRED } else { ES_CONTINUOUS }) }; });
            Mutex::new(tx)
        });
        let _ = tx.lock().unwrap().send(on);
    }
    #[cfg(not(windows))]
    let _ = on;
}
