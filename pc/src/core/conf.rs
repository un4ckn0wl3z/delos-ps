//! Settings, in the user's own profile.
use serde::{Deserialize, Serialize, de::DeserializeOwned};
use std::path::{Path, PathBuf};

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize, Deserialize, Default)]
pub enum Mode {
    /// The console starts at once and gets what has arrived so far.
    Live,
    /// Everything first, then to the console over the LAN.
    #[default]
    First,
}

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct Conf {
    pub server: String,
    pub key: String,
    pub user: String,
    /// sha256 of the server's public key, when its certificate is its own.
    pub pin: String,
    pub folder: PathBuf,
    pub lines: usize,
    pub port: u16,
    /// This PC's address on the LAN; empty = found out.
    pub lan_ip: String,
    pub mode: Mode,
    pub console: String,
    /// Delete the file here once a live one is through.
    pub drop_live: bool,
}

impl Default for Conf {
    fn default() -> Self {
        let folder = dirs::download_dir().or_else(dirs::home_dir).unwrap_or_default().join("Delos PS");
        Conf { server: String::new(), key: String::new(), user: String::new(), pin: String::new(), folder, lines: 16, port: 26480, lan_ip: String::new(), mode: Mode::First, console: String::new(), drop_live: false }
    }
}

pub fn data_dir() -> PathBuf {
    match std::env::var_os("DELOSPS_PC_DATA") {
        Some(d) => d.into(),
        None => dirs::config_dir().unwrap_or_default().join("DelosPS"),
    }
}

pub fn load<T: DeserializeOwned + Default>(name: &str) -> T {
    std::fs::read(data_dir().join(name)).ok().and_then(|b| serde_json::from_slice(&b).ok()).unwrap_or_default()
}

pub fn save<T: Serialize>(name: &str, v: &T) {
    let r = std::fs::create_dir_all(data_dir()).map_err(anyhow::Error::from).and_then(|_| write_json(&data_dir().join(name), v));
    if let Err(e) = r {
        eprintln!("{name}: {e}");
    }
}

/// Whole or not at all.
pub fn write_json<T: Serialize>(path: &Path, v: &T) -> anyhow::Result<()> {
    let tmp = path.with_extension("tmp");
    #[cfg(unix)]
    {
        use std::{io::Write, os::unix::fs::OpenOptionsExt};
        std::fs::OpenOptions::new().create(true).truncate(true).write(true).mode(0o600).open(&tmp)?.write_all(&serde_json::to_vec(v)?)?;
    }
    #[cfg(not(unix))]
    std::fs::write(&tmp, serde_json::to_vec(v)?)?;
    std::fs::rename(&tmp, path)?;
    Ok(())
}
