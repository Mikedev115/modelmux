# modelmux command line

One binary is both the hub and the tool that configures it. Every command is
safe to run non-interactively: `-json` puts one object on stdout, errors leave
a code the caller branches on, and nothing else is written to stdout, so a
program (or an agent) never has to parse a log line.

`serve` is the default when no command is given, so `modelmux -config hub.json`
still starts the hub exactly as it did before.

## Global behaviour

| flag | meaning |
|:--|:--|
| `-config path` | configuration file; default `$MODELMUX_CONFIG`, else `hub.json` |
| `-json` | print one JSON object on stdout |
| `-url url` | the hub to talk to; default is `bind` from the configuration (`https` when it serves TLS) |
| `-token t` | bearer token for the hub; by default it is found in the environment (see below) |
| `-offline` | `backends add/rm/test`: use the file (or a local probe) even when a hub is answering |

A wildcard bind (`0.0.0.0`, `::`, `:port`) is reached at `127.0.0.1`, because
that is the only address this process can call itself on.

### The token is read, never written

`hub.json` holds no secret. The hub reads its token from the variable named by
`token_env` (default `MODELMUX_TOKEN`), and each `keys[]` entry names its own
variable. The CLI finds a token in this order:

1. `-token`
2. the environment variable named by `token_env`
3. the environment variable of a key whose `scope` contains `admin`
4. the environment variable of any key

`-token` puts a secret in the process list and in shell history; prefer the
environment. A hub with no keys on loopback needs no token at all.

### Exit codes

| code | meaning |
|:--:|:--|
| 0 | the command succeeded |
| 1 | it ran and did not succeed: a hub did not answer, a probe failed, a write failed |
| 2 | the command line is wrong (unknown command or flag, a missing required flag) |
| 3 | the configuration is invalid, or the hub refused it as a configuration change |
| 4 | the hub refused the credential (401/403) |

### JSON envelope

Success:

```json
{"ok": true, "path": "hub.json", "...": "command-specific fields"}
```

Failure, with the same exit code:

```json
{"ok": false, "error": {"code": "invalid_config", "message": "bind \"x\": …"}}
```

`doctor` is the one command whose `ok` is its verdict rather than "the command
ran": it also carries `"healthy": false` and the report, because a failed
diagnosis is still a diagnosis a caller wants to read.

## Commands

### `modelmux [serve]`

Starts the hub and serves until Ctrl-C or a signal.

```
modelmux [-config hub.json] [-addr host:port] [-version]
```

`-addr` overrides `bind` for this run only; it is not written to the file, and
a non-loopback address is refused while `auth_mode` is `none`. A
positional argument is refused rather than ignored, so
`modelmux -config hub.json backends list` cannot silently start a hub instead
of editing one.

### `modelmux init`

Writes the smallest configuration that starts: this machine's Ollama at its
default address.

```
modelmux init [-config hub.json] [-bind host:port] [-force] [-json]
```

It refuses an existing file without `-force`, validates the configuration
before writing, and loads the written file back before reporting success. A
bind that cannot serve (for example a network address with no TLS) is refused
and leaves no file behind.

### `modelmux validate`

The file check: schema, defaults, duplicates, prefixes, ports, routes. It does
not read the environment and does not touch a hub.

```
modelmux validate [-config hub.json] [-json]
```

```json
{"ok": true, "path": "hub.json", "bind": "127.0.0.1:11435", "backends": 1, "warnings": []}
```

Exit 3 on an invalid file, exit 1 with `no_config_file` when it is not there.

### `modelmux schema`

The shape `hub.json` accepts, as a JSON Schema (draft-07), generated from the
same structs the decoder reads. It needs no configuration file and no
environment, so it answers the same on a machine that has never run a hub.

```
modelmux schema [-json]
```

`-json` is accepted and implied: the output is JSON either way, and it is the
only thing written to stdout. Every object carries `additionalProperties:
false`, which is what `Load` enforces, and each named shape is under `$defs`.
Exit 0.

### `modelmux doctor`

The machine check: does this configuration build the backends it declares, on
this machine, with this environment, and does each one answer?

```
modelmux doctor [-config hub.json] [-probe] [-json]
```

```json
{"ok": true, "healthy": true, "path": "hub.json", "bind": "127.0.0.1:11435",
 "backends": [{"name": "local", "remote": false, "ok": true, "models": 10, "latency_ms": 116}],
 "missing": [], "warnings": []}
```

- `-probe=false` builds the backends but does not ask them for models.
- `missing` lists configured GGUFs that are not on disk. `hub.Build` drops such
  a model with only a log line, so doctor checks the files itself; they are
  reported, not counted as a failure, because the rest of the hub still starts.
- Unhealthy prints the report and exits 1 with `"code": "unhealthy"`.

### `modelmux path`

```
modelmux path add|remove [folder] [-json]
```

Windows only: puts the folder this `modelmux.exe` lives in (or the folder
named) on or off the **user** PATH. It writes `HKCU\Environment\Path`
straight through the registry as `REG_EXPAND_SZ` without expanding `%VARS%`,
then tells running programs the environment changed. No elevation, and the
machine PATH is never touched. The Windows installer runs `path add` after
copying the files and the uninstaller runs `path remove` before deleting
them; someone who unpacked a zip can run it by hand. A folder already on PATH
is moved to the end once instead of being duplicated.

On other platforms it exits 1 with a message: the Linux `.deb` puts `modelmux`
in `/usr/bin`.

### `modelmux backends`

```
modelmux backends list [-config hub.json] [-json]
modelmux backends add  -f entry.json|-  [-offline] [-url] [-token] [-json]
modelmux backends rm   -kind K -name N [-offline] [-url] [-token] [-json]
modelmux backends test -f entry.json|-  [-offline] [-url] [-token] [-json]
```

An entry is the same object the admin API takes, so one shape works for both:

```json
{"kind": "ollama", "spec": {"name": "local", "base_url": "http://127.0.0.1:11434"}}
```

Copy-paste examples for every kind are in `docs/agents.md`. `add` replaces the
entry with the same name, whatever its kind.

`list` reads the file, not the hub: the file is what the next start serves.

`add` and `rm` apply through the running hub when it answers at `-url` or the
configuration's bind, using the same admin routes the Backends page uses, so a
change takes effect without a restart. When no hub answers, the file is edited
instead, and `restart_required` tells the caller whether a hub was running.

If the hub refuses the credential, the file is **not** touched: exit 4, and the
message names `-offline` for a caller that meant to edit the file. If the hub
refuses the change (invalid entry, the last backend, no such backend), its code
comes back unchanged — `invalid_config`, `last_backend`, `no_such_backend` —
with exit 3.

`test` probes one entry without saving it. It runs through the hub when one
answers (the environment the hub actually uses), otherwise in this process.
`checked` is `"models"` for backends that list their own models, and
`"config"` for Anthropic and Google, where the probe proves the entry and the
environment key, not the account's reachability.

### `modelmux keys`

```
modelmux keys list [-config hub.json] [-json]
modelmux keys add -name N -env ENV [-scope a,b] [-rpm N] [-daily N] [-tpm N] [-daily-tokens N] [-monthly-usd X] [-config hub.json] [-json]
modelmux keys rm -name N [-config hub.json] [-json]
```

`-scope` is a comma list of `local`, `remote`, `admin`, backend names, or
`model:<glob>` patterns (`*` inside one `/` segment, `**` across them); empty
is local only. `-rpm` caps chat requests a minute, `-daily` caps requests a
day to backends off this machine, `-tpm` caps tokens a minute,
`-daily-tokens` caps tokens per local calendar day, and `-monthly-usd` caps
USD spend per local calendar month; 0 is no cap for each. A negative `-tpm`
or `-daily-tokens`, or a negative/non-finite `-monthly-usd`, is refused as a
usage error. Adding the same name replaces that key, which is how a rotation
is written down.

`keys list` prints `tpm=`, `daily_tokens=` and `monthly_usd=` after the other
fields only when they are greater than zero:

```
capped  env=CAPPED_TOKEN  scope=local  rpm=10  daily=20  tpm=120000  daily_tokens=2500000  monthly_usd=12.5
```

Keys are read from the environment when the hub starts, so these commands edit
the file and report `restart_required` when a hub is answering. The token value
is never an argument and never lands in `hub.json`.

### `modelmux routes`

```
modelmux routes list [-config hub.json] [-json]
modelmux routes add -model M -chain a,b,c [-on start_failed,http_error] [-config hub.json] [-json]
modelmux routes rm -model M [-config hub.json] [-json]
```

`-on` lists what may move a request to the next candidate: `start_failed` (the
backend could not start or refused the connection) and `http_error` (a non-200
before the first byte). Empty is the default and means **never**: a request
leaves this machine only along a route that says so.

Routes are read when the hub starts, so the answer carries `restart_required`.

### `modelmux status`

What the running hub serves right now, from `/hub/v1/state`.

```
modelmux status [-config hub.json] [-url url] [-token t] [-json]
```

```json
{"ok": true, "state": {"machine": {"hostname": "desk", "version": "0.5.0"}, "backends": [], "models": []}}
```

Text mode prints one line per backend and per model, with `offline (refused)`,
`loading 40%` or `failed (port_busy)` where that is what it is doing. Exit 1 with
`unreachable` when nothing answers.

### `modelmux models`

What a client sees, from `/v1/models`, with the ids and prefixes that client's
key may reach.

```
modelmux models [-config hub.json] [-url url] [-token t] [-json]
```

## Live edits and the file

Three rules cover every case:

1. **Backends** can be applied to a running hub (the page already does this),
   so `backends add` / `backends rm` use the hub when one answers, and say
   `"applied": "live"`. The hub rewrites its own `hub.json` as it applies the
   change.
2. **Keys and routes** are read at start, and a key's token comes from the
   serving process's environment. They are written to the file and reported
   with `restart_required`.
3. **While a hub runs, the hub's memory is the truth.** A save from the CLI or
   the page writes that memory back to `hub.json`. Editing `hub.json` by hand
   while the hub runs is a change the next save will overwrite. Edit through
   the CLI or the page, or stop the hub first.

## TLS hubs

When the configuration sets `tls_cert`, the CLI talks `https` to `bind`. A
self-signed certificate is accepted only when the host is loopback — the hub is
this machine talking to itself. A hub on another machine must present a
certificate the system trusts; the CLI uses the system's roots and does not
have a `-insecure` flag.

## Error codes

| code | exit | meaning |
|:--|:--:|:--|
| `usage` | 2 | a flag or argument is missing or wrong |
| `exists` | 1 | `init` would overwrite a file |
| `no_config_file` | 1 | the file is not there |
| `invalid_config` | 3 | the file, or the change, does not pass `Normalize` |
| `bad_entry` | 3 | the entry is not `{"kind","spec"}` or cannot be read |
| `write_failed` | 1 | the file could not be written |
| `unreachable` | 1 | no hub answered |
| `auth_required` | 4 | the hub refused the credential |
| `hub_refused` | 1 | the hub refused for another reason; its own code is used when it sends one |
| `last_backend` | 3 | the change would leave the hub with nothing to serve |
| `no_such_backend` | 3 | `rm` names an entry the configuration does not hold |
| `no_such_key` | 3 | `keys rm` names a key that is not configured |
| `no_such_route` | 3 | `routes rm` names a route that is not configured |
| `probe_failed` | 1 | `backends test` could not build or reach the entry |
| `unhealthy` | 1 | `doctor` found a failure |

## Building

```
go build -o modelmux ./cmd/modelmux
go vet ./...
go test ./...
```

Release binaries are built for five targets by `.github/workflows/build.yml`
and attached to a `v*` tag with `SHA256SUMS.txt`, together with the Windows
and Linux installers — see [`docs/install.md`](install.md).
