# modelmux

One OpenAI-shaped endpoint in front of every model server you have: Ollama on
this machine, llama-server processes the hub starts and stops itself, other
modelmux nodes on your network, and API providers as a declared backup.

Point any OpenAI client (Aetox included) at `http://<this-machine>:11435/v1`
and it sees every model you can serve, under one address and one key per client.

Status: 0.4.0. The Ollama path is exercised end to end on Windows against
Ollama 0.33.2. The llama.cpp path — spawn, health, chat and the idle stop — is
covered end to end against `cmd/fake-model`, a real process the tests build and
start, and against a real `llama-server` when `MODELMUX_LLAMA_SERVER` and
`MODELMUX_GGUF` name a binary and weights (that test skips without them). The
Anthropic and Google adapters are covered by tests against recorded shapes;
neither has been called with a real key from here.

## What it does

- `GET /v1/models` — every model, from every backend, deduplicated and
  prefixed. An id two backends both serve is reported in the log and in
  `/hub/v1/state`, never dropped in silence.
- `POST /v1/chat/completions` — routed to the backend that serves the model,
  or along a route's candidate list, streamed through as the backend sends it.
  The answer carries `X-Modelmux-Backend`, the backend that answered.
- `POST /v1/embeddings` and `POST /v1/rerank` — served by the one backend that
  offers them: Ollama answers embeddings, llama.cpp answers both, another node
  or an OpenAI-compatible server (vLLM, SGLang) answers whatever it serves. A backend that cannot is refused with `501`
  instead of a translated guess.
- **Local knowledge (RAG)** — `POST /v1/rag/ingest`, `POST /v1/rag/query` and
  `POST /v1/vector_stores/{id}/search` index and search text stored under
  `rag.dir` beside `hub.json`: chunks and vectors stay on this machine, with no
  external service or database. Text files and pasted text only — PDFs and
  images are not parsed. The **Knowledge** page in the hub UI (admin) adds,
  lists, searches, asks questions with citations and deletes stores.
- **Ollama's own API** — `/api/version`, `/api/tags`, `/api/ps`, `/api/show`,
  `/api/chat` and `/api/generate` answer from the same hub, so
  `OLLAMA_HOST=http://<machine>:11435 ollama list` and `ollama run` work
  against it. A request carrying tools or images is refused with `400`: this
  translation does not carry them yet, and a field dropped in silence would
  answer a different question.
- `GET /hub/v1/state` — machine facts, models, each backend's memory budget
  and the routes, for a client that wants to know before asking.
- `GET /` — a small web UI over the same state: Overview, Models, Backends,
  Routes, Settings and Try. Served from the binary; no build step and no CDN.
- **Placement** — a llama.cpp model starts when its first request arrives; when
  a new one would exceed `budget_mb`, the least recently used idle model is
  stopped first. Ollama loads and unloads its own models; the hub only routes.
- **Nodes** — another modelmux on the network is one more backend: the same
  OpenAI routes and the same state route, so no second protocol.
- **Keys** — one bearer per client, each limited to the backends it may reach
  and optionally to a number of requests a minute.
- **Per-model key scope** — `keys[].scope` also takes `model:<glob>`, so one
  client reaches `model:qwen*` and nothing else on a backend it may use; the
  listing hides what the key would be refused.
- **Selectors** — `selectors` names a virtual model id that resolves to one of
  several configured models: `pin` always picks the first target, `warm` the
  first one already loaded, `least_busy` the target with the fewest requests in
  flight, `latency` the lowest recent latency, and `round_robin` rotates through
  the targets in order. The last three honour `model_settings.<id>.priority`
  (higher first), so a client asks for "fast" and the hub picks what is
  available today.
- **Pricing, cost and budgets** — `model_settings.<id>.pricing` declares USD
  per million input/output tokens; `GET /hub/v1/analytics` reports `cost_usd`,
  `cache_hits` and per-model, per-key and per-series costs. Keys can cap
  requests (`rpm`, `daily_requests`), tokens (`tpm`, `daily_tokens`) and
  monthly spend (`monthly_usd`); a refusal is `429` with a code such as
  `key_tpm_limit` or `key_monthly_budget` and a `Retry-After`.
- **Response cache** — `model_settings.<id>.cache` enables an exact-match
  cache (`ttl`, `max_entries`, `max_bytes`) for non-stream chat at effective
  temperature 0, embeddings and rerank. Eligible answers carry
  `X-Modelmux-Cache: hit|miss`; a hit costs nothing but still counts tokens.
- **Gateway overhead header** — `/v1/chat/completions`, `/v1/messages`,
  `/v1/embeddings`, `/v1/rerank`, `/v1/responses` and `/v1/rag/query` carry
  `X-Modelmux-Overhead-Ms`, the milliseconds spent before handing the request
  to the backend. Definition and benchmark method:
  [`docs/benchmarks.md`](docs/benchmarks.md).
- **Cloud as a backup** — Anthropic and Google adapters translate to and from
  the OpenAI shape. Their keys live in this machine's environment only.
- **Waiting instead of refusing** — when `budget_mb` is held by models that are
  still answering, a new model waits its turn for one of them to go idle
  instead of being refused with `503` over memory that is about to come free.
  Only a model larger than the whole budget is refused.
- **A cold model says so** — a streaming request for a model that must load
  first gets `X-Modelmux-Loading: 1` and a `: loading <model>` comment in the
  stream until the first token, so a client can say "loading" rather than show
  a spinner with no explanation.
- **A concurrency cap per model** — `concurrency_limit` answers the request over
  the cap with `429` and `Retry-After`, instead of queueing it behind a backend
  that has no slot for it.
- **Operator routes** — `/hub/v1/running` (what is loaded, in flight, its cap and
  the ids a request can be cancelled by), `/hub/v1/logs` (the hub's own log
  tail), `/hub/v1/metrics` (Prometheus text) and `/hub/v1/events` (the state,
  pushed as server-sent events only when it changes).
- **Per-model control in `hub.json`** — `aliases` (more ids reaching one model),
  `hidden`, `use_model_name`, `filters`, `protect`, `capabilities`, and
  per-model timeouts such as `idle_timeout` and `start_timeout`.
- **More than chat** — `/v1/responses` is forwarded untranslated to the backend
  that serves the model, and admin `/upstream/{backend}/{path...}` relays a
  backend's own routes (llama.cpp's `/slots`, Ollama's `/api/ps`) for the times
  the hub's answer is not enough.
- **Maintenance and memory** — `POST /hub/v1/pause` and `/hub/v1/resume` stop the
  models on this machine without stopping the hub; `POST
  /hub/v1/models/{id}/unload` frees one model's memory now instead of at its
  idle timeout.
- **`modelmux schema`** — the JSON Schema of `hub.json`, for an editor or an
  agent that has to write one without guessing.

Not here: it downloads no model (`ollama pull`, `-hf`, `lms get` already do),
it implements no inference, and it has no auto-discovery. Its RAG is local and
text-only (text is chunked, embedded and stored under `rag.dir`; there is no
PDF or image ingestion).

## Install

Release downloads include `modelmux-setup.exe` (Windows, per-user, no
elevation), `modelmux_<version>_amd64.deb` (Debian/Ubuntu) and
`modelmux-linux-amd64-portable.tar.gz` — details, silent switches and the
build commands are in [`docs/install.md`](docs/install.md).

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
| `modelmux path add\|remove` | put this folder on or off the user PATH on Windows (the installer calls it) |
| `modelmux backends list\|add\|rm\|test` | one entry at a time, a running hub applies it live |
| `modelmux keys list\|add\|rm` | the credentials clients present |
| `modelmux routes list\|add\|rm` | which candidates serve a model name |
| `modelmux status` / `modelmux models` | what the running hub serves / what a client sees |
| `modelmux schema` | the JSON Schema of `hub.json`, for an editor or an agent |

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
| `llamacpp[].models[]` | `id`, `path` (GGUF), `port`, `ctx`, `ngl`, `ram_mb`, `args[]`, `kind` (`chat`, `embedding` or `rerank`; default `chat`). One process per model |
| `nodes[]` | `name`, `base_url`, `key_env`, `prefix`. Another modelmux; always counts as remote |
| `anthropic[]` | `name`, `key_env`, `base_url`, `prefix`, `version`, `max_tokens`, `models[]` |
| `google[]` | `name`, `key_env`, `base_url`, `prefix`, `max_tokens`, `models[]` |
| `openai[]` | `name`, `base_url` (API root incl. version, e.g. `http://127.0.0.1:10100/inference/v1`), `key_env`, `prefix`, `remote`, `models[]`, `capabilities[]`. An OpenAI-compatible server (vLLM, SGLang, Magnitude, LM Studio); the hub never starts it; models are read from `GET {base_url}/models` |
| `routes[]` | `model` the client asks for, `chain[]` of candidate ids, `on[]` of triggers (`start_failed`, `http_error`, `empty_response`) |
| `keys[]` | `name`, `token_env`, `scope[]` (`local`, `remote`, `admin`, or a backend name), `rpm`, `daily_requests`, `tpm`, `daily_tokens`, `monthly_usd` |
| `model_settings[]` | live per-model overrides: `enabled`, `aliases`, `max_context`, `temperature`, `max_tokens`, `priority`, `pricing` (`input_per_mtok`, `output_per_mtok`), `cache` (`ttl`, `max_entries`, `max_bytes`) |
| `selectors.<name>` | virtual model id: `strategy` (`pin`, `warm`, `least_busy`, `latency`, `round_robin`) and `targets[]` |
| `rag` | `dir` (default `rag` beside `hub.json`), `default_embedding_model`, `chunk_chars` (default 2000), `chunk_overlap_chars` (default 200), `max_file_bytes` (default 10 MiB) |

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
backend could not start or refused the connection), `http_error` (the backend
answered with a non-200 before sending anything) and `empty_response` (the
answer carried no usable content). Either way the hub
moves on **only before the first byte**; once a backend starts answering, the
choice is final, because two models' tokens in one stream are not the answer
that was asked for.

`scope` is local-only when empty. A key without `remote` therefore cannot reach
a node, an Anthropic account or a Google account even if a route points there.

`admin` is not a reach: it is the permission to change `hub.json` from the
Backends page. The single `token_env` token counts as admin, because it is this
machine's own.

## Web UI

Open `http://<this-machine>:11435/` in a browser. The pages answer from
`/hub/v1/state`; the Settings page reads `/hub/v1/config` for an admin, and the
Try page sends one real request to `/v1/chat/completions`, so what it shows is
what a client gets.

- **Overview** — version, host, uptime, how many models are listed and loaded,
  each backend's memory ceiling, and any model id two backends both claim.
- **Models** — every model with its backend, context length, quantisation and
  size; a filter, and a popup with one model's facts that closes on Esc, on
  Close, or on a click outside it.
- **Backends** — one card per entry in `hub.json`: local or remote, the memory
  it holds against `budget_mb`, and a warning when it lists nothing. The edit
  form covers every field of every backend kind, nested llama.cpp models, env,
  filters and metadata included.
- **Routes** — each route's candidates in order, its fallback triggers, and a
  warning outline on a candidate that lives off this machine.
- **Settings** — admin-only forms for the hub listener (`bind`, `token_env`,
  `tls_cert`, `tls_key`, `allow_plaintext`), keys, routes and selectors; a key
  shows only its `token_env` name and never a token. Non-admin keys see a
  read-only summary. Backends still apply live; these four answer
  `restart_required` and take effect when modelmux restarts.
- **Knowledge** — admin view of the local vector stores: add a text file or
  pasted text, see files and chunk counts, search, ask a chat model with
  citations, and delete a store.
- **Try** — pick a chat model, send a question, and read the answer with the
  backend that produced it and how long it took (`stream: false`, so a cold
  model shows "waiting for the first token" until it answers). The list leaves
  out a model that cannot answer chat, so the first press cannot fail on one.

The **Dark** / **Light** button in the header switches the palette and remembers
the choice in this browser; with no choice made the page starts in the dark
theme rather than following the system setting.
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
`POST /hub/v1/backends`, `DELETE /hub/v1/backends/{kind}/{name}`,
`POST /hub/v1/backends/test`, `POST /hub/v1/settings`, `POST /hub/v1/keys`,
`DELETE /hub/v1/keys/{name}`, `POST /hub/v1/routes`,
`DELETE /hub/v1/routes/{model}`, `POST /hub/v1/selectors` and
`DELETE /hub/v1/selectors/{name}`; all of them refuse a key without `admin`.
Every write goes through the same validation, build and atomic save, and the
settings, keys, routes and selectors answers say `restart_required` because
the running hub reads them at start. Everything else is read-only: the page
does not load or unload a model and it keeps no request log.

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
- Five OpenAI routes only: `/v1/models`, `/v1/chat/completions`,
  `/v1/embeddings`, `/v1/rerank` and `/v1/responses` (forwarded untranslated),
  beside the local RAG routes above. There is no `/v1/completions`; an embedding model such as `bge-m3` is called
  through `/v1/embeddings` when its backend serves embeddings (Ollama does), and
  a backend that does not is a `501`, never a translation.
- The Ollama shape covers reads and chat only. `/api/embed`, `/api/pull`,
  `/api/delete`, `/api/create` and tool or image parts are not implemented, so
  a client that needs those still talks to Ollama itself.
- TLS is a certificate you provide: no ACME, no rotation. An expired file is a
  hub that stops answering.
- The web UI polls `/hub/v1/state` every three seconds while its tab is
  visible, and does not redraw when nothing changed, so an open tab is cheap.
- No auto-discovery: backends are listed in `hub.json`.
- Keys and routes are not live-editable: their commands write `hub.json` and
  report `restart_required`. Backends are applied live through the hub.
- GitHub Actions runs `go vet` and the tests on Linux, macOS and Windows, and builds static binaries for five targets; a `v*` tag publishes them with a `SHA256SUMS.txt`. The licence is MIT (`LICENSE`).

## Later

- Measure `tok_per_sec` from a backend's own timing.
- `/v1/completions` pass-through.
- Tool-call translation for the adapters, when a client needs it.
- autocert, for a hub with a real domain name.
