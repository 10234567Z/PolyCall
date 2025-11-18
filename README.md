# PolyCall — Deterministic Execution Sandbox

PolyCall is a Go-based deterministic execution sandbox that sends the same calldata to multiple RPC providers, compares every aspect of the responses, and flags non-deterministic behavior. It is built for developers and SRE teams that need evidence when RPC nodes disagree about read-only smart-contract calls.

---

## Why PolyCall Exists

- Detect non-deterministic behavior that appears when different providers see the chain at slightly different states.
- Validate new RPC providers or custom nodes before routing production traffic to them.
- Build data-driven trust reports that reveal latency, revert patterns, and correctness issues.
- Power automated monitoring pipelines so drift can be spotted before users report it.

---

## What PolyCall Detects

- Stale nodes, block propagation delays, partial sync issues.
- Provider-specific caching errors or infrastructure quirks.
- Divergent revert reasons, gas estimates, and decoded outputs.
- Majority consensus and statistical outliers across a fleet of RPC endpoints.

---

## Architecture & Execution Flow

1. **ABI ingestion** – Load any Solidity ABI from disk or a URL and cache it under `backend/internal/abi`.
2. **Call encoding** – Encode the function selector and arguments into calldata using strongly typed inputs.
3. **Concurrent fan-out** – Fire the encoded call against `N` RPC endpoints in parallel with configurable global and per-provider timeouts.
4. **Response normalization** – Parse raw bytes, decoded values, gas estimates, RPC error payloads, and revert metadata into a shared schema.
5. **Diff & consensus** – Compare every field, flag the authoritative majority, highlight outliers, and attach health telemetry.
6. **Reporting** – Stream pretty CLI output, emit machine-readable JSON reports, and persist run artifacts for later audits.

---

## Core Feature Sets

### 1. Multi-RPC Execution Engine
- Runs calls concurrently via goroutines and collects timing data per provider.
- Supports per-provider authentication, retry toggles, and deadline policies.
- Detects global failures (all providers revert) versus contentious ones (only some revert).

### 2. ABI-Driven Call Encoding
- Accepts any standard ABI file; supports complex Solidity types (uint256, address, bool, bytes, strings, arrays).
- Provides reusable call templates so reproducible experiments can be triggered via CLI or REST.
- Validates arguments before dispatch to prevent malformed calldata skewing results.

### 3. Determinism & Diff Analysis
- Compares raw return data, decoded outputs, revert reasons, error codes, and gas estimates.
- Normalizes numeric encodings and case differences so semantically equivalent values are treated as equal.
- Generates per-provider drift notes plus a per-run summary that states majority consensus and dissenters.

### 4. Provider Health & Metadata
- Tracks latency distributions, timeout rates, success/error counts, and an overall determinism score.
- Surfaces provider annotations (region, vendor, tier) to make triage easier.
- Persists metrics for historical comparisons or daily health reports.

### 5. JSON + CLI Reporting
- CLI view highlights successful consensus, outliers, and revert clusters for quick debugging.
- JSON reports contain the entire experiment payload and can be dropped into CI, dashboards, or ticket bots.
- Run artifacts are stored locally (default `backend/reports/<timestamp>.json`) so you can replay incidents.

---

## Getting Started

### Prerequisites
- Go ≥ 1.21
- Access to at least two RPC providers (public endpoints or private keys)
- `jq` (optional) for inspecting JSON results

### 1. Clone the repository
```bash
git clone <repo-url>
cd PolyCall
```

### 2. Configure providers
Create `backend/providers.json` with entries like:

```jsonc
[
  {
    "name": "alchemy-mainnet",
    "chainId": 1,
    "endpoint": "https://eth-mainnet.alchemyapi.io/v2/<key>",
    "timeoutMs": 2000,
    "maxConcurrency": 2,
    "enabled": true
  },
  {
    "name": "cloudflare-eth",
    "chainId": 1,
    "endpoint": "https://cloudflare-eth.com",
    "timeoutMs": 3000,
    "enabled": true
  }
]
```

Optional environment variables:
- `POLYCALL_PROVIDER_REGISTRY`: override the providers file path (default `providers.json`).
- `POLYCALL_ABI_DIR`: directory for ABI files (default `./internal/abi` when running from the backend folder).
- `POLYCALL_GLOBAL_TIMEOUT`: global deadline for a run (example `5s`).
- `POLYCALL_REPORT_DIR`: directory where JSON run artifacts should be saved (default `./reports`, set to `-` to disable).
- `POLYCALL_HTTP_ADDR`: bind address for the HTTP server (default `:8080`).
- `POLYCALL_ALLOWED_ORIGINS`: comma-separated allow-list for CORS (use `*` to allow every origin).

### 3. Run the backend
```bash
cd backend
go run ./cmd/http
```
The HTTP server exposes a `POST /run` endpoint that accepts a payload describing the contract, method, block tag, and arguments. CLI helpers (planned) will wrap this endpoint for local scripting.

### 4. Execute a call
```bash
curl -X POST http://localhost:8080/run \
  -H 'Content-Type: application/json' \
  -d '{
        "target":"0x0000000000000000000000000000000000000000",
        "abi":"erc20.json",
        "method":"balanceOf",
        "args":["0x1234..."],
        "blockTag":"latest"
      }'
```
PolyCall returns a structured response containing raw and decoded outputs, gas estimates, revert data, and per-provider diagnostics. Save the JSON to disk to compare multiple runs.

Available HTTP endpoints:
- `GET /healthz` – readiness check.
- `GET /providers` – lists configured provider names.
- `POST /run` – triggers a run and returns the diff report (even if partial failures occur).

---

## Operational Tips

- Keep ABI files in version control so experiments are reproducible.
- Use per-provider timeouts to weed out chronically slow endpoints that could block consensus.
- Schedule automated runs that capture the same call hourly to quantify drift windows.
- Feed JSON results into dashboards to highlight latency spikes or determinism-score regressions.

---

## Roadmap & Optional Enhancements

- `debug_traceCall` diffing to compare execution traces across providers.
- Provider scoring based on latency variance, determinism, and error budgets.
- REST hooks or WebSocket streaming for triggering runs remotely.
- Lightweight dashboard for browsing report history (could be auto-generated UI).
- Integration with CI/CD to block deployments when provider drift exceeds thresholds.

---

## Contributing & Support

Bug reports and feature requests are welcome via GitHub issues. Before sending large PRs, open a discussion outlining the change so we can align on API and data model impacts. Contributions should include:
- Tests or an explanation for any gaps.
- Updated documentation when behavior or configuration changes.
- Clear reproduction steps for newly detected provider edge cases.

Deterministic execution is a team sport—share your findings and help make RPC ecosystems more reliable. Happy diffing!
