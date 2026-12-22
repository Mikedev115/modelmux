# Security

modelmux is a proxy that holds credentials — the keys clients present, and the
API keys of any cloud provider in `hub.json`. It runs on one machine and is
reached over the network by people or programs the owner chose. This file says
what it defends against, what it deliberately does not, and how to configure it
without leaving a door open.

## Threat model

What is worth protecting, in this order:

1. **The provider keys** in this machine's environment. Leaking one spends the
   owner's money and can be used from anywhere.
2. **What a request contains.** A prompt may be a client's document. It may
   leave this machine only along a route the owner wrote down.
3. **The machine the hub runs on.** It must not be made to start processes,
   read files, or fetch addresses on behalf of a caller.
4. **The hub's availability.** A busy or hostile client must not be able to
   stop the owner from using it.

Who can reach it: by default nobody but this machine. The moment `bind` is a
network address the hub serves the local network, so every measure below is
about that case.

## Layers

### Transport

A key over plain TCP on a network is a key anyone on that network can read.

- `tls_cert` and `tls_key` turn the listener into HTTPS (`crypto/tls`, no
  dependency). Both must be given together.
- A `bind` that is not loopback and has no TLS is **refused at load**:
  `bind "0.0.0.0:11435" is not loopback and no tls_cert/tls_key is set`.
- `allow_plaintext: true` is the only way to accept that, and it exists for a
  VPN where the tunnel already encrypts. It prints a warning at startup, every
  time.

```json
{ "bind": "0.0.0.0:11435", "tls_cert": "C:/certs/hub.pem", "tls_key": "C:/certs/hub-key.pem" }
```

A certificate for a LAN address is normally self-signed; clients then need to
trust it (`curl --cacert`, or the certificate in the system store).

### Keys

- Every key is a bearer in `Authorization`. It is compared in constant time
  against every configured key, and a refusal says only that it is not
  admitted.
- A key carries a **scope**: `local` (anything not marked remote), `remote`, or
  a backend name. Empty scope is local only — the default must not be the one
  that spends money off this machine.
- `admin` in `scope` is a separate permission, not a reach: it lets that key
  rewrite `hub.json` from the Backends page. Everything that key may talk to is
  still decided by the rest of its scope.
- `rpm` caps chat requests a minute; reads (state, models) have their own
  generous ceiling so a polling page cannot spend a client's chat budget.
- `daily_requests` caps what a key may send to backends off this machine in a
  local day. A route that may fall back to a remote candidate counts, because
  that is the path a prompt takes when it leaves.
- Wrong keys are counted per address: ten failures inside a minute block that
  address with `429` and `Retry-After`. One good key forgets the count.
- The single `token_env` token still works and is treated as a key named
  `default` limited to local backends. It carries `admin`, because it is this
  machine's own token and guarding it is what makes the page's write route
  reachable only by the operator.

Keys live in environment variables named by `token_env`, so `hub.json` stays
safe to copy. Rotating a key means restarting the hub — there is no revocation
while it runs.

### The command line

The `modelmux` binary is also the configuration tool, and it is a local tool:
it reads and writes `hub.json` with the permission of the person running it,
and it calls the hub's admin routes for a live backend change. It adds no
network surface of its own.

- It never prints a token, never takes one from a file, and finds one from the
  environment the configuration names. `-token` exists but puts the value in
  the process list and in shell history; the environment is the intended path.
- A live change goes through the same admin routes the Backends page uses, so a
  key without `admin` cannot make it, and a hub with no keys on loopback lets
  this machine make it.
- A TLS hub on loopback is trusted even with a self-signed certificate, because
  it is this machine talking to itself. A hub on another machine must present a
  certificate the system trusts; the CLI offers no way to skip that check.

### What leaves the machine

- Provider keys are read from this machine's environment and never sent to a
  client. A client's `Authorization` stops at the hub; the hub signs the
  provider request itself.
- A request leaves only along a route whose `on` list is non-empty, and only
  before the first byte: once a backend starts answering, the choice is final.
- The startup warning names any route that may send a request to a remote
  backend.

### Audit

One line per chat request goes to the log:

```
msg=request key=laptop model=qwen3-14b served_as=gpu:qwen3-14b-q4 backend=gpu status=200 ms=24119 req_bytes=98
```

It carries the key's **name** and never its value, the route, the backend, the
upstream status, the duration and the request size. Prompt text is never
logged. Refused logins log the address and `reason=invalid_token`, and nothing
else.

Logs are this process's stdout — the hub keeps no database of its own.

### Data from nodes

A node is another machine, and its answer is data from outside:

- A model id must match the hub's own id shape, or it is dropped with a warning.
- Context length, size and quantisation strings are clamped before they are
  repeated to a client or written to a page.
- At most 500 models are accepted from one node.
- State from a node is marked `remote` in `/hub/v1/state`, and the UI labels it,
  because nothing here can verify it.

### The web UI

- The page is public and carries no data. Every value comes from an authorised
  call, so a stranger who opens `http://hub/` sees an empty shell and a key
  prompt.
- The key typed into the page lives in that tab's `sessionStorage` — not in
  cookies (which a browser would attach to any cross-site request) and not in
  `localStorage`. Closing the tab forgets it; *forget* clears it sooner.
- `Content-Security-Policy: default-src 'none'; script-src 'self'; …` — no
  inline script, no inline style, no outside origin. There is therefore no
  HTML injection to steal a key with, and every value from a backend is written
  as a text node.
- `Referrer-Policy: no-referrer`, `Cross-Origin-Opener-Policy: same-origin`,
  `Cross-Origin-Resource-Policy: same-origin`, `Permissions-Policy` with
  camera, microphone and geolocation off, `X-Robots-Tag: noindex`.
- Embedded assets are served `Cache-Control: no-store`: an upgraded binary must
  not run last version's script.
- Changing the configuration from the page needs `admin`. On a hub with no keys
  the write is allowed only from a loopback address; with keys, only a key whose
  scope says `admin`. The body is capped at 1 MiB and goes through the same
  validation a start does, and the new backends are built before the file is
  replaced — a change that cannot work leaves the hub serving what it served.
- A hub that asks for no key refuses other websites. Loopback is the only
  credential there, and a browser lends it to every page it opens, so a request
  whose `Host` is not this machine's own name (`untrusted_host`, DNS rebinding)
  or whose `Origin` is another site (`cross_site`) is a 403. Name an origin in
  `cors_origins` to admit it; `*` opens the model routes only, never the admin
  ones. A hub that asks for a key does not need this: a browser never attaches
  the key by itself.
- `auth_mode: "none"` holds only while the listener is loopback. `-addr` with
  another address is refused at start, and turning auth off from the page does
  not open a listener that already reaches the network.
- A write that would leave a hub asking for keys with no `admin` key is refused
  (`no_admin_key`).

### Requests and inputs

- Bodies are capped at 64 MiB before they are parsed.
- A model id from a client is checked against a fixed shape before it is used
  as a lookup key or written to a log line, and never reaches a command line:
  llama-server arguments come from `hub.json` only.
- `/hub/v1/state` carries no token, no file path and no secret.
- `/healthz` answers `ok` without a key, and nothing else.

## Deliberately not here

- **User accounts, OAuth, RBAC.** A key is a bearer, not an identity. If several
  people must be told apart, give each a key and read the audit line.
- **Login rate limiting per account.** There are no accounts; the address guard
  is the whole of it. Behind a reverse proxy every caller looks like the proxy,
  which is why `X-Forwarded-For` is not read.
- **Certificate management.** No ACME, no rotation: point `tls_cert` at a file
  and renew it out of band.
- **Persistent audit.** No database, no retention policy; whatever collects the
  process's stdout has it.
- **Hardening the machine.** A hub on a hostile host is lost with the host.

## Reporting

Found a hole? Open an issue at
`https://github.com/Mikedev115/modelmux/issues` — no separate address.
