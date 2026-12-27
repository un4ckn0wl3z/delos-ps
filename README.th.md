<p align="center"><img src="docs/images/banner.png" alt="Delos PS" width="100%"></p>

<p align="center">
  <a href="https://github.com/un4ckn0wl3z/delos-ps/releases/latest"><img alt="Release" src="https://img.shields.io/github/v/release/un4ckn0wl3z/delos-ps?style=flat-square&color=3b6fd6"></a>
  <a href="https://github.com/un4ckn0wl3z/delos-ps/actions/workflows/build.yml"><img alt="Build" src="https://img.shields.io/github/actions/workflow/status/un4ckn0wl3z/delos-ps/build.yml?branch=main&style=flat-square"></a>
</p>

<p align="center"><a href="README.md">English</a> · <b>ภาษาไทย</b></p>

เก็บ package PS4 / PS5 ของคุณเองไว้บน seedbox แล้วติดตั้งลงเครื่องผ่านเน็ต Delos PS เป็นพี่น้องของ [Delos](https://github.com/un4ckn0wl3z/delos) และใช้โค้ดส่วนผู้ใช้, HTTPS, rtorrent, log และอัปเดตร่วมกัน

> [!NOTE]
> **ยังเป็นช่วงแรก (0.7)** รันบน PS5 จริงแล้ว แต่ลองแค่เฟิร์มแวร์ **14.42** เฟิร์มแวร์อื่นอาจใช้ได้ แต่ยังไม่มีใครลอง
>
> | บน PS5 เฟิร์มแวร์ 14.42 | |
> |---|---|
> | payload, จับคู่, ดูคลังเกม | ใช้ได้ |
> | ติดตั้ง package PS5 ผ่าน http | ใช้ได้ |
> | proxy | ใช้ได้ ความเร็ว 12 ถึง 17 MB/s จาก seedbox ที่อยู่ไกล เมื่อดึงหลายเส้น (0.5 ขึ้นไป) ก่อนหน้านั้นราว 1 MB/s |
> | แอป Windows ทั้งสองโหมด | ทดสอบกับ payload ที่ build บน Linux ยังไม่ได้ลองกับ PS5 จริง |
> | ROM, https, ปุ่ม **Run** กับ **Copy** ของ homebrew, package PS4, อัปเดต และ DLC | ทดสอบบน Linux เท่านั้น |

ทำไว้สำหรับ package จากเกมที่คุณเป็นเจ้าของ และ homebrew ทั้ง package, payload และแอปแบบโฟลเดอร์ ตัวเครื่องต้อง jailbreak และโหลด kstuff เองก่อน โปรเจ็คนี้ไม่ได้ทำส่วนนั้น

## ทำงานยังไง

<img src="docs/images/how-it-works.th.svg" alt="ใช้มือถือจับคู่ server กับ payload แล้วเลือกเกม จากนั้น proxy ใน payload หรือ server จะส่งไฟล์ให้ตัวติดตั้งของ PS5" width="100%">

- **Server** (`server/`, Go, ไฟล์เดียว) รันบน seedbox
- **Payload** (`payload/`, C, `delos-ps.elf`) รันบน PS5 เปิดหน้าเว็บที่พอร์ต 9777 แล้วส่ง package ให้ตัวติดตั้งของระบบโดยตรง ไม่ต้องเก็บไฟล์ไว้ในเครื่องก่อน
- **แอป Windows** (`pc/`, Rust + Dioxus) มีหรือไม่มีก็ได้ โหลดไฟล์มาที่ PC แล้วส่งให้ PS5 ผ่านเน็ตในบ้าน

## ภาพหน้าจอ

เกมในภาพเป็นเกมสมมติ

**คลังเกม** อ่านชื่อ ปก และเวอร์ชันจากไฟล์ `.pkg`

<img src="docs/images/server-library.png" alt="หน้าคลังเกม มีปกเกม 6 เกม" width="100%">

**หน้าเกม** รวมอัปเดตกับ DLC ไว้ด้วยกัน ไม่ว่าไฟล์จะอยู่โฟลเดอร์ไหน ภาพพื้นหลังก็มาจากใน package

<img src="docs/images/server-game.png" alt="หน้าเกมที่มีภาพพื้นหลัง อัปเดต และ DLC" width="100%">

**ฝั่งเครื่อง PS5** เปิดหน้าของ payload บนมือถือ จับคู่ครั้งเดียว แล้วเลือกเกมได้เลย

<p align="center">
  <img src="docs/images/payload-pair.png" alt="หน้า payload แสดงรหัสจับคู่ 6 หลัก" width="40%">
  &nbsp;
  <img src="docs/images/payload-games.png" alt="หน้า payload ขณะกำลังโหลดเกม พร้อมรายการเกมที่ติดตั้งได้" width="40%">
</p>

**Homebrew** แยกจากเกม มีตัวกรองของตัวเอง

<img src="docs/images/server-homebrew.png" alt="หน้าคลังที่กรองเฉพาะ homebrew" width="100%">

<p align="center">
  <img src="docs/images/payload-homebrew.png" alt="หน้า payload แสดง homebrew มีแอปแบบโฟลเดอร์ให้คัดลอก และ payload ให้รัน" width="40%">
</p>

**Activity** ดูว่ากำลังโหลดอะไรอยู่ และเคยติดตั้งอะไรไปแล้ว

<img src="docs/images/server-activity.png" alt="หน้า Activity ขณะกำลังโหลดเกม" width="100%">

**Admin** จัดการคลัง ผู้ใช้ การตั้งค่า HTTPS และอัปเดต

<img src="docs/images/server-admin.png" alt="หน้า Admin" width="100%">

## ทำอะไรได้บ้าง

| | |
|---|---|
| คลังเกม | มีได้หลายโฟลเดอร์ กำหนดได้ว่าใครเห็นคลังไหน รวมเกมกับอัปเดตและ DLC ไว้ด้วยกัน และเตือนไฟล์ที่ยังโหลดไม่ครบ |
| Homebrew | มีคลังแยกของตัวเอง เก็บได้ทั้ง package, payload `.elf` และแอปแบบโฟลเดอร์ |
| ROM | ราว 40 ระบบ เลือกโฟลเดอร์ปลายทางเองได้ มีคิวโหลด |
| ข้อมูลเกม | เรื่องย่อ ปี แนวเกม คะแนน และภาพจาก IGDB ส่วนปก ROM ไม่ต้องใช้ key |
| เครื่อง PS5 | จับคู่ด้วยรหัส 6 หลัก แต่ละเครื่องมีกุญแจของตัวเอง ถอนออกได้ และแสดงเกมที่ลงแล้ว เวอร์ชัน กับพื้นที่ว่าง |
| สั่งลงจากที่ไหนก็ได้ | ส่ง package ไปที่ PS5 จากหน้าเว็บของ server |
| แอป Windows | คิวบน PC ที่สั่งลง PS5 ให้ เลือกส่งสดหรือโหลดให้ครบก่อนก็ได้ |
| ไฟล์บีบอัด | แตก `.zip`, `.rar`, `.7z` ให้หลังโหลดเสร็จ รวมแบบแยกเป็นส่วน |
| ตรวจไฟล์ | ตรวจว่า package และไฟล์บีบอัดเสียหรือไม่ |
| แจ้งเตือน | Discord และ Telegram |
| การติดตั้ง | ดูความคืบหน้า ยกเลิก และดูประวัติ ลิงก์มีลายเซ็นและวันหมดอายุ |
| ดาวน์โหลด | ลิงก์ http / https เข้าคลังโดยตรง โหลดต่อได้ ส่วน magnet และ `.torrent` ผ่าน rtorrent ของคุณ |
| เบราว์เซอร์ | extension และ userscript ที่ส่งไฟล์ไปโหลดบน server |
| ไฟล์ | แอดมินย้าย เปลี่ยนชื่อ และลบไฟล์ในคลังได้ มีถังขยะ |
| HTTPS | ใช้พอร์ตเดียวกับ http ขอใบรับรอง Let's Encrypt ผ่าน DNS ของ Cloudflare |
| ดูแลระบบ | ดู log, restart จากหน้าเว็บ อัปเดตตัวเองจาก GitHub releases และมี image สำหรับ Docker |

## ติดตั้ง

### 1. Server

รันบน seedbox:

```bash
curl -fsSL https://raw.githubusercontent.com/un4ckn0wl3z/delos-ps/main/deploy/install.sh \
  | PKG_ROOT=~/torrents/rtorrent bash
```

ถ้ามีไฟล์ server อยู่แล้ว ให้คัดลอกไฟล์นั้นกับ `deploy/install.sh` ขึ้น seedbox แล้วรัน:

```bash
BINARY=./delos-ps-server-linux-amd64 PKG_ROOT=~/torrents/rtorrent bash install.sh
```

พอเสร็จจะแสดงที่อยู่เว็บกับรหัสผ่านแอดมิน ไม่ต้องใช้สิทธิ์ root

### Server บน Docker

สำหรับเครื่องของคุณเองหรือ VPS ทั้ง x86-64 และ ARM64 ส่วน seedbox แบบแชร์มักไม่มี Docker ให้ใช้คำสั่งด้านบนแทน

```bash
mkdir delos-ps && cd delos-ps
curl -fsSLO https://raw.githubusercontent.com/un4ckn0wl3z/delos-ps/main/compose.yaml
echo "GAMES=/path/to/your/packages" > .env
echo "PUID=$(id -u)" >> .env && echo "PGID=$(id -g)" >> .env
docker compose up -d
docker compose logs   # แสดงรหัสผ่านแอดมินครั้งเดียว
```

จากนั้นเปิด `http://<IP ของเครื่อง>:26490` ใช้ https ได้ที่พอร์ตเดียวกัน

- ค่าอื่นที่ตั้งใน `.env` ได้ดูจาก `compose.yaml` เช่น `PORT`, `DATA`, `TZ`, Let's Encrypt และ rtorrent ที่มีอยู่แล้ว ผู้ใช้กับการตั้งค่าเก็บใน `./data`
- ถ้ามีหลายโฟลเดอร์ ให้เพิ่มเป็น volume แล้วเพิ่มเป็นคลังใน **Admin**
- อัปเดตด้วย `docker compose pull && docker compose up -d` ใน Docker ตัว server จะไม่อัปเดตตัวเอง
- ไม่ใช้ compose: `docker run -d --name delos-ps -p 26490:26490 -e PUID=1000 -e PGID=1000 -v ./data:/data -v /path/to/your/packages:/games ghcr.io/un4ckn0wl3z/delos-ps`
- build เอง: รัน `docker build -t ghcr.io/un4ckn0wl3z/delos-ps .` ใน repo นี้

### 2. Payload

โหลด `delos-ps.elf` จาก [release ล่าสุด](https://github.com/un4ckn0wl3z/delos-ps/releases/latest) จากนั้น jailbreak เครื่อง โหลด kstuff แล้วส่ง payload เข้า ELF loader:

```bash
nc -w 5 <IP ของ PS5> 9021 < delos-ps.elf
```

PS5 จะแจ้งเตือนที่อยู่ของหน้าเว็บ

### 3. จับคู่

1. เปิด `http://<IP ของ PS5>:9777` บนมือถือ
2. ใส่ที่อยู่ server แล้วกด **Pair with the server**
3. พิมพ์รหัสที่ได้ในหน้า server เมนู **Consoles**

<img src="docs/images/server-consoles.png" alt="หน้า Consoles ที่พิมพ์รหัสจับคู่แล้ว" width="100%">

### ไม่มีโดเมน

ใช้ IP ได้เลย ในหน้า payload ใส่ `https://<IP ของ server>:26490` ปิด **Check the server's certificate** แล้วจับคู่ เครื่องจะจำ server นี้ไว้ และไม่ยอมต่อกับเครื่องอื่นที่มาสวมแทน จะใช้ `http://` ก็ได้ แต่กุญแจของเครื่องจะถูกส่งแบบไม่เข้ารหัส ตอนโหลดให้เลือก proxy หรือ http เพราะแบบ https ตรงต้องใช้ใบรับรองที่เครื่องเชื่อถือ

## วิธีโหลด 3 แบบ

| แบบ | ใครโหลด | หมายเหตุ |
|---|---|---|
| proxy | payload ผ่าน TLS ของตัวเอง | โหลดต่อเองเมื่อเน็ตหลุด แต่ payload ต้องรันอยู่ตลอด ดึงหลายเส้นพร้อมกัน จึงเร็วที่สุดเมื่อ server อยู่ไกล |
| http | ระบบ PS5 โหลดตรงจาก server | ไม่เข้ารหัส ลิงก์เปิดได้แค่ไฟล์นั้นไฟล์เดียว |
| https | ระบบ PS5 โหลดตรงจาก server | ต้องใช้ใบรับรองที่เครื่องเชื่อถือ |

ตั้งจำนวนเส้นที่ proxy ใช้ต่อหนึ่งไฟล์ได้ในหน้าของ payload ที่ **Settings → More** (เริ่มที่ 16 เลือกได้ 1 ถึง 32) การเชื่อมต่อเส้นเดียวของ PS5 รับข้อมูลได้จำกัดต่อหนึ่งรอบไปกลับ server ที่อยู่ไกลจึงช้าถ้าใช้เส้นเดียว ดูความเร็วของแต่ละคำขอได้ใน log ส่วนสองวิธีที่ให้ระบบโหลดเองเร่งแบบนี้ไม่ได้

## Homebrew

ไปที่ **Admin → Libraries** แล้วเพิ่มโฟลเดอร์โดยเลือก Holds เป็น **Homebrew** หรือเปลี่ยนชนิดของคลังเดิม คลังแบบนี้ Delos PS จะหาเพิ่มให้ด้วย:

| ไฟล์ | บนเครื่อง PS5 |
|---|---|
| `.pkg` | ปุ่ม **Install** เหมือนเกม |
| `.elf` หรือ `.bin` ที่ข้างในเป็น ELF | ปุ่ม **Run** ส่งเข้า ELF loader พอร์ต 9021 ข้อความที่ payload พิมพ์จะอยู่ใน log ขนาดไม่เกิน 64 MB |
| โฟลเดอร์ที่มี `eboot.elf` หรือ `homebrew.js` | ปุ่ม **Copy** คัดลอกไปที่ `/data/homebrew/<โฟลเดอร์>` ให้ [homebrew launcher](https://github.com/ps5-payload-dev/websrv) ใช้ |

- payload มีสิทธิ์เต็มบนเครื่อง ใส่เฉพาะตัวที่เชื่อถือ เพราะผู้ใช้ทุกคนที่เห็นคลังนี้รันได้ และคนในเน็ตบ้านที่เปิดหน้าของ payload ได้ก็รันได้เช่นกัน
- คัดลอกซ้ำจะโหลดเฉพาะไฟล์ที่เปลี่ยน ไฟล์อื่นในโฟลเดอร์บนเครื่อง เช่น เซฟ จะยังอยู่
- คลังเกมปกติจะไม่สนใจ payload กับโฟลเดอร์ และมีแค่แอดมินที่เพิ่มดาวน์โหลดเข้าคลัง homebrew ได้ และต้องทำจากหน้าเว็บของ server เท่านั้น

## ROM

เพิ่มคลังโดยเลือก Holds เป็น **ROMs** แล้วแยกโฟลเดอร์ตามระบบ ใช้ชื่อแบบ RetroArch กับ ES-DE เช่น `nes`, `snes`, `n64`, `gb`, `gbc`, `gba`, `megadrive`, `psx`, `ps2`, `psp`, `saturn`, `dreamcast`, `arcade` ชื่ออื่นที่ใช้กันบ่อย เช่น `genesis` หรือ `ps1` ก็ได้ ใช้กับเกมที่คุณเป็นเจ้าของเท่านั้น

<img src="docs/images/server-roms.png" alt="หน้า ROM ที่มีเรื่องย่อ ปี และภาพ" width="100%">

- ไฟล์ `.cue`, `.gdi` หรือ `.m3u` กับไฟล์ที่มันอ้างถึง นับเป็นเกมเดียวและคัดลอกไปด้วยกัน ส่วน `.zip`, `.7z`, `.chd` ส่งไปทั้งไฟล์โดยไม่แตก
- กด **Download** ในหน้าของ PS5 แล้วเลือกได้ว่าจะเก็บที่ไหน: โฟลเดอร์ของ RetroArch ถ้าติดตั้งไว้ (`PPSA99169`), `/data/roms/<ระบบ>`, USB, โฟลเดอร์ที่ใช้ล่าสุด หรือเลือกเอง ติ๊ก **Always use this folder** ถ้าไม่อยากให้ถามอีกสำหรับระบบนั้น
- กดโหลดต่อคิวได้ถึง 200 รายการ ถ้ามีไฟล์ชื่อเดียวกันแต่เนื้อหาต่างกันอยู่แล้ว จะถามก่อนเขียนทับ

<p align="center">
  <img src="docs/images/payload-roms.png" alt="รายการ ROM ในหน้าของ PS5" width="40%">
  &nbsp;
  <img src="docs/images/payload-folder.png" alt="หน้าต่างเลือกโฟลเดอร์ที่จะเก็บ ROM" width="40%">
</p>

## ข้อมูลเกม

ตั้งค่าที่ **Admin → Game information**

- **ปก ROM** มาจาก [libretro-thumbnails](https://github.com/libretro-thumbnails/libretro-thumbnails) เปิดไว้ตั้งแต่แรกและไม่ต้องใช้ key ชื่อไฟล์ต้องเป็นแบบ No-Intro หรือ Redump เช่น `Game (USA).sfc`
- **[IGDB](https://www.igdb.com)** เพิ่มเรื่องย่อ ปี แนวเกม ผู้พัฒนา คะแนน และภาพ ใช้ได้ทั้ง ROM และเกม PS4 / PS5 ใช้ฟรีแบบไม่เชิงพาณิชย์ แต่ต้องมี key: ลงทะเบียนแอปที่ [dev.twitch.tv/console](https://dev.twitch.tv/console) แล้วคัดลอก Client ID กับ secret มาใส่

ข้อมูลที่หาเจอจะเก็บไว้บน server ของคุณ ถ้าชื่อไม่ใกล้เคียงพอ ระบบจะไม่เดา แอดมินเลือกเกมที่ถูกเองได้ที่ปุ่ม **Find it on IGDB** ส่วนเกมอาร์เคดใช้ชื่อไฟล์เป็นรหัสย่อ จึงต้องเลือกเอง

## ดาวน์โหลด

หน้า **Downloads** รับลิงก์ http, https, magnet และไฟล์ `.torrent` ใช้ได้ทั้งแอดมินและผู้ใช้ที่แอดมินอนุญาต

- เลือกคลังและโฟลเดอร์เองได้ ถ้าเป็น package หรือ ROM แบบตลับส่วนใหญ่ ให้ server เลือกจากชื่อไฟล์ก็ได้
- โหลดพร้อมกันได้ 3 ไฟล์ ถ้าหลุดหรือ restart จะโหลดต่อจากเดิมเมื่อเว็บต้นทางรองรับ ถ้าลิงก์หมดอายุ กด **New link** แล้วใส่ลิงก์ใหม่เพื่อโหลดต่อ
- ไม่เขียนทับไฟล์เดิม ถ้าชื่อซ้ำจะเติมเลข ถ้าทั้งชื่อและขนาดเท่ากันจะไม่โหลดซ้ำ
- แตก `.zip`, `.rar`, `.7z` ให้ข้างไฟล์เดิมเมื่อโหลดครบทุกส่วน ยกเว้นในคลัง ROM เพราะ emulator อ่านไฟล์ zip ได้เลย ถ้ามีรหัสผ่านหรือมาจาก torrent ให้ติ๊กไฟล์ในหน้า **Files** แล้วกด **Unpack** ส่วน `.zip` ที่มีรหัสผ่านเปิดไม่ได้ ตั้งค่าว่าจะแตกให้ไหมและลบไฟล์เดิมหลังแตกไหมได้ที่ **Admin → Settings**
- ตรวจ `.pkg` ให้เมื่อโหลดเสร็จ
- server โหลดจากอินเทอร์เน็ตเท่านั้น ไม่โหลดจากตัวเองหรือเครือข่ายภายใน

### ส่งจากเบราว์เซอร์

| | Extension | Userscript |
|---|---|---|
| ใช้กับ | Chrome, Edge, Brave | Tampermonkey |
| รับช่วง | ทุกการดาวน์โหลดที่เริ่มในเบราว์เซอร์ รวมปุ่มและ redirect | การคลิกลิงก์ไฟล์ โดยถามก่อนส่ง |
| ทำได้อีก | คลิกขวาที่ลิงก์, ลิงก์ทั้งหน้า, วางลิงก์เอง | ลิงก์ทั้งหน้า, ลิงก์ถัดไปที่คลิก |
| วิธีติดตั้ง | โหลด `delos-ps-extension.zip` จาก[รุ่นล่าสุด](https://github.com/un4ckn0wl3z/delos-ps/releases/latest) แตกไฟล์ เปิด `chrome://extensions` เปิด Developer mode แล้วกด **Load unpacked** | **Downloads → Userscript** บน server ของคุณ |

<p align="center">
  <img src="docs/images/browser-userscript.png" alt="userscript ถามว่าจะส่งไฟล์ที่คลิกไปไว้ที่ไหน" width="62%">
  &nbsp;
  <img src="docs/images/browser-extension.png" alt="หน้าต่างของ extension" width="30%">
</p>

1. กด **Connect** ในหน้า options ของ extension หรือ **Connect to the server** ในเมนู Tampermonkey จะมีรหัสขึ้นมา
2. พิมพ์รหัสในหน้าเว็บของ server ที่ **Downloads → Send from your browser**

- เบราว์เซอร์จะได้ key ที่ใช้เพิ่มและจัดการดาวน์โหลดได้อย่างเดียว ลบได้ที่หน้าเดียวกัน
- ส่งที่อยู่ของหน้าเว็บ ชื่อเบราว์เซอร์ และ cookie ของเว็บนั้นไปด้วย ไฟล์ที่ต้องล็อกอินจึงโหลดได้ cookie จะถูกลบเมื่อโหลดเสร็จ ถ้าที่อยู่ server เป็น `http://` จะไม่ส่ง cookie จนกว่าคุณจะอนุญาต เพราะคนอื่นระหว่างทางอ่านได้
- ลิงก์ที่ผูกกับเบราว์เซอร์หรือ IP เดียว และไฟล์ที่หน้าเว็บสร้างขึ้นเอง ส่งต่อไม่ได้ ให้โหลดในเบราว์เซอร์แทน: Alt+คลิก หรือ **Let the browser do it**

### ยังไม่มี rtorrent

**Admin → rtorrent** บอกว่าเจอ rtorrent หรือไม่ และอยู่ที่ไหน ถ้าไม่มี กด **Set it up for me** แล้ว server จะโหลดตัวที่ build สำเร็จ ([jesec/rtorrent](https://github.com/jesec/rtorrent) 0.9.8) ตรวจไฟล์ และรันไว้ให้ ไม่ต้องใช้ root ใช้ใน Docker ได้ด้วยที่พอร์ต 49200 ก่อนกดควรถามผู้ให้บริการว่ารัน client เองได้ไหม หลายเจ้ามี rtorrent ให้เปิดในหน้าแผงควบคุมอยู่แล้ว ค่าที่อยากตั้งเองใส่ใน `rtorrent/own.rc` ในโฟลเดอร์ data

## แอป Windows

<img src="docs/images/app-library.png" alt="แอป Windows แสดงคลังเกม และเปิดดูไฟล์ของเกมหนึ่ง" width="100%">

ทำงานเหมือนหน้าของ payload แต่อยู่บน PC และมีคิว ดึงไฟล์หลายเส้น โหลดต่อได้เมื่อหลุด แล้วส่งให้ PS5 ผ่านเน็ตในบ้าน

| โหมด | ทำอะไร | เหมาะกับ |
|---|---|---|
| **Live** (ส่งผ่านสด) | PS5 เริ่มติดตั้งทันที และรับไฟล์ไปพร้อมกับที่ PC โหลด | อยากเล่นเร็ว |
| **Download first** (โหลดก่อนแล้วลง) | โหลดลง PC ให้ครบ แล้วส่งให้ PS5 เร็วเท่าที่เน็ตในบ้านรับได้ | ตั้งคิวข้ามคืนโดยปิด PS5 ไว้, เน็ตช้าหรือหลุดบ่อย, อยากลงซ้ำทีหลัง |

1. โหลด `delos-ps-app-windows-x64.exe` จาก [release ล่าสุด](https://github.com/un4ckn0wl3z/delos-ps/releases/latest) เปิดได้เลย ไม่ต้องติดตั้ง แอปไม่มีลายเซ็น Windows อาจเตือน ให้กด **More info → Run anyway**
2. ใส่ที่อยู่ server แล้วพิมพ์รหัสที่ได้ในหน้า **Consoles** ของ server
3. ถ้า Windows ถามเรื่อง firewall ให้อนุญาต **Private networks**
4. เลือก PS5 ด้านบน แล้วกด **Install** ที่เกม

- server และ payload ต้องเป็น 0.7 ขึ้นไป payload ต้องรันอยู่ตอนลง และเปิดรับคำสั่งไว้ที่ **Settings → More** ส่วน PC กับ PS5 ต้องอยู่ในเน็ตบ้านเดียวกัน
- ลงเกมก่อน ตามด้วย update ล่าสุด แล้วจึง DLC โดยรอจนเครื่องมีเกมแล้วค่อยส่งตัวถัดไป
- ไฟล์อยู่ใน `Downloads\Delos PS` จนกว่าคุณจะลบ ถ้ายังมีงานค้าง การปิดหน้าต่างจะแค่ซ่อนไว้ข้างนาฬิกา
- แอปทำให้เน็ตเร็วขึ้นไม่ได้ ถ้า proxy ของ payload ใช้เน็ตเต็มเส้นอยู่แล้ว **Live** จะไม่เร็วกว่า
- Windows 10 อาจต้องลง [WebView2](https://developer.microsoft.com/microsoft-edge/webview2/) ของ Microsoft ก่อน ส่วน Windows 11 มีมาให้แล้ว

<img src="docs/images/app-queue.png" alt="คิวที่กำลังโหลดลง PC และส่งให้ PS5 พร้อมกัน" width="100%">

## สั่งลงจากหน้า server

เปิดเกมใน **Library** แล้วกด **Install** PS5 ต้องเปิดอยู่และ payload ต้องรันอยู่ แต่คุณอยู่ที่ไหนก็ได้ เพราะ payload เป็นฝ่ายถามงานจาก server จึงไม่ต้องเปิดพอร์ตที่บ้าน ดูผลได้ที่ **Consoles**

<img src="docs/images/server-install.png" alt="หน้าเกมที่บอกเวอร์ชันบนเครื่อง พื้นที่ว่าง และปุ่ม Install" width="100%">

- ส่งได้เฉพาะผู้ใช้ที่จับคู่เครื่องนั้น และส่งได้แค่ package ส่วน payload, โฟลเดอร์แอป และ ROM ต้องสั่งจากหน้าของ PS5
- ปิดได้ในหน้าของ payload ที่ **Settings → More**
- ทั้งสองหน้าบอกเวอร์ชันที่ลงอยู่ และเตือนเมื่อพื้นที่ในเครื่องไม่พอ เวอร์ชันอ่านจากไฟล์ในเครื่อง ถ้าลง update แล้วยังขึ้นเลขเก่า ให้ยึดตามที่ PS5 บอก

## ตรวจไฟล์เสีย

ปุ่ม **Check** ในหน้าเกมจะเทียบไฟล์กับสิ่งที่ไฟล์นั้นมีให้เทียบ

| ไฟล์ | เทียบกับ |
|---|---|
| ไฟล์ใน torrent | ทุกชิ้น โดย rtorrent |
| package PS4 | sha256 ของข้อมูลเกมที่อยู่ในหัวไฟล์ |
| package PS5 | checksum ของส่วนหัวเท่านั้น ตัวข้อมูลเกมไม่มี checksum ที่อ่านได้จากตรงนี้ จึงไม่ตอบว่า "ปกติ" |
| `.zip`, `.rar`, `.7z` | checksum ของทุกไฟล์ข้างใน |

ไฟล์ที่เสียจะมีป้ายบอกในคลังและบนหน้าของ PS5 ส่วน package ที่ถูกแก้โดยไม่อัปเดต checksum จะขึ้นว่าเสียด้วย

## แจ้งเตือน

ตั้ง Discord webhook หรือ Telegram bot ที่ **Admin → Notifications** เพื่อรับข้อความเมื่อดาวน์โหลด, torrent, แตกไฟล์ หรือติดตั้งเสร็จ และเมื่อมีอะไรไม่สำเร็จหรือไฟล์เสีย ชื่อไฟล์จะถูกส่งไปที่ Discord หรือ Telegram ด้วย

## ไฟล์

หน้า **Files** ให้แอดมินดูไฟล์ในแต่ละคลัง ย้าย เปลี่ยนชื่อ ลบ และสร้างโฟลเดอร์

<img src="docs/images/server-files.png" alt="หน้า Files ที่ติ๊กไว้สองไฟล์" width="100%">

- ย้ายข้ามดิสก์จะคัดลอกให้เสร็จก่อนแล้วค่อยลบต้นฉบับ และไม่เขียนทับไฟล์เดิม
- torrent จะตามไฟล์ที่ seed อยู่ไปด้วย ถ้าย้ายหรือลบแค่บางส่วน หรือเปลี่ยนชื่อไฟล์ของมัน torrent นั้นจะถูกเอาออกจากรายการของ rtorrent
- ไฟล์ที่ PS5 หรือดาวน์โหลดกำลังใช้อยู่ ย้ายหรือลบไม่ได้
- ไฟล์ที่ลบจะอยู่ในถังขยะ (**Bin**) 7 วัน หรือตามที่ตั้งใน **Admin → Settings** (0 = ไม่ใช้ถังขยะ) พื้นที่จะว่างจริงหลังจากนั้น หรือเมื่อกดล้างถังขยะ

## ควรรู้

- ลงเกมก่อน แล้วจึง update และ DLC ระบบวาง DLC ตาม ID ในไฟล์ จึงต้องมี title ID ตรงกับเกม DLC คนละโซนลงได้แต่เกมมองไม่เห็น
- ถ้าติดตั้งเกมที่มีในเครื่องอยู่แล้ว ระบบจะลบตัวเดิมและอัปเดตของมันก่อน หน้าเว็บจะถามก่อนทุกครั้ง
- หน้าเว็บของ payload ไม่มีรหัสผ่าน ใครอยู่ในเน็ตบ้านเดียวกันก็ใช้ได้
- payload เปลี่ยนสิทธิ์เฉพาะ process ของตัวเอง (root และตัวตนของบริการติดตั้ง) ไม่ได้ patch kernel
- Delos PS ไม่ลบไฟล์ package
- **มี Delos ที่ใช้ Let's Encrypt บนโดเมนเดียวกันอยู่แล้ว** ใช้ใบรับรองร่วมกันได้ เพิ่มบรรทัดนี้ใน `~/delos-ps/delos-ps.env` แล้วรัน `~/delos-ps/run.sh restart` เมื่อ Delos ต่ออายุใบรับรอง Delos PS จะใช้ใบใหม่เอง
  ```bash
  DELOSPS_TLS_CERT='<โฟลเดอร์ data ของ Delos>/tls/acme.crt'
  DELOSPS_TLS_KEY='<โฟลเดอร์ data ของ Delos>/tls/acme.key'
  ```

## Build เอง

```bash
cd server && go build
cd payload && ./get-deps.sh && make PS5_PAYLOAD_SDK=/opt/ps5-payload-sdk
python3 tests/e2e.py
cd pc && cargo build --release   # แอป Windows
python3 tests/pc.py pc/target/release/delos-ps-pc
```

เฟิร์มแวร์ 14.42 ต้องใช้ SDK ที่ build จาก branch `main` ตั้งแต่ commit `dfcd88c` ขึ้นไป

## ออก release

แก้เลขใน `VERSION` แล้ว push เข้า `main` เมื่อทดสอบผ่าน GitHub Actions จะออก release `v<VERSION>` ให้เอง มีไฟล์ server, payload, แอป Windows และ `SHA256SUMS` พร้อม push image ของ Docker ถ้าไม่ได้แก้ `VERSION` จะแค่ build และทดสอบ

## ขอบคุณ

- [ps5-payload-dev/sdk](https://github.com/ps5-payload-dev/sdk): SDK (GPL-3.0-or-later ถูกรวมอยู่ใน payload)
- [etaHEN](https://github.com/etaHEN/etaHEN) โดย LightningMods: บทความเรื่องการติดตั้ง package
- [ps5upload](https://github.com/phantomptr/ps5upload): ข้อมูลว่าตัวติดตั้งอ่านค่าอะไรเกินจากช่องที่รู้จัก และรูปแบบ package ของ PS5
- [Dioxus](https://github.com/DioxusLabs/dioxus): หน้าต่างของแอป Windows
- [jesec/rtorrent](https://github.com/jesec/rtorrent): rtorrent แบบ static
- [mbedTLS](https://github.com/Mbed-TLS/mbedtls)
