# Delos PS

**English** · [ภาษาไทย](README.th.md)

Your own PS4 and PS5 packages on a seedbox, installed on your console over the network. A sibling of [Delos](https://github.com/un4ckn0wl3z/delos), sharing its users, HTTPS, rtorrent, log and update code.

> **Proof of concept (0.1).** The server and the payload are tested together on Linux. The payload has not run on a real PS5 yet.

For packages you made from games you own, and homebrew. The console must already be able to run them (jailbreak and kstuff); this project does neither.

- **Server** (`server/`, Go, one file): reads names, covers and versions out of `.pkg` files, users with their own libraries, consoles paired by code, torrents through your rtorrent, HTTPS with Let's Encrypt, history, logs, self-update.
- **Payload** (`payload/`, C, `delos-ps.elf`): a page on the console at port 9777 that lists the library and hands a package to the system's own installer. No copy is staged first.

## Start

1. **Server**, on the seedbox (after the first release):
   `curl -fsSL https://raw.githubusercontent.com/un4ckn0wl3z/delos-ps/main/deploy/install.sh | PKG_ROOT=~/torrents/rtorrent bash`
   With a file you built or downloaded: copy it and `deploy/install.sh` there, then `BINARY=./delos-ps-server-linux-amd64 PKG_ROOT=… bash install.sh`.
2. **Payload**: jailbreak, load kstuff, then send `delos-ps.elf` to the ELF loader: `nc -w 5 <PS5 IP> 9021 < delos-ps.elf`. A notification shows the page's address.
3. Open it on a phone, enter the server's address, press **Pair**, and type the code on the server's page under **Consoles**.

## The three routes

| Route | Who downloads | |
|---|---|---|
| proxy | the payload, over its own TLS | resumes by itself; the payload must keep running |
| http | the system, straight from the server | not encrypted; the link opens that one file only |
| https | the system, straight from the server | needs a certificate the console trusts |

## Good to know

- **Already running Delos with Let's Encrypt on the same host name?** Use its certificate: add `DELOSPS_TLS_CERT='<Delos data>/tls/acme.crt'` and `DELOSPS_TLS_KEY='<Delos data>/tls/acme.key'` to `~/delos-ps/delos-ps.env` and run `run.sh restart`. Renewals are picked up by themselves.
- Installing a game that is already there removes the installed copy and its updates first. The page asks.
- The payload changes only its own process's rights (root, the install service's identity). It does not patch the kernel.
- The payload's page has no password: anyone on your home network can use it.
- Files stay where they are. Nothing here deletes a package.

## Build

`cd server && go build` · `cd payload && ./get-deps.sh && make PS5_PAYLOAD_SDK=…` (an SDK new enough for 14.42) · `python3 tests/e2e.py`

## Thanks

[ps5-payload-dev](https://github.com/ps5-payload-dev/sdk) (the SDK, GPL-3.0-or-later, linked into the payload), [LightningMods](https://github.com/etaHEN/etaHEN) for the install write-up, [ps5upload](https://github.com/phantomptr/ps5upload) for what the installer reads past its known fields and for PS5 package notes, [mbedTLS](https://github.com/Mbed-TLS/mbedtls).
