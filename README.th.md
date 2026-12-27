# Delos PS

[English](README.md) · **ภาษาไทย**

คลัง package PS4 / PS5 ของคุณเองบน seedbox แล้วติดตั้งลงเครื่องผ่านเน็ต เป็นพี่น้องของ [Delos](https://github.com/un4ckn0wl3z/delos) และใช้โค้ดผู้ใช้, HTTPS, rtorrent, log และอัปเดตร่วมกัน

> **ยังเป็น PoC (0.1)** server กับ payload ทดสอบด้วยกันบน Linux แล้ว แต่ payload ยังไม่เคยรันบน PS5 จริง

สำหรับ package ที่ทำจากเกมที่คุณเป็นเจ้าของ และ homebrew ตัวเครื่องต้อง jailbreak และโหลด kstuff เองก่อน โปรเจ็คนี้ไม่ได้ทำส่วนนั้น

## เริ่มใช้

1. **Server** บน seedbox (หลังมี release แรก):
   `curl -fsSL https://raw.githubusercontent.com/un4ckn0wl3z/delos-ps/main/deploy/install.sh | PKG_ROOT=~/torrents/rtorrent bash`
   ถ้ามีไฟล์ server อยู่แล้ว: คัดลอกไฟล์กับ `deploy/install.sh` ขึ้นไป แล้วรัน `BINARY=./delos-ps-server-linux-amd64 PKG_ROOT=… bash install.sh`
2. **Payload**: jailbreak, โหลด kstuff แล้วส่ง `delos-ps.elf` เข้า ELF loader: `nc -w 5 <IP ของ PS5> 9021 < delos-ps.elf` เครื่องจะแจ้งเตือนที่อยู่ของหน้าเว็บ
3. เปิดหน้านั้นบนมือถือ ใส่ที่อยู่ server กด **Pair** แล้วพิมพ์รหัสที่ได้ในหน้า server เมนู **Consoles**

## วิธีโหลด 3 แบบ

| แบบ | ใครโหลด | |
|---|---|---|
| proxy | payload ผ่าน TLS ของตัวเอง | ต่อเองเมื่อเน็ตหลุด แต่ payload ต้องรันอยู่ตลอด |
| http | ระบบ PS5 โหลดตรงจาก server | ไม่เข้ารหัส ลิงก์เปิดได้แค่ไฟล์นั้น |
| https | ระบบ PS5 โหลดตรงจาก server | ใบรับรองต้องเป็นตัวที่เครื่องเชื่อถือ |

## ควรรู้

- **มี Delos ที่ใช้ Let's Encrypt บนชื่อโดเมนเดียวกันอยู่แล้ว** ใช้ใบรับรองร่วมกันได้: เพิ่ม `DELOSPS_TLS_CERT='<data ของ Delos>/tls/acme.crt'` และ `DELOSPS_TLS_KEY='<data ของ Delos>/tls/acme.key'` ใน `~/delos-ps/delos-ps.env` แล้วรัน `run.sh restart` พอ Delos ต่ออายุใบรับรองก็ใช้ใบใหม่เอง
- ติดตั้งเกมที่มีในเครื่องอยู่แล้ว ระบบจะลบตัวเดิมและอัปเดตของมันก่อน หน้าเว็บจะถามก่อนเสมอ
- payload เปลี่ยนสิทธิ์เฉพาะ process ของตัวเอง ไม่ได้ patch kernel
- หน้าเว็บของ payload ไม่มีรหัสผ่าน ใครอยู่ในเน็ตบ้านเดียวกันก็ใช้ได้
- โปรแกรมนี้ไม่ลบไฟล์ package ใดๆ
