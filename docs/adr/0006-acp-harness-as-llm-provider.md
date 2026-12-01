# 0006: ACP harnesses can serve as llm providers

Date: 2026-12-01. Status: accepted (trial; not yet in production config).

## Context

Some models are only reachable through a vendor harness (agy with a Gemini Pro
subscription). `agy acp` speaks ACP (ADR 0005), so the llm integration can use it
as a text generator next to gemini, ollama and openai. A spike measured it with
`gemini-4-hydrogen-low`.

## Decision

- `llm` providers gain `type: acp` with `command`, `args`, `timeout` and
  `system_prompt`. `type` defaults to the provider name, so old configs are unchanged.
- The ACP client lives in `pkg/acp` (a shared leaf package, importable by `internal/agents`
  and by integrations). `acp.TextGen` keeps **one warm agent process per provider** and
  runs **each call in a fresh session**. Sessions are independent, so calls run
  concurrently on the shared process. The process stops after 10 idle minutes and restarts
  on demand; a call that loses its process is retried once.
- The agent runs in an empty scratch directory with no MCP servers; permission requests
  are refused. Tool use is suppressed by a system prompt, not by sandboxing.
- agy takes the system prompt per session via `_meta.antigravity.systemPrompt.append` on
  `session/new`. Other agents get it prepended to the prompt.
- Quota/limit text that arrives as an ordinary reply is turned into an error so category
  fallback works.
- Conversation hygiene uses the agy CLI, never its files: sessions we created are deleted
  with `agy conversations clean --yes <ids>` (batched, and when the process stops), and
  `--older-than 30d` runs at start and daily.
- Model: `gemini-4-hydrogen-low` is the working default for this use. Coding-capable
  models such as `gemini-pro-orchestrator-neon` are out of scope for now.

## Measured (agy 1.5.20, hydrogen-low)

| | |
|---|---|
| `initialize` | ~0.2s |
| first `session/new` on a cold process | ~2.1s (harness start); later ~0.02s |
| prompt round trip | ~1.7-2.4s |
| 8 concurrent sessions, one process | ~2.3-3.2s wall (vs ~16s serial) |
| harness overhead | ~12k input tokens per call |

## Consequences

- Not for embeddings, strict sampling control (`temperature`, `max_tokens` are ignored) or
  vision (untested). Good for chat, summarisation, classification and analysis.
- Model ids change between agy releases; they come from `session/new` `models`.
- Terms-of-service fit for automation on a subscription is unverified.
