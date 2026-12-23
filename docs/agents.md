# modelmux for AI agents

You are configuring modelmux instead of a person. This file is the whole job:
what the hub is, the field-by-field shape of `hub.json`, the commands that
change it, the exact errors that come back, and the order to do it in. The
command reference is `docs/cli.md`; this file is the playbook.

## Ground rules

1. **No secret ever goes into `hub.json`.** The file names environment
   variables (`token_env`, `key_env`); the values live in the environment of
   the process that runs the hub.
2. **Every command answers a machine.** Pass `-json`, read `ok`, branch on the
   exit code (0 ok, 1 failed, 2 usage, 3 invalid config, 4 auth). `stdout` is
   the answer and nothing else; logs are on `stderr`.
3. **Validate before serving.** `modelmux validate` reads the file;
   `modelmux doctor` proves this machine can serve it (builds every backend,
   probes each one, stats every GGUF).
4. **While a hub runs, its memory is the truth.** Backends are applied live
   through the hub; keys and routes are written to the file and need a restart.
   A save stops only the llama.cpp models whose command line it changes
   (`binary`, `path`, `port`, `ctx`, `ngl`, `kind`, `args`, `env`) or that it
   removes; every other loaded model keeps running and keeps answering.
   Do not hand-edit `hub.json` while a hub is running — its next save rewrites
   the file from memory.
5. **A request may leave this machine only when a route says so.** `routes[].on`
   empty means never. That is the default and it is deliberate.

## Golden path

From nothing to a serving hub, with a check after each step:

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

`init` writes the Ollama localhost backend; skip it only if you are writing
`hub.json` yourself. `serve` is the default, so the bare invocation above
starts the hub exactly as earlier versions did.

## Which kind to add

| kind | use when | needs |
|:--|:--|:--|
| `ollama` | a model is served by an Ollama server (this machine or another) | `name`, `base_url` (default `http://127.0.0.1:11434`) |
| `llamacpp` | a `.gguf` file should be served by `llama-server`, started on first use | `name`, `binary`, `models[]` with `id`, `path`, `port` |
| `node` | another modelmux on the network serves the models | `name`, `base_url`, `key_env` if that hub has keys |
| `anthropic` | Claude is a declared backup; the prompt may leave this machine | `name`, `key_env`, `models[]` |
| `google` | Gemini is a declared backup | `name`, `key_env`, `models[]` |
| `openai` | a server that speaks only the OpenAI API — vLLM, SGLang, Magnitude, LM Studio, an OpenAI-compatible API | `name`, `base_url` = the API root incl. version, such as `http://127.0.0.1:10100/inference/v1`; `key_env` when the server asks for a key, `remote` when another machine runs it |

A model id two backends both serve is reported as a conflict and the first one
keeps it; give one of them a `prefix` (`"desk:"`) instead of letting two
machines fight over the same name.

## Entry examples

Every `backends add` / `backends test` entry is `{"kind": ..., "spec": ...}`,
read from `-f file` or `-f -` (stdin). The spec is the object from the table in
the next section.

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

`env` adds variables to that model's `llama-server` only, and `check_path` is
the route the start waits for when the server reports ready somewhere other
than `/health`. `aliases` are further ids that resolve here (`qwen` and
`qwen3-14b-q4` both reach this model); `hidden`, `use_model_name`, `filters`,
`capabilities`, the per-model timeouts and `protect` are in the table below.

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

vLLM (port 8000 by default) and SGLang (port 30000) are `openai` entries. Start
the server yourself; the hub never does. `/v1/embeddings` and `/v1/rerank` are
forwarded to it, and SGLang's rerank array is rewritten to the Jina shape the
hub answers with. Their model list does not say what a model is for, so an
embedding or rerank server needs `capabilities`:

```json
{"kind": "openai",
 "spec": {"name": "vllm-1", "base_url": "http://127.0.0.1:8000/v1", "prefix": "gpu1:"}}
```

```json
{"kind": "openai",
 "spec": {"name": "sglang-embed", "base_url": "http://127.0.0.1:30000/v1",
          "prefix": "embed:", "capabilities": ["embedding"]}}
```

Two servers with the same model need a `prefix` each, and a selector shares the
requests between them:

```json
"selectors": {"big": {"strategy": "least_busy",
  "targets": ["gpu1:Qwen/Qwen3-0.6B", "gpu2:Qwen/Qwen3-0.6B"]}}
```

`least_busy` counts the requests this hub sent, not the queue inside the engine.
A selector never mixes targets on this machine with remote ones; that takes a
route with an `on` list.

## `hub.json` field reference

Defaults are what `Normalize` writes when the field is left out.

| field | type | default | rule |
|:--|:--|:--|:--|
| `bind` | string | `127.0.0.1:11435` | `host:port`; not loopback requires TLS |
| `token_env` | string | `MODELMUX_TOKEN` | env holding the single token; that token counts as an admin key named `default` |
| `auth_mode` | string | `""` | `none` (No-Auth, allowed on loopback only, `-addr` included) or `api_key` (require API key on all requests); empty = auto |
| `api_format` | string | `dual` | default client-facing API profile (`dual`, `openai`, or `anthropic`); all configured backends remain pooled in the hub regardless of profile |
| `enable_openai` | bool | `true` | enable or disable OpenAI-compatible endpoints live |
| `enable_anthropic` | bool | `true` | enable or disable Anthropic Messages API (`/v1/messages`) live |
| `cors_origins` | []string | `[]` | allowed CORS origins (`*` or `http(s)` origins), applied live; on a hub with no key these are also the only websites and extra host names admitted, and `*` never covers admin routes |
| `gateway.request_timeout` | string | `""` | Go duration capping upstream request execution; empty = uncapped |
| `gateway.max_retries` | int | `0` | retries (0–10) on transient upstream connection or 5xx failures |
| `gateway.fallback_policy` | string | `explicit` | `explicit` (routes with `on` only), `local_only` (auto-fallback across local backends), or `fail_fast` (no fallback); requests never leave the machine unless an explicit route declares `on` |
| `gateway.max_concurrent` | int | `0` | global gateway max concurrent requests across all models (0 = unlimited) |
| `gateway.token_saver` | string | `lossless` | trims invisible bytes from tool results before a request reaches a backend: `off`, `lossless` (invisible bytes only), or `safe` (adds the tool-output filters); header `X-Modelmux-Token-Saver: off` skips it for one request |
| `gateway.streaming` | bool | `true` | allow SSE streaming responses on chat and messages endpoints |
| `logging.level` | string | `info` | live logger level (`error`, `warn`, `info`, `debug`) |
| `logging.track_usage` | bool | `true` | record per-model and per-key request/token telemetry |
| `logging.retention_days` | int | `30` | prune stored analytics events older than this many days (0 = keep forever); the current local calendar month is kept while any key sets `monthly_usd` |
| `rag.dir` | string | `rag` | directory holding vector-store JSON files; a relative path is resolved beside `hub.json` |
| `rag.default_embedding_model` | string | `""` | model id used when an ingest request names no embedding model; empty means the request must name one |
| `rag.chunk_chars` | int | `2000` | chunk size in runes, 128–32000; 0 = default |
| `rag.chunk_overlap_chars` | int | `200` | runes repeated at the start of the next chunk; 0 = default; must be ≥ 0 and less than `chunk_chars` |
| `rag.max_file_bytes` | int | `10485760` | largest accepted upload in bytes, 1024–67108864 (1 KiB–64 MiB); 0 = default |
| `model_limits.<id>` | object | `{}` | live per-model caps (`concurrency`, `rpm`, `tpm`, `daily_tokens`; each non-negative, 0 = uncapped) enforced across every backend kind without restart |
| `model_settings.<id>` | object | `{}` | live per-model overrides (`enabled`, `aliases`, `max_context`, `temperature` 0–2, `max_tokens`, `priority`, `pricing`, `cache`) applied across all backends without restart |
| `model_settings.<id>.priority` | int | `0` | higher is preferred first; used only by `least_busy`, `latency` and `round_robin` selectors (`pin` and `warm` ignore it) |
| `model_settings.<id>.pricing.input_per_mtok` | number | `0` | USD per million input tokens, 0–1000000 |
| `model_settings.<id>.pricing.output_per_mtok` | number | `0` | USD per million output tokens, 0–1000000; both prices 0 drop the `pricing` block |
| `model_settings.<id>.cache` | object | — | present = response cache enabled for this model; defaults `ttl` `5m`, `max_entries` `128`, `max_bytes` `8388608` |
| `model_settings.<id>.cache.ttl` | string | `5m` | Go duration, 1s–24h; empty = default |
| `model_settings.<id>.cache.max_entries` | int | `128` | 1–10000; 0 = default |
| `model_settings.<id>.cache.max_bytes` | int | `8388608` | 1024–1073741824 (1 KiB–1 GiB); 0 = default |
| `tls_cert`, `tls_key` | string | — | both or neither; turns the listener into HTTPS |
| `allow_plaintext` | bool | `false` | a non-loopback bind without TLS, only behind a tunnel that already encrypts; warns at every start |
| `ollama[].name` | string | — | required; one name across all kinds |
| `ollama[].base_url` | string | `http://127.0.0.1:11434` | http(s) |
| `ollama[].prefix` | string | `""` | must look like `"desk:"`; unique |
| `ollama[].remote` | bool | `false` | true = another machine; a local-only key cannot reach it |
| `ollama[].concurrency_limit` | int | `0` | requests in flight for this server's models; 0 = no cap |
| `llamacpp[].name` | string | — | required; unique |
| `llamacpp[].binary` | string | — | required; the `llama-server` path |
| `llamacpp[].idle_timeout` | string | `15m` | Go duration; the process is stopped after this long with no request |
| `llamacpp[].start_timeout` | string | `2m` | Go duration; killed when its check path (`/health` by default) does not answer in time |
| `llamacpp[].budget_mb` | int | `0` | 0 = no cap; caps what this backend keeps resident |
| `llamacpp[].concurrency_limit` | int | `0` | requests in flight for this backend's models; a model's own value overrides it; 0 = no cap |
| `llamacpp[].models[].id` | string | — | model-id shape, unique across the file |
| `llamacpp[].models[].path` | string | — | required; a missing file is dropped at build and reported by `doctor` |
| `llamacpp[].models[].port` | int | — | 1–65535, unique across the file |
| `llamacpp[].models[].ctx` | int | 0 | passed to `llama-server` as `-c` when set |
| `llamacpp[].models[].ngl` | int | 0 | GPU layers |
| `llamacpp[].models[].ram_mb` | int | 0 | declared, not detected; must not exceed `budget_mb` when a budget is set |
| `llamacpp[].models[].concurrency_limit` | int | backend's value | overrides the backend's cap for this model; 0 = no cap |
| `llamacpp[].models[].args` | []string | — | extra `llama-server` arguments, one per element |
| `llamacpp[].models[].env` | object | — | extra environment for this model's `llama-server`, after the hub's own; keys match `^[A-Za-z_][A-Za-z0-9_]*$`, values hold no NUL or newline |
| `llamacpp[].models[].kind` | string | `chat` | `chat`, `embedding` or `rerank`; sets the llama-server flag (`--embeddings` / `--reranking`) and what the state route reports |
| `llamacpp[].models[].check_path` | string | `/health` | the route the start waits for; starts with `/`, no whitespace, no `..` |
| `llamacpp[].models[].aliases` | []string | `[]` | further ids that resolve to this model; model-id shape, unique across every model id and alias in the file, never the model's own id |
| `llamacpp[].models[].hidden` | bool | `false` | left out of `/v1/models`, its aliases too; still callable by the ids it has |
| `llamacpp[].models[].use_model_name` | string | `""` | written into the body's `model` before the call goes upstream; model-id shape; routing, logs and metrics keep the requested id |
| `llamacpp[].models[].filters.strip_params` | []string | `[]` | dotted JSON paths removed from the body; each matches `^[A-Za-z0-9_.-]+$`; `model` is refused |
| `llamacpp[].models[].filters.set_params` | object | `{}` | dotted path → JSON value written into the body; a key ending in `?` is set only when the path is absent; keys match the same rule, `model` refused |
| `llamacpp[].models[].capabilities` | []string | the kind's mapping | `chat`, `embedding`, `rerank`, `vision`; no duplicates; replaces what `kind` reports |
| `llamacpp[].models[].idle_timeout` | string | backend's `idle_timeout` | Go duration; overrides it for this model; `0s` = never unloaded for being idle |
| `llamacpp[].models[].start_timeout` | string | backend's `start_timeout` | Go duration, greater than zero; overrides it for this model |
| `llamacpp[].models[].protect` | bool | `false` | never the model an over-budget start evicts; needs `ram_mb`, since a model without one is never an eviction candidate anyway |
| `llamacpp[].models[].metadata` | object | `{}` | at most 32 keys matching `^[a-z0-9_.-]{1,32}$`, values at most 256 characters with no control character; shown as `meta` in `/v1/models` (its aliases too) and in `/hub/v1/state`, and never logged |
| `nodes[].name` | string | — | required; unique |
| `nodes[].base_url` | string | — | required, http(s) |
| `nodes[].key_env` | string | `""` | env holding the other hub's token; empty means it accepts without one |
| `nodes[].prefix` | string | `""` | must look like `"desk:"`; unique |
| `anthropic[].name` | string | — | required; unique |
| `anthropic[].key_env` | string | — | required; the hub refuses to start when it is empty |
| `anthropic[].base_url` | string | `https://api.anthropic.com` | |
| `anthropic[].version` | string | `2023-06-01` | `anthropic-version` header |
| `anthropic[].max_tokens` | int | `4096` | |
| `anthropic[].models` | []string | — | required, non-empty, unique |
| `google[].base_url` | string | `https://generativelanguage.googleapis.com` | |
| `google[].max_tokens` | int | `4096` | |
| `openai[].name` | string | — | required; one name across all kinds |
| `openai[].base_url` | string | — | required, http(s); the API root including the version, such as `http://127.0.0.1:10100/inference/v1`; a trailing `/` is trimmed |
| `openai[].key_env` | string | `""` | env holding the bearer key; empty means the server accepts requests without one; must match `^[A-Za-z_][A-Za-z0-9_]*$` |
| `openai[].prefix` | string | `""` | must look like `"desk:"`; unique |
| `openai[].remote` | bool | `false` | true = another machine; a local-only key cannot reach it |
| `openai[].models` | []string | `[]` | optional explicit model ID list; when empty, models are auto-discovered from `GET {base_url}/models` |
| `openai[].capabilities` | []string | `["chat"]` | what this server's models do: `chat`, `embedding`, `rerank`, `vision`; no duplicates; decides where the page lists them, not which routes are forwarded |
| `routes[].model` | string | — | model id a client asks for; unique |
| `routes[].chain` | []string | — | non-empty; candidate model ids in order |
| `routes[].on` | []string | `[]` | `start_failed`, `http_error`, `empty_response`; empty = never |
| `keys[].name` | string | — | required; unique |
| `keys[].token_env` | string | — | env holding the token (required unless `token_hash` is set) |
| `keys[].token_hash` | string | `""` | 64-char lowercase hex SHA-256 digest of a generated API key (never plaintext) |
| `keys[].key_prefix` | string | `""` | non-secret display prefix for a generated key (e.g. `mmx_live_a1b2••••c3d4`) |
| `keys[].created_at` | string | `""` | RFC3339 creation timestamp for a generated key |
| `keys[].revoked` | bool | `false` | true = key is immediately rejected without deleting its record |
| `keys[].scope` | []string | `[]` | `local`, `remote`, `admin`, backend names, or `model:<glob>` patterns; empty = local only; a word that is none of those is refused |
| `keys[].rpm` | int | `0` | chat requests a minute; 0 = no cap |
| `keys[].daily_requests` | int | `0` | requests a day to backends off this machine; 0 = no cap |
| `keys[].tpm` | int | `0` | tokens a minute; 0 = no cap |
| `keys[].daily_tokens` | int | `0` | tokens per local calendar day; 0 = no cap |
| `keys[].monthly_usd` | number | `0` | USD spend per local calendar month; finite, ≥ 0; 0 = no cap |
| `selectors.<name>` | object | — | a virtual model id a client may ask for; model-id shape, and never a model id or alias already in the file |
| `selectors.<name>.strategy` | string | — | `pin` = always `targets[0]`; `warm` = the first target already loaded, then the first whose backend says it is ready, then `targets[0]`; `least_busy` = fewest in-flight requests; `latency` = lowest recent latency (5-sample minimum); `round_robin` = rotate through targets in order. The last three use the highest-`priority` eligible targets only |
| `selectors.<name>.targets` | []string | — | required, non-empty; model ids or aliases this file configures, in preference order; an `openai` model by its `prefix`, or by its place in `models` when there is no prefix; local and remote `openai` targets do not mix |

Model ids match `^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,127}$` and may not contain
`..`. Prefixes match `^[A-Za-z0-9][A-Za-z0-9._-]*:$`.

A `keys[].scope` entry of the form `model:<glob>` narrows that key to the
model ids the pattern matches, matched against the fully-qualified routed id
(`desk:qwen3-4b`, prefix and all): `*` is every character but `/`, `**` every
character, everything else stands for itself, and the pattern is anchored at
both ends. A key with no such entry reaches whatever its backend scope allows;
the grant narrows a key and never widens it, and `/v1/models` and
`/hub/v1/state` hide what the asking key would be refused.

A `concurrency_limit` of `0` means unlimited: nothing is refused, and a
llama-server that is already busy queues the request inside itself until the
client's own timeout ends it. That is what the hub did before the field
existed. A positive value answers the request that would exceed it with `429`,
an error whose `code` is `concurrency_limit`, and `Retry-After: 1`; the
backend is never called for it.

A model's body filters apply in this order on the way upstream:
`strip_params`, then `set_params`, then `use_model_name`. A `set_params` key
ending in `?` is written only when the client left that path out, so a value
the client chose survives. A `protect`ed model is never the one a start over
`budget_mb` evicts: with a full budget the request waits in the queue until a
model it may evict is idle and freed.

An inbound id is resolved before anything is routed: an alias from a model's
`aliases` list becomes the model id it names, so a route, a concurrency limit
and the backend all see the canonical id, while the log line, the metric and
the answer keep the id the the client sent. `use_model_name` and `filters` ride
on the id, not on the backend that answers it: a name or a filter declared on a
llama.cpp entry applies when an Ollama server serves that same id, and the
rewrite runs on the body the adapter is about to send — the payload `/api/embed`
builds included. A node is the one exception: its ids are its own, so its
bodies are forwarded exactly as they arrived. `/v1/models` leaves a `hidden`
model and its aliases out and lists every alias of a visible model as an entry
of its own, model order then alias order.

## RAG, pricing, cache and selectors

These sections sit in `hub.json` beside the backend entries:

```json
{
  "rag": {
    "dir": "rag",
    "default_embedding_model": "bge-m3",
    "chunk_chars": 2000,
    "chunk_overlap_chars": 200,
    "max_file_bytes": 10485760
  },
  "model_settings": {
    "cloud:claude-sonnet-4-5": {
      "priority": 10,
      "pricing": {"input_per_mtok": 3.0, "output_per_mtok": 15.0},
      "cache": {"ttl": "5m", "max_entries": 128, "max_bytes": 8388608}
    }
  },
  "keys": [
    {"name": "laptop", "token_env": "LAPTOP_TOKEN", "scope": ["local"],
     "tpm": 120000, "daily_tokens": 2500000, "monthly_usd": 12.5}
  ],
  "selectors": {
    "fast": {"strategy": "least_busy",
             "targets": ["local:qwen3-4b", "gpu:qwen3-4b", "desk:qwen3-4b"]}
  }
}
```

**RAG is local and text-only.** `rag.dir` (default `rag`, relative to the
directory holding `hub.json`) holds one JSON file per vector store, and deleting
a store deletes its file. `POST /v1/rag/ingest` takes a base64-encoded text file
(`file.filename`, `file.content`, optional `file.content_type`) plus
`ingest_options` (`vector_store.vector_store_id` to append, `name` for a new
store, `embedding.model`, optional `chunk_chars` / `chunk_overlap_chars`) and
splits it into chunks of `chunk_chars` runes with overlap. No PDF or image parsing is done.
A hub started without a configuration file has no RAG directory and answers
`503` with `rag_unavailable`. `POST /v1/rag/query` embeds the last user message,
retrieves from `retrieval_config.vector_store_id` (optional `retrieval_config.top_k`,
default 10), optionally reranks (`rerank.enabled`, `rerank.model`, `rerank.top_n`,
default 5), and sends the chat request with numbered excerpts in the system
message; a non-stream answer includes `_hidden_params.search_results` (and
`rerank_results` when rerank ran). `POST /v1/vector_stores/{id}/search` returns
ranked chunks (`query` required, `max_num_results` default 5, capped at 50)
without a chat call.

**Pricing and cost.** `pricing` is USD per million tokens; each finished request
costs `input/1e6 * input_per_mtok + output/1e6 * output_per_mtok`, rounded to six
decimals, with the resolved target id looked up before the requested id. Price
edits never rewrite recorded events. `GET /hub/v1/analytics` adds `cost_usd` and
`cache_hits` totals, `cost_usd` on each model, key and series row, and per-key
limit/used fields (`tpm_limit`, `tpm_used`, `daily_tokens_limit`,
`daily_tokens_used`, `monthly_usd_limit`, `monthly_usd_used`). An unpriced model
costs 0, so a `monthly_usd` cap cannot stop spend on it.

**Response cache.** A present `cache` object enables an in-memory exact-match
cache per model, keyed by the canonical request body (whitespace, key order,
`stream` and `stream_options` ignored) plus target and path. Eligible requests
are non-stream chat with effective temperature 0 (body `temperature` 0, or no
`temperature` while `model_settings.<id>.temperature` is 0), embeddings and
rerank; only those carry `X-Modelmux-Cache: hit|miss`. RAG queries are never
cached. A hit adds no cost and records a cache hit, but its tokens still count
against model and key budgets. Changing the model's cache settings or removing
it clears that model's entries; the cache does not survive a restart.

**Monthly budgets and retention.** `tpm` and `daily_tokens` counters are in
memory. Monthly spend for `monthly_usd` comes from the analytics ledger, which
lives in memory and is appended to the sibling `<config-name>.metrics.jsonl`
when `logging.track_usage` is true (the default); a restart rebuilds it from
that file. While any key sets `monthly_usd`, events from the current local
calendar month are kept even when `logging.retention_days` is shorter, so a
restart can still enforce the budget. With `logging.track_usage=false`, monthly
spend is kept in memory only (still enforced live) and the spend accumulated
while it is off is lost on restart. A refused request answers `429` with
`Retry-After` and code `key_tpm_limit`, `key_daily_tokens` or
`key_monthly_budget`.

**Selector strategies and priority.** `pin` always picks `targets[0]`; `warm`
picks the first loaded target, then the first whose backend reports ready, then
`targets[0]`; both ignore priority. `least_busy`, `latency` and `round_robin`
first drop targets that cannot serve the request (unresolvable, outside the
calling key's scope, local while paused, or cooling), then keep only the highest
`priority` group (`model_settings.<id>.priority`, higher first, resolved id
looked up before target id); a lower-priority target is used only when every
higher one is unavailable. In that pool `least_busy` picks the fewest in-flight
requests, `latency` the lowest recent latency (an EWMA over successful answers;
a target needs 5 samples, and the first target wins when none has 5), and
`round_robin` rotates through targets in order. With no eligible target they
fall back to `targets[0]`. Round-robin counters and latency estimates are in
memory and reset on restart.

**Overhead header.** `X-Modelmux-Overhead-Ms` is integer milliseconds from
handler entry to backend handoff on `/v1/chat/completions`, `/v1/messages`,
`/v1/embeddings`, `/v1/rerank`, `/v1/responses` and `/v1/rag/query`; backend
load, queue and generation time are excluded. Definition and benchmark method:
[`docs/benchmarks.md`](benchmarks.md).

## Operator and client routes beyond /v1

These routes exist beside the OpenAI shapes. Each has one trap; that trap is
what the route is for, not a bug to work around.

| route | access | answers |
|:--|:--|:--|
| `POST /v1/responses` | any key | the OpenAI Responses API, forwarded to the backend that serves `model` |
| `POST /v1/rag/ingest` | any key | `{"id":"ingest_…","status":"completed","vector_store_id":"vs_…","file_id":"file_…","chunks":N}` |
| `POST /v1/rag/query` | any key | a chat completion with retrieved excerpts in the system message; non-stream carries `_hidden_params.search_results` |
| `POST /v1/vector_stores/{id}/search` | any key | `{"object":"vector_store.search_results.page","search_query":[…],"data":[…],"has_more":false,"next_page":null}` |
| `GET /upstream/{backend}/{path...}` | admin | one backend's own server, raw: llama.cpp's `/slots`, Ollama's `/api/ps` |
| `POST /hub/v1/models/{id}/unload` | admin | `{"unloaded":"<canonical id>"}` |
| `POST /hub/v1/pause` | admin | `{"paused":true,"unloaded":N}` |
| `POST /hub/v1/resume` | admin | `{"paused":false}` |
| `GET /hub/v1/events` | admin | the `/hub/v1/state` body as server-sent events |
| `POST /hub/v1/inflight/{id}/cancel` | admin | `{"cancelled":"<id>"}` |
| `GET /hub/v1/config/export` | admin | `hub.json` as a download |
| `POST /hub/v1/config/import` | admin | `{"ok":true,"restart_required":true}` |
| `GET /hub/v1/env-check?name=N` | admin | `{"name":"N","found":true}`; never the value |
| `POST /hub/v1/backends` | admin | `{"ok":true}` |
| `POST /hub/v1/backends/test` | admin | the probe of one entry, nothing saved |
| `DELETE /hub/v1/backends/{kind}/{name}` | admin | `{"ok":true}` |
| `POST /hub/v1/auth-mode` | admin | `{"ok":true}` |
| `POST /hub/v1/limits` | admin | `{"ok":true}` |
| `DELETE /hub/v1/limits/{model}` | admin | `{"ok":true}` |
| `DELETE /hub/v1/models/{id}/settings` | admin | `{"ok":true}` |
| `POST /hub/v1/keys/{name}/revoke` | admin | `{"ok":true,"revoked":true}` |
| `POST /hub/v1/maintenance/clear-logs` | admin | `{"ok":true}` |
| `POST /hub/v1/maintenance/clear-cache` | admin | `{"ok":true}` |
| `POST /hub/v1/settings` | admin | `{"ok":true,"restart_required":true}` |
| `POST /hub/v1/gateway` | admin | `{"ok":true}` |
| `POST /hub/v1/models/{id}/settings` | admin | `{"ok":true}` |
| `POST /hub/v1/keys` | admin | `{"ok":true,"restart_required":true}` |
| `POST /hub/v1/keys/generate` | admin | `{"ok":true,"key":"mmx_live_…","record":{…}}` |
| `DELETE /hub/v1/keys/{name}` | admin | `{"ok":true,"restart_required":true}` |
| `POST /hub/v1/routes` | admin | `{"ok":true,"restart_required":true}` |
| `DELETE /hub/v1/routes/{model}` | admin | `{"ok":true,"restart_required":true}` |
| `POST /hub/v1/selectors` | admin | `{"ok":true,"restart_required":true}` |
| `DELETE /hub/v1/selectors/{name}` | admin | `{"ok":true,"restart_required":true}` |
| `GET /hub/v1/rag/stores` | admin | `{"stores":[…]}` |
| `GET /hub/v1/rag/stores/{id}` | admin | one store with `files[]`, `chunks` and `bytes` |
| `DELETE /hub/v1/rag/stores/{id}` | admin | `{"deleted":"<id>"}` |

- `POST /v1/responses` is a passthrough only. The id is resolved and its
  concurrency slot taken as for chat, but the body and the answer are not
  translated, so a backend that cannot forward this shape (Anthropic, Google)
  answers `501` instead of a guess. A route's first candidate answers; there is
  no fallback.
- `GET /upstream/{backend}/{path...}` never loads a model. A llama.cpp model is
  reported at its configured port whether or not it is running, so
  `/upstream/gpu/<model id>/slots` on a stopped model is `502` saying it is not
  loaded — that is the observation, not a failure to fix. For llama.cpp the
  model id is the first path segment because each model has its own port;
  Ollama and a node take the whole path. A path that climbs out (`..`) is `400`.
- `POST /hub/v1/models/{id}/unload` stops the model's process now, with the
  graceful stop, and cancels its idle timer. An operator unload is a decision:
  requests in flight on that model are stopped anyway and their callers see the
  proxy error. A second unload is `404`, an Ollama or node id is `501` (the hub
  does not own those processes), and an alias is accepted and answered with the
  canonical id.
- `POST /hub/v1/pause` is the maintenance switch. It sets the paused flag, then
  stops every model on this machine that owns a process (`llamacpp`, through
  the same unload) and answers how many it stopped; `POST /hub/v1/resume`
  clears the flag. A paused hub still serves cloud and node candidates, so a
  declared backup keeps answering; only a request whose whole chain is local is
  answered `503` with `"code":"paused"` and a message naming
  `POST /hub/v1/resume`. `/hub/v1/state` reports `"paused": true|false` either
  way.
- `/hub/v1/state` says what each model and backend is doing. A model carries
  `status` while it is not simply idle or loaded: `phase` is `waiting` (for
  memory another model holds), `loading`, `stopping` or `failed`, with
  `elapsed_ms`, `last_load_ms`, and `progress` (0–1) only when the model server
  reports one; stock `llama-server` does not. A failed model carries `code`:
  `port_busy`, `no_memory`, `exited`, `crashed`, `timeout` or `start_failed`;
  the next request for it tries again. A backend carries `online` and, when it
  is not, `problem.code`: `timeout`, `refused`, `dns`, `unauthorized` or
  `error`. The error text itself, `detail`, is sent to an admin only.
- A backend that does not answer delays a request for another backend's model by
  at most 3 s the first time and 250 ms after that; most requests do not wait at
  all, and the backend is used again as soon as it answers.
- `GET /hub/v1/events` is the state route as SSE: one `event: state` frame with
  the same JSON on connect, then a frame only when that JSON changes (compared
  by SHA-256), and a `: ping` comment every 15 s so a proxy does not close an
  idle connection. There is no replay: a reconnecting client gets the current
  state, which is all a snapshot is.
- `POST /hub/v1/settings`, `/hub/v1/keys`, `/hub/v1/routes` and
  `/hub/v1/selectors` (with their `DELETE` forms) write the same `hub.json`
  through the same validate, build and atomic save as a backend edit, and
  answer `restart_required: true`. Only the listener and a key read from the
  environment (`token_env`) really wait for that restart; routes and selectors
  are used from the next request. `POST /hub/v1/settings` takes `bind`,
  `token_env`, `tls_cert`, `tls_key` and `allow_plaintext`; the key body is a
  `keys[]` entry (`token_env`, never a token; it also accepts `tpm`,
  `daily_tokens` and `monthly_usd`), the route body a `routes[]` entry, and the
  selector body `{"name","strategy","targets"}`. `POST /hub/v1/keys/generate`
  mints a random `mmx_live_…` key, stores only its hash and prefix, returns the
  raw key once, and takes the same limit fields (`rpm`, `daily_requests`,
  `tpm`, `daily_tokens`, `monthly_usd`). A delete of a name the file does not
  hold is `404` (`no_such_key`, `no_such_route`, `no_such_selector`). A write
  that would leave the hub asking for keys with no `admin` key is `409`
  `no_admin_key`: the first key of an open hub must carry `admin`.
- `POST /hub/v1/gateway` applies live and answers `{"ok":true}`; it accepts
  `api_format`, `enable_openai`, `enable_anthropic`, `cors_origins`,
  `gateway`, `logging` and `rag`. `POST /hub/v1/models/{id}/settings` also
  applies live and takes `enabled`, `aliases`, `max_context`, `temperature`,
  `max_tokens`, `priority`, `pricing`, `cache` and `limit`. `GET /hub/v1/config`
  returns the effective `rag` section with defaults filled, plus `keys`,
  `model_settings` and `selectors`.
- `GET /hub/v1/analytics?range=24h|7d|30d|all` (any valid key) returns the
  usage summary with `cost_usd`, `cache_hits`, per-model/key/series `cost_usd`,
  and the per-key limits and usage counters (`tpm_limit`, `tpm_used`,
  `daily_tokens_limit`, `daily_tokens_used`, `monthly_usd_limit`,
  `monthly_usd_used`).
- The RAG endpoints use the local store beside `hub.json`. `POST /v1/rag/query`
  and `POST /v1/vector_stores/{id}/search` require the store's embedding model
  to resolve; ingest takes the model from `ingest_options.embedding.model` or
  `rag.default_embedding_model`. The admin store routes list, show and delete
  stores (`no_such_store` is `404`).
- `POST /hub/v1/inflight/{id}/cancel` stops one request and answers
  `{"cancelled":"<id>"}`. The id is `<model>-<n>`, listed in
  `GET /hub/v1/running` under that model's `ids` and in the request log line; a
  `/` in the model id becomes `_` so the id stays one path segment. Ids die
  with the process: one from before a restart is `404` with
  `inflight_not_found`, and so is a second cancel of the same id. Only
  `/v1/chat/completions`, `/v1/embeddings`, `/v1/rerank` and `/v1/responses` are
  tracked; admin routes and `/upstream` are the operator's own calls.

Three read routes report on a hub that is running, all with any valid key:
`GET /hub/v1/running` (each model's `loaded`, `inflight`, `limit` and the live
`ids` a request can be cancelled by),
`GET /hub/v1/logs?limit=N` (the last N hub log lines as text, default 200, at
most 1000) and `GET /hub/v1/metrics` (Prometheus text:
`modelmux_requests_total`, `modelmux_concurrency_inflight`,
`modelmux_concurrency_rejected_total`).

## Errors, verbatim, and what to do

`validate`, `doctor` and `serve` speak these sentences; the fix is the right
column.

| message | fix |
|:--|:--|
| `bind "x": … missing port in address` | `host:port`, e.g. `127.0.0.1:11435` |
| `bind "0.0.0.0:11435" is not loopback and no tls_cert/tls_key is set` | add TLS, or `allow_plaintext` behind a tunnel |
| `tls_cert and tls_key must be set together` | both or neither |
| `backend name "x" is used by both ollama and node` | names are one namespace; rename one |
| `ollama "x": prefix "y" must look like "desk:"` | a prefix ends in `:` |
| `prefix "desk:" is used by both …` | prefixes are unique |
| `ollama "x": base_url "y" is not an http(s) URL` | scheme and host are required |
| `llamacpp "x": binary is empty` | set `binary` |
| `llamacpp "x": idle_timeout: … invalid duration` | Go duration: `15m`, `2m`, `90s` |
| `llamacpp "x" has no models` | at least one model entry |
| `llamacpp "x": model id "y" is not a model id` | see the shape above |
| `model id "m" is configured twice (gpu and cpu)` | model ids are unique across the file |
| `model "m": path is empty` | set the GGUF path |
| `model "m": port 70000 out of range` | 1–65535 |
| `port 18080 is used by both "a" and "b"` | one port per model, across the file |
| `port 18080 is held by another program; …` (hub log, when the model starts) | stop that program or change the model's `port`; the hub never sends requests to a server it did not start |
| `llamacpp "gpu": model "m" declares ram_mb 20000, more than budget_mb 16000` | lower `ram_mb` or raise the budget |
| `model "m": env key "BAD KEY" must match ^[A-Za-z_][A-Za-z0-9_]*$` | a shell-style variable name |
| `model "m": check_path "/../x" must not hold ..` | an absolute path inside the server, with no traversal |
| `model "m": alias "q" is another model's id` | an alias may not be a model id, and two models cannot share one |
| `model "m": capability "tools" must be chat, embedding, rerank or vision` | declare those four only |
| `openai "x": capability "tools" must be chat, embedding, rerank or vision` | declare those four only |
| `model "m": protect is set but ram_mb is 0: …` | declare `ram_mb`, or drop `protect` |
| `node "desk": base_url "y" is not an http(s) URL` | scheme and host are required |
| `route: model "x" is not a model id` | see the shape above |
| `route "x" is configured twice` | one route per model |
| `route "x": chain is empty` | at least one candidate |
| `route "x": "timeout" is not a trigger (start_failed, http_error, empty_response)` | only those three triggers exist |
| `anthropic "claude": key_env is empty` | name the env var holding the key |
| `anthropic "claude" has no models` | list the model ids the account serves |
| `key "laptop": token_env is empty` | name the env var holding the token |
| `key "laptop": scope has an empty entry` | no blank items in the list |
| `key "laptop": scope "model:qwen?": the pattern holds '?', …` | a `model:` pattern is model-id characters and `*` only |
| `key "laptop": scope "loca" is not local, remote, admin, a backend name, or a model:<glob> pattern` | spell the scope word, or add that backend |
| `key "laptop": tpm must not be negative` | `tpm` is 0 or more |
| `key "laptop": daily_tokens must not be negative` | `daily_tokens` is 0 or more |
| `key "laptop": monthly_usd must not be negative` | `monthly_usd` is 0 or more |
| `key "laptop": monthly_usd must be finite` | a plain number, not NaN or Inf |
| `rag.chunk_chars must be between 128 and 32000` | 128–32000 (0 defaults to 2000) |
| `rag.chunk_overlap_chars must not be negative` | 0 or more |
| `rag.chunk_overlap_chars must be less than chunk_chars` | overlap must stay below the chunk size |
| `rag.max_file_bytes must be between 1024 and 67108864` | 1 KiB–64 MiB (0 defaults to 10 MiB) |
| `rag.default_embedding_model "x" is not a model id` | an id shape the file's models use |
| `model_settings "m": pricing.input_per_mtok must be between 0 and 1000000` | USD per million tokens, 0–1000000 |
| `model_settings "m": pricing.output_per_mtok must be between 0 and 1000000` | USD per million tokens, 0–1000000 |
| `model_settings "m": cache.ttl: …` | a Go duration between `1s` and `24h` |
| `model_settings "m": cache.ttl must be between 1s and 24h` | clamp or widen the TTL |
| `model_settings "m": cache.max_entries must be between 1 and 10000` | 1–10000 |
| `model_settings "m": cache.max_bytes must be between 1024 and 1073741824` | 1 KiB–1 GiB |
| `selector "fast": strategy is empty; it must be pin, warm, least_busy, latency, or round_robin` | name one of the five strategies |
| `selector "fast": strategy "y" must be pin, warm, least_busy, latency, or round_robin` | use one of the five strategies |
| `selector "fast": target "x" is not a model id or alias this file configures; …` | fix the id; for an `openai` entry give it a `prefix`, or list the model in `models` |
| `selector "fast": target "a" is on this machine and "b" is remote; …` | keep the targets on one side, or use a route with an `on` list |
| `no backends configured` | add at least one |

These only appear when something starts:

| message | fix |
|:--|:--|
| `key "laptop": LAPTOP_TOKEN is empty` | export it in the environment of the hub |
| `anthropic "claude": ANTHROPIC_API_KEY is empty` | same, for the provider key |
| `bind "0.0.0.0:11435" is not loopback and MODELMUX_TOKEN is empty: refusing to serve without a token` | set the token, or bind loopback |
| `no backend is usable: check the model paths in the configuration` | every GGUF is missing; fix the paths |
| `addr "0.0.0.0:11435" is not loopback and auth_mode is "none": refusing to serve the network without a key` | set `auth_mode` to `api_key`, or drop `-addr` |

These are the HTTP refusals callers branch on (OpenAI-shaped error body:
`error.type` / `error.code` / `error.message`):

| code | status | when / fix |
|:--|:--|:--|
| `untrusted_host` | 403 | hub without a key reached under a foreign host name; add it to `cors_origins` or require a key |
| `cross_site` | 403 | hub without a key called from another website; add the origin to `cors_origins` or require a key |
| `no_admin_key` | 409 | the write would lock everyone out; create a key with `admin` first |
| `key_tpm_limit` | 429 | key reached its `keys[].tpm` 60-second window; `Retry-After` is seconds until room frees |
| `key_daily_tokens` | 429 | key reached its `keys[].daily_tokens` for the local day; `Retry-After` is seconds until local midnight |
| `key_monthly_budget` | 429 | key reached its `keys[].monthly_usd` spend for the local month (needs `pricing`); `Retry-After` is seconds until the next local month |
| `rag_unavailable` | 503 | the hub runs without a configuration file, so no RAG directory |
| `no_such_store` | 404 | vector store id is malformed or unknown |
| `bad_rag_file` | 400 | filename missing/unsafe, content not base64, empty, over `rag.max_file_bytes`, or no text |
| `embedding_model_required` | 400 | no embedding model on the request or in `rag.default_embedding_model`, or the store has none |
| `not_an_embedding_model` | 400 | the model does not serve embeddings |
| `not_a_rerank_model` | 400 | the model named for rerank does not serve rerank |
| `vector_store_required` | 400 | `retrieval_config.vector_store_id` missing, not a string, or `retrieval_config` absent |
| `unsupported_field` | 400 | `retrieval_config` is not an object or carries a key other than `vector_store_id`, `top_k`, `custom_llm_provider` |
| `invalid_query` | 400 | `query`/`messages` missing, or the last user message has no text |
| `rag_ingest_failed` | 502/500 | the embedding backend or store write failed |
| `rag_query_failed` | 502/500 | store read/search or embedding failed while answering a query |
| `rag_rerank_failed` | 502 | the rerank backend failed |
| `rag_search_failed` | 502/500 | embedding backend or store read/search failed on vector search |
| `rag_store_failed` | 500 | an admin store read failed |
| `rag_delete_failed` | 500 | an admin store delete failed |

RAG routes reuse the standard refusals too: `invalid_model` (400),
`model_disabled` (403), `model_not_found` (404), `key_scope` (403),
`backend_unreachable` (502), `daily_limit` (429), `paused` (503),
`streaming_disabled` (400), `body_too_large` (413), `body_unreadable` (400)
and `invalid_json` (400).

## Recipes

**Ollama on this machine.** `init` already does it. If Ollama listens
elsewhere, add an entry with its `base_url`; set `remote: true` when it is
another machine, so a local-only key cannot reach it.

**A GGUF file.** Point `binary` at `llama-server`, add one model with its
`path`, `port`, and measured `ram_mb`; set `budget_mb` to what the machine can
keep resident. `backends test -f entry.json` proves the entry before it is
saved. The first request starts the process; an idle one is stopped after
`idle_timeout`.

**Join another modelmux.** On the serving machine: give the other hub a key
(`keys add -name peer -env PEER_TOKEN -scope local`), set `PEER_TOKEN`, restart.
On this machine: a `node` entry with that value in its `key_env`, then a key
for the client with `scope` including `remote` (or the node's backend name).
A client whose key is local-only will not see the node's models — by design.
A route that may fall back to `desk:…` needs `on` filled in, because empty
means never.

**Cloud as a backup.** Put the provider key in the environment, add the entry,
and end a route chain with `claude:claude-sonnet-4-5` / `gemini:…`. Only then
can a prompt leave this machine. `daily_requests` on the client key caps that
spend; `rpm` caps the pace.

**Rotate a key.** Put the new value in a new environment variable, add the key
with the same `-name` (it replaces), restart the hub with both variables set,
move the client, then remove the old variable and `keys rm -name …` if the key
is gone.

**Move the hub to the network.** `bind` to the interface, add `tls_cert` and
`tls_key`, set `token_env`, add one key per client with the narrowest scope,
`validate`, `doctor`, restart. A non-loopback bind without TLS is refused
before it serves anything.

**Diagnose "no models".** `validate` (file), `doctor` (machine), `status`
(hub), `models` (what this key sees). A local-only key does not see remote
backends, loaded models show `loaded: true`, and a model both backends claim is
reported as a conflict with the first keeping the id.

## What the CLI will not do

- Download a model (`ollama pull`, `-hf`, `lms get` already do).
- Start or stop Ollama, or write a TLS certificate.
- Change keys or routes on a running hub — that is a restart by design, because
  their values are read when the process starts.
- Add API routes of its own: it calls the same `/hub/v1/*` routes the page
  calls, and `/v1/*` the clients call.
