# Persistent ACP sessions for llm and the chat router

Date: 2026-12-01. Status: proposed. T3-T5 (chat router adoption) superseded 2026-12-04 by Track J / ADR 0014; T0-T2 remain for batch use. Depends on ADR 0006 (ACP harness as llm provider).

## Why

`acp.TextGen` runs every call in a fresh session. That keeps calls isolated but
resends the harness prompt each time. Measured on `gemini-4-hydrogen-low` over a
10-turn session:

| | Fresh session per call | Continued session |
|---|---|---|
| Uncached input tokens | ~12.0k | ~2.1k per turn (~10k cache reads) |
| Latency | 1.5-2s | 1.7-2.7s (no gain) |
| Memory | none | recalled a fact after 9 turns |

The saving is quota, if the subscription meters tokens. The real gain is context
carried across turns. **Measure real quota burn on the stateless trial before
building this** (see Gate).

## Where it helps and where it hurts

- **Chat with Nathan (Webex):** good fit. History is native to the session.
- **Batch assessment (notes, emails):** poor fit. Items contaminate each other and
  context grows without bound. Keep these on fresh sessions (parallel, shared system
  prompt). Do not build session support for them.

## Gate (before any code)

Run the stateless `agy` provider in `fast` and `evaluator` (eve.yaml, 2026-12-01) for
about a week. Look at: Gemini Pro quota consumption, fallback rate to `openai`,
p50/p95 latency, quota-text errors. Proceed only if per-turn overhead or lack of context
is a visible problem in chat.

## Design

### `pkg/acp`
Add a session handle beside stateless `Generate`:

```go
s, err := g.OpenSession(ctx, SessionOpts{Model, System})
res, err := s.Send(ctx, prompt)   // one turn; serialised per session
err = s.Close(ctx)
```

- Sends are serialised by a per-session mutex (agy mishandles a second prompt on a busy
  session; see the opencode v2 spike).
- `TextGen` owns a registry of open sessions with an idle TTL (default 30m) and a cap
  (default 8). Expiry closes the session and queues it for pruning.
- While any session is open the agent process is not idle-stopped.
- A dead process loses its sessions. `Send` on a lost session returns `ErrSessionLost`.
  `session/load` exists (agy advertises `loadSession`) but replays history; skip it.
- Open sessions are excluded from the agy prune batch until closed or expired.

### Plugin and tool surface
- `contract.GenerateRequest` gains optional `session` (id). `GenerateResponse` gains
  `session` (id of the session used or created).
- `generate` tool: new optional `session` string and `keep` boolean. `keep: true` with no
  `session` creates a session and returns its id. With `session`, only the *new* messages
  are sent. A session is bound to one acp provider, so category fallback does not apply
  to it; passing a session whose provider is not in the category is an error.
- New `session_close` tool. Regenerate `clara types gen` output and update the schema.
- Contract change is additive; omitting both fields keeps today's behaviour.
- `ErrSessionLost` surfaces as a typed error string `session_lost`. The caller recovers
  by retrying statelessly with its full `messages` history, then asks for a new session.

### Concurrency and lifecycle
- Many sessions share one process (verified: 8 concurrent sessions in ~2.3-3.2s).
- Plugin shutdown closes the process; stale conversations fall to the daily 30-day prune.

## Chat router (finding)

`~/.config/clara/scripts/assistant/chat_router.ts` does **not** call Clara's `llm` tool.
`runConversationalAgent` talks straight to an OpenAI-compatible gateway
(`LLM_BASE_URL`, Bifrost :8080, local MLX with cloud fallback) in a loop that uses native
OpenAI tool calling (`clara_call_tool`, `delegate_to_opencode`), up to 10 turns, with the
last 12 messages re-sent from SQLite every time. So swapping in agy is not a config change:
ACP is a text endpoint with no OpenAI `tool_calls` surface.

Options, in increasing effort:

1. **Text protocol over `llm.generate`.** The router already parses inline tool calls
   (` ```json {"name":...}``` `, `<clara_call_tool>` XML) as a fallback for weak local
   models. Route text turns through `llm.generate` (optionally with a session) and keep
   the existing loop and tool dispatch in the router. Lowest risk; relies on the model
   following the text protocol. Good first experiment.
2. **Give the harness Clara's MCP server** (`mcpServers` on `session/new`) and let agy do
   the tool calling natively. This is what the harness is good at, but it changes the
   security posture: agy would reach `shell.run` and `fs.write_file`. It needs a
   permission policy (today `session/request_permission` is refused) and an allowlist of
   tools per session. Needs its own ADR before building.
3. **Leave the router on its gateway** and use sessions only for non-tool chat.

Recommendation: option 1 behind a flag (`CLARA_CHAT_BACKEND=llm`), single category
`fast`, sessions off first (history already comes from SQLite), sessions on second.
Decide on option 2 after seeing how option 1 performs.

## Tasks

- [ ] T0 Gate: one-week trial of stateless agy in fast/evaluator; record findings here.
- [ ] T1 `pkg/acp`: Session handle, registry, TTL, cap, `ErrSessionLost`; fake-agent tests
      (serialised sends, expiry, process death, no prune of live sessions).
- [ ] T2 Plugin: contract fields, `generate` session/keep params, `session_close`,
      provider binding, `session_lost` error; update typestub output and tool docs.
- [ ] T3 Chat router: `CLARA_CHAT_BACKEND=llm` text-protocol path (option 1), no sessions.
- [ ] T4 Chat router: per-conversation session map with TTL; fallback to stateless replay.
- [ ] T5 ADR for option 2 (native MCP tools in the harness) if T3/T4 look good.

## Open questions

- Does quota count tokens, requests or compute? Decides whether any of this matters.
- How well does hydrogen-low follow the text tool protocol compared with the gateway model?
- Is a ~2s turn acceptable for chat versus the local MLX path?
