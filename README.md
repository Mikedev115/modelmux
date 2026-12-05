# modelmux

One OpenAI-shaped endpoint in front of the model servers on this machine:
Ollama, and llama-server processes the hub starts and stops itself.

Point any OpenAI client (Aetox included) at `http://<this-machine>:11435/v1`
and it sees every model this machine can serve, under one address and one
token.

Status: 0.1.0. The Ollama path is exercised end to end on Windows against
Ollama 0.33.2. The llama.cpp path (start on first use, stop when idle) is
covered by tests with a fake process; it has not yet been run against a real
`llama-server.exe`, because this machine has none.

## What it does

- `GET /v1/models` — every model, from every backend, OpenAI-shaped.
- `POST /v1/chat/completions` — routed to the backend that serves the model,
  streamed through as the backend sends it.
- `GET /hub/v1/state` — machine and model facts (context length, quantisation,
  size, whether it is loaded), for a client that wants to know before asking.
- **Placement** — a llama.cpp model starts when its first request arrives and
  its process is stopped after `idle_timeout` with nothing in flight. Ollama
  loads and unloads its own models; the hub only routes to it.
- **One credential** — a bearer token for the whole hub.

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

## Configuration (`hub.json`)

| key | meaning |
|:--|:--|
| `bind` | listen address, default `127.0.0.1:11435`. A non-loopback bind **requires** a token |
| `token_env` | environment variable holding the bearer token, default `MODELMUX_TOKEN` |
| `ollama[]` | `name`, `base_url` (default `http://127.0.0.1:11434`). The hub never starts it |
| `llamacpp[]` | `name`, `binary`, `idle_timeout` (default `15m`), `start_timeout` (default `2m`), `models[]` |
| `llamacpp[].models[]` | `id`, `path` (GGUF), `port`, `ctx`, `ngl`, `args[]`. One process per model |

An example with both sections is `hub.example.json`. A llama.cpp entry whose
file is missing is skipped at startup with a warning, so a stale config never
shows a phantom model to a client.

## Security model

- The hub serves only what this machine can already serve; the token is the
  only door.
- A bind address other machines can reach, with no token, is refused at
  startup: `bind "0.0.0.0:11435" is not loopback and MODELMUX_TOKEN is empty`.
- A model id from a request is checked against a fixed shape before it is used
  as a lookup key or written to a log line, and it never reaches a command
  line: llama-server arguments come from `hub.json` only.
- A client's `Authorization` header stops at the hub; backends see no client
  credential.
- `/hub/v1/state` carries no token, no file path and no secret.
- Request bodies are capped at 64 MiB before they are parsed.

## Using it from Aetox

Add an `openai-compatible` provider with base URL `http://<machine>:11435/v1`
and the token as the key. Aetox needs no engine change: the hub answers the
two routes it already calls.

## Limits, honestly

- `tok_per_sec` is **not** reported. The only span this layer can time is the
  whole request, load included; a rate mixing load with decode would be
  wrong, and a wrong number is worse than a missing one. It returns when a
  backend reports its own generation timing.
- Only `/v1/models` and `/v1/chat/completions` today — no `/v1/completions`
  and no `/v1/embeddings`, so an embedding model such as `bge-m3` is listed
  but cannot be called through the hub yet.
- No auto-discovery: backends are listed in `hub.json`.
- The llama.cpp path is tested with a fake process, not against a real
  `llama-server.exe` on this machine.
- No CI, no licence file and no prebuilt binaries yet.

## Later

- Measure `tok_per_sec` from a backend's own timing (Ollama `/api/chat`
  `eval_duration`, llama-server timings).
- `/v1/embeddings` and `/v1/completions` pass-through.
- Auto-discovery of Ollama on the LAN (mDNS), off by default.
- Static binaries and GitHub Actions.
