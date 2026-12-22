// Every visible string on the site. Thai lives in th.ts and is typed against
// this object, so a key added here without a Thai line fails the type check.
export const en = {
  a11y: {
    skipToContent: "Skip to content",
  },
  nav: {
    primaryAria: "Primary",
    brandAria: "modelmux home",
    features: "Features",
    install: "Install",
    quickstart: "Quickstart",
    docs: "Docs",
    controlsAria: "Project links and display",
    github: "GitHub",
    langAria: "Language",
    langSwitchTitle: "Read this page in Thai",
    externalSr: "(opens in a new tab)",
  },
  theme: {
    toLight: "Switch to light theme",
    toDark: "Switch to dark theme",
  },
  footer: {
    license: "MIT",
    github: "GitHub",
    security: "SECURITY.md",
    versionPrefix: "v",
  },
  docsUi: {
    sidebarAria: "Documentation pages",
    groupStart: "Start here",
    groupOperate: "Operate and secure",
    onThisPage: "On this page",
    tocLabel: "Table of contents",
    prev: "Previous",
    next: "Next",
    copy: "Copy",
    copied: "Copied",
    copyPage: "Copy page",
    notFound: "Not found",
    notFoundTitle: "Page not found",
    notFoundText: "That page is not in this documentation. Pick a page from the list or go back to the overview.",
    pages: {
      overview: {
        label: "Overview",
        description: "Start here: what the hub is, how the parts fit, and where the rest of the documentation goes.",
      },
      install: {
        label: "Install",
        description: "Download, install, check, update and remove modelmux on Windows, Linux and macOS.",
      },
      cli: {
        label: "Command line",
        description: "Every command, the exit codes a caller branches on, and the -json envelope.",
      },
      agents: {
        label: "For AI agents",
        description: "The hub.json playbook for an agent: field rules, exact errors, and the order to do things in.",
      },
      security: {
        label: "Security",
        description: "The threat model: what leaves this machine, how keys and tokens are kept, and what the hub refuses.",
      },
    },
  },
  meta: {
    home: {
      title: "modelmux — One OpenAI-shaped endpoint in front of every model server you have",
      description: "Point any OpenAI client at http://<machine>:11435/v1 and it sees every model you can serve, under one address and one key per client. Ollama, llama.cpp, other modelmux nodes, and Anthropic or Google as a declared backup.",
    },
    ogAlt: "modelmux — one OpenAI-shaped endpoint in front of every model server",
    docs: {
      overview: {
        title: "Overview — modelmux docs",
        description: "Start here: what the hub is, how the parts fit, and where the rest of the documentation goes.",
      },
      install: {
        title: "Install — modelmux docs",
        description: "Download, install, check, update and remove modelmux on Windows, Linux and macOS.",
      },
      cli: {
        title: "Command line — modelmux docs",
        description: "Every command, the exit codes a caller branches on, and the -json envelope.",
      },
      agents: {
        title: "For AI agents — modelmux docs",
        description: "The hub.json playbook for an agent: field rules, exact errors, and the order to do things in.",
      },
      security: {
        title: "Security — modelmux docs",
        description: "The threat model: what leaves this machine, how keys and tokens are kept, and what the hub refuses.",
      },
    },
  },
  landing: {
    hero: {
      eyebrow: "One endpoint · every backend",
      h1: "One OpenAI-shaped endpoint in front of every model server you have.",
      sub: "Point any OpenAI client at http://<machine>:11435/v1 and it sees every model you can serve, under one address and one key per client.",
      ctaDownload: "Download",
      ctaStart: "Read the docs",
      ctaGithub: "GitHub",
      commandLabel: "Quick setup",
      command: "modelmux init -config hub.json",
    },
    features: {
      eyebrow: "What it does",
      title: "Every model server behind one address",
      lead: "All of it is answered by the same Go binary, from one hub.json.",
      items: [
        {
          tag: "OpenAI",
          title: "One endpoint",
          text: "/v1/models, /v1/chat/completions, /v1/embeddings, /v1/rerank and /v1/responses answer on one address, and so does Anthropic's /v1/messages. A chat answer carries X-Modelmux-Backend, the backend that answered.",
        },
        {
          tag: "Ollama",
          title: "Ollama-shaped API",
          text: "/api/version, /api/tags, /api/ps, /api/show, /api/chat and /api/generate answer from the same hub, so OLLAMA_HOST=http://<machine>:11435 ollama list and ollama run work against it. A request carrying tools or images is refused with 400.",
        },
        {
          tag: "llama.cpp",
          title: "llama.cpp on demand",
          text: "A llama.cpp model starts when its first request arrives. When a new model would exceed budget_mb, the least recently used idle model stops first. A model that must load makes a request wait instead of answering 503, and the stream says X-Modelmux-Loading: 1 and : loading <model> until the first token. A process that crashes is started again by the next request, and a busy port is replaced by a free one.",
        },
        {
          tag: "Keys",
          title: "Keys per client",
          text: "One bearer per client. keys[].scope limits it to local, remote, admin, a backend name or model:<glob>; rpm, daily_requests, daily_tokens and monthly_usd cap what it may use. The model listing hides what the key would be refused.",
        },
        {
          tag: "Routes",
          title: "Routes and cloud backup",
          text: "routes[].chain names candidate models and routes[].on decides whether a request may leave this machine (start_failed, http_error, empty_response). Failover happens only before the first byte. An empty on list means the request never leaves this machine; Anthropic and Google are declared backups whose keys stay in the environment.",
        },
        {
          tag: "Operator",
          title: "One status everywhere",
          text: "The web UI, /hub/v1/state and modelmux status agree on what every model is doing (waiting, loading, stopping, failed) and why a backend is offline. The web UI ships inside the program, in English and Thai, with analytics, keys, local knowledge and a page to try a model.",
        },
      ],
    },
    topology: {
      eyebrow: "Topology",
      title: "What sits around the hub",
      lead: "Clients talk to one address; the hub routes to Ollama, llama.cpp processes it starts, other modelmux nodes, or a declared cloud backup.",
      clientsLabel: "Clients",
      clientAetox: "Aetox",
      clientAetoxSub: "OpenAI-compatible provider",
      clientOpenai: "OpenAI client",
      clientOpenaiSub: "base URL /v1",
      clientOllama: "ollama CLI",
      clientOllamaSub: "OLLAMA_HOST",
      hubLabel: "hub",
      hubTitle: "modelmux",
      hubAddr: ":11435",
      hubRoutes: "/v1/* · /api/* · keys",
      backendsLabel: "Backends",
      backendOllama: "Ollama",
      backendOllamaSub: ":11434",
      backendLlama: "llama.cpp",
      backendLlamaSub: "llama-server, spawned",
      backendNode: "node",
      backendNodeSub: "another modelmux",
      backendCompat: "OpenAI-compatible",
      backendCompatSub: "vLLM · SGLang · LM Studio",
      cloudName: "Anthropic · Google",
      cloudNote: "cloud backup — route on[] only",
      svgTitle: "modelmux topology",
      svgDesc: "Clients on the left reach the modelmux hub on port 11435. The hub routes to Ollama on 11434, llama-server processes it spawns, another modelmux node and OpenAI-compatible servers such as LM Studio or vLLM on the right. A dashed line leads to Anthropic and Google as a cloud backup, used only when a route's on list allows it.",
    },
    install: {
      eyebrow: "Install",
      title: "Download and run it",
      lead: "One program with nothing else to install. It needs a model server beside it: Ollama, or llama-server with a GGUF file.",
      systems: [
        {
          name: "Windows",
          note: "Windows 10/11, amd64. Installs for your user, without administrator rights, and puts modelmux on your PATH.",
          button: "Download modelmux-setup.exe",
          also: "Program only (.exe)",
          codeLabel: "new terminal",
        },
        {
          name: "Linux",
          note: "The .deb is for Debian and Ubuntu on amd64. Any other distribution runs the portable folder.",
          button: "Download the .deb",
          also: "Portable .tar.gz",
          codeLabel: "terminal",
        },
        {
          name: "macOS",
          note: "One file for Apple silicon and one for Intel. The command downloads the Apple silicon one.",
          button: "Download for Apple silicon",
          also: "Intel Mac",
          codeLabel: "terminal",
        },
      ],
      arm: "Linux arm64",
      unsigned: "The files are not signed yet, so Windows SmartScreen and macOS Gatekeeper ask before the first run. Compare the file with SHA256SUMS.txt first.",
      checksums: "SHA256SUMS.txt",
      allFiles: "All files and release notes",
      guide: "Full install guide",
    },
    quickstart: {
      eyebrow: "Quickstart",
      title: "From nothing to a serving hub",
      lead: "Three steps once modelmux is installed and Ollama is running.",
      steps: [
        {
          title: "Write hub.json and start the hub",
          text: "modelmux init writes a one-backend hub.json: Ollama on this machine, reachable from this machine only. The second command starts the hub, and http://127.0.0.1:11435/ opens its web UI.",
          codeLabel: "terminal",
          code: "modelmux init -config hub.json\nmodelmux -config hub.json",
        },
        {
          title: "Ask it for models and chat",
          text: "List what the hub serves, then send a streaming chat request; any id that /v1/models returns works. The Try page of the web UI does the same without a terminal.",
          codeLabel: "Linux · macOS",
          code: "curl http://127.0.0.1:11435/v1/models\n\ncurl -N -X POST http://127.0.0.1:11435/v1/chat/completions \\\n  -H \"Content-Type: application/json\" \\\n  -d '{\"model\":\"qwen3:4b\",\"stream\":true,\"messages\":[{\"role\":\"user\",\"content\":\"say ok\"}]}'",
        },
        {
          title: "Point your app at it",
          text: "Give any OpenAI client this address. A new hub asks for no key, so the key can be any text until you add one.",
          codeLabel: "environment",
          code: "OPENAI_BASE_URL=http://127.0.0.1:11435/v1\nOPENAI_API_KEY=local",
        },
      ],
    },
    limits: {
      eyebrow: "Limits, honestly",
      title: "What it does not do",
      lede: "The project states what is missing instead of filling the gap with a guess.",
      items: [
        {
          title: "tok_per_sec is not reported",
          text: "The only span this layer can time is the whole request, load included; a rate that mixes load with decode would be wrong, and a wrong number is worse than a missing one.",
        },
        {
          title: "Adapters refuse tools, images and audio",
          text: "The Anthropic and Google adapters answer 400 for tool calling, image parts and audio parts instead of translating them badly. The Ollama translation also refuses tools and images with 400.",
        },
        {
          title: "ram_mb is declared, not detected",
          text: "llama.cpp offloads part of a model, so the real figure is neither the file size nor the driver's free memory. A model with no ram_mb does not count against budget_mb; the budget covers llama.cpp models on the machine that runs them.",
        },
        {
          title: "Not here",
          text: "No model download (ollama pull, -hf and lms get already do), no inference and no auto-discovery: backends are listed in hub.json. Nothing starts the hub at boot, it does not update itself, and its local RAG reads text only, not PDF or images.",
        },
      ],
    },
    docsCards: {
      eyebrow: "Documentation",
      title: "Read before you wire it in",
      lead: "Five pages cover the hub, installing it, its command line, the agent playbook and the security model.",
      items: {
        overview: {
          title: "Overview",
          description: "Start here: what the hub is, how the parts fit, and where the rest of the documentation goes.",
        },
        install: {
          title: "Install",
          description: "Download, install, check, update and remove modelmux on Windows, Linux and macOS.",
        },
        cli: {
          title: "Command line",
          description: "Every command, the exit codes a caller branches on, and the -json envelope.",
        },
        agents: {
          title: "For AI agents",
          description: "The hub.json playbook for an agent: field rules, exact errors, and the order to do things in.",
        },
        security: {
          title: "Security",
          description: "The threat model: what leaves this machine, how keys and tokens are kept, and what the hub refuses.",
        },
      },
    },
    footer: {
      title: "One binary, one hub.json",
      text: "MIT-licensed. The hub ships as one Go binary and serves its own web UI from it — no build step and no CDN.",
    },
  },
};
