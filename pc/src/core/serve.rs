//! The file server for the console: GET and HEAD of one file under a random address, with
//! ranges. A file that is still coming in is sent as far as it goes, and then waited for.
use super::store::{PIECE, Store};
use anyhow::Result;
use std::{collections::HashMap, net::{IpAddr, SocketAddr}, sync::{Arc, Mutex}, time::{Duration, Instant}};
use tokio::{io::{AsyncReadExt, AsyncWriteExt}, net::{TcpListener, TcpStream}};

pub struct Offer {
    pub store: Arc<Store>,
    name: String,
    /// By piece: how much of it went out.
    sent: Mutex<Vec<u32>>,
    pub last: Mutex<Option<Instant>>,
}

impl Offer {
    pub fn sent(&self) -> u64 { self.sent.lock().unwrap().iter().map(|&n| n as u64).sum() }
}

#[derive(Default)]
pub struct Server { offers: Mutex<HashMap<String, Arc<Offer>>>, pub port: Mutex<u16>, pub error: Mutex<String> }

fn home(ip: IpAddr) -> bool {
    match ip {
        IpAddr::V4(v) => v.is_private() || v.is_loopback() || v.is_link_local(),
        IpAddr::V6(v) => v.is_loopback() || v.to_ipv4_mapped().is_some_and(|v| home(v.into())),
    }
}

impl Server {
    pub fn offer(&self, token: &str, name: &str, store: Arc<Store>) -> Arc<Offer> {
        let n = store.size.div_ceil(PIECE) as usize;
        let mut m = self.offers.lock().unwrap();
        let sent = m.get(token).map(|o| o.sent.lock().unwrap().clone()).filter(|s| s.len() == n).unwrap_or_else(|| vec![0; n]);
        let o = Arc::new(Offer { store, name: name.into(), sent: Mutex::new(sent), last: Mutex::new(None) });
        m.insert(token.into(), o.clone());
        o
    }
    pub fn get(&self, token: &str) -> Option<Arc<Offer>> { self.offers.lock().unwrap().get(token).cloned() }
    pub fn withdraw(&self, token: &str) {
        if let Some(o) = self.offers.lock().unwrap().remove(token) {
            o.store.moved.notify_waiters();
        }
    }

    pub async fn run(self: Arc<Self>, port: u16) -> Result<()> {
        let l = match TcpListener::bind(("0.0.0.0", port)).await {
            Ok(l) => l,
            Err(_) => TcpListener::bind(("0.0.0.0", 0)).await?, // taken: any other
        };
        *self.port.lock().unwrap() = l.local_addr()?.port();
        loop {
            match l.accept().await {
                Ok((s, from)) if home(from.ip()) => {
                    let me = self.clone();
                    tokio::spawn(async move { let _ = me.answer(s, from).await; });
                }
                Ok(_) => {} // not from this network
                Err(_) => tokio::time::sleep(Duration::from_millis(200)).await,
            }
        }
    }

    async fn answer(&self, mut s: TcpStream, _from: SocketAddr) -> Result<()> {
        let mut head = Vec::new();
        let mut b = [0u8; 2048];
        while !head.windows(4).any(|w| w == b"\r\n\r\n") {
            let n = tokio::time::timeout(Duration::from_secs(20), s.read(&mut b)).await??;
            if n == 0 || head.len() > 16 << 10 { return Ok(()); }
            head.extend_from_slice(&b[..n]);
        }
        let head = String::from_utf8_lossy(&head).into_owned();
        let mut first = head.lines().next().unwrap_or_default().split(' ');
        let (method, path) = (first.next().unwrap_or_default(), first.next().unwrap_or_default());
        let mut parts = file_path(path).split('/').skip(1);
        let found = match (parts.next(), parts.next(), parts.next(), parts.next()) {
            (Some("f"), Some(t), Some(name), None) => self.get(t).filter(|o| o.name == name).map(|o| (t.to_string(), o)),
            _ => None,
        };
        let Some((token, offer)) = found.filter(|_| method == "GET" || method == "HEAD") else {
            s.write_all(b"HTTP/1.1 404 Not Found\r\nConnection: close\r\nContent-Length: 0\r\n\r\n").await?;
            return Ok(());
        };
        let total = offer.store.size;
        let range = head.lines().find_map(|l| l.split_once(':').filter(|(k, _)| k.eq_ignore_ascii_case("range")).map(|(_, v)| v.trim().to_string()));
        let (from, to, status) = match range.as_deref().map(|r| parse_range(r, total)) {
            None | Some(Ok(None)) => (0, total, "200 OK"),
            Some(Ok(Some((a, b)))) => (a, b, "206 Partial Content"),
            Some(Err(())) => {
                s.write_all(format!("HTTP/1.1 416 Range Not Satisfiable\r\nConnection: close\r\nContent-Range: bytes */{total}\r\nContent-Length: 0\r\n\r\n").as_bytes()).await?;
                return Ok(());
            }
        };
        let mut h = format!("HTTP/1.1 {status}\r\nContent-Type: application/octet-stream\r\nAccept-Ranges: bytes\r\nConnection: close\r\nContent-Length: {}\r\n", to - from);
        if status.starts_with("206") { h += &format!("Content-Range: bytes {from}-{}/{total}\r\n", to - 1); }
        s.write_all((h + "\r\n").as_bytes()).await?;
        if method == "HEAD" { return Ok(()); }
        let _ = s.set_nodelay(true);
        let reader = offer.store.reader();
        let mut buf = vec![0u8; 1 << 20];
        let mut at = from;
        while at < to {
            reader.at(at);
            let moved = offer.store.moved.notified();
            tokio::pin!(moved);
            moved.as_mut().enable(); // before looking, so nothing is missed in between
            let n = offer.store.ready(at).min(to - at).min(buf.len() as u64) as usize;
            if n == 0 {
                if self.get(&token).is_none() { return Ok(()); } // taken back
                tokio::select! {
                    _ = moved => {}
                    _ = tokio::time::sleep(Duration::from_secs(2)) => {}
                    r = s.readable() => { // the console hung up?
                        r?;
                        match s.try_read(&mut [0u8; 64]) { Ok(0) => return Ok(()), Ok(_) => {}, Err(e) if e.kind() == std::io::ErrorKind::WouldBlock => {}, Err(e) => return Err(e.into()) }
                    }
                }
                continue;
            }
            let n = tokio::task::block_in_place(|| offer.store.read(&mut buf[..n], at))?;
            if n == 0 { return Ok(()); }
            tokio::time::timeout(Duration::from_secs(600), s.write_all(&buf[..n])).await??;
            offer.count(at, n as u64);
            at += n as u64;
        }
        s.shutdown().await?;
        Ok(())
    }
}

impl Offer {
    fn count(&self, at: u64, n: u64) {
        *self.last.lock().unwrap() = Some(Instant::now());
        let mut v = self.sent.lock().unwrap();
        let (mut a, end) = (at, at + n);
        while a < end {
            let i = (a / PIECE) as usize;
            let stop = ((i as u64 + 1) * PIECE).min(end);
            v[i] = v[i].max((stop - i as u64 * PIECE) as u32); // the console reads forwards
            a = stop;
        }
    }
}

/// The console adds a query of its own to the address ("?…"), and may send all of it.
fn file_path(target: &str) -> &str {
    let t = target.strip_prefix("http://").map_or(target, |r| r.find('/').map_or("/", |i| &r[i..]));
    t.split(['?', '#']).next().unwrap_or_default()
}

/// None = the whole file (several ranges, or something odd), Err = beyond its end.
fn parse_range(r: &str, total: u64) -> Result<Option<(u64, u64)>, ()> {
    let Some((a, b)) = r.strip_prefix("bytes=").and_then(|r| r.split_once('-')) else { return Ok(None) };
    match (a.trim().parse::<u64>(), b.trim().parse::<u64>()) {
        (Ok(a), _) if a >= total => Err(()),
        (Ok(a), Ok(b)) if b >= a => Ok(Some((a, (b + 1).min(total)))),
        (Ok(a), _) if b.trim().is_empty() => Ok(Some((a, total))),
        (Err(_), Ok(n)) if a.trim().is_empty() && n > 0 => Ok(Some((total.saturating_sub(n), total))),
        _ => Ok(None),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn paths() {
        for t in ["/f/ab/x.pkg", "/f/ab/x.pkg?threadId=0&a=/b", "http://192.168.1.2:26480/f/ab/x.pkg?x"] {
            assert_eq!(file_path(t), "/f/ab/x.pkg");
        }
    }
    #[test]
    fn ranges() {
        assert_eq!(parse_range("bytes=0-9", 100), Ok(Some((0, 10))));
        assert_eq!(parse_range("bytes=90-", 100), Ok(Some((90, 100))));
        assert_eq!(parse_range("bytes=90-999", 100), Ok(Some((90, 100))));
        assert_eq!(parse_range("bytes=-5", 100), Ok(Some((95, 100))));
        assert_eq!(parse_range("bytes=100-", 100), Err(()));
        assert_eq!(parse_range("bytes=0-1,5-6", 100), Ok(None));
        assert_eq!(parse_range("bytes=9-3", 100), Ok(None));
        assert!(home("192.168.0.4".parse().unwrap()) && !home("8.8.8.8".parse().unwrap()));
    }
}
