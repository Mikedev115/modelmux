# modelmux

ปลายทางรูปทรง OpenAI หนึ่งเดียวที่อยู่หน้าเซิร์ฟเวอร์โมเดลทุกตัวที่คุณมี: Ollama บนเครื่องนี้ โปรเซส llama-server ที่ hub เริ่มและหยุดเอง โหนด modelmux อื่นบนเครือข่ายของคุณ และผู้ให้บริการ API ในฐานะตัวสำรองที่ประกาศไว้

ชี้ client แบบ OpenAI ตัวไหนก็ได้ (รวมถึง Aetox) มาที่ `http://<this-machine>:11435/v1` แล้ว client นั้นจะเห็นทุกโมเดลที่คุณให้บริการได้ ภายใต้ที่อยู่เดียวและคีย์เดียวต่อ client หนึ่งตัว

สถานะ: 0.5.0 สำหรับ Windows, Linux และ macOS เส้นทาง Ollama ถูกทดสอบตั้งแต่ต้นจนจบบน Windows กับ Ollama 0.33.2 เส้นทาง llama.cpp — การ spawn, health, แชท, การหยุดเมื่อ idle, การล้มกลางคัน และพอร์ตที่ถูกใช้อยู่ — ครอบคลุมตั้งแต่ต้นจนจบกับ `cmd/fake-model` ซึ่งเป็นโปรเซสจริงที่ test บิลด์และเริ่มขึ้นมา และกับ `llama-server` จริงเมื่อ `MODELMUX_LLAMA_SERVER` และ `MODELMUX_GGUF` ระบุไบนารีและไฟล์น้ำหนัก (test นั้นจะข้ามถ้าไม่มีสองอย่างนี้) อะแดปเตอร์ vLLM, SGLang, Anthropic และ Google ครอบคลุมด้วย test กับเซิร์ฟเวอร์จำลอง ยังไม่เคยถูกเรียกกับของจริงจากที่นี่

## สิ่งที่ทำได้

- `GET /v1/models` — ทุกโมเดลจากทุก backend ตัดรายการซ้ำและเติม prefix แล้ว id ที่สอง backend ให้บริการทั้งคู่จะถูกรายงานใน log และใน `/hub/v1/state` ไม่เคยถูกตัดทิ้งเงียบ ๆ
- `POST /v1/chat/completions` — ส่งต่อไปยัง backend ที่ให้บริการโมเดลนั้น หรือไปตามรายการ candidate ของเส้นทาง แล้วสตรีมผ่านออกไปตามที่ backend ส่ง การตอบกลับมี `X-Modelmux-Backend` ซึ่งคือ backend ที่ตอบ
- `POST /v1/embeddings` และ `POST /v1/rerank` — ให้บริการโดย backend เดียวที่รองรับ: Ollama ตอบ embeddings, llama.cpp ตอบได้ทั้งสอง, node อื่นหรือเซิร์ฟเวอร์ที่รองรับ OpenAI (vLLM, SGLang) ตอบเท่าที่ตัวเองให้บริการ backend ที่ทำไม่ได้จะถูกปฏิเสธด้วย `501` แทนการแปลแบบเดา
- **คลังความรู้ในเครื่อง (RAG)** — `POST /v1/rag/ingest`, `POST /v1/rag/query` และ `POST /v1/vector_stores/{id}/search` จัดเก็บและค้นหาข้อความภายใต้ `rag.dir` ข้าง `hub.json`: chunk และเวกเตอร์อยู่ในเครื่องนี้ ไม่มีบริการภายนอกหรือฐานข้อมูล รับเฉพาะไฟล์ข้อความและข้อความที่วาง — ไม่แยกเนื้อหา PDF หรือรูปภาพ หน้า **คลังความรู้** ใน UI ของ hub (admin) เพิ่ม แสดงรายการ ค้นหา ถามคำถามพร้อมอ้างอิง และลบ store ได้
- **Messages API ของ Anthropic** — `POST /v1/messages` ตอบจาก hub เดียวกัน รวม tools และการสตรีม ไม่ว่า backend ไหนให้บริการโมเดลนั้น client ที่พูดได้แค่รูปแบบนี้จึงใช้โมเดลในเครื่องได้
- **API ของ Ollama เอง** — `/api/version`, `/api/tags`, `/api/ps`, `/api/show`, `/api/chat` และ `/api/generate` ตอบจาก hub เดียวกัน ดังนั้น `OLLAMA_HOST=http://<machine>:11435 ollama list` และ `ollama run` ใช้กับ hub นี้ได้ request ที่พา tools หรือรูปภาพมาจะถูกปฏิเสธด้วย `400`: การแปลงนี้ยังไม่รองรับสิ่งเหล่านั้น และการทิ้งฟิลด์ไปเงียบ ๆ จะตอบคนละคำถาม
- `GET /hub/v1/state` — ข้อเท็จจริงของเครื่อง โมเดล งบหน่วยความจำของแต่ละ backend และเส้นทาง สำหรับ client ที่อยากรู้ก่อนจะถาม
- `GET /` — เว็บ UI บน state เดียวกัน มีภาษาอังกฤษและไทย ให้บริการจากตัวไบนารี; ไม่มีขั้นตอน build และไม่มี CDN รายชื่อหน้าอยู่ในหัวข้อ *เว็บ UI* ด้านล่าง
- **การจัดวาง (Placement)** — โมเดล llama.cpp จะเริ่มเมื่อ request แรกมาถึง; เมื่อโมเดลใหม่จะทำให้เกิน `budget_mb` โมเดลที่ idle และไม่ได้ถูกใช้นานที่สุดจะถูกหยุดก่อน Ollama โหลดและ unload โมเดลของตัวเอง; hub แค่ส่งต่อไปตามเส้นทาง
- **Nodes** — modelmux อีกตัวบนเครือข่ายก็คือ backend อีกหนึ่งตัว: ใช้เส้นทาง OpenAI ชุดเดียวกันและเส้นทาง state เดียวกัน จึงไม่มีโปรโตคอลที่สอง
- **คีย์** — bearer หนึ่งตัวต่อ client แต่ละตัวจำกัดไว้ที่ backend ที่เข้าถึงได้ และอาจจำกัดจำนวน request ต่อนาทีด้วย
- **scope ของคีย์รายโมเดล** — `keys[].scope` รับ `model:<glob>` ได้ด้วย ดังนั้น client หนึ่งตัวจึงเข้าถึง `model:qwen*` และไม่มีอย่างอื่นบน backend ที่คีย์นั้นใช้ได้; รายการจะซ่อนสิ่งที่คีย์นั้นจะถูกปฏิเสธ
- **ตัวเลือก** — `selectors` ตั้งชื่อ id ของโมเดลเสมือนที่ชี้ไปยังโมเดลที่ตั้งค่าไว้ตัวใดตัวหนึ่งจากหลายตัว: `pin` เลือกเป้าหมายแรกเสมอ, `warm` เลือกตัวแรกที่โหลดอยู่แล้ว, `least_busy` เลือกเป้าหมายที่มี request กำลังทำงานน้อยที่สุด, `latency` เลือก latency ล่าสุดต่ำที่สุด และ `round_robin` วนตามลำดับเป้าหมาย สามตัวหลังใช้ `model_settings.<id>.priority` (ค่ามากกว่าก่อน) ดังนั้น client จึงขอ "fast" ได้ แล้ว hub จะเลือกตัวที่พร้อมในตอนนั้น
- **ราคา ค่าใช้จ่าย และงบ** — `model_settings.<id>.pricing` ประกาศ USD ต่อล้าน input/output token; `GET /hub/v1/analytics` รายงาน `cost_usd`, `cache_hits` และค่าใช้จ่ายต่อโมเดล ต่อคีย์ และต่อ series คีย์จำกัด request (`rpm`, `daily_requests`), token (`tpm`, `daily_tokens`) และค่าใช้จ่ายรายเดือน (`monthly_usd`) ได้; การปฏิเสธเป็น `429` พร้อม code เช่น `key_tpm_limit` หรือ `key_monthly_budget` และ `Retry-After`
- **Response cache** — `model_settings.<id>.cache` เปิดแคชแบบจับคู่ตรง (`ttl`, `max_entries`, `max_bytes`) สำหรับแชทแบบไม่สตรีมที่ effective temperature 0, embeddings และ rerank คำตอบที่เข้าเงื่อนไขมี `X-Modelmux-Cache: hit|miss`; cache hit ไม่มีค่าใช้จ่ายแต่ยังนับ token
- **Header overhead ของ gateway** — `/v1/chat/completions`, `/v1/messages`, `/v1/embeddings`, `/v1/rerank`, `/v1/responses` และ `/v1/rag/query` มี `X-Modelmux-Overhead-Ms` คือจำนวนมิลลิวินาทีก่อนส่ง request ต่อให้ backend นิยามและวิธีวัด: [`docs/benchmarks.md`](docs/benchmarks.md)
- **คลาวด์เป็นตัวสำรอง** — อะแดปเตอร์ Anthropic และ Google แปลงไปและกลับกับรูปแบบ OpenAI คีย์ของพวกมันอยู่ใน environment ของเครื่องนี้เท่านั้น
- **รอแทนที่จะปฏิเสธ** — เมื่อ `budget_mb` ถูกถืออยู่โดยโมเดลที่ยังตอบอยู่ โมเดลใหม่จะรอคิวให้ตัวใดตัวหนึ่งว่างก่อน แทนที่จะถูกปฏิเสธด้วย `503` เพราะหน่วยความจำที่ใกล้จะว่างแล้ว มีเพียงโมเดลที่ใหญ่กว่าทั้งงบเท่านั้นที่ถูกปฏิเสธ
- **โมเดลที่ต้องโหลดก่อนจะบอกให้รู้** — request แบบสตรีมสำหรับโมเดลที่ต้องโหลดก่อนจะได้รับ `X-Modelmux-Loading: 1` และคอมเมนต์ `: loading <model>` ในสตรีมจนกว่า token แรกจะมา ดังนั้น client จึงบอกได้ว่า "กำลังโหลด" แทนที่จะแสดง spinner เปล่า ๆ โดยไม่อธิบายอะไร
- **สถานะเดียวกันทุกที่** — `/hub/v1/state`, เว็บ UI และ `modelmux status` บอกตรงกันว่าโมเดลกำลังทำอะไร (`waiting`, `loading`, `stopping`, `failed`) และทำไม backend ถึงออฟไลน์ (`timeout`, `refused`, `dns`, `unauthorized`) เปอร์เซ็นต์จะขึ้นเฉพาะเมื่อเซิร์ฟเวอร์ของโมเดลรายงานมา; `llama-server` ไม่รายงาน หน้าจึงแสดงเวลาที่ผ่านไปและเวลาโหลดครั้งก่อนแทน
- **โมเดลที่ล้มจะกลับมาเอง** — `llama-server` ที่ปิดตัวเองจะถูกตรวจพบทันที error ของมันถูกเก็บไว้เป็นเหตุผล และ request ถัดไปจะเริ่มมันใหม่ ถ้าตัว hub ถูก kill โปรเซสโมเดลจะปิดตามไปด้วย ทั้งบน Windows และ Linux
- **พอร์ตชนไม่ทำให้โมเดลใช้ไม่ได้** — เมื่อโปรแกรมอื่นใช้ `port` ของโมเดลอยู่ hub จะเริ่มโมเดลบนพอร์ตที่ว่าง และ log ทั้งสองหมายเลข
- **backend ที่ตายไม่ถ่วงตัวอื่น** — เครื่องที่ปิดอยู่ทำให้ request ของ backend อื่นช้าไม่เกิน 3 วินาทีครั้งเดียว และ 250 ms หลังจากนั้น และจะถูกใช้อีกทันทีที่มันตอบ
- **เพดาน concurrency ต่อโมเดล** — `concurrency_limit` ตอบ request ที่เกินเพดานด้วย `429` และ `Retry-After` แทนที่จะให้ต่อคิวอยู่หลัง backend ที่ไม่มีสล็อตว่างให้
- **เส้นทางของผู้ดูแล** — `/hub/v1/running` (อะไรโหลดอยู่ กำลังทำงานอยู่ เพดานของมัน และ id ที่ใช้ยกเลิก request ได้), `/hub/v1/logs` (ท้าย log ของ hub เอง), `/hub/v1/metrics` (ข้อความ Prometheus) และ `/hub/v1/events` (state ที่ push เป็น server-sent events เฉพาะเมื่อมีการเปลี่ยนแปลง)
- **การควบคุมรายโมเดลใน `hub.json`** — `aliases` (id เพิ่มเติมที่ชี้มาที่โมเดลเดียว), `hidden`, `use_model_name`, `filters`, `protect`, `capabilities` และ timeout รายโมเดล เช่น `idle_timeout` และ `start_timeout`
- **มากกว่าแค่แชท** — `/v1/responses` ถูกส่งต่อไปยัง backend ที่ให้บริการโมเดลโดยไม่แปล และ `/upstream/{backend}/{path...}` ของ admin ส่งต่อไปยังเส้นทางของ backend เอง (เช่น `/slots` ของ llama.cpp, `/api/ps` ของ Ollama) สำหรับเวลาที่คำตอบของ hub ยังไม่พอ
- **การบำรุงรักษาและหน่วยความจำ** — `POST /hub/v1/pause` และ `/hub/v1/resume` หยุดโมเดลบนเครื่องนี้โดยไม่หยุด hub; `POST
  /hub/v1/models/{id}/unload` ปล่อยหน่วยความจำของโมเดลหนึ่งทันทีแทนที่จะรอถึง idle timeout ของมัน
- **`modelmux schema`** — JSON Schema ของ `hub.json` สำหรับ editor หรือ agent ที่ต้องเขียนไฟล์โดยไม่เดา

ไม่มีในนี้: มันไม่ดาวน์โหลดโมเดล (`ollama pull`, `-hf`, `lms get` ทำอยู่แล้ว) ไม่ได้ทำ inference เอง และไม่มีการ discovery อัตโนมัติ ส่วน RAG เป็นแบบในเครื่องและข้อความเท่านั้น (ข้อความถูกตัดเป็น chunk, สร้าง embedding และเก็บภายใต้ `rag.dir`; ไม่มี PDF หรือรูปภาพ)

## ติดตั้ง

ดาวน์โหลดจาก [release ล่าสุด](https://github.com/Mikedev115/modelmux/releases/latest):

| เครื่องของคุณ | ไฟล์ |
|:--|:--|
| Windows 10/11 | [`modelmux-setup.exe`](https://github.com/Mikedev115/modelmux/releases/latest/download/modelmux-setup.exe) — ระดับผู้ใช้ ไม่ต้องใช้สิทธิ์ผู้ดูแล |
| Debian/Ubuntu | `modelmux_<version>_amd64.deb` ในหน้า release |
| Linux อื่น ๆ แบบ amd64 | [`modelmux-linux-amd64-portable.tar.gz`](https://github.com/Mikedev115/modelmux/releases/latest/download/modelmux-linux-amd64-portable.tar.gz) |
| Linux arm64 | [`modelmux-linux-arm64`](https://github.com/Mikedev115/modelmux/releases/latest/download/modelmux-linux-arm64) |
| macOS, Apple silicon | [`modelmux-darwin-arm64`](https://github.com/Mikedev115/modelmux/releases/latest/download/modelmux-darwin-arm64) |
| macOS, Intel | [`modelmux-darwin-amd64`](https://github.com/Mikedev115/modelmux/releases/latest/download/modelmux-darwin-amd64) |

จากนั้นเปิดเทอร์มินัลใหม่:

```sh
modelmux init
modelmux -config hub.json
```

แล้วเปิด `http://127.0.0.1:11435/` ไฟล์ยังไม่ได้เซ็นลายเซ็นดิจิทัล Windows SmartScreen และ macOS Gatekeeper จึงถามก่อนรันครั้งแรก ขั้นตอนละเอียดของแต่ละระบบ, checksum, การอัปเดต และการถอนอยู่ใน [`docs/install.th.md`](docs/install.th.md)

## บิลด์จากซอร์ส (Windows, ติดตั้ง Ollama ไว้แล้ว)

```powershell
git clone https://github.com/Mikedev115/modelmux
cd modelmux
go build -o modelmux.exe ./cmd/modelmux
copy hub.example.json hub.json
.\modelmux.exe -config hub.json
```

จากนั้นในเชลล์อีกหน้าต่างหนึ่ง:

```powershell
curl.exe http://127.0.0.1:11435/v1/models

curl.exe -N -X POST http://127.0.0.1:11435/v1/chat/completions `
  -H "Content-Type: application/json" `
  -d '{\"model\":\"qwen3:4b\",\"stream\":true,\"messages\":[{\"role\":\"user\",\"content\":\"say ok\"}]}'
```

แทนที่จะคัดลอกไฟล์ตัวอย่าง `modelmux init` เขียน config แบบ backend เดียวแบบเดียวกันให้ในขั้นตอนเดียว (Ollama บนเครื่องนี้, bind แบบ loopback)

## บรรทัดคำสั่ง

ไบนารีนี้ยังเป็นเครื่องมือที่ใช้ตั้งค่า hub ด้วย สคริปต์หรือ AI agent จึงตั้งค่าได้โดยไม่ต้องใช้เว็บ UI ทุกคำสั่งรับ `-json` และตอบเป็นออบเจกต์เดียวบน stdout พร้อม exit code ให้ผู้เรียกแยกทางได้ (0 สำเร็จ, 1 ล้มเหลว, 2 usage, 3 config ไม่ถูกต้อง, 4 auth ถูกปฏิเสธ)

| คำสั่ง | สิ่งที่ทำ |
|:--|:--|
| `modelmux` / `modelmux serve` | เริ่ม hub (ค่าเริ่มต้น) |
| `modelmux init` | เขียน `hub.json` ตั้งต้น |
| `modelmux validate` | ตรวจไฟล์ |
| `modelmux doctor` | บิลด์ทุก backend, probe แต่ละตัว, แสดง GGUF ที่หายไป |
| `modelmux path add\|remove` | เพิ่ม/เอาโฟลเดอร์นี้ใน PATH ของผู้ใช้บน Windows (ตัวติดตั้งเรียกให้) |
| `modelmux backends list\|add\|rm\|test` | ครั้งละหนึ่งรายการ, hub ที่กำลังทำงานจะใช้การเปลี่ยนแปลงทันที |
| `modelmux keys list\|add\|rm` | credential ที่ client ส่งมา |
| `modelmux routes list\|add\|rm` | candidate ไหนบ้างที่ให้บริการชื่อโมเดลหนึ่ง |
| `modelmux status` / `modelmux models` | สิ่งที่ hub ที่ทำงานอยู่ให้บริการ / สิ่งที่ client เห็น |
| `modelmux schema` | JSON Schema ของ `hub.json` สำหรับ editor หรือ agent |

backend ถูกนำไปใช้ผ่านเส้นทาง admin ของ hub เองเมื่อมีตัวตอบอยู่ การเปลี่ยนแปลงจึงมีผลโดยไม่ต้องรีสตาร์ต และเขียน `hub.json` ไฟล์เดิมกลับมา คีย์และเส้นทางถูกอ่านตอน hub เริ่ม: คำสั่งของมันจะเขียนไฟล์และรายงาน `restart_required` token admin หาได้จาก environment ที่ระบุใน config; มันไม่ถูกเขียนลงที่ใดเลย ส่วนหน้าเว็บมีผลเร็วกว่า: เส้นทาง, selector หรือคีย์ที่สร้างจากหน้าเว็บใช้ได้ตั้งแต่ request ถัดไป เอกสารอ้างอิงฉบับเต็มอยู่ที่ [`docs/cli.th.md`](docs/cli.th.md)

## การตั้งค่า (`hub.json`)

| คีย์ | ความหมาย |
|:--|:--|
| `bind` | ที่อยู่ที่ฟัง (listen), ค่าเริ่มต้น `127.0.0.1:11435` bind ที่ไม่ใช่ loopback **ต้อง** ตั้ง `token_env` |
| `tls_cert`, `tls_key` | ให้บริการ HTTPS; ตั้งทั้งคู่หรือไม่ตั้งเลย bind แบบไม่ใช่ loopback ที่ไม่มีสองอย่างนี้จะถูกปฏิเสธ |
| `allow_plaintext` | ยอมรับ bind แบบไม่ใช่ loopback ที่ไม่มี TLS — เฉพาะเมื่ออยู่หลังอุโมงค์ที่เข้ารหัสอยู่แล้ว พิมพ์คำเตือน |
| `token_env` | ตัวแปร environment ที่เก็บ bearer token ตัวเดียว, ค่าเริ่มต้น `MODELMUX_TOKEN` |
| `auth_mode` | `none` (loopback เท่านั้น) หรือ `api_key`; ว่าง = ตัดสินจากคีย์ที่มี |
| `api_format`, `enable_openai`, `enable_anthropic` | hub ตอบ client ด้วยรูปแบบ API ใดบ้าง |
| `cors_origins[]` | เว็บที่เบราว์เซอร์เรียก hub ได้; บน hub ที่ไม่ใช้คีย์ คือเว็บชุดเดียวที่เข้าได้ |
| `gateway` | `request_timeout`, `max_retries`, `fallback_policy`, `max_concurrent`, `token_saver`, `streaming` |
| `logging` | `level`, `track_usage`, `retention_days` |
| `ollama[]` | `name`, `base_url` (ค่าเริ่มต้น `http://127.0.0.1:11434`), `prefix`, `remote` hub ไม่เคยเริ่มมัน |
| `llamacpp[]` | `name`, `binary`, `prefix`, `idle_timeout` (ค่าเริ่มต้น `15m`), `start_timeout` (ค่าเริ่มต้น `2m`), `budget_mb`, `models[]` |
| `llamacpp[].models[]` | `id`, `path` (GGUF), `port`, `ctx`, `ngl`, `ram_mb`, `args[]`, `kind` (`chat`, `embedding` หรือ `rerank`; ค่าเริ่มต้น `chat`) หนึ่งโปรเซสต่อหนึ่งโมเดล |
| `nodes[]` | `name`, `base_url`, `key_env`, `prefix` modelmux อีกตัว; นับเป็น remote เสมอ |
| `anthropic[]` | `name`, `key_env`, `base_url`, `prefix`, `version`, `max_tokens`, `models[]` |
| `google[]` | `name`, `key_env`, `base_url`, `prefix`, `max_tokens`, `models[]` |
| `openai[]` | `name`, `base_url` (root ของ API รวมเวอร์ชัน เช่น `http://127.0.0.1:10100/inference/v1`), `key_env`, `prefix`, `remote`, `models[]`, `capabilities[]` เซิร์ฟเวอร์ที่รองรับ OpenAI (vLLM, SGLang, Magnitude, LM Studio); hub ไม่เคยเริ่มมัน; โมเดลอ่านจาก `GET {base_url}/models` |
| `routes[]` | `model` ที่ client ขอ, `chain[]` ของ id ของ candidate, `on[]` ของ trigger (`start_failed`, `http_error`, `empty_response`) |
| `keys[]` | `name`, `token_env`, `scope[]` (`local`, `remote`, `admin`, ชื่อ backend หรือ `model:<glob>`), `rpm`, `daily_requests`, `tpm`, `daily_tokens`, `monthly_usd` |
| `model_limits.<id>` | เพดานต่อโมเดลแบบ live: `concurrency`, `rpm`, `tpm`, `daily_tokens` |
| `model_settings.<id>` | override ต่อโมเดลแบบ live: `enabled`, `aliases`, `max_context`, `temperature`, `max_tokens`, `priority`, `pricing` (`input_per_mtok`, `output_per_mtok`), `cache` (`ttl`, `max_entries`, `max_bytes`) |
| `selectors.<name>` | id ของโมเดลเสมือน: `strategy` (`pin`, `warm`, `least_busy`, `latency`, `round_robin`) และ `targets[]` |
| `rag` | `dir` (ค่าเริ่มต้น `rag` ข้าง `hub.json`), `default_embedding_model`, `chunk_chars` (ค่าเริ่มต้น 2000), `chunk_overlap_chars` (ค่าเริ่มต้น 200), `max_file_bytes` (ค่าเริ่มต้น 10 MiB) |

`prefix` (`"desk:"`) ทำให้ id ของ backend อยู่ในเนมสเปซ: client เห็น `desk:qwen3-4b` แต่ backend ถูกขอ `qwen3-4b` สองเครื่องที่ให้บริการ GGUF เดียวกันจึงแยกจากกันได้

```json
"nodes": [
  { "name": "desk", "base_url": "http://192.168.1.20:11435",
    "key_env": "DESK_TOKEN", "prefix": "desk:" }
],
"anthropic": [
  { "name": "claude", "key_env": "ANTHROPIC_API_KEY",
    "prefix": "claude:", "models": ["claude-sonnet-4-5"] }
],
"routes": [
  { "model": "qwen3-14b",
    "chain": ["gpu:qwen3-14b-q4", "desk:qwen3-14b-q4", "claude:claude-sonnet-4-5"],
    "on": [] }
],
"keys": [
  { "name": "laptop", "token_env": "LAPTOP_TOKEN", "scope": ["local"], "rpm": 30 }
]
```

`on` **ว่างโดยค่าเริ่มต้น และค่าว่างหมายถึงไม่เคยเลย**: request จะออกจากเครื่องนี้ได้เฉพาะตามเส้นทางที่ระบุไว้เท่านั้น trigger มี `start_failed` (backend เริ่มไม่ได้หรือปฏิเสธการเชื่อมต่อ), `http_error` (backend ตอบสถานะที่ไม่ใช่ 200 ก่อนส่งอะไรเลย) และ `empty_response` (คำตอบไม่มีเนื้อหาที่ใช้ได้) ไม่ทางใดก็ทางหนึ่ง hub จะไปต่อตัวถัดไป**เฉพาะก่อนไบต์แรกเท่านั้น**; เมื่อ backend เริ่มตอบแล้ว ตัวเลือกนั้นเป็นที่สิ้นสุด เพราะ token ของสองโมเดลในสตรีมเดียวไม่ใช่คำตอบที่ถูกถามมา

`scope` เป็น local อย่างเดียวเมื่อว่าง คีย์ที่ไม่มี `remote` จึงไปถึง node, บัญชี Anthropic หรือบัญชี Google ไม่ได้ แม้เส้นทางจะชี้ไปที่นั่น

`admin` ไม่ใช่ขอบเขตการเข้าถึง: มันคือสิทธิ์ในการแก้ `hub.json` จากหน้าเว็บ token ตัวเดียวของ `token_env` นับเป็น admin เพราะมันเป็นของเครื่องนี้เอง

## เว็บ UI

เปิด `http://<this-machine>:11435/` ในเบราว์เซอร์ หน้าต่าง ๆ ตอบจาก `/hub/v1/state` และหน้าทดลองส่ง request จริงหนึ่งรายการไปที่ `/v1/chat/completions` สิ่งที่แสดงจึงเป็นสิ่งที่ client ได้รับจริง

- **ภาพรวม** — เวอร์ชัน, โฮสต์, เวลาที่ทำงานมา, จำนวนโมเดลที่อยู่ในรายการและโหลดอยู่, อะไรกำลังโหลดตอนนี้, เพดานหน่วยความจำของแต่ละ backend, id ของโมเดลที่สอง backend อ้างสิทธิ์ทั้งคู่ และสวิตช์พักโมเดลบนเครื่องนี้
- **โมเดล** — ทุกโมเดลพร้อมสถานะ, backend, ความยาว context, quantisation และขนาด; มีตัวกรอง และแผงข้อมูลของโมเดลหนึ่งตัวพร้อมการตั้งค่าและเพดานแบบ live และปุ่ม unload
- **Backends** — การ์ดหนึ่งใบต่อหนึ่งรายการใน `hub.json`: ออนไลน์หรือออฟไลน์และเพราะอะไร, local หรือ remote, หน่วยความจำที่มันถืออยู่เทียบกับ `budget_mb` ฟอร์มแก้ไขครอบคลุมทุกฟิลด์ของ backend ทุก kind รวมถึงโมเดล llama.cpp ที่ซ้อนอยู่, env, filters และ metadata
- **ส่งออกและ API Keys** — ตัวฟังของ hub, บังคับใช้คีย์หรือไม่, คีย์ของ client และ candidate ของแต่ละเส้นทางตามลำดับ พร้อมคำเตือนบนตัวที่อยู่นอกเครื่องนี้ คีย์ที่สร้างใหม่แสดงครั้งเดียวและเก็บไว้เฉพาะ hash
- **เชื่อมต่อ & API** — รูปแบบ API ที่ hub ตอบ และตัวอย่างพร้อมใช้สำหรับ client ยอดนิยม
- **สถิติ & Token** — request, token และค่าใช้จ่ายตามเวลา แยกตามโมเดลและตามคีย์
- **คลังความรู้** — มุมมอง admin ของ vector store ในเครื่อง: เพิ่มไฟล์ข้อความหรือข้อความที่วาง ดูรายการไฟล์และจำนวน chunk ค้นหา ถามโมเดลแชทพร้อมอ้างอิง และลบ store ได้
- **ทดลอง** — เลือกโมเดลแชท ส่งคำถาม แล้วอ่านคำตอบพร้อม backend ที่ผลิตคำตอบและเวลาที่ใช้ รายการจะตัดโมเดลที่ตอบแชทไม่ได้ออก การกดส่งครั้งแรกจึงไม่ล้มเหลวเพราะโมเดลนั้น
- **ตั้งค่า** — ฟอร์มเฉพาะ admin สำหรับส่วนที่เหลือทั้งหมดของ `hub.json` พร้อมการส่งออกและนำเข้าไฟล์ คีย์ที่ไม่มี `admin` จะเห็นสรุปแบบอ่านอย่างเดียว
- **คอนโซล** — ลิ้นชักในทุกหน้าที่แสดง request ล่าสุดและ log ของ hub เอง

ปุ่ม **มืด** / **สว่าง** บนส่วนหัวสลับชุดสีและจำตัวเลือกไว้ในเบราว์เซอร์นี้; ถ้ายังไม่ได้เลือก หน้าจะเริ่มในธีมมืดแทนที่จะตามการตั้งค่าของระบบ

เมนูภาษาจะแสดงทุกภาษาที่อยู่ใน `internal/server/ui/i18n.js` — ตอนนี้มีไทยกับอังกฤษ — และการเข้าชมครั้งแรกจะตามภาษาของเบราว์เซอร์ การเพิ่มภาษาใหม่คือออบเจกต์หนึ่งในไฟล์นั้นที่มี `_name` ของตัวเอง; คีย์ที่ขาดหายไปจากมันจะ fallback ไปเป็นอังกฤษแทนที่จะแสดงช่องว่าง

ถ้า hub มีคีย์ หน้าจะขอคีย์ในส่วนหัว คีย์ถูกเก็บไว้ใน `sessionStorage` ของแท็บนั้นเท่านั้น — ปิดแท็บแล้วลืม และปุ่ม *forget* จะล้างก่อนนั้น ตัวหน้าเองเป็นสาธารณะและไม่มีข้อมูลติดมา: ทุกค่ามาจากการเรียกที่ได้รับอนุญาต, CSP ไม่อนุญาตต้นทางอื่น และทุก id ของโมเดลถูกเขียนเป็นข้อความไม่ใช่ markup

หน้าเหล่านี้แก้ไขได้สำหรับ admin และทุกการบันทึกผ่านการตรวจสอบ, build และการเขียน `hub.json` แบบ atomic ชุดเดียวกัน; การเปลี่ยนแปลงที่ใช้ไม่ได้จะทิ้งให้ hub ให้บริการแบบเดิม backend, เส้นทาง, selector, การตั้งค่าโมเดล และคีย์ที่สร้างจากหน้าเว็บใช้ได้ตั้งแต่ request ถัดไป ส่วนตัวฟัง (`bind`, `tls_cert`, `tls_key`) และคีย์ที่อ่านจาก environment (`token_env`) ต้องรอรีสตาร์ต และหน้าจะบอกไว้ การบันทึก backend หยุดเฉพาะโมเดล llama.cpp ที่ command line เปลี่ยน; ตัวอื่นยังตอบต่อ คีย์ต้องมี `admin` ใน `scope` จึงจะเขียนได้; hub ที่ไม่มีคีย์ให้เครื่องนี้เขียนได้และไม่มีใครอื่น เส้นทางเบื้องหลังหน้าเหล่านี้อยู่ใน [`docs/agents.th.md`](docs/agents.th.md)

## แบบจำลองความปลอดภัย

`SECURITY.md` มีแบบจำลองทั้งหมด: อะไรถูกป้องกันบ้าง แยกเป็นชั้น ๆ และอะไรที่ตั้งใจไม่ครอบคลุม โดยสรุป:

- `bind` ที่เครื่องอื่นเข้าถึงได้ต้องเป็น HTTPS คีย์ที่ส่งผ่าน TCP ธรรมดาจะถูกปฏิเสธตอนโหลด เว้นแต่ `allow_plaintext` จะระบุไว้เป็นอย่างอื่น เพราะคีย์บนเครือข่ายคือคีย์ที่ใครก็ตามบนเครือข่ายนั้นอ่านได้
- คีย์ผิดสิบครั้งจากที่อยู่เดียวภายในหนึ่งนาทีจะบล็อกที่อยู่นั้นด้วย `429` และ `Retry-After` คีย์ที่ถูกหนึ่งครั้งจะล้างจำนวนนับทิ้ง
- แชทและการอ่านมีเพดานแยกกันต่อคีย์ และ `daily_requests` จำกัดสิ่งที่คีย์ส่งไปยัง backend ที่อยู่นอกเครื่องนี้ได้
- ทุก request แชทบันทึกหนึ่งบรรทัด: **ชื่อ**ของคีย์, เส้นทาง, backend, สถานะ, ระยะเวลา, ไบต์ ไม่เคยบันทึกตัวคีย์ และไม่เคยบันทึก prompt
- คำตอบของ node คือข้อมูลจากภายนอก: id ถูกตรวจ, ขนาดและ context ถูกจำกัดค่า, รายการมีเพดาน และหน้าจะติดป้ายข้อเท็จจริงเหล่านั้นว่า `remote`
- hub ให้บริการเฉพาะสิ่งที่เครื่องนี้ให้บริการได้อยู่แล้ว; คีย์คือประตูเดียว bind ที่เครื่องอื่นเข้าถึงได้โดยไม่มีคีย์จะถูกปฏิเสธตอนเริ่ม: `bind "0.0.0.0:11435" is not loopback and MODELMUX_TOKEN is empty`
- hub ที่ไม่ใช้คีย์ตอบเฉพาะเครื่องนี้ และปฏิเสธ request ที่เว็บอื่นส่งผ่านเบราว์เซอร์บนเครื่องนี้
- คีย์ของผู้ให้บริการอ่านจาก environment ของเครื่องนี้ (`key_env`) และไม่เคยถูกส่งให้ client header `Authorization` ของ client หยุดที่ hub; backend ไม่เห็น credential ของ client request ไปยังผู้ให้บริการถูกเซ็นโดย hub ดังนั้นการเพิ่มหรือลบคีย์คลาวด์ทำได้ที่เดียว
- id ของโมเดลจาก request ถูกตรวจกับรูปแบบที่กำหนดไว้ก่อนจะถูกใช้เป็นคีย์สำหรับค้นหาหรือเขียนลงบรรทัด log และมันไม่เคยไปถึง command line: อาร์กิวเมนต์ของ llama-server มาจาก `hub.json` เท่านั้น
- `/hub/v1/state` ไม่มี token, ไม่มีพาธไฟล์ และไม่มี secret
- บอดี้ของ request ถูกจำกัดที่ 64 MiB ก่อนจะถูก parse
- เส้นทางที่อาจ fallback ไปยังสิ่งที่เครื่องอื่นให้บริการจะถูกระบุในคำเตือนตอนเริ่ม

## สำหรับ AI agent

`AGENTS.md` คือคู่มือของ repo และ [`docs/agents.th.md`](docs/agents.th.md) คือ playbook การตั้งค่าที่เขียนไว้สำหรับ agent: เส้นทางหลักจากโฟลเดอร์ว่างจนถึง hub ที่พร้อมให้บริการ, หนึ่งรายการต่อ backend kind, ทุกฟิลด์ของ `hub.json` พร้อมค่าเริ่มต้นและกฎ, ประโยค error แบบตรงตัวพร้อมวิธีแก้ และรายการ "สิ่งที่จะไม่ทำ" เอกสารอ้างอิงคำสั่งอยู่ที่ [`docs/cli.th.md`](docs/cli.th.md)

## การใช้งานจาก Aetox

เพิ่มผู้ให้บริการแบบ `openai-compatible` ด้วย base URL `http://<machine>:11435/v1` และใช้คีย์ตัวใดตัวหนึ่งเป็น token Aetox ไม่ต้องเปลี่ยนเอนจิน: hub ตอบสองเส้นทางที่มันเรียกอยู่แล้ว

## ข้อจำกัด อย่างตรงไปตรงมา

- `tok_per_sec` **ไม่**มีการรายงาน ช่วงเวลาที่เลเยอร์นี้จับเวลาได้มีเพียง request ทั้งหมด รวมการโหลดด้วย; อัตราที่ผสมการโหลดกับ decode จะผิด และตัวเลขที่ผิดก็แย่กว่าตัวเลขที่หายไป
- tool calling, image parts และ audio parts ถูก**ปฏิเสธด้วย 400** โดยอะแดปเตอร์ Anthropic และ Google การแปลอย่างไม่ดีจะตอบเป็นอีกคำถามหนึ่ง; error ไม่ทำเช่นนั้น
- `ram_mb` ถูกประกาศไว้ ไม่ได้ถูกตรวจวัด llama.cpp offload โมเดลบางส่วน ดังนั้นตัวเลขจริงจึงไม่ใช่ทั้งขนาดไฟล์และหน่วยความจำว่างของไดรเวอร์ โมเดลที่ไม่มี `ram_mb` จะไม่นับรวมกับ `budget_mb` และคำเตือนตอนเริ่มจะระบุชื่อ backend เมื่อมีหลายโมเดลที่ไม่มีงบ
- งบครอบคลุมโมเดล llama.cpp บนเครื่องที่รันมัน Ollama จัดการหน่วยความจำของตัวเอง
- มีเส้นทาง OpenAI เพียงห้าเส้นทาง: `/v1/models`, `/v1/chat/completions`, `/v1/embeddings`, `/v1/rerank` และ `/v1/responses` (ส่งต่อไปโดยไม่แปล) นอกเหนือจาก `/v1/messages` และเส้นทาง RAG ในเครื่องด้านบน ไม่มี `/v1/completions`; โมเดล embedding เช่น `bge-m3` ถูกเรียกผ่าน `/v1/embeddings` เมื่อ backend ของมันให้บริการ embeddings (Ollama ทำได้) และ backend ที่ทำไม่ได้จะได้ `501` ไม่ใช่การแปล
- รูปแบบ Ollama ครอบคลุมเฉพาะการอ่านและแชท `/api/embed`, `/api/pull`, `/api/delete`, `/api/create` และส่วน tool หรือรูปภาพยังไม่ได้ทำ ดังนั้น client ที่ต้องการสิ่งเหล่านั้นยังต้องคุยกับ Ollama เอง
- TLS คือใบรับรองที่คุณจัดหาเอง: ไม่มี ACME, ไม่มีการหมุนเวียน ไฟล์ที่หมดอายุคือ hub ที่หยุดตอบ
- เว็บ UI โพลล์ `/hub/v1/state` ทุกสามวินาทีขณะแท็บมองเห็นอยู่ ถี่ขึ้นเฉพาะตอนมีโมเดลกำลังโหลด และไม่วาดใหม่เมื่อไม่มีอะไรเปลี่ยน แท็บที่เปิดค้างจึงกินทรัพยากรน้อย
- ไม่มีการ discovery อัตโนมัติ: backend ถูกระบุไว้ใน `hub.json`
- คำสั่ง `keys` และ `routes` เขียนเฉพาะ `hub.json` hub ที่กำลังทำงานจึงต้องรีสตาร์ตก่อนจะเห็น; การเปลี่ยนแบบเดียวกันจากหน้าเว็บไม่ต้อง ยกเว้นคีย์ที่อ่านจาก environment
- ไม่มีอะไรเริ่ม hub ตอนเปิดเครื่อง และมันไม่อัปเดตตัวเอง: ไม่มี service, ไม่มี auto-update และไฟล์ดาวน์โหลดยังไม่ได้เซ็น
- GitHub Actions รัน `go vet` และ test บน Linux, macOS และ Windows และบิลด์ไบนารีแบบ static สำหรับห้าเป้าหมาย; แท็ก `v*` จะเผยแพร่ไบนารีเหล่านั้นและตัวติดตั้งพร้อม `SHA256SUMS.txt` สัญญาอนุญาตคือ MIT (`LICENSE`)

## ภายหลัง

- วัด `tok_per_sec` จากเวลาของ backend เอง
- ส่งผ่าน `/v1/completions`
- แปล tool-call สำหรับอะแดปเตอร์ เมื่อ client ต้องการ
- autocert สำหรับ hub ที่มีโดเมนจริง
