import type { Dict } from "./index.ts";

// Typed against the English object: a missing or misspelled key is a compile
// error, and every string is reviewed Thai (hub vocabulary: route = เส้นทาง,
// key = คีย์, model = โมเดล, backend = backend, hub = hub, theme = ธีม,
// overview = ภาพรวม).
export const th: Dict = {
  a11y: {
    skipToContent: "ข้ามไปที่เนื้อหา",
  },
  nav: {
    primaryAria: "เมนูหลัก",
    brandAria: "หน้าแรก modelmux",
    features: "ฟีเจอร์",
    quickstart: "เริ่มต้นเร็ว",
    docs: "เอกสาร",
    controlsAria: "ลิงก์โครงการและการแสดงผล",
    github: "GitHub",
    langAria: "ภาษา",
    langSwitchTitle: "อ่านหน้านี้เป็นภาษาอังกฤษ",
    externalSr: "(เปิดในแท็บใหม่)",
  },
  theme: {
    toLight: "เปลี่ยนเป็นโหมดสว่าง",
    toDark: "เปลี่ยนเป็นโหมดมืด",
  },
  footer: {
    license: "MIT",
    github: "GitHub",
    security: "SECURITY.md",
    versionPrefix: "v",
  },
  docsUi: {
    sidebarAria: "หน้าเอกสาร",
    groupStart: "เริ่มที่นี่",
    groupOperate: "ดูแลและความปลอดภัย",
    onThisPage: "ในหน้านี้",
    tocLabel: "สารบัญ",
    prev: "ก่อนหน้า",
    next: "ถัดไป",
    copy: "คัดลอก",
    copied: "คัดลอกแล้ว",
    copyPage: "คัดลอกหน้านี้",
    notFound: "ไม่พบหน้า",
    notFoundTitle: "ไม่พบหน้านี้",
    notFoundText: "ไม่มีหน้านี้ในเอกสาร เลือกจากรายการด้านข้างหรือกลับไปที่ภาพรวม",
    pages: {
      overview: {
        label: "ภาพรวม",
        description: "เริ่มที่นี่: ฮับคืออะไร ส่วนต่าง ๆ ประกอบกันอย่างไร และเอกสารที่เหลือไปทางไหน",
      },
      cli: {
        label: "บรรทัดคำสั่ง",
        description: "ทุกคำสั่ง รหัสออกที่ผู้เรียกใช้แยกแยะ และรูปแบบ -json",
      },
      agents: {
        label: "สำหรับเอเจนต์ AI",
        description: "คู่มือ hub.json สำหรับเอเจนต์: กฎของแต่ละฟิลด์ ข้อผิดพลาดที่ได้จริง และลำดับการทำงาน",
      },
      security: {
        label: "ความปลอดภัย",
        description: "แบบจำลองภัยคุกคาม: อะไรออกจากเครื่องนี้ คีย์และโทเคนเก็บที่ไหน และฮับปฏิเสธอะไร",
      },
    },
  },
  meta: {
    home: {
      title: "modelmux — ปลายทางเดียวแบบ OpenAI อยู่หน้าโมเดลเซิร์ฟเวอร์ทุกตัวของคุณ",
      description: "ชี้ client แบบ OpenAI ตัวไหนก็ได้มาที่ http://<machine>:11435/v1 แล้วมันเห็นทุกโมเดลที่คุณให้บริการ ใต้ที่อยู่เดียวและคีย์เดียวต่อ client — Ollama, llama.cpp, โหนด modelmux อื่น และ Anthropic หรือ Google เป็นคลาวด์สำรองที่ประกาศไว้",
    },
    ogAlt: "modelmux — ปลายทางเดียวแบบ OpenAI อยู่หน้าโมเดลเซิร์ฟเวอร์ทุกตัว",
    docs: {
      overview: {
        title: "ภาพรวม — เอกสาร modelmux",
        description: "เริ่มที่นี่: ฮับคืออะไร ส่วนต่าง ๆ ประกอบกันอย่างไร และเอกสารที่เหลือไปทางไหน",
      },
      cli: {
        title: "บรรทัดคำสั่ง — เอกสาร modelmux",
        description: "ทุกคำสั่ง รหัสออกที่ผู้เรียกใช้แยกแยะ และรูปแบบ -json",
      },
      agents: {
        title: "สำหรับเอเจนต์ AI — เอกสาร modelmux",
        description: "คู่มือ hub.json สำหรับเอเจนต์: กฎของแต่ละฟิลด์ ข้อผิดพลาดที่ได้จริง และลำดับการทำงาน",
      },
      security: {
        title: "ความปลอดภัย — เอกสาร modelmux",
        description: "แบบจำลองภัยคุกคาม: อะไรออกจากเครื่องนี้ คีย์และโทเคนเก็บที่ไหน และฮับปฏิเสธอะไร",
      },
    },
  },
  landing: {
    hero: {
      eyebrow: "ปลายทางเดียว · ทุก backend",
      h1: "ปลายทางเดียวแบบ OpenAI อยู่หน้าโมเดลเซิร์ฟเวอร์ทุกตัวของคุณ",
      sub: "ชี้ client แบบ OpenAI ตัวไหนก็ได้มาที่ http://<machine>:11435/v1 แล้วมันเห็นทุกโมเดลที่คุณให้บริการ ใต้ที่อยู่เดียวและคีย์เดียวต่อ client",
      ctaStart: "เริ่มต้นใช้งาน",
      ctaGithub: "GitHub",
      commandLabel: "ตั้งค่าด่วน",
      command: "modelmux init -config hub.json",
    },
    features: {
      eyebrow: "สิ่งที่มันทำ",
      title: "โมเดลเซิร์ฟเวอร์ทุกตัวหลังที่อยู่เดียว",
      lead: "ทั้งหมดตอบจากไบนารี Go เดียวกัน จาก hub.json ไฟล์เดียว",
      items: [
        {
          tag: "OpenAI",
          title: "ปลายทางเดียว",
          text: "/v1/models, /v1/chat/completions, /v1/embeddings, /v1/rerank และ /v1/responses ตอบจากที่อยู่เดียว คำตอบของ chat แนบ X-Modelmux-Backend บอกว่า backend ไหนตอบ",
        },
        {
          tag: "Ollama",
          title: "API แบบ Ollama",
          text: "/api/version, /api/tags, /api/ps, /api/show, /api/chat และ /api/generate ตอบจาก hub เดียวกัน จึงใช้ OLLAMA_HOST=http://<machine>:11435 กับ ollama list และ ollama run ได้ คำขอที่มี tools หรือรูปภาพถูกปฏิเสธด้วย 400",
        },
        {
          tag: "llama.cpp",
          title: "llama.cpp เมื่อต้องใช้",
          text: "โมเดล llama.cpp เริ่มเมื่อมีคำขอแรกเข้ามา เมื่อโมเดลใหม่จะเกิน budget_mb โมเดลที่ไม่ได้ใช้มานานที่สุดจะถูกหยุดก่อน โมเดลที่ต้องโหลดจะให้คำขอรอแทนการตอบ 503 และในสตรีมมี X-Modelmux-Loading: 1 กับ : loading <model> จนถึงโทเคนแรก",
        },
        {
          tag: "คีย์",
          title: "คีย์ต่อ client",
          text: "หนึ่ง bearer ต่อ client keys[].scope จำกัดให้เข้าถึง local, remote, admin, ชื่อ backend หรือ model:<glob>; rpm และ daily_requests จำกัดอัตราการเรียก และรายการโมเดลจะซ่อนสิ่งที่คีย์นั้นเรียกแล้วถูกปฏิเสธ",
        },
        {
          tag: "เส้นทาง",
          title: "เส้นทางและคลาวด์สำรอง",
          text: "routes[].chain ระบุโมเดลผู้สมัคร และ routes[].on ตัดสินว่าคำขอออกจากเครื่องนี้ได้ไหม (start_failed, http_error) การสลับสำรองเกิดก่อนไบต์แรกเท่านั้น on ว่างหมายถึงคำขอไม่ออกจากเครื่องนี้เลย Anthropic และ Google เป็นคลาวด์สำรองที่ประกาศไว้ โดยคีย์อยู่ใน environment ของเครื่อง",
        },
        {
          tag: "ผู้ดูแล",
          title: "เส้นทางสำหรับผู้ดูแล",
          text: "/hub/v1/state, /hub/v1/running, /hub/v1/logs, /hub/v1/metrics และ /hub/v1/events รายงานสถานะ หยุดหรือเปิดโมเดล โหลดคืนหน่วยความจำทีละโมเดล และส่งการเปลี่ยนแปลงแบบ push ฮับมี Web UI ห้าหน้าจากไบนารีเดียวกัน และ modelmux schema พิมพ์ JSON Schema ของ hub.json ให้เอดิเตอร์หรือเอเจนต์",
        },
      ],
    },
    topology: {
      eyebrow: "โครงสร้าง",
      title: "อะไรอยู่รอบฮับ",
      lead: "client คุยกับที่อยู่เดียว แล้วฮับกระจายต่อไปยัง Ollama, โปรเซส llama.cpp ที่มันเริ่มเอง, โหนด modelmux อื่น หรือคลาวด์สำรองที่ประกาศไว้",
      clientsLabel: "Client",
      clientAetox: "Aetox",
      clientAetoxSub: "ผู้ให้บริการแบบ OpenAI",
      clientOpenai: "OpenAI client",
      clientOpenaiSub: "base URL /v1",
      clientOllama: "ollama CLI",
      clientOllamaSub: "OLLAMA_HOST",
      hubLabel: "ฮับ",
      hubTitle: "modelmux",
      hubAddr: ":11435",
      hubRoutes: "/v1/* · /api/* · คีย์",
      backendsLabel: "backend",
      backendOllama: "Ollama",
      backendOllamaSub: ":11434",
      backendLlama: "llama.cpp",
      backendLlamaSub: "llama-server · เริ่มให้",
      backendNode: "node",
      backendNodeSub: "modelmux อีกตัว",
      backendCompat: "OpenAI-compatible",
      backendCompatSub: "LM Studio · vLLM",
      cloudName: "Anthropic · Google",
      cloudNote: "คลาวด์สำรอง — ส่งเมื่อ route on[] เท่านั้น",
      svgTitle: "โครงสร้างของ modelmux",
      svgDesc: "client ทางซ้ายติดต่อฮับ modelmux ที่พอร์ต 11435 ฮับกระจายต่อไปยัง Ollama ที่ 11434, โปรเซส llama-server ที่มันเริ่มเอง, โหนด modelmux อีกตัว และเซิร์ฟเวอร์แบบ OpenAI อย่าง LM Studio หรือ vLLM ทางขวา เส้นประไปยัง Anthropic และ Google เป็นคลาวด์สำรองที่ใช้เมื่อรายการ on ของเส้นทางอนุญาตเท่านั้น",
    },
    quickstart: {
      eyebrow: "เริ่มต้นเร็ว",
      title: "จากศูนย์ถึงฮับที่พร้อมให้บริการ",
      lead: "สามขั้นตอนบนเครื่องที่มี Go และ Ollama ติดตั้งอยู่แล้ว",
      steps: [
        {
          title: "build ไบนารี",
          text: "build ฮับจากรีโป บน Windows ให้ตั้งชื่อไฟล์ออกเป็น modelmux.exe",
          codeLabel: "เชลล์",
          code: "go build -o modelmux ./cmd/modelmux",
        },
        {
          title: "เขียน hub.json แล้วเริ่มฮับ",
          text: "modelmux init เขียน hub.json แบบ backend เดียว — Ollama บนเครื่องนี้ ผูกกับ loopback — หรือคัดลอก hub.example.json ก็ได้ แล้วเริ่มฮับด้วยไฟล์นั้น",
          codeLabel: "เชลล์",
          code: "modelmux init -config hub.json\n./modelmux -config hub.json",
        },
        {
          title: "ถามรายการโมเดลและคุยกับมัน",
          text: "ดูว่าฮับให้บริการอะไรอยู่ แล้วส่งคำขอ chat แบบสตรีม โมเดล qwen3:4b คือตัวในตัวอย่าง README; ใช้ id ใดก็ได้ที่ /v1/models ตอบกลับมา",
          codeLabel: "เชลล์",
          code: "curl http://127.0.0.1:11435/v1/models\n\ncurl -N -X POST http://127.0.0.1:11435/v1/chat/completions \\\n  -H \"Content-Type: application/json\" \\\n  -d '{\"model\":\"qwen3:4b\",\"stream\":true,\"messages\":[{\"role\":\"user\",\"content\":\"say ok\"}]}'",
        },
      ],
    },
    limits: {
      eyebrow: "ขีดจำกัดตามจริง",
      title: "สิ่งที่มันไม่ทำ",
      lede: "โปรเจกต์บอกสิ่งที่ยังขาด แทนที่จะเติมช่องว่างด้วยการเดา",
      items: [
        {
          title: "ไม่รายงาน tok_per_sec",
          text: "ช่วงเดียวที่ชั้นนี้จับเวลาได้คือทั้งคำขอรวมเวลาโหลด และอัตราที่ปนเวลาโหลดกับ decode จะเป็นตัวเลขที่ผิด ตัวเลขที่ผิดแย่กว่าตัวเลขที่ไม่มี",
        },
        {
          title: "อะแดปเตอร์ปฏิเสธ tools รูปภาพ และเสียง",
          text: "อะแดปเตอร์ Anthropic และ Google ตอบ 400 กับ tool calling, image parts และ audio parts แทนที่จะแปลอย่างผิด ๆ การแปลแบบ Ollama ก็ปฏิเสธ tools และรูปภาพด้วย 400",
        },
        {
          title: "ram_mb ต้องประกาศเอง ไม่ได้ตรวจวัด",
          text: "llama.cpp offload โมเดลบางส่วน ขนาดไฟล์จึงไม่ใช่คำตอบ และหน่วยความจำว่างของไดรเวอร์ก็ไม่ใช่ โมเดลที่ไม่มี ram_mb จะไม่นับใน budget_mb และงบครอบคลุมเฉพาะโมเดล llama.cpp บนเครื่องที่รันมัน",
        },
        {
          title: "ไม่ได้อยู่ในนี้",
          text: "ไม่ดาวน์โหลดโมเดล (ollama pull, -hf และ lms get ทำอยู่แล้ว) ไม่ได้ทำ inference เอง ไม่มี RAG และไม่ค้นหา backend เอง: backend ทั้งหมดระบุใน hub.json",
        },
      ],
    },
    docsCards: {
      eyebrow: "เอกสาร",
      title: "อ่านก่อนเอาไปต่อ",
      lead: "สี่หน้าครอบคลุมตัวฮับ บรรทัดคำสั่ง คู่มือสำหรับเอเจนต์ และแบบจำลองความปลอดภัย",
      items: {
        overview: {
          title: "ภาพรวม",
          description: "เริ่มที่นี่: ฮับคืออะไร ส่วนต่าง ๆ ประกอบกันอย่างไร และเอกสารที่เหลือไปทางไหน",
        },
        cli: {
          title: "บรรทัดคำสั่ง",
          description: "ทุกคำสั่ง รหัสออกที่ผู้เรียกใช้แยกแยะ และรูปแบบ -json",
        },
        agents: {
          title: "สำหรับเอเจนต์ AI",
          description: "คู่มือ hub.json สำหรับเอเจนต์: กฎของแต่ละฟิลด์ ข้อผิดพลาดที่ได้จริง และลำดับการทำงาน",
        },
        security: {
          title: "ความปลอดภัย",
          description: "แบบจำลองภัยคุกคาม: อะไรออกจากเครื่องนี้ คีย์และโทเคนเก็บที่ไหน และฮับปฏิเสธอะไร",
        },
      },
    },
    footer: {
      title: "ไบนารีเดียว hub.json ไฟล์เดียว",
      text: "สัญญาอนุญาต MIT ฮับมาเป็นไบนารี Go ไฟล์เดียวและเสิร์ฟ Web UI ของตัวเองจากในนั้น — ไม่มีขั้นตอน build และไม่มี CDN",
    },
  },
};
