# Changelog

## v0.1.0
- Initial release of `llm-eval-gate`: zero-dependency Go CI regression gate for enterprise prompts, RAG pipelines, and MCP agents.
- Deterministic checks: JSON structural contracts (`SCHEMA-01`), RAG citation grounding (`GROUNDING-01`), content/regex assertions (`CONTENT-01`), MCP tool trajectories (`TOOL-01`), PII/secret leak detection (`LEAK-01`), latency/cost budgets (`LATENCY-01`, `COST-01`), and baseline regression diffing (`REGRESSION-01`).
- Offline JSONL `--replay`, `--demo`, and live HTTPS `openai` / `anthropic` / `http` provider execution.
- Reporters: ANSI Terminal (`NO_COLOR` aware), PR Markdown, JSON (`schemaVersion: "1.0"`), GitHub Actions annotations, and SARIF v2.1.0.
