# modelmux สำหรับ AI agent

คุณกำลังตั้งค่า modelmux แทนคนคนหนึ่ง ไฟล์นี้คือทุกอย่างของงาน: hub คืออะไร, รูปร่างของ `hub.json` ทีละฟิลด์, คำสั่งที่เปลี่ยนมัน, error ที่ส่งกลับมาแบบตรงตัว และลำดับขั้นตอนที่ต้องทำ การอ้างอิงคำสั่งคือ `docs/cli.md`; ไฟล์นี้คือ playbook

## กฎพื้นฐาน

1. **ห้ามมี secret ลงใน `hub.json` เด็ดขาด** ไฟล์ระบุชื่อตัวแปร environment (`token_env`, `key_env`); ค่าอยู่ใน environment ของโปรเซสที่รัน hub
2. **ทุกคำสั่งตอบให้เครื่องอ่าน** ส่ง `-json`, อ่าน `ok`, แยกทางตาม exit code (0 ok, 1 ล้มเหลว, 2 usage, 3 config ไม่ถูกต้อง, 4 auth) `stdout` คือคำตอบและไม่มีอย่างอื่น; log อยู่บน `stderr`
3. **ตรวจสอบก่อนให้บริการ** `modelmux validate` อ่านไฟล์; `modelmux doctor` พิสูจน์ว่าเครื่องนี้ให้บริการได้ (บิลด์ทุก backend, probe แต่ละตัว, stat ทุก GGUF)
4. **ขณะ hub ทำงาน หน่วยความจำของ hub คือความจริง** backend ถูกนำไปใช้แบบ live ผ่าน hub; คีย์และเส้นทางถูกเขียนลงไฟล์และต้องรีสตาร์ต อย่าแก้ `hub.json` ด้วยมือขณะ hub กำลังทำงาน — การบันทึกครั้งถัดไปจะเขียนไฟล์ใหม่จากหน่วยความจำ
5. **request จะออกจากเครื่องนี้ได้เฉพาะเมื่อเส้นทางระบุไว้เท่านั้น** `routes[].on` ว่างหมายถึงไม่เคยเลย นั่นคือค่าเริ่มต้นและตั้งใจให้เป็นแบบนั้น

## เส้นทางหลัก

จากศูนย์จนถึง hub ที่พร้อมให้บริการ โดยมีการตรวจหลังทุกขั้นตอน:

```sh
modelmux init -config hub.json -json
modelmux validate -config hub.json -json
modelmux doctor -config hub.json -json          # needs Ollama running

# add whatever else the machine has, one JSON entry at a time
modelmux backends test -f entry.json -config hub.json -json
modelmux backends add  -f entry.json -config hub.json -json

# a credential for the client that will call the hub
modelmux keys add -name laptop -env LAPTOP_TOKEN -scope local -config hub.json -json

# start it, then look at it from the client's side
modelmux -config hub.json
modelmux status -config hub.json -json
modelmux models -config hub.json -json
```

`init` เขียน backend Ollama บน localhost; ข้ามมันได้เฉพาะเมื่อคุณเขียน `hub.json` เอง `serve` เป็นค่าเริ่มต้น การเรียกเปล่า ๆ ข้างบนจึงเริ่ม hub ได้เหมือนเวอร์ชันก่อน ๆ ทุกประการ

## จะเพิ่ม kind ไหน

| kind | ใช้เมื่อ | ต้องมี |
|:--|:--|:--|
| `ollama` | โมเดลถูกให้บริการโดยเซิร์ฟเวอร์ Ollama (เครื่องนี้หรือเครื่องอื่น) | `name`, `base_url` (ค่าเริ่มต้น `http://127.0.0.1:11434`) |
| `llamacpp` | ต้องการให้ `llama-server` ให้บริการไฟล์ `.gguf` โดยเริ่มเมื่อใช้ครั้งแรก | `name`, `binary`, `models[]` ที่มี `id`, `path`, `port` |
| `node` | modelmux อีกตัวบนเครือข่ายให้บริการโมเดล | `name`, `base_url`, `key_env` ถ้า hub นั้นมีคีย์ |
| `anthropic` | Claude เป็นตัวสำรองที่ประกาศไว้; prompt อาจออกจากเครื่องนี้ | `name`, `key_env`, `models[]` |
| `google` | Gemini เป็นตัวสำรองที่ประกาศไว้ | `name`, `key_env`, `models[]` |
| `openai` | เซิร์ฟเวอร์ที่พูดได้เฉพาะ OpenAI API — Magnitude, LM Studio, vLLM, API ที่รองรับ OpenAI | `name`, `base_url` = root ของ API รวมเวอร์ชัน เช่น `http://127.0.0.1:10100/inference/v1`; `key_env` เมื่อเซิร์ฟเวอร์ขอคีย์, `remote` เมื่อเครื่องอื่นรันมัน |

id ของโมเดลที่สอง backend ให้บริการทั้งคู่จะถูกรายงานเป็นความขัดแย้ง และตัวแรกได้ id ไป; ให้ `prefix` (`"desk:"`) กับตัวใดตัวหนึ่งแทนที่จะปล่อยให้สองเครื่องแย่งชื่อเดียวกัน

## ตัวอย่างรายการ

ทุกรายการของ `backends add` / `backends test` คือ `{"kind": ..., "spec": ...}` อ่านจาก `-f file` หรือ `-f -` (stdin) spec คือออบเจกต์จากตารางในหัวข้อถัดไป

```json
{"kind": "ollama",
 "spec": {"name": "cloud", "base_url": "http://10.0.0.9:11434", "remote": true}}
```

```json
{"kind": "llamacpp",
 "spec": {"name": "gpu", "binary": "C:\\tools\\llama.cpp\\llama-server.exe",
          "idle_timeout": "15m", "start_timeout": "2m", "budget_mb": 24000,
          "models": [{"id": "qwen3-14b-q4", "path": "D:\\models\\qwen3-14b-q4_k_m.gguf",
                      "port": 18080, "ctx": 16384, "ngl": 99, "ram_mb": 12000,
                      "aliases": ["qwen"],
                      "env": {"CUDA_VISIBLE_DEVICES": "0"}}]}}
```

`env` เพิ่มตัวแปรให้ `llama-server` ของโมเดลนั้นเท่านั้น และ `check_path` คือเส้นทางที่การเริ่มรอเมื่อเซิร์ฟเวอร์รายงานว่าพร้อมในที่อื่นที่ไม่ใช่ `/health` `aliases` คือ id เพิ่มเติมที่ชี้มาที่นี่ (`qwen` และ `qwen3-14b-q4` ไปถึงโมเดลนี้ทั้งคู่); `hidden`, `use_model_name`, `filters`, `capabilities`, timeout รายโมเดล และ `protect` อยู่ในตารางด้านล่าง

```json
{"kind": "node",
 "spec": {"name": "desk", "base_url": "https://192.168.1.20:11435",
          "key_env": "DESK_TOKEN", "prefix": "desk:"}}
```

```json
{"kind": "anthropic",
 "spec": {"name": "claude", "key_env": "ANTHROPIC_API_KEY",
          "prefix": "claude:", "models": ["claude-sonnet-4-5"]}}
```

```json
{"kind": "google",
 "spec": {"name": "gemini", "key_env": "GEMINI_API_KEY",
          "prefix": "gemini:", "models": ["gemini-2.5-pro"]}}
```

```json
{"kind": "openai",
 "spec": {"name": "magnitude", "base_url": "http://127.0.0.1:10100/inference/v1"}}
```

## รายการอ้างอิงฟิลด์ `hub.json`

ค่าเริ่มต้นคือสิ่งที่ `Normalize` เขียนเมื่อไม่ได้ระบุฟิลด์นั้น

| ฟิลด์ | ชนิด | ค่าเริ่มต้น | กฎ |
|:--|:--|:--|:--|
| `bind` | string | `127.0.0.1:11435` | `host:port`; ถ้าไม่ใช่ loopback ต้องใช้ TLS |
| `token_env` | string | `MODELMUX_TOKEN` | env ที่เก็บ token ตัวเดียว; token นั้นนับเป็นคีย์ admin ชื่อ `default` |
| `tls_cert`, `tls_key` | string | — | ตั้งทั้งคู่หรือไม่ตั้งเลย; เปลี่ยน listener เป็น HTTPS |
| `allow_plaintext` | bool | `false` | bind แบบไม่ใช่ loopback ที่ไม่มี TLS, เฉพาะหลังอุโมงค์ที่เข้ารหัสอยู่แล้ว; เตือนทุกครั้งที่เริ่ม |
| `ollama[].name` | string | — | จำเป็น; ชื่ออยู่ในเนมสเปซเดียวกันทุก kind |
| `ollama[].base_url` | string | `http://127.0.0.1:11434` | http(s) |
| `ollama[].prefix` | string | `""` | ต้องมีรูปแบบเหมือน `"desk:"`; ห้ามซ้ำ |
| `ollama[].remote` | bool | `false` | true = เครื่องอื่น; คีย์ local เท่านั้นไปถึงไม่ได้ |
| `ollama[].concurrency_limit` | int | `0` | request ที่กำลังทำงานอยู่ของโมเดลในเซิร์ฟเวอร์นี้; 0 = ไม่จำกัด |
| `llamacpp[].name` | string | — | จำเป็น; ห้ามซ้ำ |
| `llamacpp[].binary` | string | — | จำเป็น; พาธของ `llama-server` |
| `llamacpp[].idle_timeout` | string | `15m` | Go duration; โปรเซสจะถูกหยุดหลังไม่มี request เป็นเวลานานเท่านี้ |
| `llamacpp[].start_timeout` | string | `2m` | Go duration; ถูก kill เมื่อ check path ของมัน (ค่าเริ่มต้น `/health`) ไม่ตอบทันเวลา |
| `llamacpp[].budget_mb` | int | `0` | 0 = ไม่จำกัด; จำกัดสิ่งที่ backend นี้เก็บไว้ในหน่วยความจำ |
| `llamacpp[].concurrency_limit` | int | `0` | request ที่กำลังทำงานอยู่ของโมเดลใน backend นี้; ค่าของโมเดลเองจะแทนที่ค่านี้; 0 = ไม่จำกัด |
| `llamacpp[].models[].id` | string | — | รูปแบบ id ของโมเดล, ห้ามซ้ำทั้งไฟล์ |
| `llamacpp[].models[].path` | string | — | จำเป็น; ไฟล์ที่หายไปจะถูกตัดตอนบิลด์และถูกรายงานโดย `doctor` |
| `llamacpp[].models[].port` | int | — | 1–65535, ห้ามซ้ำทั้งไฟล์ |
| `llamacpp[].models[].ctx` | int | 0 | ส่งให้ `llama-server` เป็น `-c` เมื่อตั้งค่า |
| `llamacpp[].models[].ngl` | int | 0 | จำนวนเลเยอร์ GPU |
| `llamacpp[].models[].ram_mb` | int | 0 | ประกาศไว้ ไม่ได้ตรวจวัด; ต้องไม่เกิน `budget_mb` เมื่อมีการตั้งงบ |
| `llamacpp[].models[].concurrency_limit` | int | ค่าของ backend | แทนที่เพดานของ backend สำหรับโมเดลนี้; 0 = ไม่จำกัด |
| `llamacpp[].models[].args` | []string | — | อาร์กิวเมนต์เพิ่มเติมของ `llama-server`, หนึ่งรายการต่อหนึ่ง element |
| `llamacpp[].models[].env` | object | — | environment เพิ่มเติมสำหรับ `llama-server` ของโมเดลนี้ ต่อจากของ hub เอง; คีย์ต้องตรงกับ `^[A-Za-z_][A-Za-z0-9_]*$`, ค่าห้ามมี NUL หรือ newline |
| `llamacpp[].models[].kind` | string | `chat` | `chat`, `embedding` หรือ `rerank`; กำหนดแฟล็กของ llama-server (`--embeddings` / `--reranking`) และสิ่งที่เส้นทาง state รายงาน |
| `llamacpp[].models[].check_path` | string | `/health` | เส้นทางที่การเริ่มรอ; ขึ้นต้นด้วย `/`, ห้ามมีช่องว่าง, ห้ามมี `..` |
| `llamacpp[].models[].aliases` | []string | `[]` | id เพิ่มเติมที่ชี้มาที่โมเดลนี้; รูปแบบ id ของโมเดล, ห้ามซ้ำกับ id ของโมเดลและ alias ทุกตัวในไฟล์, ห้ามเป็น id ของโมเดลเอง |
| `llamacpp[].models[].hidden` | bool | `false` | ถูกตัดออกจาก `/v1/models` รวมถึง alias ของมัน; ยังเรียกได้ด้วย id ที่มันมี |
| `llamacpp[].models[].use_model_name` | string | `""` | เขียนลงใน `model` ของบอดี้ก่อนส่งต่อไป upstream; รูปแบบ id ของโมเดล; การส่งต่อเส้นทาง, log และ metrics ยังใช้ id ที่ถูกขอ |
| `llamacpp[].models[].filters.strip_params` | []string | `[]` | พาธ JSON แบบจุดที่ถูกลบออกจากบอดี้; แต่ละตัวต้องตรงกับ `^[A-Za-z0-9_.-]+$`; `model` ถูกปฏิเสธ |
| `llamacpp[].models[].filters.set_params` | object | `{}` | พาธแบบจุด → ค่า JSON ที่เขียนลงในบอดี้; คีย์ที่ลงท้ายด้วย `?` จะถูกตั้งเฉพาะเมื่อไม่มีพาธนั้น; คีย์ต้องตรงกฎเดียวกัน, `model` ถูกปฏิเสธ |
| `llamacpp[].models[].capabilities` | []string | การแมปของ kind | `chat`, `embedding`, `rerank`, `vision`; ห้ามซ้ำ; แทนที่สิ่งที่ `kind` รายงาน |
| `llamacpp[].models[].idle_timeout` | string | `idle_timeout` ของ backend | Go duration; แทนที่ค่านั้นสำหรับโมเดลนี้; `0s` = ไม่ถูก unload เพราะ idle |
| `llamacpp[].models[].start_timeout` | string | `start_timeout` ของ backend | Go duration ที่มากกว่าศูนย์; แทนที่ค่านั้นสำหรับโมเดลนี้ |
| `llamacpp[].models[].protect` | bool | `false` | ไม่เป็นโมเดลที่การเริ่มเกินงบจะ evict; ต้องมี `ram_mb` เพราะโมเดลที่ไม่มีค่านั้นไม่ใช่ candidate ให้ evict อยู่แล้ว |
| `llamacpp[].models[].metadata` | object | `{}` | ไม่เกิน 32 คีย์ที่ตรงกับ `^[a-z0-9_.-]{1,32}$`, ค่ายาวไม่เกิน 256 ตัวอักษรและห้ามมีอักขระควบคุม; แสดงเป็น `meta` ใน `/v1/models` (รวม alias ของมัน) และใน `/hub/v1/state`, และไม่ถูกบันทึกใน log |
| `nodes[].name` | string | — | จำเป็น; ห้ามซ้ำ |
| `nodes[].base_url` | string | — | จำเป็น, http(s) |
| `nodes[].key_env` | string | `""` | env ที่เก็บ token ของ hub อีกฝั่ง; ว่างหมายถึงรับได้โดยไม่ต้องมี token |
| `nodes[].prefix` | string | `""` | ต้องมีรูปแบบเหมือน `"desk:"`; ห้ามซ้ำ |
| `anthropic[].name` | string | — | จำเป็น; ห้ามซ้ำ |
| `anthropic[].key_env` | string | — | จำเป็น; hub จะปฏิเสธการเริ่มถ้าค่านี้ว่าง |
| `anthropic[].base_url` | string | `https://api.anthropic.com` | |
| `anthropic[].version` | string | `2023-06-01` | header `anthropic-version` |
| `anthropic[].max_tokens` | int | `4096` | |
| `anthropic[].models` | []string | — | จำเป็น, ต้องไม่ว่าง, ห้ามซ้ำ |
| `google[].base_url` | string | `https://generativelanguage.googleapis.com` | |
| `google[].max_tokens` | int | `4096` | |
| `openai[].name` | string | — | จำเป็น; ชื่ออยู่ในเนมสเปซเดียวกันทุก kind |
| `openai[].base_url` | string | — | จำเป็น, http(s); root ของ API รวมเวอร์ชัน เช่น `http://127.0.0.1:10100/inference/v1`; `/` ท้ายจะถูกตัดออก |
| `openai[].key_env` | string | `""` | env ที่เก็บคีย์ bearer; ว่างหมายถึงเซิร์ฟเวอร์รับ request โดยไม่ต้องมีคีย์; ต้องตรงกับ `^[A-Za-z_][A-Za-z0-9_]*$` |
| `openai[].prefix` | string | `""` | ต้องมีรูปแบบเหมือน `"desk:"`; ห้ามซ้ำ |
| `openai[].remote` | bool | `false` | true = เครื่องอื่น; คีย์ local เท่านั้นไปถึงไม่ได้ |
| `routes[].model` | string | — | id ของโมเดลที่ client ขอ; ห้ามซ้ำ |
| `routes[].chain` | []string | — | ต้องไม่ว่าง; id ของโมเดลของแต่ละ candidate ตามลำดับ |
| `routes[].on` | []string | `[]` | `start_failed`, `http_error`, `empty_response`; ว่าง = ไม่เคย |
| `keys[].name` | string | — | จำเป็น; ห้ามซ้ำ |
| `keys[].token_env` | string | — | จำเป็น; env ที่เก็บ token |
| `keys[].scope` | []string | `[]` | `local`, `remote`, `admin`, ชื่อ backend หรือแพตเทิร์น `model:<glob>`; ว่าง = local อย่างเดียว; คำที่ไม่ใช่สิ่งเหล่านี้จะถูกปฏิเสธ |
| `keys[].rpm` | int | `0` | request แชทต่อนาที; 0 = ไม่จำกัด |
| `keys[].daily_requests` | int | `0` | request ต่อวันไปยัง backend นอกเครื่องนี้; 0 = ไม่จำกัด |
| `selectors.<name>` | object | — | id ของโมเดลเสมือนที่ client ขอได้; รูปแบบ id ของโมเดล, และห้ามเป็น id ของโมเดลหรือ alias ที่มีอยู่ในไฟล์แล้ว |
| `selectors.<name>.strategy` | string | — | `pin` = `targets[0]` เสมอ; `warm` = เป้าหมายแรกที่โหลดอยู่แล้ว, จากนั้นเป้าหมายแรกที่ backend บอกว่าพร้อม, จากนั้น `targets[0]` |
| `selectors.<name>.targets` | []string | — | จำเป็น, ต้องไม่ว่าง; id ของโมเดลหรือ alias ที่ไฟล์นี้ตั้งค่าไว้ เรียงตามลำดับความชอบ |

id ของโมเดลต้องตรงกับ `^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,127}$` และห้ามมี `..` prefix ต้องตรงกับ `^[A-Za-z0-9][A-Za-z0-9._-]*:$`

รายการ `keys[].scope` ในรูปแบบ `model:<glob>` จำกัดคีย์นั้นให้เหลือเฉพาะ id ของโมเดลที่แพตเทิร์นตรง โดยจับกับ id แบบเต็มที่ถูกส่งต่อตามเส้นทาง (`desk:qwen3-4b` รวม prefix และทั้งหมด): `*` คือทุกตัวอักษรยกเว้น `/`, `**` คือทุกตัวอักษร, ตัวอื่นแทนตัวเอง และแพตเทิร์นตรึงไว้ทั้งสองปลาย คีย์ที่ไม่มีรายการแบบนี้เข้าถึงได้ตามที่ backend scope ของมันอนุญาต; การให้สิทธินี้จำกัดคีย์ให้แคบลงและไม่เคยขยาย และ `/v1/models` กับ `/hub/v1/state` จะซ่อนสิ่งที่คีย์ที่ถามจะถูกปฏิเสธ

`concurrency_limit` เท่ากับ `0` หมายถึงไม่จำกัด: ไม่มีอะไรถูกปฏิเสธ และ llama-server ที่ยุ่งอยู่แล้วจะต่อคิว request ไว้ในตัวเองจนกว่า timeout ของ client เองจะจบมัน นั่นคือสิ่งที่ hub ทำก่อนฟิลด์นี้จะมีอยู่ ค่าบวกจะตอบ request ที่จะเกินเพดานด้วย `429`, error ที่มี `code` เป็น `concurrency_limit` และ `Retry-After: 1`; backend ไม่ถูกเรียกสำหรับ request นั้นเลย

ฟิลเตอร์บอดี้ของโมเดลถูกใช้ตามลำดับนี้ระหว่างทางไป upstream: `strip_params`, จากนั้น `set_params`, จากนั้น `use_model_name` คีย์ของ `set_params` ที่ลงท้ายด้วย `?` จะถูกเขียนเฉพาะเมื่อ client ไม่ได้ส่งพาธนั้นมา ค่าที่ client เลือกจึงยังอยู่ โมเดลที่ `protect` ไว้จะไม่เป็นตัวที่การเริ่มเกิน `budget_mb` เลือก evict: เมื่องบเต็ม request จะรอในคิวจนกว่าโมเดลที่ evict ได้จะ idle และถูกปล่อย

id ขาเข้าถูกแปลงก่อนจะมีการส่งต่อใด ๆ: alias จากรายการ `aliases` ของโมเดลจะกลายเป็น id ของโมเดลที่มันชี้ไป ดังนั้นเส้นทาง, concurrency limit และ backend จะเห็น canonical id ทั้งหมด ขณะที่บรรทัด log, metric และคำตอบยังคง id ที่ client ส่งมา `use_model_name` และ `filters` ติดไปกับ id ไม่ใช่กับ backend ที่ตอบ: ชื่อหรือฟิลเตอร์ที่ประกาศบนรายการ llama.cpp จะมีผลเมื่อเซิร์ฟเวอร์ Ollama ให้บริการ id เดียวกันนั้น และการเขียนใหม่จะทำกับบอดี้ที่อะแดปเตอร์กำลังจะส่ง — รวมถึง payload ที่ `/api/embed` สร้างด้วย node เป็นข้อยกเว้นเดียว: id ของมันเป็นของมันเอง บอดี้ของมันจึงถูกส่งต่อตรงตามที่มาถึง `/v1/models` ตัดโมเดล `hidden` และ alias ของมันออก และแสดง alias ทุกตัวของโมเดลที่มองเห็นเป็นรายการของตัวเอง เรียงตามโมเดลแล้วตาม alias

## เส้นทางของผู้ดูแลและ client นอกเหนือจาก /v1

มีเจ็ดเส้นทางข้าง ๆ รูปแบบ OpenAI แต่ละเส้นทางมีกับดักหนึ่งอย่าง; กับดักนั้นคือจุดประสงค์ของเส้นทาง ไม่ใช่บั๊กที่ต้องเลี่ยง

| เส้นทาง | สิทธิ์เข้าถึง | คำตอบ |
|:--|:--|:--|
| `POST /v1/responses` | คีย์ใดก็ได้ | OpenAI Responses API ส่งต่อไปยัง backend ที่ให้บริการ `model` |
| `GET /upstream/{backend}/{path...}` | admin | เซิร์ฟเวอร์ของ backend หนึ่งแบบดิบ: `/slots` ของ llama.cpp, `/api/ps` ของ Ollama |
| `POST /hub/v1/models/{id}/unload` | admin | `{"unloaded":"<canonical id>"}` |
| `POST /hub/v1/pause` | admin | `{"paused":true,"unloaded":N}` |
| `POST /hub/v1/resume` | admin | `{"paused":false}` |
| `GET /hub/v1/events` | admin | บอดี้ของ `/hub/v1/state` ในรูปแบบ server-sent events |
| `POST /hub/v1/inflight/{id}/cancel` | admin | `{"cancelled":"<id>"}` |
| `POST /hub/v1/settings` | admin | `{"ok":true,"restart_required":true}` |
| `POST /hub/v1/keys` | admin | `{"ok":true,"restart_required":true}` |
| `DELETE /hub/v1/keys/{name}` | admin | `{"ok":true,"restart_required":true}` |
| `POST /hub/v1/routes` | admin | `{"ok":true,"restart_required":true}` |
| `DELETE /hub/v1/routes/{model}` | admin | `{"ok":true,"restart_required":true}` |
| `POST /hub/v1/selectors` | admin | `{"ok":true,"restart_required":true}` |
| `DELETE /hub/v1/selectors/{name}` | admin | `{"ok":true,"restart_required":true}` |

- `POST /v1/responses` เป็นเพียงการส่งผ่านเท่านั้น id ถูกแปลงและจองสล็อต concurrency ของมันเหมือนกับแชท แต่บอดี้และคำตอบไม่ถูกแปล backend ที่ส่งต่อรูปร่างนี้ไม่ได้ (Anthropic, Google) จึงตอบ `501` แทนการเดา candidate แรกของเส้นทางตอบ; ไม่มี fallback
- `GET /upstream/{backend}/{path...}` ไม่โหลดโมเดลเลย โมเดล llama.cpp ถูกรายงานที่พอร์ตที่ตั้งค่าไว้ไม่ว่ามันจะทำงานอยู่หรือไม่ ดังนั้น `/upstream/gpu/<model id>/slots` บนโมเดลที่หยุดอยู่จะเป็น `502` บอกว่ามันไม่ได้โหลด — นั่นคือสิ่งที่สังเกตได้ ไม่ใช่ความล้มเหลวที่ต้องแก้ สำหรับ llama.cpp id ของโมเดลคือส่วนแรกของพาธเพราะแต่ละโมเดลมีพอร์ตของตัวเอง; Ollama และ node ใช้พาธทั้งหมด พาธที่ปีนออก (`..`) จะเป็น `400`
- `POST /hub/v1/models/{id}/unload` หยุดโปรเซสของโมเดลทันทีด้วยการหยุดแบบ graceful และยกเลิก idle timer ของมัน การ unload ของผู้ดูแลเป็นการตัดสินใจ: request ที่กำลังทำงานอยู่บนโมเดลนั้นจะถูกหยุดไปด้วย และผู้เรียกจะเห็น proxy error การ unload ครั้งที่สองเป็น `404`, id ของ Ollama หรือ node เป็น `501` (hub ไม่ได้เป็นเจ้าของโปรเซสเหล่านั้น) และ alias ถูกยอมรับและตอบกลับด้วย canonical id
- `POST /hub/v1/pause` คือสวิตช์บำรุงรักษา มันตั้งแฟล็ก paused แล้วหยุดทุกโมเดลบนเครื่องนี้ที่เป็นเจ้าของโปรเซส (`llamacpp`, ผ่าน unload เดียวกัน) และตอบว่าหยุดไปกี่ตัว; `POST /hub/v1/resume` ล้างแฟล็ก hub ที่ paused ยังให้บริการ candidate ที่เป็นคลาวด์และ node ตัวสำรองที่ประกาศไว้จึงยังตอบอยู่; เฉพาะ request ที่ทั้ง chain อยู่ในเครื่องจะได้คำตอบ `503` พร้อม `"code":"paused"` และข้อความที่ระบุ `POST /hub/v1/resume`; `/hub/v1/state` รายงาน `"paused": true|false` ทั้งสองกรณี
- `GET /hub/v1/events` คือเส้นทาง state ในรูปแบบ SSE: หนึ่งเฟรม `event: state` ที่มี JSON เดียวกันตอนเชื่อมต่อ จากนั้นมีเฟรมเฉพาะเมื่อ JSON นั้นเปลี่ยน (เทียบด้วย SHA-256) และคอมเมนต์ `: ping` ทุก 15 วินาทีเพื่อไม่ให้ proxy ปิดการเชื่อมต่อที่ idle ไม่มีการเล่นซ้ำ: client ที่เชื่อมต่อใหม่จะได้ state ปัจจุบัน ซึ่งเป็นทั้งหมดของ snapshot
- `POST /hub/v1/settings`, `/hub/v1/keys`, `/hub/v1/routes` และ `/hub/v1/selectors` (พร้อมรูปแบบ `DELETE` ของมัน) เขียน `hub.json` ไฟล์เดียวกันผ่านการ validate, build และ atomic save แบบเดียวกับการแก้ backend และตอบ `restart_required: true`: hub ที่กำลังทำงานอ่านตัวฟัง, คีย์, เส้นทาง และตัวเลือกตอนเริ่ม `POST /hub/v1/settings` รับ `bind`, `token_env`, `tls_cert`, `tls_key` และ `allow_plaintext`; บอดี้ของคีย์คือรายการ `keys[]` (`token_env`, ไม่เคยเป็น token), บอดี้ของเส้นทางคือรายการ `routes[]`, และบอดี้ของตัวเลือกคือ `{"name","strategy","targets"}` การลบชื่อที่ไฟล์ไม่มีจะเป็น `404` (`no_such_key`, `no_such_route`, `no_such_selector`)
- `POST /hub/v1/inflight/{id}/cancel` หยุดหนึ่ง request และตอบ `{"cancelled":"<id>"}` id มีรูปแบบ `<model>-<n>` แสดงอยู่ใน `GET /hub/v1/running` ใต้ `ids` ของโมเดลนั้นและในบรรทัด request log; `/` ใน id ของโมเดลจะกลายเป็น `_` เพื่อให้ id ยังเป็นพาธส่วนเดียว id ตายไปพร้อมโปรเซส: id จากก่อนรีสตาร์ตจะเป็น `404` พร้อม `inflight_not_found` เช่นเดียวกับการยกเลิก id เดิมครั้งที่สอง มีเพียง `/v1/chat/completions`, `/v1/embeddings`, `/v1/rerank` และ `/v1/responses` ที่ถูกติดตาม; เส้นทาง admin และ `/upstream` เป็นการเรียกของผู้ดูแลเอง

มีเส้นทางอ่านสามเส้นทางที่รายงาน hub ที่กำลังทำงาน ทั้งหมดใช้คีย์ที่ถูกต้องอะไรก็ได้: `GET /hub/v1/running` (`loaded`, `inflight`, `limit` ของแต่ละโมเดล และ `ids` สด ๆ ที่ใช้ยกเลิก request ได้), `GET /hub/v1/logs?limit=N` (N บรรทัด log ล่าสุดของ hub เป็นข้อความ, ค่าเริ่มต้น 200, มากสุด 1000) และ `GET /hub/v1/metrics` (ข้อความ Prometheus: `modelmux_requests_total`, `modelmux_concurrency_inflight`, `modelmux_concurrency_rejected_total`)

## error ตามตัวอักษร และสิ่งที่ต้องทำ

`validate`, `doctor` และ `serve` พูดประโยคเหล่านี้; วิธีแก้อยู่ในคอลัมน์ขวา

| ข้อความ | วิธีแก้ |
|:--|:--|
| `bind "x": … missing port in address` | `host:port`, เช่น `127.0.0.1:11435` |
| `bind "0.0.0.0:11435" is not loopback and no tls_cert/tls_key is set` | เพิ่ม TLS หรือใช้ `allow_plaintext` หลังอุโมงค์ |
| `tls_cert and tls_key must be set together` | ตั้งทั้งคู่หรือไม่ตั้งเลย |
| `backend name "x" is used by both ollama and node` | ชื่ออยู่ในเนมสเปซเดียวกัน; เปลี่ยนชื่อตัวใดตัวหนึ่ง |
| `ollama "x": prefix "y" must look like "desk:"` | prefix ต้องลงท้ายด้วย `:` |
| `prefix "desk:" is used by both …` | prefix ต้องไม่ซ้ำกัน |
| `ollama "x": base_url "y" is not an http(s) URL` | ต้องมี scheme และ host |
| `llamacpp "x": binary is empty` | ตั้ง `binary` |
| `llamacpp "x": idle_timeout: … invalid duration` | Go duration: `15m`, `2m`, `90s` |
| `llamacpp "x" has no models` | ต้องมีรายการโมเดลอย่างน้อยหนึ่งรายการ |
| `llamacpp "x": model id "y" is not a model id` | ดูรูปแบบด้านบน |
| `model id "m" is configured twice (gpu and cpu)` | id ของโมเดลต้องไม่ซ้ำกันทั้งไฟล์ |
| `model "m": path is empty` | ตั้งพาธของ GGUF |
| `model "m": port 70000 out of range` | 1–65535 |
| `port 18080 is used by both "a" and "b"` | หนึ่งพอร์ตต่อหนึ่งโมเดล ทั้งไฟล์ |
| `llamacpp "gpu": model "m" declares ram_mb 20000, more than budget_mb 16000` | ลด `ram_mb` หรือเพิ่มงบ |
| `model "m": env key "BAD KEY" must match ^[A-Za-z_][A-Za-z0-9_]*$` | ชื่อตัวแปรแบบเชลล์ |
| `model "m": check_path "/../x" must not hold ..` | พาธแบบ absolute ภายในเซิร์ฟเวอร์ โดยไม่มีการไต่พาธ |
| `model "m": alias "q" is another model's id` | alias ห้ามเป็น id ของโมเดล และสองโมเดลแชร์ alias เดียวกันไม่ได้ |
| `model "m": capability "tools" must be chat, embedding, rerank or vision` | ประกาศได้เพียงสี่อย่างนั้น |
| `model "m": protect is set but ram_mb is 0: …` | ประกาศ `ram_mb` หรือเอา `protect` ออก |
| `node "desk": base_url "y" is not an http(s) URL` | ต้องมี scheme และ host |
| `route: model "x" is not a model id` | ดูรูปแบบด้านบน |
| `route "x" is configured twice` | หนึ่งเส้นทางต่อหนึ่งโมเดล |
| `route "x": chain is empty` | ต้องมี candidate อย่างน้อยหนึ่งตัว |
| `route "x": "timeout" is not a trigger (start_failed, http_error, empty_response)` | มีเพียงสาม trigger นั้น |
| `anthropic "claude": key_env is empty` | ระบุชื่อตัวแปร env ที่เก็บคีย์ |
| `anthropic "claude" has no models` | ระบุ id ของโมเดลที่บัญชีนั้นให้บริการ |
| `key "laptop": token_env is empty` | ระบุชื่อตัวแปร env ที่เก็บ token |
| `key "laptop": scope has an empty entry` | ห้ามมีรายการว่างในลิสต์ |
| `key "laptop": scope "model:qwen?": the pattern holds '?', …` | แพตเทิร์น `model:` ใช้ได้เฉพาะตัวอักษรของ id ของโมเดล และ `*` เท่านั้น |
| `key "laptop": scope "loca" is not local, remote, admin, a backend name, or a model:<glob> pattern` | สะกดคำ scope ให้ถูก หรือเพิ่ม backend นั้น |
| `no backends configured` | เพิ่มอย่างน้อยหนึ่ง backend |

เหล่านี้ปรากฏเฉพาะตอนมีบางอย่างเริ่มทำงาน:

| ข้อความ | วิธีแก้ |
|:--|:--|
| `key "laptop": LAPTOP_TOKEN is empty` | export มันใน environment ของ hub |
| `anthropic "claude": ANTHROPIC_API_KEY is empty` | เช่นเดียวกัน สำหรับคีย์ของผู้ให้บริการ |
| `bind "0.0.0.0:11435" is not loopback and MODELMUX_TOKEN is empty: refusing to serve without a token` | ตั้ง token หรือ bind แบบ loopback |
| `no backend is usable: check the model paths in the configuration` | GGUF หายไปทั้งหมด; แก้พาธ |

## สูตรการตั้งค่า

**Ollama บนเครื่องนี้** `init` ทำไว้ให้แล้ว ถ้า Ollama ฟังอยู่ที่อื่น ให้เพิ่มรายการพร้อม `base_url` ของมัน; ตั้ง `remote: true` เมื่อมันเป็นเครื่องอื่น เพื่อให้คีย์ local เท่านั้นไปถึงไม่ได้

**ไฟล์ GGUF** ชี้ `binary` ไปที่ `llama-server`, เพิ่มโมเดลหนึ่งตัวพร้อม `path`, `port` และ `ram_mb` ที่วัดได้; ตั้ง `budget_mb` ให้เท่าที่เครื่องเก็บไว้ในหน่วยความจำได้ `backends test -f entry.json` พิสูจน์รายการก่อนบันทึก request แรกจะเริ่มโปรเซส; ตัวที่ idle จะถูกหยุดหลัง `idle_timeout`

**เชื่อมกับ modelmux อีกตัว** บนเครื่องที่ให้บริการ: ให้คีย์กับ hub อีกฝั่ง (`keys add -name peer -env PEER_TOKEN -scope local`), ตั้ง `PEER_TOKEN`, รีสตาร์ต บนเครื่องนี้: เพิ่มรายการ `node` ที่มีค่านั้นใน `key_env` ของมัน จากนั้นเพิ่มคีย์สำหรับ client ที่มี `scope` รวม `remote` (หรือชื่อ backend ของ node) client ที่คีย์เป็น local อย่างเดียวจะไม่เห็นโมเดลของ node — เป็นการตั้งใจ เส้นทางที่อาจ fallback ไปที่ `desk:…` ต้องเติม `on` เพราะค่าว่างหมายถึงไม่เคย

**คลาวด์เป็นตัวสำรอง** ใส่คีย์ของผู้ให้บริการใน environment, เพิ่มรายการ และปิดท้าย chain ของเส้นทางด้วย `claude:claude-sonnet-4-5` / `gemini:…` เมื่อนั้นเท่านั้นที่ prompt จึงออกจากเครื่องนี้ได้ `daily_requests` บนคีย์ของ client จำกัดการใช้จ่ายนั้น; `rpm` จำกัดจังหวะ

**หมุนเวียนคีย์** ใส่ค่าใหม่ในตัวแปร environment ใหม่, เพิ่มคีย์ด้วย `-name` เดิม (มันจะแทนที่), รีสตาร์ต hub โดยตั้งทั้งสองตัวแปรไว้, ย้าย client มาใช้คีย์ใหม่, จากนั้นลบตัวแปรเก่า และ `keys rm -name …` ถ้าคีย์เก่าเลิกใช้แล้ว

**ย้าย hub ขึ้นเครือข่าย** ตั้ง `bind` เป็นอินเทอร์เฟซ, เพิ่ม `tls_cert` และ `tls_key`, ตั้ง `token_env`, เพิ่มคีย์หนึ่งตัวต่อ client โดยใช้ scope แคบที่สุด, `validate`, `doctor`, รีสตาร์ต bind แบบไม่ใช่ loopback ที่ไม่มี TLS จะถูกปฏิเสธก่อนจะให้บริการอะไร

**วินิจฉัย "ไม่มีโมเดล"** `validate` (ไฟล์), `doctor` (เครื่อง), `status` (hub), `models` (สิ่งที่คีย์นี้เห็น) คีย์ local อย่างเดียวไม่เห็น backend ระยะไกล, โมเดลที่โหลดอยู่แสดง `loaded: true` และโมเดลที่สอง backend อ้างสิทธิ์ทั้งคู่จะถูกรายงานเป็นความขัดแย้งโดยตัวแรกได้ id ไป

## สิ่งที่ CLI จะไม่ทำ

- ดาวน์โหลดโมเดล (`ollama pull`, `-hf`, `lms get` ทำอยู่แล้ว)
- เริ่มหรือหยุด Ollama หรือเขียนใบรับรอง TLS
- เปลี่ยนคีย์หรือเส้นทางบน hub ที่กำลังทำงาน — นั่นต้องรีสตาร์ตโดยการออกแบบ เพราะค่าของมันถูกอ่านตอนโปรเซสเริ่ม
- เพิ่มเส้นทาง API ของตัวเอง: มันเรียกเส้นทาง `/hub/v1/*` ชุดเดียวกับที่หน้าเรียก และ `/v1/*` ที่ client เรียก
