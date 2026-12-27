//! One package on this PC, filled in pieces by several connections, and readable from
//! the front while it is still coming in.
use super::{api::{Api, LinkError}, conf::write_json};
use anyhow::{Result, anyhow, bail};
use futures_util::StreamExt;
use serde::{Deserialize, Serialize};
use std::{collections::HashMap, fs::File, path::{Path, PathBuf}, sync::{Arc, Mutex, atomic::{AtomicBool, AtomicU64, Ordering::Relaxed}}, time::Duration};
use tokio::sync::Notify;

pub const PIECE: u64 = 4 << 20;

/// Kept beside an unfinished file.
#[derive(Serialize, Deserialize, Default, PartialEq)]
struct Map { item: String, size: u64, modified: String, have: Vec<bool> }

struct Pieces { got: Vec<u32>, taken: Vec<bool>, readers: HashMap<u64, u64> }

pub struct Store {
    file: File,
    pub path: PathBuf,
    item: String,
    pub size: u64,
    modified: String,
    p: Mutex<Pieces>,
    /// More has arrived, or the end has come.
    pub moved: Notify,
    pub stop: AtomicBool,
    pub got: AtomicU64,
    next_reader: AtomicU64,
    saved: Mutex<std::time::Instant>,
}

pub fn part(path: &Path) -> PathBuf { path.with_extension("pkg.part") }
fn map(path: &Path) -> PathBuf { path.with_extension("pkg.map") }

fn write_at(f: &File, b: &[u8], at: u64) -> std::io::Result<()> {
    #[cfg(unix)]
    return std::os::unix::fs::FileExt::write_all_at(f, b, at);
    #[cfg(windows)]
    {
        let mut done = 0;
        while done < b.len() {
            match std::os::windows::fs::FileExt::seek_write(f, &b[done..], at + done as u64)? {
                0 => return Err(std::io::ErrorKind::WriteZero.into()),
                n => done += n,
            }
        }
        Ok(())
    }
}

pub fn read_at(f: &File, b: &mut [u8], at: u64) -> std::io::Result<usize> {
    #[cfg(unix)]
    return std::os::unix::fs::FileExt::read_at(f, b, at);
    #[cfg(windows)]
    return std::os::windows::fs::FileExt::seek_read(f, b, at);
}

impl Store {
    /// A file that is here in full.
    pub fn whole(path: &Path, size: u64) -> Result<Arc<Store>> {
        let file = File::open(path).map_err(|_| anyhow!("the file isn't on this PC any more"))?;
        if file.metadata()?.len() != size {
            bail!("the file on this PC has another size than it should");
        }
        let n = size.div_ceil(PIECE) as usize;
        let got = (0..n).map(|i| piece_len(size, i) as u32).collect();
        Ok(Arc::new(Store { file, path: path.into(), item: String::new(), size, modified: String::new(), p: Mutex::new(Pieces { got, taken: vec![true; n], readers: HashMap::new() }), moved: Notify::new(), stop: AtomicBool::new(false), got: AtomicU64::new(size), next_reader: AtomicU64::new(0), saved: Mutex::new(std::time::Instant::now()) }))
    }

    /// Starts one, or goes on with what is there of the same file.
    pub fn open(path: &Path, item: &str, size: u64, modified: &str) -> Result<Arc<Store>> {
        if size == 0 {
            bail!("the file on the server is empty");
        }
        let dir = path.parent().ok_or_else(|| anyhow!("no folder"))?;
        std::fs::create_dir_all(dir).map_err(|e| anyhow!("can't make the folder {}: {e}", dir.display()))?;
        let n = size.div_ceil(PIECE) as usize;
        let old: Option<Map> = std::fs::read(map(path)).ok().and_then(|b| serde_json::from_slice(&b).ok());
        let file = File::options().read(true).write(true).create(true).truncate(false).open(part(path)).map_err(|e| anyhow!("can't write in {}: {e}", dir.display()))?;
        let have = match old {
            Some(m) if m.item == item && m.size == size && m.modified == modified && m.have.len() == n && file.metadata()?.len() == size => m.have,
            _ => vec![false; n],
        };
        let missing: u64 = (0..n).filter(|&i| !have[i]).map(|i| piece_len(size, i)).sum();
        if file.metadata()?.len() != size {
            let free = fs4::available_space(dir).unwrap_or(u64::MAX);
            if free < missing + (256 << 20) {
                drop(file);
                let _ = std::fs::remove_file(part(path));
                bail!("the disk is too full: it needs {}, {} is free", super::size(missing), super::size(free));
            }
            #[cfg(windows)]
            sparse(&file); // else Windows writes zeros up to where the last piece begins
            file.set_len(size)?;
        }
        let got: Vec<u32> = (0..n).map(|i| if have[i] { piece_len(size, i) as u32 } else { 0 }).collect();
        let total = got.iter().map(|&g| g as u64).sum();
        let s = Store { file, path: path.into(), item: item.into(), size, modified: modified.into(), p: Mutex::new(Pieces { got, taken: have, readers: HashMap::new() }), moved: Notify::new(), stop: AtomicBool::new(false), got: AtomicU64::new(total), next_reader: AtomicU64::new(0), saved: Mutex::new(std::time::Instant::now()) };
        s.remember()?;
        Ok(Arc::new(s))
    }

    /// What is noted as here has to be on the disk first, or a power cut leaves holes.
    fn remember(&self) -> Result<()> {
        let mut saved = self.saved.lock().unwrap();
        *saved = std::time::Instant::now();
        let have = { let p = self.p.lock().unwrap(); p.got.iter().enumerate().map(|(i, &g)| g as u64 == piece_len(self.size, i)).collect() };
        self.file.sync_data()?;
        write_json(&map(&self.path), &Map { item: self.item.clone(), size: self.size, modified: self.modified.clone(), have })
    }

    pub fn complete(&self) -> bool { self.got.load(Relaxed) >= self.size }

    /// How many bytes can be read at `at` right now.
    pub fn ready(&self, at: u64) -> u64 {
        if at >= self.size { return 0; }
        let p = self.p.lock().unwrap();
        let mut i = (at / PIECE) as usize;
        let mut end = i as u64 * PIECE + p.got[i] as u64;
        while p.got[i] as u64 == piece_len(self.size, i) && i + 1 < p.got.len() && end < at + (1 << 20) {
            i += 1;
            end += p.got[i] as u64;
        }
        end.saturating_sub(at)
    }

    pub fn read(&self, b: &mut [u8], at: u64) -> std::io::Result<usize> { read_at(&self.file, b, at) }

    /// What a console is reading comes first; its place is moved as it goes.
    pub fn reader(self: &Arc<Self>) -> Reader { Reader { id: self.next_reader.fetch_add(1, Relaxed), s: self.clone() } }

    fn take(&self) -> Option<usize> {
        let mut p = self.p.lock().unwrap();
        let mut from: Vec<usize> = p.readers.values().map(|&at| (at / PIECE) as usize).collect();
        from.sort_unstable();
        from.push(0);
        let i = from.iter().find_map(|&f| (f..p.taken.len()).find(|&i| !p.taken[i]))?;
        p.taken[i] = true;
        Some(i)
    }

    /// Fills it up. Ends early when `stop` is set.
    pub async fn fetch(self: &Arc<Self>, api: &Api, item: &str, link: String, lines: usize) -> Result<()> {
        let link = Arc::new(tokio::sync::Mutex::new((link, 0u32)));
        let mut set = tokio::task::JoinSet::new();
        for _ in 0..lines.clamp(1, 32) {
            let (s, api, item, link) = (self.clone(), api.clone(), item.to_string(), link.clone());
            set.spawn(async move { s.line(&api, &item, &link).await });
        }
        let mut first = Ok(());
        while let Some(r) = set.join_next().await {
            let r = r.map_err(|e| anyhow!("{e}")).and_then(|r| r);
            if r.is_err() && first.is_ok() {
                first = r;
                self.stop.store(true, Relaxed);
            }
        }
        self.remember()?;
        self.moved.notify_waiters();
        first?;
        if !self.complete() {
            return Ok(()); // paused
        }
        self.file.sync_all()?;
        std::fs::rename(part(&self.path), &self.path).map_err(|e| anyhow!("can't give the file its name: {e}"))?;
        let _ = std::fs::remove_file(map(&self.path));
        Ok(())
    }

    async fn line(&self, api: &Api, item: &str, link: &tokio::sync::Mutex<(String, u32)>) -> Result<()> {
        while let Some(i) = self.take() {
            let r = self.piece(api, item, link, i).await;
            if self.p.lock().unwrap().got[i] as u64 != piece_len(self.size, i) {
                let mut p = self.p.lock().unwrap(); // for whoever goes on with it
                self.got.fetch_sub(p.got[i] as u64, Relaxed);
                p.got[i] = 0;
                p.taken[i] = false;
            }
            r?;
            if self.stop.load(Relaxed) { return Ok(()); }
            let due = self.saved.try_lock().is_ok_and(|t| t.elapsed() > Duration::from_secs(10));
            if due { tokio::task::block_in_place(|| self.remember())?; }
        }
        Ok(())
    }

    async fn piece(&self, api: &Api, item: &str, link: &tokio::sync::Mutex<(String, u32)>, i: usize) -> Result<()> {
        let (from, len) = (i as u64 * PIECE, piece_len(self.size, i));
        let (mut done, mut tries) = (0u64, 0u32);
        while done < len {
            if self.stop.load(Relaxed) { return Ok(()); }
            if tries > 0 {
                tokio::time::sleep(Duration::from_secs([1, 2, 5, 10, 20, 30][(tries as usize - 1).min(5)])).await;
            }
            tries += 1;
            let (path, age) = link.lock().await.clone();
            let resp = match api.range(&path, from + done, from + len, &self.modified).await {
                Ok(r) => r,
                Err(LinkError::Fatal(e)) if e == "expired" => {
                    let mut l = link.lock().await;
                    if l.1 == age { // the first to notice gets a new one for all
                        if age > 50 { bail!("the server's links expire at once; check its clock"); }
                        *l = (api.link(item).await?, age + 1);
                    }
                    continue;
                }
                Err(LinkError::Fatal(e)) => bail!("{e}"),
                Err(LinkError::Retry(e)) if tries > 60 => bail!("{e}"),
                Err(LinkError::Retry(_)) => continue,
            };
            let mut body = resp.bytes_stream();
            while let Some(Ok(b)) = body.next().await {
                if self.stop.load(Relaxed) { return Ok(()); }
                if done + b.len() as u64 > len { bail!("the server sent too much"); }
                tokio::task::block_in_place(|| write_at(&self.file, &b, from + done)).map_err(|e| anyhow!("can't write the file: {e}"))?;
                done += b.len() as u64;
                self.p.lock().unwrap().got[i] = done as u32;
                self.got.fetch_add(b.len() as u64, Relaxed);
                self.moved.notify_waiters();
                tries = 0;
            }
        }
        Ok(())
    }
}

pub struct Reader { id: u64, s: Arc<Store> }
impl Reader {
    pub fn at(&self, at: u64) { self.s.p.lock().unwrap().readers.insert(self.id, at); }
}
impl Drop for Reader {
    fn drop(&mut self) { self.s.p.lock().unwrap().readers.remove(&self.id); }
}

fn piece_len(size: u64, i: usize) -> u64 { PIECE.min(size - i as u64 * PIECE) }

pub fn forget(path: &Path) {
    for p in [part(path), map(path), path.to_path_buf()] {
        let _ = std::fs::remove_file(p);
    }
}

#[cfg(windows)]
fn sparse(f: &File) {
    use std::os::windows::io::AsRawHandle;
    use windows_sys::Win32::System::{IO::DeviceIoControl, Ioctl::FSCTL_SET_SPARSE};
    let mut n = 0u32;
    // Fails on FAT drives, which only makes the start slower.
    unsafe { DeviceIoControl(f.as_raw_handle() as _, FSCTL_SET_SPARSE, std::ptr::null(), 0, std::ptr::null_mut(), 0, &mut n, std::ptr::null_mut()) };
}
