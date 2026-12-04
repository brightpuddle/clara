# 0014: Free-form chat is backed by opencode sessions

Date: 2026-12-04. Status: proposed. Plan: `docs/superpowers/plans/2026-12-04-opencode-backed-chat.md`.

## Context

`chat_router.ts` runs its own agent loop: an OpenAI-compatible gateway (local MLX, cloud
fallback), hand-written tool-call parsing for several model formats, a 10-turn cap, and chat
history in SQLite. On 2026-12-03 a local Qwen reply in `<function=...>` format was not
parsed and was posted verbatim as the answer, with no progress indication for minutes. We
are rebuilding what a coding harness already does (tool formats, retries, streaming, model
fallback, transcripts), and every device already has opencode with full visibility.

Clara already has the pieces: `internal/agents/opencode` (peer client), `agent.session.*`,
`agent.prompt.send`, `agent.events.read`, `agent.attention.*`.

## Decision

- Each chat room (Webex 1:1 DM, Discord `#notify`) maps to one long-lived opencode session.
  Free-form messages become prompts to that session; Clara tools are exposed to it.
- Progress and the final answer are relayed from the session's events, not from a loop in the
  router. The session transcript is the visibility surface on every device.
- Fast-path commands (`status`, `runs`, `triggers`, `run`, `new`, `help`) stay in the router.
- The old gateway loop remains as a fallback until the daily-driver check passes, then is deleted.
- agy/ACP as a chat backend (tasks T3-T5 of the 2026-12-01 plan) is paused; opencode replaces it
  for chat. ACP/`llm.generate` stays for batch work.

## Consequences

- Chat sessions are permissive agents reachable from a messaging surface, and tool results
  (mail, Webex) are untrusted text. A tool allowlist for chat sessions is a hard requirement
  before this replaces the gateway loop (plan task J3).
- Needs an event-driven relay that survives router/daemon restarts (roadmap A2).
