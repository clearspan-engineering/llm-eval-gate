# llm-eval-gate

[![CI](https://github.com/clearspan-engineering/llm-eval-gate/actions/workflows/ci.yml/badge.svg)](https://github.com/clearspan-engineering/llm-eval-gate/actions/workflows/ci.yml)
[![License](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
![Go](https://img.shields.io/badge/Go-1.24-00ADD8?logo=go&logoColor=white)

> **Zero-dependency Go CI regression gate for enterprise LLM prompts, RAG pipelines, and MCP agents.**

Built by [Clearspan Engineering](https://clearspanengineering.com) to move enterprise AI initiatives from ad-hoc notebook spot checks to deterministic, PR-gated software engineering.

## Why llm-eval-gate?

Prompt edits, model version bumps, and RAG chunking tweaks silently introduce citation hallucinations, broken JSON contracts, prompt-injection tool misuse, and latency or token-cost spikes. `llm-eval-gate` compiles to a single static binary with **zero external runtime dependencies** and blocks bad merges in GitHub Actions with exit code `2`.

### Deterministic Checks Included
- **JSON Schema / Structural Contracts (`SCHEMA-01`):** Validates required keys, forbidden keys, field types (`string`, `number`, `boolean`, `array`, `object`), and allowed enums (supports markdown-fenced JSON).
- **RAG Citation Grounding (`GROUNDING-01`):** Extracts `[doc:ID]` / `[ID]` references and flags hallucinated citations that do not exist in `retrievedContext`, plus minimum citation thresholds.
- **MCP / Tool-Call Trajectory (`TOOL-01`):** Verifies required tool invocations, required tool arguments, max call counts, and blocks forbidden/mutating tools triggered by indirect prompt injection.
- **PII & Secret Leak Detection (`LEAK-01`):** Flags AWS keys (`AKIA*`), GitHub PATs, OpenAI/Anthropic/Stripe keys, PEM private keys, bearer tokens, raw JWTs, and US SSNs echoed in outputs.
- **Latency & Token-Cost Budgets (`LATENCY-01`, `COST-01`):** Tracks P50/P95 latency, suite cost, and projected cost per 10,000 calls.
- **Baseline Regression Diffing (`REGRESSION-01`):** Compares candidate runs against a saved main-branch `--baseline` report to catch pass-rate drops, P95 latency spikes, and unit-cost creep.

## Quickstart

```bash
make build

# 1. Run built-in enterprise RAG + MCP agent demo (zero network calls)
./bin/llm-eval-gate --demo

# 2. Validate a golden suite file strictly in CI
./bin/llm-eval-gate --validate-suite --suite examples/enterprise-rag-suite.json

# 3. Evaluate recorded traces offline and output PR Markdown or SARIF
./bin/llm-eval-gate \
  --suite examples/enterprise-rag-suite.json \
  --replay examples/candidate-responses.jsonl \
  --format markdown \
  --output eval-report.md

# 4. Run live against OpenAI-compatible (vLLM / Ollama / LiteLLM / OpenAI) or Anthropic endpoints
export OPENAI_API_KEY="sk-..."
./bin/llm-eval-gate \
  --suite examples/enterprise-rag-suite.json \
  --provider openai \
  --model gpt-4o-mini \
  --baseline main-baseline.json \
  --format github
```

## Output Formats & Exit Codes
- `--format terminal` (default, respects `NO_COLOR` and TTY auto-detection)
- `--format markdown` (PR comment summary table)
- `--format json` (`schemaVersion: "1.0"`)
- `--format github` (`::error::` and `::warning::` GitHub Actions annotations)
- `--format sarif` (SARIF v2.1.0 for GitHub Code Scanning)

| Exit Code | Meaning |
|---:|---|
| `0` | Evaluation gate `PASS` (or `--fail-on-gate=false`) |
| `1` | CLI usage, config validation, or I/O error |
| `2` | Evaluation gate `FAIL` (threshold or baseline regression breached) |

## Architecture & Security
- See [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for C4 Context, Container, and Component diagrams.
- Remote `--provider` endpoints enforce HTTPS (`http://` restricted to `localhost`/`127.0.0.1`), disable 3xx redirects (SSRF defense), cap responses at 10 MiB, and write reports/baselines with `0600` permissions.

## License
Apache License 2.0 — see [LICENSE](LICENSE).

---

### Maintained by [Clearspan Engineering](https://clearspanengineering.com)

Free to self-host under Apache License 2.0 with zero vendor lock-in. Need deterministic LLM/MCP evaluation pipelines, custom provider adapters, or ongoing platform stewardship? Contact James Greene at [james.greene@clearspanengineering.com](mailto:james.greene@clearspanengineering.com).
