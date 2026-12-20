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
| `openai` | a server that speaks only the OpenAI API — Magnitude, LM Studio, vLLM, an OpenAI-compatible API | `name`, `base_url` = the API root incl. version, such as `http://127.0.0.1:10100/inference/v1`; `key_env` when the server asks for a key, `remote` when another machine runs it |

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

## `hub.json` field reference

Defaults are what `Normalize` writes when the field is left out.

| field | type | default | rule |
|:--|:--|:--|:--|
| `bind` | string | `127.0.0.1:11435` | `host:port`; not loopback requires TLS |
| `token_env` | string | `MODELMUX_TOKEN` | env holding the single token; that token counts as an admin key named `default` |
| `auth_mode` | string | `""` | `none` (No-Auth, allowed on loopback only) or `api_key` (require API key on all requests); empty = auto |
| `api_format` | string | `dual` | default client-facing API profile (`dual`, `openai`, or `anthropic`); all configured backends remain pooled in the hub regardless of profile |
| `enable_openai` | bool | `true` | enable or disable OpenAI-compatible endpoints live |
| `enable_anthropic` | bool | `true` | enable or disable Anthropic Messages API (`/v1/messages`) live |
| `cors_origins` | []string | `[]` | allowed CORS origins (`*` or `http(s)` origins), applied live |
| `gateway.request_timeout` | string | `""` | Go duration capping upstream request execution; empty = uncapped |
| `gateway.max_retries` | int | `0` | retries (0–10) on transient upstream connection or 5xx failures |
| `gateway.fallback_policy` | string | `explicit` | `explicit` (routes with `on` only), `local_only` (auto-fallback across local backends), or `fail_fast` (no fallback); requests never leave the machine unless an explicit route declares `on` |
| `gateway.max_concurrent` | int | `0` | global gateway max concurrent requests across all models (0 = unlimited) |
| `gateway.token_saver` | string | `lossless` | trims invisible bytes from tool results before a request reaches a backend: `off`, `lossless` (invisible bytes only), or `safe` (adds the tool-output filters); header `X-Modelmux-Token-Saver: off` skips it for one request |
| `gateway.streaming` | bool | `true` | allow SSE streaming responses on chat and messages endpoints |
| `logging.level` | string | `info` | live logger level (`error`, `warn`, `info`, `debug`) |
| `logging.track_usage` | bool | `true` | record per-model and per-key request/token telemetry |
| `logging.retention_days` | int | `30` | prune stored analytics events older than this many days (0 = keep forever) |
| `model_limits.<id>` | object | `{}` | live per-model caps (`concurrency`, `rpm`, `tpm`, `daily_tokens`; each non-negative, 0 = uncapped) enforced across every backend kind without restart |
| `model_settings.<id>` | object | `{}` | live per-model overrides (`enabled`, `aliases`, `max_context`, `temperature` 0–2, `max_tokens`, `priority`) applied across all backends without restart |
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
| `selectors.<name>` | object | — | a virtual model id a client may ask for; model-id shape, and never a model id or alias already in the file |
| `selectors.<name>.strategy` | string | — | `pin` = always `targets[0]`; `warm` = the first target already loaded, then the first whose backend says it is ready, then `targets[0]` |
| `selectors.<name>.targets` | []string | — | required, non-empty; model ids or aliases this file configures, in preference order |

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

## Operator and client routes beyond /v1

Seven routes exist beside the OpenAI shapes. Each has one trap; that trap is
what the route is for, not a bug to work around.

| route | access | answers |
|:--|:--|:--|
| `POST /v1/responses` | any key | the OpenAI Responses API, forwarded to the backend that serves `model` |
| `GET /upstream/{backend}/{path...}` | admin | one backend's own server, raw: llama.cpp's `/slots`, Ollama's `/api/ps` |
| `POST /hub/v1/models/{id}/unload` | admin | `{"unloaded":"<canonical id>"}` |
| `POST /hub/v1/pause` | admin | `{"paused":true,"unloaded":N}` |
| `POST /hub/v1/resume` | admin | `{"paused":false}` |
| `GET /hub/v1/events` | admin | the `/hub/v1/state` body as server-sent events |
| `POST /hub/v1/inflight/{id}/cancel` | admin | `{"cancelled":"<id>"}` |
| `POST /hub/v1/settings` | admin | `{"ok":true,"restart_required":true}` |
| `POST /hub/v1/keys` | admin | `{"ok":true,"restart_required":true}` |
| `DELETE /hub/v1/keys/{name}` | admin | `{"ok":true,"restart_required":true}` |
| `POST /hub/v1/routes` | admin | `{"ok":true,"restart_required":true}` |
| `DELETE /hub/v1/routes/{model}` | admin | `{"ok":true,"restart_required":true}` |
| `POST /hub/v1/selectors` | admin | `{"ok":true,"restart_required":true}` |
| `DELETE /hub/v1/selectors/{name}` | admin | `{"ok":true,"restart_required":true}` |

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
- `GET /hub/v1/events` is the state route as SSE: one `event: state` frame with
  the same JSON on connect, then a frame only when that JSON changes (compared
  by SHA-256), and a `: ping` comment every 15 s so a proxy does not close an
  idle connection. There is no replay: a reconnecting client gets the current
  state, which is all a snapshot is.
- `POST /hub/v1/settings`, `/hub/v1/keys`, `/hub/v1/routes` and
  `/hub/v1/selectors` (with their `DELETE` forms) write the same `hub.json`
  through the same validate, build and atomic save as a backend edit, and
  answer `restart_required: true`: the running hub reads the listener, keys,
  routes and selectors at start. `POST /hub/v1/settings` takes `bind`,
  `token_env`, `tls_cert`, `tls_key` and `allow_plaintext`; the key body is a
  `keys[]` entry (`token_env`, never a token), the route body a `routes[]`
  entry, and the selector body `{"name","strategy","targets"}`. A delete of a
  name the file does not hold is `404` (`no_such_key`, `no_such_route`,
  `no_such_selector`).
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
| `llamacpp "gpu": model "m" declares ram_mb 20000, more than budget_mb 16000` | lower `ram_mb` or raise the budget |
| `model "m": env key "BAD KEY" must match ^[A-Za-z_][A-Za-z0-9_]*$` | a shell-style variable name |
| `model "m": check_path "/../x" must not hold ..` | an absolute path inside the server, with no traversal |
| `model "m": alias "q" is another model's id` | an alias may not be a model id, and two models cannot share one |
| `model "m": capability "tools" must be chat, embedding, rerank or vision` | declare those four only |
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
| `no backends configured` | add at least one |

These only appear when something starts:

| message | fix |
|:--|:--|
| `key "laptop": LAPTOP_TOKEN is empty` | export it in the environment of the hub |
| `anthropic "claude": ANTHROPIC_API_KEY is empty` | same, for the provider key |
| `bind "0.0.0.0:11435" is not loopback and MODELMUX_TOKEN is empty: refusing to serve without a token` | set the token, or bind loopback |
| `no backend is usable: check the model paths in the configuration` | every GGUF is missing; fix the paths |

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
