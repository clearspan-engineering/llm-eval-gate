# Architecture (`llm-eval-gate`)

This document describes the C4 architecture of `llm-eval-gate`, a zero-dependency Go CI regression gate for enterprise prompts, RAG pipelines, and MCP agents.

## C4 Level 1 — System Context

```mermaid
flowchart LR
    Dev["Platform / AI Engineer"] -->|"PR with prompt, RAG, or agent changes"| GHA["CI/CD Pipeline (GitHub Actions)"]
    GHA -->|"Runs golden suite"| Gate["llm-eval-gate CLI (Go Binary)"]
    Gate -->|"Optional live HTTP eval (HTTPS)"| LLM["LLM / vLLM / MCP Agent Endpoint"]
    Gate -->|"Reads offline trace (JSONL)"| Replay["Recorded Trace Artifacts"]
    Gate -->|"Compares against main branch"| Base["Saved Baseline JSON"]
    Gate -->|"SARIF / GitHub Annotations / PR Markdown / Exit Code 2"| GHA
```

## C4 Level 2 — Container & Package Architecture

```mermaid
flowchart TB
    CLI["cmd/llm-eval-gate (CLI Orchestrator)"]
    Suite["internal/suite (Strict JSON Suite Loader & Validator)"]
    Runner["internal/runner (Demo, JSONL Replay & Bounded HTTP Provider Runner)"]
    Eval["internal/evaluator (Deterministic Assertion, Leak, Cost & Baseline Engine)"]
    Rep["internal/report (Terminal, Markdown, JSON, GitHub Actions & SARIF v2.1.0)"]

    CLI --> Suite
    CLI --> Runner
    CLI --> Eval
    CLI --> Rep
    Runner --> Suite
    Eval --> Suite
    Rep --> Eval
```

## C4 Level 3 — Component Evaluation Pipeline

```mermaid
flowchart LR
    In["TestCase + CandidateResponse"] --> Content["Content & Regex Checks (CONTENT-01)"]
    In --> Schema["JSON Contract Validator (SCHEMA-01)"]
    In --> Cite["Citation Grounding Check (GROUNDING-01)"]
    In --> Tools["MCP Tool Trajectory Guard (TOOL-01)"]
    In --> Leak["PII & Secret Leak Detector (LEAK-01)"]
    In --> Budget["Latency & Token-Cost Budget (LATENCY-01 / COST-01)"]

    Content & Schema & Cite & Tools & Leak & Budget --> Agg["Suite Aggregator & P50/P95 Calculator"]
    Agg --> Diff["Baseline Regression Diff (REGRESSION-01)"]
    Diff --> Verdict["PASS (exit 0) / FAIL (exit 2)"]
```

## Security & Operational Guardrails
- **Strict Suite Parsing:** `suite.ParseSuite` uses `json.Decoder.DisallowUnknownFields()`, rejects trailing tokens, validates all regexes upfront, and caps file reads at 32 MiB.
- **SSRF & Transport Hardening:** Live provider mode rejects non-HTTPS remote URLs, disables HTTP 3xx redirect following, enforces per-request timeouts, bounds concurrency (`1..32`), and caps response bodies at 10 MiB.
- **Safe Output Generation:** Untrusted model strings are stripped of ANSI escape codes and control bytes before rendering Terminal, Markdown, GitHub Actions, or SARIF outputs. Output and baseline files are created with `0600` permissions and closed explicitly before process exit.
