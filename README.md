<p align="center"><img src="docs/images/banner.png" alt="Delos PS" width="100%"></p>

<p align="center">
  <a href="https://github.com/un4ckn0wl3z/delos-ps/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/un4ckn0wl3z/delos-ps?style=flat-square&color=3b6fd6"></a>
  <a href="https://github.com/un4ckn0wl3z/delos-ps/actions/workflows/build.yml"><img alt="Build" src="https://img.shields.io/github/actions/workflow/status/un4ckn0wl3z/delos-ps/build.yml?branch=main&style=flat-square"></a>
</p>

<p align="center"><b>English</b> · <a href="README.th.md">ภาษาไทย</a></p>

Host your own PS4 and PS5 packages on a seedbox and install them on your console over the network. Delos PS is a sibling of [Delos](https://github.com/un4ckn0wl3z/delos) and shares its code for users, HTTPS, rtorrent, logs and updates.

> [!NOTE]
> **Early days (0.6).** It runs on a real PS5, tried on firmware **14.42** only. Other firmware may work but has not been tried.
>
> | On a PS5 with 14.42 | |
> |---|---|
> | Payload, pairing, library | works |
> | Installing a PS5 package over http | works |
> | Proxy | works; 12 to 17 MB/s from a distant seedbox with several connections (0.5 or later), about 1 MB/s before that |
> | ROMs, https, **Run** and **Copy** for homebrew, PS4 packages, updates and add-ons | tested on Linux only |

It is meant for packages you made from games you own, and for homebrew: packages, payloads and app folders. The console must already be able to run them (jailbreak and kstuff). This project does neither.

## How it works

<img src="docs/images/how-it-works.en.svg" alt="A phone pairs the server with the payload and picks a game. The payload's proxy or the server itself feeds the PS5's system installer." width="100%">

- **Server** (`server/`, Go, a single file) runs on the seedbox.
- **Payload** (`payload/`, C, `delos-ps.elf`) runs on the PS5. It shows a page on port 9777 and hands the package to the system's own installer, so no copy is stored first.

## Screenshots

The games shown are made up.

**The library.** Names, covers and versions are read from the `.pkg` files.

<img src="docs/images/server-library.png" alt="Library page with six game covers" width="100%">

**A game.** Its updates and add-ons are listed with it, wherever the files are. The background comes from the package too.

<img src="docs/images/server-game.png" alt="A game opened, with its background picture, update and add-on" width="100%">

**On the console.** Open the payload's page from a phone, pair it once, then pick a game.

<p align="center">
  <img src="docs/images/payload-pair.png" alt="Payload page showing a six-digit pairing code" width="40%">
  &nbsp;
  <img src="docs/images/payload-games.png" alt="Payload page with a download in progress and games to install" width="40%">
</p>

**Homebrew.** Kept apart from the games, with a filter of its own.

<img src="docs/images/server-homebrew.png" alt="Library filtered to homebrew" width="100%">

<p align="center">
  <img src="docs/images/payload-homebrew.png" alt="Payload page showing homebrew: app folders to copy and payloads to run" width="40%">
</p>

**Activity.** What is downloading now, and what was installed before.

<img src="docs/images/server-activity.png" alt="Activity page with a download in progress" width="100%">

**Admin.** Libraries, users, settings, HTTPS and updates.

<img src="docs/images/server-admin.png" alt="Admin page" width="100%">

## Features

| | |
|---|---|
| Library | several folders; each user sees all or some of them; games grouped with their updates and add-ons; half-downloaded files are flagged |
| Homebrew | libraries of their own for packages, `.elf` payloads and app folders |
| ROMs | 40 or so systems, copied to the folder you choose, with a queue |
| Game information | story, year, genres, score and pictures from IGDB; box art for ROMs without a key |
| Consoles | paired with a six-digit code; each has its own key that you can remove; shows what is installed, its version and the free space |
| Install from anywhere | send a package to a console from the server's page |
| Archives | `.zip`, `.rar` and `.7z`, in parts too, are unpacked after downloading |
| Checks | packages and archives are checked for damage |
| Notifications | Discord and Telegram |
| Installs | progress, cancel, history, signed links that expire |
| Downloads | http and https links straight into a library, with resume; magnets and `.torrent` files through your rtorrent |
| Your browser | an extension and a userscript that send downloads to the server |
| Files | admins move, rename and delete what is in the libraries, with a bin |
| HTTPS | on the same port as http; Let's Encrypt through Cloudflare DNS |
| Upkeep | logs you can search, download and clear, restart from the web page, self-update from GitHub releases |

## Install

### 1. Server

On the seedbox:

```bash
curl -fsSL https://raw.githubusercontent.com/un4ckn0wl3z/delos-ps/main/deploy/install.sh \
  | PKG_ROOT=~/torrents/rtorrent bash
```

With a server file you already have, copy it and `deploy/install.sh` to the seedbox:

```bash
BINARY=./delos-ps-server-linux-amd64 PKG_ROOT=~/torrents/rtorrent bash install.sh
```

It prints the address and the admin's password. No root is needed.

### 2. Payload

Get `delos-ps.elf` from the [latest release](https://github.com/un4ckn0wl3z/delos-ps/releases/latest). Jailbreak the console, load kstuff, then send the payload to the ELF loader:

```bash
nc -w 5 <PS5 IP> 9021 < delos-ps.elf
```

A notification on the PS5 shows the page's address.

### 3. Pair

1. Open `http://<PS5 IP>:9777` on a phone.
2. Enter the server's address and press **Pair with the server**.
3. Type the code on the server's page, under **Consoles**.

<img src="docs/images/server-consoles.png" alt="Consoles page with the pairing code typed in" width="100%">

### Without a domain name

An IP address works. On the payload's page enter `https://<server IP>:26490`, turn off **Check the server's certificate**, then pair. The console remembers the server from then on and refuses another one in its place. `http://` works as well, but then the console's key travels unencrypted. Use the proxy or http way to download: https straight from the server needs a certificate the console trusts.

## The three ways to download

| Way | Who downloads | Notes |
|---|---|---|
| proxy | the payload, over its own TLS | several connections at once, the fastest when the server is far away; resumes by itself; the payload must keep running |
| http | the system, straight from the server | not encrypted; the link opens that one file only |
| https | the system, straight from the server | needs a certificate the console trusts |

How many connections the proxy opens for one file is set on the payload's page under **Settings → More** (16 at first, 1 to 32). One connection on the console carries only so much per round trip, so a distant server stays slow without this. The log shows the speed of every request. The two system ways can't be sped up like this.

## Homebrew

Under **Admin → Libraries**, add a folder that holds **Homebrew**, or change what an existing one holds. In such a library Delos PS also finds:

| What | On the console |
|---|---|
| `.pkg` | **Install**, the same as a game |
| `.elf`, or a `.bin` that is an ELF | **Run**: sent to the ELF loader on port 9021. What it prints goes to the log. Up to 64 MB |
| a folder with `eboot.elf` or `homebrew.js` in it | **Copy**: goes to `/data/homebrew/<folder>`, for the [homebrew launcher](https://github.com/ps5-payload-dev/websrv) |

- A payload has full rights on the console. Only put ones you trust there: every user who sees the library can run them, and so can anyone on your home network who opens the payload's page.
- Copying again fetches only the files that changed. Other files in the folder on the console, such as saves, stay.
- In a library of games, payloads and folders are ignored. Only admins may add downloads to a homebrew library, and only on the server's own page.

## ROMs

Add a library that holds **ROMs**, with a folder for each system, named as RetroArch and ES-DE name them: `nes`, `snes`, `n64`, `gb`, `gbc`, `gba`, `megadrive`, `psx`, `ps2`, `psp`, `saturn`, `dreamcast`, `arcade` and so on. Common other names (`genesis`, `ps1`) work too. Only use games you own.

<img src="docs/images/server-roms.png" alt="A ROM's page with its story, year and picture" width="100%">

- A `.cue`, `.gdi` or `.m3u` and the files it names are one game, and are copied together. `.zip`, `.7z` and `.chd` are taken as they are.
- **Download** on the console's page asks where to save: RetroArch's folder when it is installed (`PPSA99169`), `/data/roms/<system>`, a USB drive, the folder used last, or any folder you pick. Tick **Always use this folder** to stop being asked for that system.
- Downloads queue up, up to 200. A different file of the same name is only replaced after asking.

<p align="center">
  <img src="docs/images/payload-roms.png" alt="ROMs on the console's page" width="40%">
  &nbsp;
  <img src="docs/images/payload-folder.png" alt="Choosing the folder a ROM goes to" width="40%">
</p>

## Game information

Under **Admin → Game information**:

- **Box art for ROMs** comes from [libretro-thumbnails](https://github.com/libretro-thumbnails/libretro-thumbnails), on from the start and without a key. The file has to be named as No-Intro and Redump name it, like `Game (USA).sfc`.
- **[IGDB](https://www.igdb.com)** adds the story, year, genres, maker, score and pictures, for ROMs and for PS4 and PS5 games. It is free for non-commercial use and needs a key: register an application at [dev.twitch.tv/console](https://dev.twitch.tv/console), then copy its Client ID and secret.

Everything found is kept on your server. When the name isn't close enough nothing is filled in; an admin can choose the right game with **Find it on IGDB**. Arcade sets have short code names and have to be matched by hand.

## Downloads

**Downloads** takes http, https and magnet links, and `.torrent` files. Admins can use it, and users an admin allows to.

- A link goes to the library and folder you choose, or, for packages and most cartridge ROMs, where its name says it belongs.
- Three run at a time. They go on where they stopped after a break or a restart, when the site allows it. If a link has expired, **New link** carries on with a fresh one.
- Nothing is written over. A file of the same name gets a number, one of the same name and size isn't fetched again.
- `.zip`, `.rar` and `.7z` are unpacked beside the archive once every part is in, but not in ROM libraries, as emulators take them zipped. For one with a password, or one that came by torrent, tick it under **Files** and press **Unpack**. A `.zip` with a password can't be opened. Whether this happens, and whether the archive is deleted after, is set under **Admin → Settings**.
- A `.pkg` is checked for damage when it has come in.
- The server only fetches from the internet, never from itself or its own network.

### From your browser

| | Extension | Userscript |
|---|---|---|
| For | Chrome, Edge, Brave | Tampermonkey |
| Takes over | every download that starts in the browser, buttons and redirects too | clicks on links to files; it asks first |
| Also | right-click a link, all links on a page, a pasted link | all links on a page, the next link you click |
| Get it | `delos-ps-extension.zip` from the [latest release](https://github.com/un4ckn0wl3z/delos-ps/releases/latest); unpack it, open `chrome://extensions`, turn on Developer mode, **Load unpacked** | **Downloads → Userscript** on your server |

<p align="center">
  <img src="docs/images/browser-userscript.png" alt="The userscript asking where a clicked file should go" width="62%">
  &nbsp;
  <img src="docs/images/browser-extension.png" alt="The extension's popup" width="30%">
</p>

1. Press **Connect** in the extension's options, or **Connect to the server** in the Tampermonkey menu. It shows a code.
2. Type the code on the server's page, under **Downloads → Send from your browser**.

- The browser gets a key that can only add and manage downloads. Remove it on the same page.
- The page's address, the browser's name and the site's cookies go along, so files behind a sign-in work. Cookies are forgotten when the download is done. If your server's address is `http://`, cookies are not sent unless you allow it, because others on the way could read them.
- Links made for one browser or one address, and downloads a page builds by itself, can't be handed over. Keep those in the browser: Alt+click, or **Let the browser do it**.

## Install from the server's page

Open a game in the **Library** and press **Install**. The console has to be on with the payload running, but you can be anywhere: the payload asks the server for orders, so no port has to be opened at home. How it went is under **Consoles**.

<img src="docs/images/server-install.png" alt="A game's panel with its version on the console, the free space, and Install buttons" width="100%">

- Only the user who paired a console can send to it, and only packages. Payloads, app folders and ROMs are started from the console's own page.
- It can be switched off on the payload's page, under **Settings → More**.
- Both pages show the version that is installed and warn when the console's own storage is too small. The versions come from the console's own files; when an update was installed and the old version still shows, trust the console.

## Checking for damage

**Check** in a game's panel compares a file with whatever it carries to compare with:

| File | Compared with |
|---|---|
| part of a torrent | every piece, by rtorrent |
| PS4 package | the sha256 of the game's data in its header |
| PS5 package | the checksums of its headers only. The game's data has none that can be read here, so the answer is never "fine" |
| `.zip`, `.rar`, `.7z` | the checksum of every file in it |

A damaged file is marked in the library and on the console. Packages that a tool changed without updating their checksum are reported as damaged too.

## Notifications

Under **Admin → Notifications**, a Discord webhook or a Telegram bot tells you when a download, torrent, unpacking or install is done, and when something fails or is damaged. The names of the files go to Discord or Telegram.

## Files

**Files** shows admins what is in each library, to move, rename and delete, or to make folders.

<img src="docs/images/server-files.png" alt="The Files page with two files ticked" width="100%">

- Moving between disks copies first and deletes the original after. Nothing is written over.
- A torrent follows the files it seeds. If only a part of it is moved or deleted, or its file is renamed, it is taken off rtorrent's list.
- What a console or a download is using can't be moved or deleted.
- What you delete goes to the **Bin** for 7 days, or as long as you set under **Admin → Settings** (0 = no bin). Its room is only free after that, or when you empty the bin.

## Good to know

- Installing a game that is already there removes the installed copy and its updates first. The page asks before it does.
- The payload's page has no password: anyone on your home network can use it.
- The payload changes only its own process's rights (root, the install service's identity). It does not patch the kernel.
- Delos PS never deletes a package.
- **Already running Delos with Let's Encrypt on the same host name?** Use its certificate: add these lines to `~/delos-ps/delos-ps.env`, then run `~/delos-ps/run.sh restart`. Renewals are picked up by themselves.
  ```bash
  DELOSPS_TLS_CERT='<Delos data>/tls/acme.crt'
  DELOSPS_TLS_KEY='<Delos data>/tls/acme.key'
  ```

## Build

```bash
cd server && go build
cd payload && ./get-deps.sh && make PS5_PAYLOAD_SDK=/opt/ps5-payload-sdk
python3 tests/e2e.py
```

Firmware 14.42 needs an SDK built from its `main` branch, at commit `dfcd88c` or later.

## Releases

Raise the number in `VERSION` and push to `main`. When the tests pass, GitHub Actions makes the release `v<VERSION>` with the servers, the payload and `SHA256SUMS`. A push that leaves `VERSION` alone is only built and tested.

## Thanks

- [ps5-payload-dev/sdk](https://github.com/ps5-payload-dev/sdk): the SDK (GPL-3.0-or-later, linked into the payload)
- [etaHEN](https://github.com/etaHEN/etaHEN), LightningMods: the write-up on installing packages
- [ps5upload](https://github.com/phantomptr/ps5upload): what the installer reads past its known fields, and notes on PS5 packages
- [mbedTLS](https://github.com/Mbed-TLS/mbedtls)
