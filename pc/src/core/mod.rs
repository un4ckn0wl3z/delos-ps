//! Everything but the window: the server, the files on this PC, the queue, and the
//! small file server the console downloads from.
pub mod api;
pub mod conf;
pub mod queue;
pub mod serve;
pub mod shelf;
pub mod store;

pub const VERSION: &str = match option_env!("DELOSPS_VERSION") {
    Some(v) => v,
    None => "dev",
};

pub fn size(n: u64) -> String {
    let (mut v, mut u) = (n as f64, 0);
    while v >= 1024.0 && u < 4 {
        v /= 1024.0;
        u += 1;
    }
    let name = ["B", "KB", "MB", "GB", "TB"][u];
    if u < 2 { format!("{v:.0} {name}") } else { format!("{v:.1} {name}") }
}

/// 0.10 is newer than 0.9.
pub fn newer(a: &str, b: &str) -> bool {
    let nums = |s: &str| s.split('.').map(|p| p.parse::<u64>().unwrap_or(0)).collect::<Vec<_>>();
    let (a, b) = (nums(a), nums(b));
    for i in 0..a.len().max(b.len()) {
        let (x, y) = (a.get(i).copied().unwrap_or(0), b.get(i).copied().unwrap_or(0));
        if x != y {
            return x > y;
        }
    }
    false
}

pub fn token() -> String {
    rand::random::<[u8; 16]>().iter().map(|b| format!("{b:02x}")).collect()
}

/// A name that is fine for Windows and in an address: the console only takes these.
pub fn file_name(content_id: &str, item: &str) -> String {
    let ok = |s: &str| !s.is_empty() && s.len() <= 60 && s.chars().all(|c| c.is_ascii_alphanumeric() || c == '-' || c == '_');
    format!("{}.pkg", if ok(content_id) { format!("{content_id}-{}", &item[..item.len().min(8)]) } else { format!("package-{}", &item[..item.len().min(16)]) })
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn small_things() {
        assert_eq!((size(512).as_str(), size(5 << 30).as_str()), ("512 B", "5.0 GB"));
        assert!(newer("01.10", "01.9") && !newer("01.00", "1.0") && newer("0.7.0", "0.6.9"));
        assert_eq!(file_name("UP0000-CUSA00001_00-GAME", "abcdef0123456789"), "UP0000-CUSA00001_00-GAME-abcdef01.pkg");
        assert_eq!(file_name("../x", "abcdef"), "package-abcdef.pkg");
        assert_eq!(token().len(), 32);
    }
}
