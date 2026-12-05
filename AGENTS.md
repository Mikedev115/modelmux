# Working on modelmux

modelmux is one OpenAI-shaped endpoint in front of every model server on a
machine: Ollama, `llama-server` processes it starts itself, other modelmux
nodes, and Anthropic/Google as declared backups. Go, standard library only.

## Build, test, run

```sh
go build -o modelmux ./cmd/modelmux
go vet ./...
go test ./...
./modelmux -config hub.json
```

A tag matching `v*` makes CI build five targets and publish them with
`SHA256SUMS.txt`; every push runs `go vet` and the tests on Linux, macOS and
Windows (`.github/workflows/build.yml`).

## Where things live

| path | holds |
|:--|:--|
| `cmd/modelmux` | `main`, a call into `internal/cli` |
| `internal/cli` | every command, the JSON envelope, exit codes, the hub client |
| `internal/config` | `hub.json` shapes, `Normalize` (the one validator), edits, atomic `Save` |
| `internal/server` | HTTP routes, auth, rate limits, the web UI, admin writes |
| `internal/hub` | configuration → backends; the one place that knows each kind |
| `internal/backend` | one adapter per kind (Ollama, llama.cpp, node, Anthropic, Google) |

The version string is in `internal/cli/cli.go`.

## Rules the code holds to

- `hub.json` never carries a secret: tokens and provider keys are read from the
  environment through `token_env` / `key_env`.
- One validator: a new or changed field gets its rule in `Config.Normalize`,
  a test, and a row in the `hub.json` table in `docs/agents.md`.
- The CLI adds no HTTP route: it calls the admin routes the page calls.
- A request leaves the machine only along a route whose `on` list is non-empty.
- Comments say what breaks without them; no placeholder or mock code.

Command reference: `docs/cli.md`. Configuration playbook for agents:
`docs/agents.md`. Security model: `SECURITY.md`.
