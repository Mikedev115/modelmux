# modelmux

One OpenAI-shaped endpoint in front of every model server you have: Ollama on
this machine, llama-server processes the hub starts and stops itself, other
modelmux nodes on your network, and API providers as a declared backup.

Point any OpenAI client (Aetox included) at `http://<this-machine>:11435/v1`
and it sees every model you can serve, under one address and one key per client.

Status: 0.5.0, for Windows, Linux and macOS. The Ollama path is exercised end to
end on Windows against Ollama 0.33.2. The llama.cpp path — spawn, health, chat,
the idle stop, a crash and a busy port — is covered end to end against
`cmd/fake-model`, a real process the tests build and start, and against a real
`llama-server` when `MODELMUX_LLAMA_SERVER` and `MODELMUX_GGUF` name a binary
and weights (that test skips without them). The vLLM, SGLang, Anthropic and
Google adapters are covered by tests against stand-in servers; none has been
called for real from here.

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
- **Anthropic's Messages API** — `POST /v1/messages` answers from the same hub,
  tools and streaming included, whichever backend serves the model, so a client
  that speaks only that shape can use a local model.
- **Ollama's own API** — `/api/version`, `/api/tags`, `/api/ps`, `/api/show`,
  `/api/chat` and `/api/generate` answer from the same hub, so
  `OLLAMA_HOST=http://<machine>:11435 ollama list` and `ollama run` work
  against it. A request carrying tools or images is refused with `400`: this
  translation does not carry them yet, and a field dropped in silence would
  answer a different question.
- `GET /hub/v1/state` — machine facts, models, each backend's memory budget
  and the routes, for a client that wants to know before asking.
- `GET /` — a web UI over the same state, in English and Thai. Served from the
  binary; no build step and no CDN. The pages are listed under *Web UI* below.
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
- **One status everywhere** — `/hub/v1/state`, the web UI and `modelmux status`
  say the same thing about a model (`waiting`, `loading`, `stopping`, `failed`)
  and why a backend is offline (`timeout`, `refused`, `dns`, `unauthorized`).
  A percentage appears only when the model server reports one; `llama-server`
  does not, so the page shows the elapsed time and the last load time instead.
- **A model that dies comes back** — a `llama-server` that exits on its own is
  noticed at once, its error is kept as the reason, and the next request starts
  it again. When the hub itself is killed its model processes go with it, on
  Windows and on Linux.
- **A busy port does not block a model** — when another program holds a model's
  `port`, the hub starts the model on a free one and logs both numbers.
- **A dead backend does not slow the others** — a machine that is switched off
  costs another backend's request at most 3 s once and 250 ms after that, and
  it is used again as soon as it answers.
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

Download from the [latest release](https://github.com/Mikedev115/modelmux/releases/latest):

| your machine | file |
|:--|:--|
| Windows 10/11 | [`modelmux-setup.exe`](https://github.com/Mikedev115/modelmux/releases/latest/download/modelmux-setup.exe) — per user, no administrator rights |
| Debian/Ubuntu | `modelmux_<version>_amd64.deb`, on the release page |
| any other Linux, amd64 | [`modelmux-linux-amd64-portable.tar.gz`](https://github.com/Mikedev115/modelmux/releases/latest/download/modelmux-linux-amd64-portable.tar.gz) |
| Linux arm64 | [`modelmux-linux-arm64`](https://github.com/Mikedev115/modelmux/releases/latest/download/modelmux-linux-arm64) |
| macOS, Apple silicon | [`modelmux-darwin-arm64`](https://github.com/Mikedev115/modelmux/releases/latest/download/modelmux-darwin-arm64) |
| macOS, Intel | [`modelmux-darwin-amd64`](https://github.com/Mikedev115/modelmux/releases/latest/download/modelmux-darwin-amd64) |

Then, in a new terminal:

```sh
modelmux init
modelmux -config hub.json
```

and open `http://127.0.0.1:11435/`. The files are not signed yet, so Windows
SmartScreen and macOS Gatekeeper ask before the first run. Every step per
system, checksums, updating and removing are in
[`docs/install.md`](docs/install.md).

## Build from source (Windows, Ollama already installed)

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
configuration; it is never written anywhere. The page is more direct: a route, a
selector or a generated key saved there is used from the next request. The full
reference is
[`docs/cli.md`](docs/cli.md).

## Configuration (`hub.json`)

| key | meaning |
|:--|:--|
| `bind` | listen address, default `127.0.0.1:11435`. A non-loopback bind **requires** `token_env` to be set |
| `tls_cert`, `tls_key` | serve HTTPS; set both or neither. A non-loopback bind without them is refused |
| `allow_plaintext` | accept a non-loopback bind without TLS — only behind a tunnel that already encrypts. Prints a warning |
| `token_env` | environment variable holding the single bearer token, default `MODELMUX_TOKEN` |
| `auth_mode` | `none` (loopback only) or `api_key`; empty decides from the keys present |
| `api_format`, `enable_openai`, `enable_anthropic` | which client-facing shapes the hub answers |
| `cors_origins[]` | websites a browser may call the hub from; on a hub with no key, the only ones admitted |
| `gateway` | `request_timeout`, `max_retries`, `fallback_policy`, `max_concurrent`, `token_saver`, `streaming` |
| `logging` | `level`, `track_usage`, `retention_days` |
| `ollama[]` | `name`, `base_url` (default `http://127.0.0.1:11434`), `prefix`, `remote`. The hub never starts it |
| `llamacpp[]` | `name`, `binary`, `prefix`, `idle_timeout` (default `15m`), `start_timeout` (default `2m`), `budget_mb`, `models[]` |
| `llamacpp[].models[]` | `id`, `path` (GGUF), `port`, `ctx`, `ngl`, `ram_mb`, `args[]`, `kind` (`chat`, `embedding` or `rerank`; default `chat`). One process per model |
| `nodes[]` | `name`, `base_url`, `key_env`, `prefix`. Another modelmux; always counts as remote |
| `anthropic[]` | `name`, `key_env`, `base_url`, `prefix`, `version`, `max_tokens`, `models[]` |
| `google[]` | `name`, `key_env`, `base_url`, `prefix`, `max_tokens`, `models[]` |
| `openai[]` | `name`, `base_url` (API root incl. version, e.g. `http://127.0.0.1:10100/inference/v1`), `key_env`, `prefix`, `remote`, `models[]`, `capabilities[]`. An OpenAI-compatible server (vLLM, SGLang, Magnitude, LM Studio); the hub never starts it; models are read from `GET {base_url}/models` |
| `routes[]` | `model` the client asks for, `chain[]` of candidate ids, `on[]` of triggers (`start_failed`, `http_error`, `empty_response`) |
| `keys[]` | `name`, `token_env`, `scope[]` (`local`, `remote`, `admin`, a backend name or `model:<glob>`), `rpm`, `daily_requests`, `tpm`, `daily_tokens`, `monthly_usd` |
| `model_limits.<id>` | live caps per model: `concurrency`, `rpm`, `tpm`, `daily_tokens` |
| `model_settings.<id>` | live per-model overrides: `enabled`, `aliases`, `max_context`, `temperature`, `max_tokens`, `priority`, `pricing` (`input_per_mtok`, `output_per_mtok`), `cache` (`ttl`, `max_entries`, `max_bytes`) |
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

`admin` is not a reach: it is the permission to change `hub.json` from the page. The single `token_env` token counts as admin, because it is this
machine's own.

## Web UI

Open `http://<this-machine>:11435/` in a browser. The pages answer from
`/hub/v1/state`, and the Try page sends one real request to
`/v1/chat/completions`, so what it shows is what a client gets.

- **Overview** — version, host, uptime, how many models are listed and loaded,
  what is loading now, each backend's memory ceiling, any model id two backends
  both claim, and the switch that pauses this machine's models.
- **Models** — every model with its status, backend, context length,
  quantisation and size; a filter, and a panel with one model's facts, its live
  settings and limits, and an unload button.
- **Backends** — one card per entry in `hub.json`: online or offline and why,
  local or remote, the memory it holds against `budget_mb`. The edit form
  covers every field of every backend kind, nested llama.cpp models, env,
  filters and metadata included.
- **Gateway & Keys** — the listener, whether a key is required, the client
  keys, and each route's candidates in order with a warning on one that lives
  off this machine. A generated key is shown once and only its hash is stored.
- **Connect & API** — the API shape the hub answers and ready-made snippets for
  common clients.
- **Analytics** — requests, tokens and cost over time, per model and per key.
- **Knowledge** — admin view of the local vector stores: add a text file or
  pasted text, see files and chunk counts, search, ask a chat model with
  citations, and delete a store.
- **Try** — pick a chat model, send a question, and read the answer with the
  backend that produced it and how long it took. The list leaves out a model
  that cannot answer chat, so the first press cannot fail on one.
- **Settings** — admin-only forms for everything else in `hub.json`, with
  export and import of the file. A key without `admin` sees a read-only summary.
- **Console** — a drawer on every page with the latest requests and the hub's
  own log.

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

The pages are editable for an admin, and every save goes through the same
validation, build and atomic write of `hub.json`; a change that cannot work
leaves the hub serving what it served. Backends, routes, selectors, model
settings and generated keys are used from the next request. The listener
(`bind`, `tls_cert`, `tls_key`) and a key read from the environment
(`token_env`) wait for a restart, and the page says so. A saved backend stops
only the llama.cpp models whose command line it changes; the rest keep
answering. A key needs `admin` in its `scope` to write; a hub with no keys lets
this machine write and nobody else. The routes behind the pages are listed in
[`docs/agents.md`](docs/agents.md).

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
- A hub that asks for no key answers only this machine, and refuses requests
  other websites make through a browser on it.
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
  beside `/v1/messages` and the local RAG routes above. There is no `/v1/completions`; an embedding model such as `bge-m3` is called
  through `/v1/embeddings` when its backend serves embeddings (Ollama does), and
  a backend that does not is a `501`, never a translation.
- The Ollama shape covers reads and chat only. `/api/embed`, `/api/pull`,
  `/api/delete`, `/api/create` and tool or image parts are not implemented, so
  a client that needs those still talks to Ollama itself.
- TLS is a certificate you provide: no ACME, no rotation. An expired file is a
  hub that stops answering.
- The web UI polls `/hub/v1/state` every three seconds while its tab is
  visible, faster only while a model is loading, and does not redraw when
  nothing changed, so an open tab is cheap.
- No auto-discovery: backends are listed in `hub.json`.
- The `keys` and `routes` commands only write `hub.json`, so a running hub needs
  a restart to see them; the same change on the page needs none, except for a
  key read from the environment.
- Nothing starts the hub at boot, and it does not update itself: no service, no
  auto-update, and the downloads are not signed.
- GitHub Actions runs `go vet` and the tests on Linux, macOS and Windows, and builds static binaries for five targets; a `v*` tag publishes them and the installers with a `SHA256SUMS.txt`. The licence is MIT (`LICENSE`).

## Later

- Measure `tok_per_sec` from a backend's own timing.
- `/v1/completions` pass-through.
- Tool-call translation for the adapters, when a client needs it.
- autocert, for a hub with a real domain name.
