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
                      "port": 18080, "ctx": 16384, "ngl": 99, "ram_mb": 12000}]}}
```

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

## `hub.json` field reference

Defaults are what `Normalize` writes when the field is left out.

| field | type | default | rule |
|:--|:--|:--|:--|
| `bind` | string | `127.0.0.1:11435` | `host:port`; not loopback requires TLS |
| `token_env` | string | `MODELMUX_TOKEN` | env holding the single token; that token counts as an admin key named `default` |
| `tls_cert`, `tls_key` | string | — | both or neither; turns the listener into HTTPS |
| `allow_plaintext` | bool | `false` | a non-loopback bind without TLS, only behind a tunnel that already encrypts; warns at every start |
| `ollama[].name` | string | — | required; one name across all kinds |
| `ollama[].base_url` | string | `http://127.0.0.1:11434` | http(s) |
| `ollama[].prefix` | string | `""` | must look like `"desk:"`; unique |
| `ollama[].remote` | bool | `false` | true = another machine; a local-only key cannot reach it |
| `llamacpp[].name` | string | — | required; unique |
| `llamacpp[].binary` | string | — | required; the `llama-server` path |
| `llamacpp[].idle_timeout` | string | `15m` | Go duration; the process is stopped after this long with no request |
| `llamacpp[].start_timeout` | string | `2m` | Go duration; killed when `/health` does not answer in time |
| `llamacpp[].budget_mb` | int | `0` | 0 = no cap; caps what this backend keeps resident |
| `llamacpp[].models[].id` | string | — | model-id shape, unique across the file |
| `llamacpp[].models[].path` | string | — | required; a missing file is dropped at build and reported by `doctor` |
| `llamacpp[].models[].port` | int | — | 1–65535, unique across the file |
| `llamacpp[].models[].ctx` | int | 0 | passed to `llama-server` as `-c` when set |
| `llamacpp[].models[].ngl` | int | 0 | GPU layers |
| `llamacpp[].models[].ram_mb` | int | 0 | declared, not detected; must not exceed `budget_mb` when a budget is set |
| `llamacpp[].models[].args` | []string | — | extra `llama-server` arguments, one per element |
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
| `routes[].model` | string | — | model id a client asks for; unique |
| `routes[].chain` | []string | — | non-empty; candidate model ids in order |
| `routes[].on` | []string | `[]` | `start_failed`, `http_error`; empty = never |
| `keys[].name` | string | — | required; unique |
| `keys[].token_env` | string | — | required; env holding the token |
| `keys[].scope` | []string | `[]` | `local`, `remote`, `admin`, or backend names; empty = local only |
| `keys[].rpm` | int | `0` | chat requests a minute; 0 = no cap |
| `keys[].daily_requests` | int | `0` | requests a day to backends off this machine; 0 = no cap |

Model ids match `^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,127}$` and may not contain
`..`. Prefixes match `^[A-Za-z0-9][A-Za-z0-9._-]*:$`.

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
| `node "desk": base_url "y" is not an http(s) URL` | scheme and host are required |
| `route: model "x" is not a model id` | see the shape above |
| `route "x" is configured twice` | one route per model |
| `route "x": chain is empty` | at least one candidate |
| `route "x": "timeout" is not a trigger (start_failed, http_error)` | only those two triggers exist |
| `anthropic "claude": key_env is empty` | name the env var holding the key |
| `anthropic "claude" has no models` | list the model ids the account serves |
| `key "laptop": token_env is empty` | name the env var holding the token |
| `key "laptop": scope has an empty entry` | no blank items in the list |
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
