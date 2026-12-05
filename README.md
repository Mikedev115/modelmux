# modelmux

One OpenAI-shaped endpoint in front of every model server you have: Ollama on
this machine, llama-server processes the hub starts and stops itself, other
modelmux nodes on your network, and API providers as a declared backup.

Point any OpenAI client (Aetox included) at `http://<this-machine>:11435/v1`
and it sees every model you can serve, under one address and one key per client.

Status: 0.3.0. The Ollama path is exercised end to end on Windows against
Ollama 0.33.2. The llama.cpp path is covered by tests with a fake process; it
has not been run against a real `llama-server.exe` on this machine. The
Anthropic and Google adapters are covered by tests against recorded shapes;
neither has been called with a real key from here.

## What it does

- `GET /v1/models` — every model, from every backend, deduplicated and
  prefixed. An id two backends both serve is reported in the log and in
  `/hub/v1/state`, never dropped in silence.
- `POST /v1/chat/completions` — routed to the backend that serves the model,
  or along a route's candidate list, streamed through as the backend sends it.
  The answer carries `X-Modelmux-Backend`, the backend that answered.
- `GET /hub/v1/state` — machine facts, models, each backend's memory budget
  and the routes, for a client that wants to know before asking.
- `GET /` — a small web UI over the same state: Overview, Models, Backends,
  Routes and Try. Served from the binary; no build step and no CDN.
- **Placement** — a llama.cpp model starts when its first request arrives; when
  a new one would exceed `budget_mb`, the least recently used idle model is
  stopped first. Ollama loads and unloads its own models; the hub only routes.
- **Nodes** — another modelmux on the network is one more backend: the same
  OpenAI routes and the same state route, so no second protocol.
- **Keys** — one bearer per client, each limited to the backends it may reach
  and optionally to a number of requests a minute.
- **Cloud as a backup** — Anthropic and Google adapters translate to and from
  the OpenAI shape. Their keys live in this machine's environment only.

Not here: it downloads no model (`ollama pull`, `-hf`, `lms get` already do),
it implements no inference, and it has no auto-discovery.

## Quickstart (Windows, Ollama already installed)

```powershell
git clone https://github.com/Mikedev115/modelmux
cd modelmux
go build -o modelmux.exe ./cmd/modelmux
copy hub.example.json hub.json
.\modelmux.exe -config hub.json
```

Then, in another shell:

```powershell
curl.exe http://127.0.0.1:11435/v1/models

curl.exe -N -X POST http://127.0.0.1:11435/v1/chat/completions `
  -H "Content-Type: application/json" `
  -d '{\"model\":\"qwen3:4b\",\"stream\":true,\"messages\":[{\"role\":\"user\",\"content\":\"say ok\"}]}'
```

Instead of copying the example, `modelmux init` writes the same one-backend
configuration in one step (Ollama on this machine, loopback bind).

## Command line

The binary is also the tool that configures the hub, so a script or an AI agent
can set it up without the web UI. Every command takes `-json` and answers one
object on stdout, with exit codes a caller branches on (0 ok, 1 failed, 2
usage, 3 invalid configuration, 4 auth refused).

| command | what it does |
|:--|:--|
| `modelmux` / `modelmux serve` | start the hub (the default) |
| `modelmux init` | write a starter `hub.json` |
| `modelmux validate` | check the file |
| `modelmux doctor` | build every backend, probe it, list missing GGUFs |
| `modelmux backends list\|add\|rm\|test` | one entry at a time, a running hub applies it live |
| `modelmux keys list\|add\|rm` | the credentials clients present |
| `modelmux routes list\|add\|rm` | which candidates serve a model name |
| `modelmux status` / `modelmux models` | what the running hub serves / what a client sees |

Backends are applied through the hub's own admin routes when one is answering,
so a change lands without a restart and rewrites the same `hub.json`. Keys and
routes are read when the hub starts: their commands write the file and report
`restart_required`. An admin token is found from the environment named in the
configuration; it is never written anywhere. The full reference is
[`docs/cli.md`](docs/cli.md).

## Configuration (`hub.json`)

| key | meaning |
|:--|:--|
| `bind` | listen address, default `127.0.0.1:11435`. A non-loopback bind **requires** `token_env` to be set |
| `tls_cert`, `tls_key` | serve HTTPS; set both or neither. A non-loopback bind without them is refused |
| `allow_plaintext` | accept a non-loopback bind without TLS — only behind a tunnel that already encrypts. Prints a warning |
| `token_env` | environment variable holding the single bearer token, default `MODELMUX_TOKEN` |
| `ollama[]` | `name`, `base_url` (default `http://127.0.0.1:11434`), `prefix`, `remote`. The hub never starts it |
| `llamacpp[]` | `name`, `binary`, `prefix`, `idle_timeout` (default `15m`), `start_timeout` (default `2m`), `budget_mb`, `models[]` |
| `llamacpp[].models[]` | `id`, `path` (GGUF), `port`, `ctx`, `ngl`, `ram_mb`, `args[]`. One process per model |
| `nodes[]` | `name`, `base_url`, `key_env`, `prefix`. Another modelmux; always counts as remote |
| `anthropic[]` | `name`, `key_env`, `base_url`, `prefix`, `version`, `max_tokens`, `models[]` |
| `google[]` | `name`, `key_env`, `base_url`, `prefix`, `max_tokens`, `models[]` |
| `routes[]` | `model` the client asks for, `chain[]` of candidate ids, `on[]` of triggers |
| `keys[]` | `name`, `token_env`, `scope[]` (`local`, `remote`, `admin`, or a backend name), `rpm`, `daily_requests` |

A `prefix` (`"desk:"`) namespaces a backend's ids: the client sees
`desk:qwen3-4b`, the backend is asked for `qwen3-4b`. Two machines serving the
same GGUF then stay apart.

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

`on` is **empty by default, and empty means never**: a request leaves this
machine only along a route that says so. The triggers are `start_failed` (the
backend could not start or refused the connection) and `http_error` (the
backend answered with a non-200 before sending anything). Either way the hub
moves on **only before the first byte**; once a backend starts answering, the
choice is final, because two models' tokens in one stream are not the answer
that was asked for.

`scope` is local-only when empty. A key without `remote` therefore cannot reach
a node, an Anthropic account or a Google account even if a route points there.

`admin` is not a reach: it is the permission to change `hub.json` from the
Backends page. The single `token_env` token counts as admin, because it is this
machine's own.

## Web UI

Open `http://<this-machine>:11435/` in a browser. The five pages answer from
`/hub/v1/state` and the Try page sends one real request to
`/v1/chat/completions`, so what it shows is what a client gets.

- **Overview** — version, host, uptime, how many models are listed and loaded,
  each backend's memory ceiling, and any model id two backends both claim.
- **Models** — every model with its backend, context length, quantisation and
  size; a filter, and a popup with one model's facts that closes on Esc, on
  Close, or on a click outside it.
- **Backends** — one card per entry in `hub.json`: local or remote, the memory
  it holds against `budget_mb`, and a warning when it lists nothing.
- **Routes** — each route's candidates in order, its fallback triggers, and a
  warning outline on a candidate that lives off this machine.
- **Try** — pick a model, send a question, and read the answer with the backend
  that produced it and how long it took (`stream: false`, so a cold model shows
  "waiting for the first token" until it answers).

The **Dark** / **Light** button in the header switches the palette and remembers
the choice in this browser; with no choice made it follows the system setting.
The language menu lists every language in `internal/server/ui/i18n.js` — Thai
and English ship today — and a first visit follows the browser's own language.
Adding a language is one object in that file with its own `_name`; a key missing
from it falls back to English rather than showing a blank.

If the hub has keys, the page asks for one in the header. It is kept in that
tab's `sessionStorage` only — closing the tab forgets it, and the *forget*
button clears it sooner. The page itself is public and carries no data: every
value comes from an authorised call, the CSP allows no other origin, and every
model id is written as text rather than markup.

The **Backends** page is editable for an admin: add, change, test and remove
one entry, and the hub applies it without a restart — the entry is validated,
the backends are rebuilt from it, `hub.json` is rewritten, and the previous
backends are closed, so a llama.cpp model that was loaded is stopped. A key
needs `admin` in its `scope` to write; a hub with no keys lets this machine
write and nobody else. The write routes are `GET /hub/v1/config`,
`POST /hub/v1/backends`, `DELETE /hub/v1/backends/{kind}/{name}` and
`POST /hub/v1/backends/test`, and all four refuse a key without `admin`.
Everything else is read-only: the page does not load or unload a model and it
keeps no request log.

## Security model

`SECURITY.md` has the whole model: what is protected, layer by layer, and what
is deliberately not covered. In short:

- A `bind` other machines can reach must be HTTPS. Keys over plain TCP are
  refused at load unless `allow_plaintext` says otherwise, because a key on a
  network is a key anyone on that network can read.
- Ten wrong keys from one address inside a minute block that address with
  `429` and a `Retry-After`. One good key forgets the count.
- Chat and reads have separate ceilings per key, and `daily_requests` caps what
  a key may send to a backend off this machine.
- Every chat request logs one line: key **name**, route, backend, status,
  duration, bytes. Never the key, never the prompt.
- A node's answer is data from outside: ids are checked, sizes and context
  clamped, the list capped, and the page labels those facts `remote`.
- The hub serves only what this machine can already serve; a key is the only
  door. A bind address other machines can reach, with no key, is refused at
  startup: `bind "0.0.0.0:11435" is not loopback and MODELMUX_TOKEN is empty`.
- Provider keys are read from this machine's environment (`key_env`) and never
  sent to a client. The client's `Authorization` header stops at the hub;
  backends see no client credential. A request to a provider is signed by the
  hub, so adding or removing a cloud key is done in one place.
- A model id from a request is checked against a fixed shape before it is used
  as a lookup key or written to a log line, and it never reaches a command
  line: llama-server arguments come from `hub.json` only.
- `/hub/v1/state` carries no token, no file path and no secret.
- Request bodies are capped at 64 MiB before they are parsed.
- A route that may fall back to something another machine serves is named in a
  warning at startup.

## For AI agents

`AGENTS.md` is the repo guide, and [`docs/agents.md`](docs/agents.md) is the
configuration playbook written for an agent: the golden path from an empty
folder to a serving hub, one entry per backend kind, every `hub.json` field
with its default and rule, the exact error sentences and their fixes, and the
"will not do" list. The command reference is [`docs/cli.md`](docs/cli.md).

## Using it from Aetox

Add an `openai-compatible` provider with base URL `http://<machine>:11435/v1`
and one of the keys as the token. Aetox needs no engine change: the hub answers
the two routes it already calls.

## Limits, honestly

- `tok_per_sec` is **not** reported. The only span this layer can time is the
  whole request, load included; a rate mixing load with decode would be wrong,
  and a wrong number is worse than a missing one.
- Tool calling, image parts and audio parts are **refused with 400** by the
  Anthropic and Google adapters. Translating them badly would answer a
  different question; an error does not.
- `ram_mb` is declared, not detected. llama.cpp offloads part of a model, so
  the real figure is neither the file size nor the driver's free memory. A
  model with no `ram_mb` does not count against `budget_mb`, and a warning at
  startup names the backend when several models have no budget.
- The budget covers llama.cpp models on the machine that runs them. Ollama
  manages its own memory.
- Only `/v1/models` and `/v1/chat/completions` — no `/v1/completions` and no
  `/v1/embeddings`, so an embedding model such as `bge-m3` is listed but cannot
  be called through the hub yet.
- TLS is a certificate you provide: no ACME, no rotation. An expired file is a
  hub that stops answering.
- The web UI polls `/hub/v1/state` every three seconds while its tab is
  visible, and does not redraw when nothing changed, so an open tab is cheap.
- No auto-discovery: backends are listed in `hub.json`.
- Keys and routes are not live-editable: their commands write `hub.json` and
  report `restart_required`. Backends are applied live through the hub.
- GitHub Actions runs `go vet` and the tests on Linux, macOS and Windows, and builds static binaries for five targets; a `v*` tag publishes them with a `SHA256SUMS.txt`. There is no licence file yet.

## Later

- Measure `tok_per_sec` from a backend's own timing.
- `/v1/embeddings` and `/v1/completions` pass-through.
- Tool-call translation for the adapters, when a client needs it.
- autocert, for a hub with a real domain name.
