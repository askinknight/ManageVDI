# Inet VDI

โปรแกรมสำหรับให้ผู้ใช้เชื่อมต่อ Windows Remote Desktop ผ่านเว็บ ประกอบด้วย
Windows Service, Web Gateway, Control API และหน้าเว็บ RDP ในไฟล์โปรแกรมเดียว

```text
เว็บเบราว์เซอร์ -- HTTPS/WSS --> Inet VDI -- RDP --> Windows เครื่องนี้
```

## 1. Build โปรแกรมสำหรับนำไปแจกจ่าย

ทำบนเครื่องพัฒนาที่ใช้ Windows x64 และติดตั้ง Go แล้ว

เปิด PowerShell ในโฟลเดอร์โปรเจกต์ แล้วรัน:

```powershell
go test ./...
powershell -ExecutionPolicy Bypass -File scripts\build-release.ps1
```

ไฟล์ที่สร้างคือ `Inet-VDI.exe` ในโฟลเดอร์โปรเจกต์ เป็นโปรแกรม Windows x64
แบบไฟล์เดียว รวมหน้าเว็บและ Go dependencies แล้ว เครื่องปลายทางไม่ต้องติดตั้ง Go,
Node.js หรือ runtime เพิ่ม

การ build ปกติใช้หน้าเว็บที่มีอยู่ใน `web\dist` อยู่แล้ว หากต้องการสร้าง browser client
ขึ้นใหม่ ให้ติดตั้ง Git, Node.js และเครื่องมือ build ตามข้อกำหนดของโปรเจกต์ IronRDP
แล้วรันสคริปต์นี้ก่อน build โปรแกรม:

```powershell
powershell -ExecutionPolicy Bypass -File scripts\build-webclient.ps1
powershell -ExecutionPolicy Bypass -File scripts\build-release.ps1
```

## 2. ติดตั้งบนเครื่องที่จะให้บริการ

1. คัดลอก `Inet-VDI.exe` ไปยังเครื่อง Windows x64 ที่ต้องการใช้เป็น VDI
2. ดับเบิลคลิกไฟล์ แล้วกดยืนยันหน้าต่าง UAC เพื่ออนุญาตการติดตั้ง
3. โปรแกรมจะคัดลอกตัวเองไปที่ `%ProgramFiles%\WebRDPAgent`,
   ติดตั้ง `Inet VDI` เป็น Windows Service แบบเริ่มอัตโนมัติ และเริ่ม Service
4. เมื่อ Service พร้อม โปรแกรมจะเปิดหน้า Manage บนเครื่องนั้น

การดับเบิลคลิกครั้งถัดไปจะเปิดหน้า Manage โดยไม่ติดตั้ง Service ซ้ำ
Service จะทำงานต่อแม้ปิดหน้าต่างติดตั้งหรือออกจากระบบตามการตั้งค่าของ Windows

เมื่อต้องการถอนการติดตั้ง ให้เปิด PowerShell แบบ Run as administrator แล้วรัน:

```powershell
& "$env:ProgramFiles\WebRDPAgent\webrdp-agent.exe" uninstall
```

คำสั่งนี้ลบ Windows Service แต่เก็บไฟล์ตั้งค่าและประวัติไว้ใน
`%ProgramData%\WebRDPAgent`

## 3. ตั้งค่าครั้งแรก

ไฟล์ตั้งค่าและ API token อยู่ที่:

```text
%ProgramData%\WebRDPAgent\config.json
```

หน้า Manage เปิดได้บนเครื่อง VDI ที่:

```text
http://127.0.0.1:9443/manage/
```

นำค่า `api_token` ใน `config.json` มาใส่เพื่อเข้าสู่ระบบจัดการ หน้า Manage และ
Control API พอร์ต 9443 ผูกไว้กับ localhost เพื่อไม่เปิดหน้าควบคุมระบบออกสู่อินเทอร์เน็ต

ในหน้า Manage สามารถดูสถานะระบบและ RDP Wrapper, ควบคุม Web Gateway, ตั้ง URL
ตรวจสอบ Wrapper, เลือกจำนวนวันเก็บประวัติ, เปลี่ยนพอร์ตเว็บและพอร์ต RDP,
กำหนด IP allowlist และอัปโหลด TLS certificate/private key ได้

ค่าเริ่มต้น:

| รายการ | ค่าเริ่มต้น |
|---|---|
| URL ตรวจสถานะ RDP Wrapper | `http://127.0.0.1:8765/api/status` |
| รอบตรวจสถานะ | ทุก 30 วินาที |
| ระยะเวลาเก็บประวัติ | 30 วัน (ปรับได้ 1–365 วัน) |
| HTTPS Web Gateway | พอร์ต 8443 และปิดไว้จนกว่าจะกดเปิด |
| Control API และหน้า Manage | `127.0.0.1:9443` |
| Windows RDP | พอร์ต 3389 |

ประวัติ RDP Wrapper เก็บไว้ในเครื่องที่:

```text
%ProgramData%\WebRDPAgent\status-history.jsonl
```

## 4. เปิดให้เชื่อมต่อผ่านเว็บ

1. ในหน้า Manage อัปโหลด certificate และ private key ที่เป็นคู่กัน
   หรือเลือกใช้ certificate อัตโนมัติ (self-signed)
2. ตั้ง Web dashboard port เช่น `443` หากต้องการใช้ HTTPS มาตรฐาน
3. กด **บันทึกการตั้งค่า** แล้วกด **เปิด Web Gateway**
4. เปิดจากเบราว์เซอร์ด้วย `https://ชื่อโดเมน/` หรือ
   `https://ชื่อโดเมน:8443/` ตามพอร์ตที่ตั้งไว้

การเปลี่ยนพอร์ตเว็บมีผลกับ Web Gateway เท่านั้น การเปลี่ยนพอร์ต RDP เป็นการตั้งค่า
พอร์ตของ Windows RDP และอาจต้อง Restart TermService จึงจะมีผล

### หากต้องการให้เข้าจากเครือข่ายภายนอก

การตั้งพอร์ตในโปรแกรมอย่างเดียวไม่เปิดทางผ่าน Router หรือ Firewall ให้อัตโนมัติ
ให้ตรวจสอบรายการต่อไปนี้:

- ตั้ง DNS ของชื่อโดเมนให้ชี้มายัง Public IP ของเครือข่าย
- ตั้ง Router/NAT ให้ forward TCP port ที่เลือก (เช่น 443) มายัง IP ภายในของเครื่อง VDI
  ที่พอร์ตเดียวกัน
- อนุญาต inbound TCP port ดังกล่าวใน Windows Firewall และ Firewall ของเครือข่าย
- ตรวจสอบว่าเครือข่ายมี Public IP ที่รับการเชื่อมต่อขาเข้าได้ ไม่ได้อยู่หลัง CGNAT
- certificate ต้องครอบคลุมชื่อโดเมนที่ใช้เปิดเว็บ การเข้าเว็บด้วย IP อาจทำให้ชื่อไม่ตรง
- ถ้าพอร์ตถูกใช้งานอยู่แล้ว Web Gateway จะเริ่มไม่ได้ ให้ตรวจสอบโปรแกรมอื่นที่ใช้พอร์ตนั้น

คำว่า “พร้อมใช้งาน” ในสถานะ certificate หมายถึงตรวจพบ certificate/private key
ที่อ่านได้ เป็นคู่กัน และใบรับรองอยู่ในช่วงวันที่ใช้งานได้ ไม่ได้ยืนยันว่าสามารถเข้าจาก
Public IP ได้ หรือตรวจสอบ DNS, Router, Firewall และความตรงกันของชื่อโดเมนแล้ว

## 5. การเข้าสู่ Remote Desktop

เมื่อเปิด Web Gateway แล้ว ให้เข้า URL HTTPS ของเครื่องและลงชื่อเข้าใช้ด้วยบัญชี Windows
ของเครื่องปลายทาง สำหรับบัญชีโดเมนใช้รูปแบบ `DOMAIN\user` หรือ `user@domain`

การเชื่อมต่อจะเปิดหน้าจอ Remote Desktop ในแท็บใหม่ อนุญาต pop-up ให้เว็บไซต์นี้
หากเบราว์เซอร์บล็อกไว้ Clipboard และการส่ง/รับไฟล์ต้องอาศัย HTTPS และการรองรับ
clipboard redirection ของเครื่อง Windows

### แป้นพิมพ์และการเปลี่ยนภาษา

- **Physical keys** ส่งตำแหน่งปุ่มจริงตาม scancode และให้ Windows ปลายทางแปลตาม
  keyboard layout ที่ตั้งไว้ใน Windows
- **Typed characters (Unicode)** ส่งอักขระที่เบราว์เซอร์อ่านได้โดยตรง เหมาะกับ Mac
  หรือกรณี layout ของแป้นพิมพ์ฝั่งผู้ใช้ไม่ตรงกับเครื่องปลายทาง โดยเลือกให้อัตโนมัติ
  เป็นค่าเริ่มต้นบน Mac และเปลี่ยนได้จาก toolbar
- ปุ่ม **Switch remote language** ส่งคีย์ลัดที่เลือก (Win+Space, Alt+Shift,
  Ctrl+Shift หรือ Ctrl+Space) ไปยัง Windows ปลายทาง ใช้เมื่อ Windows ฝั่งนั้น
  ตั้งคีย์ลัดสำหรับสลับภาษาไว้แล้ว
- ปุ่ม **Send Windows key** ส่งปุ่ม Windows ไปยังเครื่องปลายทางโดยตรง เช่น ใช้เปิด Start
- บนมือถือหรือแท็บเล็ต กด **Device keyboard** เพื่อเรียกแป้นพิมพ์ native ของอุปกรณ์
  รองรับการพิมพ์ผ่าน IME/composition พร้อมปุ่ม Ctrl, Alt, Shift และ Win แบบกดค้าง
  ใช้ร่วมกับการพิมพ์ครั้งถัดไป รวมถึงปุ่ม Tab, Esc, Enter, Backspace และปุ่มลูกศร

เบราว์เซอร์ไม่สามารถดักคีย์ที่ระบบปฏิบัติการเครื่องผู้ใช้รับไปก่อน เช่น Windows/Command
shortcut, Globe/Fn หรือคีย์ลัดเปลี่ยนภาษาของ macOS จึงอาจทำให้คำสั่งเหล่านั้นทำงานกับ
เครื่องผู้ใช้แทน การสลับภาษาที่เครื่องปลายทางให้ใช้ปุ่ม **Switch remote language**
และตั้ง keyboard layout/คีย์ลัดที่ Windows ปลายทางก่อน โหมด Unicode และแป้นพิมพ์
native ส่งอักขระที่พิมพ์ได้ รวมถึงข้อความที่ IME ประกอบเสร็จแล้ว แต่ไม่ได้ซิงก์สถานะภาษา
หรือ IME ของระบบระหว่างสองเครื่อง

## 6. Control API

ทุก endpoint ใต้ `/api/v1` ต้องส่ง API token ใน HTTP header:

```text
Authorization: Bearer <api_token>
```

ตัวอย่าง PowerShell:

```powershell
$config = Get-Content "$env:ProgramData\WebRDPAgent\config.json" | ConvertFrom-Json
$headers = @{ Authorization = "Bearer $($config.api_token)" }
Invoke-RestMethod "http://127.0.0.1:9443/api/v1/status" -Headers $headers
```

Endpoint ที่ใช้บ่อย:

| Method | Path | ใช้ทำอะไร |
|---|---|---|
| GET | `/api/v1/status` | สถานะ Web Gateway และ RDP |
| GET | `/api/v1/settings` | อ่านการตั้งค่า |
| PUT | `/api/v1/settings` | แก้ URL Wrapper, ระยะเวลาเก็บข้อมูล และข้อจำกัดเว็บ |
| GET | `/api/v1/history?days=7` | อ่านประวัติย้อนหลัง |
| POST | `/api/v1/web/enable` | เปิด Web Gateway |
| POST | `/api/v1/web/disable` | ปิด Web Gateway |
| PUT | `/api/v1/web/port` | เปลี่ยนพอร์ต Web Gateway เช่น `{"port":443}` |
| POST | `/api/v1/web/certificate` | อัปโหลด certificate และ private key แบบ multipart |
| DELETE | `/api/v1/web/certificate` | กลับไปใช้ certificate อัตโนมัติ |
| GET | `/api/v1/web/sessions` | ดู Web sessions |
| POST | `/api/v1/rdp/enable` หรือ `/api/v1/rdp/disable` | เปิดหรือปิด Windows RDP |
| PUT | `/api/v1/rdp/port` | เปลี่ยนพอร์ต Windows RDP เช่น `{"port":3390}` |
| POST | `/api/v1/rdp/restart-service` | Restart TermService |

## 7. Log และแก้ปัญหา

Log ของโปรแกรมอยู่ที่:

```text
%ProgramData%\WebRDPAgent\webrdp.log
```

ดู log ล่าสุดด้วย PowerShell:

```powershell
Get-Content "$env:ProgramData\WebRDPAgent\webrdp.log" -Tail 50
```

- ถ้า Web Gateway ไม่เริ่ม ให้ตรวจ log และดูว่าพอร์ตที่ตั้งไว้มีโปรแกรมอื่นใช้งานหรือไม่
- ถ้าเข้าได้ในเครื่องแต่เข้าไม่ได้จากภายนอก ให้ตรวจ DNS, Public IP, Router/NAT และ Firewall
- ถ้าเห็น TLS handshake error ให้ตรวจว่าเปิดด้วยชื่อโดเมนที่อยู่ใน certificate,
  certificate ยังไม่หมดอายุ และ client เชื่อถือผู้ออกใบรับรอง
- โปรแกรมเชื่อมต่อ Windows RDP ภายในผ่าน TLS 1.2 เพื่อรองรับ CredSSP/NLA
