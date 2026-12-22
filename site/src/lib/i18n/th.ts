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
    install: "ติดตั้ง",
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
      install: {
        label: "การติดตั้ง",
        description: "ดาวน์โหลด ติดตั้ง ตรวจไฟล์ อัปเดต และถอน modelmux บน Windows, Linux และ macOS",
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
      install: {
        title: "การติดตั้ง — เอกสาร modelmux",
        description: "ดาวน์โหลด ติดตั้ง ตรวจไฟล์ อัปเดต และถอน modelmux บน Windows, Linux และ macOS",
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
      ctaDownload: "ดาวน์โหลด",
      ctaStart: "อ่านเอกสาร",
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
          text: "/v1/models, /v1/chat/completions, /v1/embeddings, /v1/rerank และ /v1/responses ตอบจากที่อยู่เดียว รวมถึง /v1/messages แบบ Anthropic คำตอบของ chat แนบ X-Modelmux-Backend บอกว่า backend ไหนตอบ",
        },
        {
          tag: "Ollama",
          title: "API แบบ Ollama",
          text: "/api/version, /api/tags, /api/ps, /api/show, /api/chat และ /api/generate ตอบจาก hub เดียวกัน จึงใช้ OLLAMA_HOST=http://<machine>:11435 กับ ollama list และ ollama run ได้ คำขอที่มี tools หรือรูปภาพถูกปฏิเสธด้วย 400",
        },
        {
          tag: "llama.cpp",
          title: "llama.cpp เมื่อต้องใช้",
          text: "โมเดล llama.cpp เริ่มเมื่อมีคำขอแรกเข้ามา เมื่อโมเดลใหม่จะเกิน budget_mb โมเดลที่ไม่ได้ใช้มานานที่สุดจะถูกหยุดก่อน โมเดลที่ต้องโหลดจะให้คำขอรอแทนการตอบ 503 และในสตรีมมี X-Modelmux-Loading: 1 กับ : loading <model> จนถึงโทเคนแรก โปรเซสที่ล้มจะถูกเริ่มใหม่โดยคำขอถัดไป และพอร์ตที่ถูกใช้อยู่จะถูกแทนด้วยพอร์ตที่ว่าง",
        },
        {
          tag: "คีย์",
          title: "คีย์ต่อ client",
          text: "หนึ่ง bearer ต่อ client keys[].scope จำกัดให้เข้าถึง local, remote, admin, ชื่อ backend หรือ model:<glob>; rpm, daily_requests, daily_tokens และ monthly_usd จำกัดการใช้งาน และรายการโมเดลจะซ่อนสิ่งที่คีย์นั้นเรียกแล้วถูกปฏิเสธ",
        },
        {
          tag: "เส้นทาง",
          title: "เส้นทางและคลาวด์สำรอง",
          text: "routes[].chain ระบุโมเดลผู้สมัคร และ routes[].on ตัดสินว่าคำขอออกจากเครื่องนี้ได้ไหม (start_failed, http_error, empty_response) การสลับสำรองเกิดก่อนไบต์แรกเท่านั้น on ว่างหมายถึงคำขอไม่ออกจากเครื่องนี้เลย Anthropic และ Google เป็นคลาวด์สำรองที่ประกาศไว้ โดยคีย์อยู่ใน environment ของเครื่อง",
        },
        {
          tag: "ผู้ดูแล",
          title: "สถานะเดียวกันทุกที่",
          text: "Web UI, /hub/v1/state และ modelmux status บอกตรงกันว่าโมเดลแต่ละตัวกำลังทำอะไร (waiting, loading, stopping, failed) และทำไม backend ถึงออฟไลน์ Web UI มาในโปรแกรมเลย มีภาษาอังกฤษและไทย พร้อมสถิติ คีย์ คลังความรู้ในเครื่อง และหน้าทดลองโมเดล",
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
      backendCompatSub: "vLLM · SGLang · LM Studio",
      cloudName: "Anthropic · Google",
      cloudNote: "คลาวด์สำรอง — ส่งเมื่อ route on[] เท่านั้น",
      svgTitle: "โครงสร้างของ modelmux",
      svgDesc: "client ทางซ้ายติดต่อฮับ modelmux ที่พอร์ต 11435 ฮับกระจายต่อไปยัง Ollama ที่ 11434, โปรเซส llama-server ที่มันเริ่มเอง, โหนด modelmux อีกตัว และเซิร์ฟเวอร์แบบ OpenAI อย่าง LM Studio หรือ vLLM ทางขวา เส้นประไปยัง Anthropic และ Google เป็นคลาวด์สำรองที่ใช้เมื่อรายการ on ของเส้นทางอนุญาตเท่านั้น",
    },
    install: {
      eyebrow: "ติดตั้ง",
      title: "ดาวน์โหลดแล้วรันได้เลย",
      lead: "โปรแกรมเดียว ไม่ต้องติดตั้งอะไรเพิ่ม แต่ต้องมีเซิร์ฟเวอร์โมเดลอยู่ข้างกัน: Ollama หรือ llama-server กับไฟล์ GGUF",
      systems: [
        {
          name: "Windows",
          note: "Windows 10/11 แบบ amd64 ติดตั้งให้ผู้ใช้ของคุณ ไม่ต้องใช้สิทธิ์ผู้ดูแล และเพิ่ม modelmux ลง PATH ให้",
          button: "ดาวน์โหลด modelmux-setup.exe",
          also: "เฉพาะตัวโปรแกรม (.exe)",
          codeLabel: "เทอร์มินัลใหม่",
        },
        {
          name: "Linux",
          note: ".deb สำหรับ Debian และ Ubuntu แบบ amd64 ส่วน distribution อื่นใช้โฟลเดอร์แบบพกพา",
          button: "ดาวน์โหลด .deb",
          also: "แบบพกพา .tar.gz",
          codeLabel: "เทอร์มินัล",
        },
        {
          name: "macOS",
          note: "มีไฟล์สำหรับ Apple silicon และสำหรับ Intel คำสั่งนี้ดาวน์โหลดตัว Apple silicon",
          button: "ดาวน์โหลดสำหรับ Apple silicon",
          also: "Mac แบบ Intel",
          codeLabel: "เทอร์มินัล",
        },
      ],
      arm: "Linux arm64",
      unsigned: "ไฟล์ยังไม่ได้เซ็นลายเซ็นดิจิทัล Windows SmartScreen และ macOS Gatekeeper จึงถามก่อนรันครั้งแรก ให้เทียบไฟล์กับ SHA256SUMS.txt ก่อน",
      checksums: "SHA256SUMS.txt",
      allFiles: "ไฟล์ทั้งหมดและบันทึกการเปลี่ยนแปลง",
      guide: "คู่มือติดตั้งฉบับเต็ม",
    },
    quickstart: {
      eyebrow: "เริ่มต้นเร็ว",
      title: "จากศูนย์ถึงฮับที่พร้อมให้บริการ",
      lead: "สามขั้นตอนเมื่อติดตั้ง modelmux แล้วและ Ollama ทำงานอยู่",
      steps: [
        {
          title: "เขียน hub.json แล้วเริ่มฮับ",
          text: "modelmux init เขียน hub.json แบบ backend เดียว: Ollama บนเครื่องนี้ และเข้าถึงได้จากเครื่องนี้เท่านั้น คำสั่งที่สองเริ่มฮับ แล้วเปิด Web UI ได้ที่ http://127.0.0.1:11435/",
          codeLabel: "เทอร์มินัล",
          code: "modelmux init -config hub.json\nmodelmux -config hub.json",
        },
        {
          title: "ถามรายการโมเดลและคุยกับมัน",
          text: "ดูว่าฮับให้บริการอะไรอยู่ แล้วส่งคำขอ chat แบบสตรีม ใช้ id ใดก็ได้ที่ /v1/models ตอบกลับมา หน้าทดลองของ Web UI ทำแบบเดียวกันได้โดยไม่ต้องใช้เทอร์มินัล",
          codeLabel: "Linux · macOS",
          code: "curl http://127.0.0.1:11435/v1/models\n\ncurl -N -X POST http://127.0.0.1:11435/v1/chat/completions \\\n  -H \"Content-Type: application/json\" \\\n  -d '{\"model\":\"qwen3:4b\",\"stream\":true,\"messages\":[{\"role\":\"user\",\"content\":\"say ok\"}]}'",
        },
        {
          title: "ชี้แอปของคุณมาที่ฮับ",
          text: "ให้ที่อยู่นี้กับ client แบบ OpenAI ตัวไหนก็ได้ ฮับใหม่ยังไม่ถามหาคีย์ ใส่คีย์เป็นข้อความอะไรก็ได้จนกว่าคุณจะเพิ่มคีย์จริง",
          codeLabel: "environment",
          code: "OPENAI_BASE_URL=http://127.0.0.1:11435/v1\nOPENAI_API_KEY=local",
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
          text: "ไม่ดาวน์โหลดโมเดล (ollama pull, -hf และ lms get ทำอยู่แล้ว) ไม่ได้ทำ inference เอง และไม่ค้นหา backend เอง: backend ทั้งหมดระบุใน hub.json ไม่มีอะไรเริ่มฮับตอนเปิดเครื่อง ไม่อัปเดตตัวเอง และ RAG ในเครื่องอ่านได้เฉพาะข้อความ ไม่รวม PDF หรือรูปภาพ",
        },
      ],
    },
    docsCards: {
      eyebrow: "เอกสาร",
      title: "อ่านก่อนเอาไปต่อ",
      lead: "ห้าหน้าครอบคลุมตัวฮับ การติดตั้ง บรรทัดคำสั่ง คู่มือสำหรับเอเจนต์ และแบบจำลองความปลอดภัย",
      items: {
        overview: {
          title: "ภาพรวม",
          description: "เริ่มที่นี่: ฮับคืออะไร ส่วนต่าง ๆ ประกอบกันอย่างไร และเอกสารที่เหลือไปทางไหน",
        },
        install: {
          title: "การติดตั้ง",
          description: "ดาวน์โหลด ติดตั้ง ตรวจไฟล์ อัปเดต และถอน modelmux บน Windows, Linux และ macOS",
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
