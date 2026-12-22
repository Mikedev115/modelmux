# Benchmarks: hub overhead

This page defines the `X-Modelmux-Overhead-Ms` response header, shows how to
measure it with `cmd/bench` against a mock backend, and reports one real run on
this machine. The numbers here are gateway overhead on a mock backend, not
model performance.

## What `X-Modelmux-Overhead-Ms` measures

`X-Modelmux-Overhead-Ms` is an integer number of milliseconds the hub spent on
a request **before handing it to the chosen backend**. The clock starts when
the handler receives the request and stops when the backend is selected and
the call is handed off. For a streaming request whose model is still loading,
the stream opens first, so the header marks the time until the stream opens.

The routes that carry the header are `/v1/chat/completions`, `/v1/messages`,
`/v1/embeddings`, `/v1/rerank`, `/v1/responses` and `/v1/rag/query`.

It measures gateway-side work only: routing, auth and request preparation up
to the handoff. It excludes backend model loading, backend queueing, and
backend generation or thinking time. It is **not** end-to-end latency and it
is **not** time to first token.

Time to first token (TTFT) and total request time are client-observed and
measured separately by `cmd/bench`. `cmd/bench` calls
`POST /v1/chat/completions` with `"stream": true`, timing from the request
being sent until the first content/reasoning delta (TTFT) and until the stream
ends (total). It reads `X-Modelmux-Overhead-Ms` from the response header and
reports it alongside those client-side numbers:

- Each per-request JSON line has `overhead_ms` (`-1` when the header is
  missing, unparsable or negative; the request still succeeds).
- The summary has `overhead_ms_p50`, `overhead_ms_p95` and
  `overhead_samples`. Percentiles are computed only over successful requests
  with `overhead_ms >= 0`. When there are no samples, `overhead_ms_p50` and
  `overhead_ms_p95` are omitted from the JSON while `overhead_samples` stays
  `0`.

## Method

The benchmark runs a real `modelmux` hub against `cmd/fake-model`, a
llama-server stand-in that speaks the routes the llama.cpp adapter uses and
adds no artificial delay. The hub is configured with a `llamacpp` backend
whose `binary` is `fake-model` and whose model path is a small fixture file;
the hub spawns `fake-model` on the first request, exactly as it would spawn a
real `llama-server`. `bin/bench-run/` is a git-ignored scratch/config
directory.

Run from the repository root in PowerShell 7 on Windows (on Linux/macOS drop
the `.exe` suffixes and use POSIX paths):

```powershell
# from the repo root
New-Item -ItemType Directory -Force -Path bin\bench-run | Out-Null
go build -o bin\bench-run\modelmux.exe ./cmd/modelmux
go build -o bin\bench-run\bench.exe ./cmd/bench
go build -o bin\bench-run\fake-model.exe ./cmd/fake-model

# the llama.cpp adapter checks that the model path exists; fake-model ignores the file itself
Set-Content -Path bin\bench-run\ignored.gguf -Value 'fixture' -NoNewline

$root = (Get-Location).Path
@{
  bind = "127.0.0.1:19435"
  token_env = "MODELMUX_TOKEN"
  llamacpp = @(@{
    name = "mock"
    binary = "$root\bin\bench-run\fake-model.exe"
    idle_timeout = "5m"
    start_timeout = "20s"
    models = @(@{ id = "fake-model"; path = "$root\bin\bench-run\ignored.gguf"; port = 19436 })
  })
} | ConvertTo-Json -Depth 10 | Set-Content -Path bin\bench-run\hub.json

$env:MODELMUX_TOKEN = "bench-local-token"
$hub = Start-Process -FilePath "$root\bin\bench-run\modelmux.exe" `
  -ArgumentList "-config", "$root\bin\bench-run\hub.json" `
  -WorkingDirectory "$root\bin\bench-run" -PassThru `
  -RedirectStandardOutput "$root\bin\bench-run\hub.out.log" `
  -RedirectStandardError "$root\bin\bench-run\hub.err.log"

# wait for the hub to answer
$ok = $false
for ($i = 0; $i -lt 100; $i++) {
  try {
    if ((Invoke-WebRequest http://127.0.0.1:19435/healthz -UseBasicParsing -TimeoutSec 2).StatusCode -eq 200) { $ok = $true; break }
  } catch {}
  Start-Sleep -Milliseconds 100
}
if (-not $ok) { throw "hub did not become ready" }

# warm-up: loads the model process once, excluded from the measured run
& .\bin\bench-run\bench.exe -base http://127.0.0.1:19435 -token bench-local-token -model fake-model -n 1 -json | Out-Null

# measured runs
& .\bin\bench-run\bench.exe -base http://127.0.0.1:19435 -token bench-local-token -model fake-model -json -n 50 -c 1 | Tee-Object bin\bench-run\bench-c1.json
& .\bin\bench-run\bench.exe -base http://127.0.0.1:19435 -token bench-local-token -model fake-model -json -n 50 -c 4 | Tee-Object bin\bench-run\bench-c4.json

# stop the hub and the fake-model process it spawned
$modelProc = (Get-NetTCPConnection -LocalPort 19436 -State Listen -ErrorAction SilentlyContinue).OwningProcess
Stop-Process -Id $hub.Id -ErrorAction SilentlyContinue
if ($modelProc) { Stop-Process -Id $modelProc -ErrorAction SilentlyContinue }
```

Run parameters:

- Date: 2026-12-21 (UTC+07:00)
- Requests: `n = 50` per run; concurrency `c = 1`, plus a second run at `c = 4`
- Prompt: the `cmd/bench` default,
  `Explain in one sentence why the sky is blue.`
- Warm-up: one request (`-n 1`) before the measured runs, not included in the
  results, so the `fake-model` process is already spawned and ready
- Backend: `cmd/fake-model` via a `llamacpp` entry, with no load delay
  (`-load-ms` is not configured, so `/health` is ready immediately)

### Environment

| item | value |
|:--|:--|
| date | 2026-12-21 (UTC+07:00) |
| commit | `772b4f9` (HEAD), working tree had uncommitted changes (this header and `cmd/bench` changes were not committed) |
| OS | Microsoft Windows 11 Home Single Language, version 10.0.26300 |
| CPU | Intel(R) Core(TM) i5-14450HX, 10 cores / 16 logical processors |
| RAM | 33,251,576 KB visible (~31.7 GiB) |
| Go | go1.27.0 windows/amd64 |

## Results

Mock-backend run on the environment above. All 50 requests in both runs
succeeded and carried the header (`overhead_samples: 50`). Every per-request
`overhead_ms` was `0`: the header is integer milliseconds, and localhost
routing to the mock backend took less than 1 ms per request, so it truncates
to `0`.

| run | n | c | errors | overhead samples | overhead p50 | overhead p95 | TTFT p50 | TTFT p95 | total p50 | total p95 | wall | usage_seen |
|:--|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|--:|
| 1 | 50 | 1 | 0 | 50 | 0 ms | 0 ms | 0.5 ms | 1.1 ms | 0.5 ms | 1.1 ms | 0.03 s | 0 |
| 2 | 50 | 4 | 0 | 50 | 0 ms | 0 ms | 1.1 ms | 3.2 ms | 1.1 ms | 3.2 ms | 0.02 s | 0 |

Exact summary JSON lines from those two runs:

```json
{"model":"fake-model","requests":50,"concurrency":1,"errors":0,"overhead_ms_p50":0,"overhead_ms_p95":0,"overhead_samples":50,"ttft_ms_p50":0.5,"ttft_ms_p95":1.1,"total_ms_p50":0.5,"total_ms_p95":1.1,"usage_seen":0,"wall_s":0.03}
```

```json
{"model":"fake-model","requests":50,"concurrency":4,"errors":0,"overhead_ms_p50":0,"overhead_ms_p95":0,"overhead_samples":50,"ttft_ms_p50":1.1,"ttft_ms_p95":3.2,"total_ms_p50":1.1,"total_ms_p95":3.2,"usage_seen":0,"wall_s":0.02}
```

`usage_seen` is `0` because `fake-model`'s SSE stream does not include a usage
chunk, so `cmd/bench` correctly omits `tok_s` rather than estimating tokens
from chunks. `cmd/bench` rounds reported milliseconds to 0.1 ms, which is why
sub-millisecond TTFT/total values appear with one decimal.

Because the backend is a mock that replies immediately with one content chunk,
the backend adds effectively no latency. In this run total time is close to
gateway overhead plus local network/HTTP handling (all under 1 ms here), which
is why total p50/p95 track TTFT p50/p95 almost exactly. This says nothing
about model inference speed.

### Running the same benchmark against a real llama-server

Replace the mock `llamacpp` entry in `bin\bench-run\hub.json` with the real
binary and model, for example:

```powershell
llamacpp = @(@{
  name = "gpu"
  binary = "C:\tools\llama.cpp\llama-server.exe"
  idle_timeout = "15m"
  start_timeout = "2m"
  models = @(@{ id = "qwen3-14b-q4"; path = "D:\models\qwen3-14b-q4_k_m.gguf"; port = 19436; ctx = 16384; ngl = 99; ram_mb = 12000 })
})
```

Keep the warm-up request before measuring if you want TTFT and total to
describe inference rather than cold model loading (the hub's overhead header
stops at handoff and excludes backend load either way). Then run the same
`bench.exe` command with `-model qwen3-14b-q4` (or whatever id you configured),
for example:

```powershell
& .\bin\bench-run\bench.exe -base http://127.0.0.1:19435 -token bench-local-token -model qwen3-14b-q4 -json -n 50 -c 1
```

On a real backend, `overhead_ms` still reports only the hub's pre-handoff
work; `ttft_ms` and `total_ms` grow with prompt processing and token
generation, and `tok_s` is reported when the backend sends usage in its
stream.

## Reading the number

- `X-Modelmux-Overhead-Ms` is a gateway overhead measurement, not end-to-end
  latency and not a model benchmark. End-to-end time also includes network,
  queueing, backend model loading, prompt processing and token generation.
- Do not compare overhead numbers across machines, methods, concurrency
  levels, configurations or builds without measuring them under identical
  conditions. Integer-millisecond resolution also means sub-millisecond
  overhead reads as `0`.
- LiteLLM publishes a similar gateway-overhead header and benchmark
  (`docs.litellm.ai/docs/benchmarks`). It is mentioned for context only; no
  head-to-head comparison is claimed here, and the methods, hardware and
  backends are not the same.
- `cmd/bench` measures `/v1/chat/completions` streaming only. The header is
  also set on `/v1/messages`, `/v1/embeddings`, `/v1/rerank`,
  `/v1/responses` and `/v1/rag/query`, but this run does not measure those
  routes.
