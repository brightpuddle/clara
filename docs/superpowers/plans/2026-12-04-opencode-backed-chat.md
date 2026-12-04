# opencode-backed chat (Track J)

Date: 2026-12-04. Status: proposed. ADR 0014. Supersedes T3-T5 of
`2026-12-01-acp-sessions-and-chat.md` (agy as chat backend).

## Goal

Free-form Webex/Discord messages are answered by a long-lived opencode session per room.
The user can always see what is happening, from chat and from any opencode client.

## Design

- **Mapping:** `room_id -> opencode session id` in the router's SQLite (or the agent hub).
  Created lazily by `agent.session.create` in a dedicated chat workspace
  (`~/.local/share/clara/chat/`) whose `AGENTS.md` describes Clara, the tools and house style.
  `new`/`reset` closes and clears the mapping.
- **Send:** router calls `agent.prompt.send` and returns; it does not wait. (The current
  router is one Bun process per message with a hard timeout; waiting there is what makes
  restarts lose work.)
- **Relay:** a supervised worker trigger subscribes to `agent.*` bus events for chat-owned
  sessions and posts, as separate messages: ack, one line per tool call (throttled), heartbeat
  when quiet, `needs_you` questions (existing `agent.attention.*` + reply-in-channel), and the
  final answer. It keeps a cursor so a restart neither loses nor repeats messages (A2).
- **Tools:** opencode reaches Clara through its MCP server. Chat sessions get an allowlist
  (read/query tools; `shell.run`, `fs.write*` and similar only via explicit confirmation).
  This is the security gate; see J3.
- **Context seeding:** when Clara posts an alert (for example "vault-link-pass is failing"),
  it records the alert and the latest run receipt in the room's session so that a reply like
  "why is it failing?" starts with the facts.
- **Model:** a fast, cheap model for chat; switch with `agent.session.model`.
- **Fallback:** if the opencode service is unavailable, use the existing gateway loop (with
  the progress messages and parser fixes from J0) until the daily-driver check passes.

## Tasks

- [x] J0 Quick fixes in the current router: immediate ack, per-tool and heartbeat progress
      messages, Qwen `<function=...>` parser, never post raw tool markup (2026-12-04).
- [ ] J1 Spike: drive one room end to end (create session, prompt, read events, post final) from
      a script; measure latency and event shape. Record findings here.
- [ ] J2 Relay worker with cursor and restart safety; progress mapping from events; attention
      replies reuse the existing flow.
- [ ] J3 Chat tool allowlist and prompt-injection policy (ADR amendment if it changes the
      agent permission model). Blocks J4.
- [ ] J4 Switch free-form chat to the session path; keep gateway loop as fallback.
- [ ] J5 Alert context seeding (trigger failure alerts, digest items).
- [ ] J6 Delete the gateway loop and the text tool protocol after the daily-driver check.

## Open questions

- Per-message router process plus a relay worker, or one long-lived chat worker? (Leaning:
  router only enqueues; worker relays.)
- Where does the room-to-session map live: router SQLite, or the agent hub (visible to all clients)?
- Should the Sophia host serve its own chat sessions or only Eve's?
- Does `agy` with remote control add anything opencode does not? Revisit only after J4.

## Daily-driver check

For a week every free-form chat question is answered through an opencode session, and no
question goes more than ~10s without a visible update.
