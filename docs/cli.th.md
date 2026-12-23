# บรรทัดคำสั่ง modelmux

ไบนารีเดียวเป็นทั้ง hub และเครื่องมือที่ใช้ตั้งค่า hub ทุกคำสั่งรันแบบไม่โต้ตอบได้อย่างปลอดภัย: `-json` ใส่หนึ่งออบเจกต์บน stdout, error ทิ้ง exit code ให้ผู้เรียกแยกทางได้ และไม่มีอย่างอื่นเขียนลง stdout โปรแกรม (หรือ agent) จึงไม่ต้อง parse บรรทัด log เลย

`serve` เป็นค่าเริ่มต้นเมื่อไม่ระบุคำสั่ง ดังนั้น `modelmux -config hub.json` ยังเริ่ม hub ได้เหมือนเดิมทุกประการ

## พฤติกรรมโดยรวม

| แฟล็ก | ความหมาย |
|:--|:--|
| `-config path` | ไฟล์ config; ค่าเริ่มต้น `$MODELMUX_CONFIG` ถ้าไม่มีก็ `hub.json` |
| `-json` | พิมพ์ JSON หนึ่งออบเจกต์บน stdout |
| `-url url` | hub ที่จะคุยด้วย; ค่าเริ่มต้นคือ `bind` จาก config (`https` เมื่อให้บริการ TLS) |
| `-token t` | bearer token สำหรับ hub; โดยค่าเริ่มต้นหาได้จาก environment (ดูด้านล่าง) |
| `-offline` | `backends add/rm/test`: ใช้ไฟล์ (หรือ probe ในเครื่อง) แม้มี hub ตอบอยู่ |

bind แบบไวลด์การ์ด (`0.0.0.0`, `::`, `:port`) จะถูกเข้าถึงที่ `127.0.0.1` เพราะนั่นคือที่อยู่เดียวที่โปรเซสนี้เรียกตัวเองได้

### token ถูกอ่าน ไม่เคยถูกเขียน

`hub.json` ไม่เก็บ secret hub อ่าน token จากตัวแปรที่ระบุใน `token_env` (ค่าเริ่มต้น `MODELMUX_TOKEN`) และแต่ละรายการใน `keys[]` ระบุตัวแปรของตัวเอง CLI หา token ตามลำดับนี้:

1. `-token`
2. ตัวแปร environment ที่ระบุใน `token_env`
3. ตัวแปร environment ของคีย์ที่ `scope` มี `admin`
4. ตัวแปร environment ของคีย์ใดก็ได้

`-token` ใส่ secret ลงในรายการโปรเซสและประวัติเชลล์; ควรใช้ environment ดีกว่า hub ที่ไม่มีคีย์บน loopback ไม่ต้องใช้ token เลย

### รหัสออก (exit code)

| รหัส | ความหมาย |
|:--|:--|
| 0 | คำสั่งสำเร็จ |
| 1 | รันแล้วแต่ไม่สำเร็จ: hub ไม่ตอบ, probe ล้มเหลว, เขียนไม่สำเร็จ |
| 2 | บรรทัดคำสั่งผิด (ไม่รู้จักคำสั่งหรือแฟล็ก, ขาดแฟล็กที่จำเป็น) |
| 3 | config ไม่ถูกต้อง หรือ hub ปฏิเสธเป็นการเปลี่ยนแปลง config |
| 4 | hub ปฏิเสธ credential (401/403) |

### ซอง JSON (JSON envelope)

สำเร็จ:

```json
{"ok": true, "path": "hub.json", "...": "command-specific fields"}
```

ล้มเหลว พร้อม exit code เดียวกัน:

```json
{"ok": false, "error": {"code": "invalid_config", "message": "bind \"x\": …"}}
```

`doctor` เป็นคำสั่งเดียวที่ `ok` คือคำตัดสิน ไม่ใช่ "คำสั่งรันแล้ว": มันยังมี `"healthy": false` และรายงานด้วย เพราะการวินิจฉัยที่ล้มเหลวก็ยังเป็นการวินิจฉัยที่ผู้เรียกอยากอ่าน

## คำสั่ง

### `modelmux [serve]`

เริ่ม hub และให้บริการจนกด Ctrl-C หรือได้รับสัญญาณ

```
modelmux [-config hub.json] [-addr host:port] [-version]
```

`-addr` แทนที่ `bind` เฉพาะการรันครั้งนี้; ไม่ถูกเขียนลงไฟล์ และที่อยู่ที่ไม่ใช่ loopback จะถูกปฏิเสธเมื่อ `auth_mode` เป็น `none` อาร์กิวเมนต์แบบ positional จะถูกปฏิเสธแทนที่จะถูกละเลย ดังนั้น `modelmux -config hub.json backends list` จึงไม่สามารถแอบเริ่ม hub แทนการแก้ไขไฟล์ได้

### `modelmux init`

เขียน config ที่เล็กที่สุดที่เริ่มได้: Ollama ของเครื่องนี้ที่ที่อยู่เริ่มต้นของมัน

```
modelmux init [-config hub.json] [-bind host:port] [-force] [-json]
```

มันปฏิเสธไฟล์ที่มีอยู่แล้วถ้าไม่มี `-force`, ตรวจสอบ config ก่อนเขียน และโหลดไฟล์ที่เขียนกลับมาอ่านก่อนรายงานสำเร็จ bind ที่ให้บริการไม่ได้ (เช่นที่อยู่เครือข่ายที่ไม่มี TLS) จะถูกปฏิเสธและไม่ทิ้งไฟล์ไว้

### `modelmux validate`

การตรวจไฟล์: schema, ค่าเริ่มต้น, รายการซ้ำ, prefix, พอร์ต, เส้นทาง มันไม่อ่าน environment และไม่แตะ hub

```
modelmux validate [-config hub.json] [-json]
```

```json
{"ok": true, "path": "hub.json", "bind": "127.0.0.1:11435", "backends": 1, "warnings": []}
```

exit 3 เมื่อไฟล์ไม่ถูกต้อง, exit 1 พร้อม `no_config_file` เมื่อไม่มีไฟล์นั้น

### `modelmux schema`

รูปร่างที่ `hub.json` ยอมรับ ในรูป JSON Schema (draft-07) สร้างจาก struct ชุดเดียวกับที่ decoder อ่าน มันไม่ต้องใช้ไฟล์ config หรือ environment จึงตอบเหมือนกันบนเครื่องที่ไม่เคยรัน hub มาก่อน

```
modelmux schema [-json]
```

`-json` รับได้และเป็นค่าโดยปริยาย: เอาต์พุตเป็น JSON อยู่แล้วไม่ว่าจะใส่หรือไม่ และเป็นสิ่งเดียวที่เขียนลง stdout ทุกออบเจกต์มี `additionalProperties:
false`, which is what `Load` enforces, and each named shape is under `$defs`. exit 0

### `modelmux doctor`

การตรวจเครื่อง: config นี้สร้าง backend ที่มันประกาศไว้บนเครื่องนี้ด้วย environment นี้ได้ไหม และแต่ละตัวตอบไหม

```
modelmux doctor [-config hub.json] [-probe] [-json]
```

```json
{"ok": true, "healthy": true, "path": "hub.json", "bind": "127.0.0.1:11435",
 "backends": [{"name": "local", "remote": false, "ok": true, "models": 10, "latency_ms": 116}],
 "missing": [], "warnings": []}
```

- `-probe=false` สร้าง backend แต่ไม่ถามโมเดลจากพวกมัน
- `missing` แสดงรายการ GGUF ที่ตั้งค่าไว้แต่ไม่มีบนดิสก์ `hub.Build` ตัดโมเดลแบบนั้นทิ้งโดยมีแค่บรรทัด log, doctor จึงตรวจไฟล์เอง; พวกมันถูกรายงาน ไม่นับเป็นความล้มเหลว เพราะส่วนที่เหลือของ hub ยังเริ่มได้
- ถ้าไม่ healthy จะพิมพ์รายงานและออกด้วย exit 1 พร้อม `"code": "unhealthy"`

### `modelmux path`

```
modelmux path add|remove [folder] [-json]
```

Windows เท่านั้น: เพิ่มหรือเอาโฟลเดอร์ที่ `modelmux.exe` นี้อยู่ (หรือโฟลเดอร์ที่ระบุ)
ออกจาก PATH ของ **ผู้ใช้** เขียน `HKCU\Environment\Path` ผ่าน registry ตรง ๆ
เป็น `REG_EXPAND_SZ` โดยไม่ขยาย `%VARS%` แล้วบอกโปรแกรมที่ทำงานอยู่ว่า
environment เปลี่ยนแล้ว ไม่ต้องยกระดับสิทธิ์ และไม่แตะ PATH ของเครื่อง ตัวติดตั้ง
Windows เรียก `path add` หลังคัดลอกไฟล์ และตัวถอนเรียก `path remove` ก่อนลบไฟล์;
คนที่แตก zip เรียกเองได้ โฟลเดอร์ที่อยู่ใน PATH อยู่แล้วจะถูกย้ายไปไว้ท้ายสุดครั้งเดียว
ไม่ถูกเพิ่มซ้ำ

บนแพลตฟอร์มอื่นจะออกด้วย exit 1 พร้อมข้อความ: `.deb` ของ Linux วาง
`modelmux` ไว้ที่ `/usr/bin`

### `modelmux backends`

```
modelmux backends list [-config hub.json] [-json]
modelmux backends add  -f entry.json|-  [-offline] [-url] [-token] [-json]
modelmux backends rm   -kind K -name N [-offline] [-url] [-token] [-json]
modelmux backends test -f entry.json|-  [-offline] [-url] [-token] [-json]
```

รายการคือออบเจกต์เดียวกับที่ admin API รับ รูปร่างเดียวจึงใช้ได้ทั้งสองทาง:

```json
{"kind": "ollama", "spec": {"name": "local", "base_url": "http://127.0.0.1:11434"}}
```

ตัวอย่างสำหรับก๊อปวางของทุก kind อยู่ใน `docs/agents.md`; `add` แทนที่รายการที่ชื่อเดียวกัน ไม่ว่าจะเป็น kind ไหน

`list` อ่านไฟล์ ไม่ใช่ hub: ไฟล์คือสิ่งที่การเริ่มครั้งถัดไปจะให้บริการ

`add` และ `rm` จะนำไปใช้ผ่าน hub ที่กำลังทำงานเมื่อ hub ตอบที่ `-url` หรือ bind จาก config โดยใช้เส้นทาง admin ชุดเดียวกับที่หน้า Backends ใช้ การเปลี่ยนแปลงจึงมีผลโดยไม่ต้องรีสตาร์ต เมื่อไม่มี hub ตอบ จะแก้ไฟล์แทน และ `restart_required` บอกผู้เรียกว่ามี hub ทำงานอยู่หรือไม่

ถ้า hub ปฏิเสธ credential ไฟล์จะ**ไม่**ถูกแตะ: exit 4 และข้อความระบุ `-offline` สำหรับผู้เรียกที่ตั้งใจจะแก้ไฟล์ ถ้า hub ปฏิเสธการเปลี่ยนแปลง (รายการไม่ถูกต้อง, backend ตัวสุดท้าย, ไม่มี backend นั้น) code ของ hub จะกลับมาอย่างเดิม — `invalid_config`, `last_backend`, `no_such_backend` — พร้อม exit 3

`test` probe รายการหนึ่งโดยไม่บันทึก เมื่อมี hub ตอบมันจะรันผ่าน hub (environment ที่ hub ใช้จริง) ไม่เช่นนั้นจะรันในโปรเซสนี้ `checked` เป็น `"models"` สำหรับ backend ที่แสดงรายการโมเดลของตัวเอง และเป็น `"config"` สำหรับ Anthropic และ Google ซึ่งการ probe พิสูจน์ว่ารายการและคีย์ใน environment ใช้ได้ ไม่ได้พิสูจน์ว่าบัญชีนั้นเข้าถึงได้จริง

### `modelmux keys`

```
modelmux keys list [-config hub.json] [-json]
modelmux keys add -name N -env ENV [-scope a,b] [-rpm N] [-daily N] [-tpm N] [-daily-tokens N] [-monthly-usd X] [-config hub.json] [-json]
modelmux keys rm -name N [-config hub.json] [-json]
```

`-scope` คือรายการคั่นด้วยจุลภาคของ `local`, `remote`, `admin`, ชื่อ backend หรือแพตเทิร์น `model:<glob>` (`*` ภายในหนึ่งส่วนที่คั่นด้วย `/`, `**` ข้ามส่วน); ว่างหมายถึง local อย่างเดียว `-rpm` จำกัด request แชทต่อนาที, `-daily` จำกัด request ต่อวันไปยัง backend นอกเครื่องนี้, `-tpm` จำกัด token ต่อนาที, `-daily-tokens` จำกัด token ต่อวันปฏิทินตามเวลาท้องถิ่น และ `-monthly-usd` จำกัดค่าใช้จ่าย USD ต่อเดือนปฏิทินตามเวลาท้องถิ่น; 0 คือไม่จำกัดสำหรับแต่ละค่า `-tpm` หรือ `-daily-tokens` ที่เป็นลบ หรือ `-monthly-usd` ที่เป็นลบ/ไม่ใช่จำนวนจำกัด จะถูกปฏิเสธเป็น usage error การเพิ่มชื่อเดิมจะแทนที่คีย์นั้น ซึ่งเป็นวิธีบันทึกการหมุนเวียนคีย์

`keys list` พิมพ์ `tpm=`, `daily_tokens=` และ `monthly_usd=` ต่อจากฟิลด์อื่นเฉพาะเมื่อค่ามากกว่าศูนย์:

```
capped  env=CAPPED_TOKEN  scope=local  rpm=10  daily=20  tpm=120000  daily_tokens=2500000  monthly_usd=12.5
```

คีย์ถูกอ่านจาก environment ตอน hub เริ่ม คำสั่งเหล่านี้จึงแก้ไฟล์และรายงาน `restart_required` เมื่อมี hub ตอบอยู่ ค่าของ token ไม่เคยเป็นอาร์กิวเมนต์และไม่เคยลงใน `hub.json`

### `modelmux routes`

```
modelmux routes list [-config hub.json] [-json]
modelmux routes add -model M -chain a,b,c [-on start_failed,http_error] [-config hub.json] [-json]
modelmux routes rm -model M [-config hub.json] [-json]
```

`-on` ระบุสิ่งที่ทำให้ request ไปยัง candidate ถัดไปได้: `start_failed` (backend เริ่มไม่ได้หรือปฏิเสธการเชื่อมต่อ) และ `http_error` (สถานะที่ไม่ใช่ 200 ก่อนไบต์แรก) ค่าว่างเป็นค่าเริ่มต้นและหมายถึง**ไม่เคยเลย**: request ออกจากเครื่องนี้ได้เฉพาะตามเส้นทางที่ระบุไว้เท่านั้น

เส้นทางถูกอ่านตอน hub เริ่ม คำตอบจึงมี `restart_required`

### `modelmux status`

สิ่งที่ hub ที่กำลังทำงานให้บริการอยู่ตอนนี้ จาก `/hub/v1/state`

```
modelmux status [-config hub.json] [-url url] [-token t] [-json]
```

```json
{"ok": true, "state": {"machine": {"hostname": "desk", "version": "0.5.0"}, "backends": [], "models": []}}
```

โหมดข้อความพิมพ์หนึ่งบรรทัดต่อหนึ่ง backend และต่อหนึ่งโมเดล พร้อม `offline (refused)`, `loading 40%` หรือ `failed (port_busy)` ตามสถานะจริง exit 1 พร้อม `unreachable` เมื่อไม่มีอะไรตอบ

### `modelmux models`

สิ่งที่ client เห็น จาก `/v1/models` พร้อม id และ prefix ที่คีย์ของ client นั้นเข้าถึงได้

```
modelmux models [-config hub.json] [-url url] [-token t] [-json]
```

## การแก้แบบ live กับไฟล์

สามกฎครอบคลุมทุกกรณี:

1. **Backend** นำไปใช้กับ hub ที่กำลังทำงานได้ (หน้าทำอยู่แล้ว) ดังนั้น `backends add` / `backends rm` ใช้ hub เมื่อมีตัวตอบ และรายงาน `"applied": "live"` hub เขียน `hub.json` ของตัวเองใหม่ขณะนำการเปลี่ยนแปลงไปใช้
2. **คีย์และเส้นทาง** ถูกอ่านตอนเริ่ม และ token ของคีย์มาจาก environment ของโปรเซสที่ให้บริการ พวกมันถูกเขียนลงไฟล์และรายงานพร้อม `restart_required`
3. **ขณะ hub ทำงาน หน่วยความจำของ hub คือความจริง** การบันทึกจาก CLI หรือหน้าจะเขียนหน่วยความจำนั้นกลับลง `hub.json` การแก้ `hub.json` ด้วยมือขณะ hub ทำงานคือการเปลี่ยนแปลงที่การบันทึกครั้งถัดไปจะเขียนทับ แก้ผ่าน CLI หรือหน้า หรือหยุด hub ก่อน

## hub แบบ TLS

เมื่อ config ตั้ง `tls_cert` CLI จะคุย `https` กับ `bind` ใบรับรองแบบ self-signed จะถูกรับเฉพาะเมื่อโฮสต์เป็น loopback — hub คือเครื่องนี้คุยกับตัวเอง hub บนเครื่องอื่นต้องแสดงใบรับรองที่ระบบเชื่อถือ; CLI ใช้ root ของระบบและไม่มีแฟล็ก `-insecure`

## รหัสข้อผิดพลาด (Error codes)

| รหัส | exit | ความหมาย |
|:--|:--:|:--|
| `usage` | 2 | แฟล็กหรืออาร์กิวเมนต์ขาดหรือผิด |
| `exists` | 1 | `init` จะเขียนทับไฟล์ |
| `no_config_file` | 1 | ไม่มีไฟล์นั้น |
| `invalid_config` | 3 | ไฟล์หรือการเปลี่ยนแปลงไม่ผ่าน `Normalize` |
| `bad_entry` | 3 | รายการไม่ใช่ `{"kind","spec"}` หรืออ่านไม่ได้ |
| `write_failed` | 1 | เขียนไฟล์ไม่ได้ |
| `unreachable` | 1 | ไม่มี hub ตอบ |
| `auth_required` | 4 | hub ปฏิเสธ credential |
| `hub_refused` | 1 | hub ปฏิเสธด้วยเหตุอื่น; ใช้ code ของ hub เองเมื่อมันส่งมา |
| `last_backend` | 3 | การเปลี่ยนแปลงจะทำให้ hub ไม่เหลืออะไรให้บริการ |
| `no_such_backend` | 3 | `rm` ระบุรายการที่ config ไม่มี |
| `no_such_key` | 3 | `keys rm` ระบุคีย์ที่ไม่ได้ตั้งค่าไว้ |
| `no_such_route` | 3 | `routes rm` ระบุเส้นทางที่ไม่ได้ตั้งค่าไว้ |
| `probe_failed` | 1 | `backends test` สร้างหรือไปถึงรายการนั้นไม่ได้ |
| `unhealthy` | 1 | `doctor` พบความล้มเหลว |

## การบิลด์

```
go build -o modelmux ./cmd/modelmux
go vet ./...
go test ./...
```

ไบนารีสำหรับ release ถูกบิลด์สำหรับห้าเป้าหมายโดย `.github/workflows/build.yml` และแนบไปกับแท็ก `v*` พร้อม `SHA256SUMS.txt` รวมทั้งตัวติดตั้งสำหรับ Windows และ Linux — ดู [`docs/install.th.md`](install.th.md)
