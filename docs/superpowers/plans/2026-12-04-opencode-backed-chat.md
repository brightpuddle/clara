# opencode-backed chat (Track J)

Date: 2026-12-04. Status: proposed. ADR 0014. Supersedes T3-T5 of
`2026-12-01-acp-sessions-and-chat.md` (agy as chat backend).

## Goal

Free-form Webex/Discord messages are answered by a long-lived opencode session per room.
The user can always see what is happening, from chat and from any opencode client.

## Design

- **Mapping:** `room_id -> opencode session id` in the router's SQLite (or the agent hub).
  Created lazily by `agent.session.create` in a dedicated chat workspace
  (`~/.config/clara/chat/`, tracked in the workflows repo) whose `AGENTS.md` describes Clara, the tools and house style.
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
- **Model:** default `ollama/qwen3.5:9b` (a provider block was added to `~/.config/opencode/opencode.json`);
  pass it explicitly on `agent.session.create` (project-config `model` is not applied to API-created
  sessions). Nathan escalates inside opencode itself when a question needs a stronger model.
- **Fallback:** if the opencode service is unavailable, use the existing gateway loop (with
  the progress messages and parser fixes from J0) until the daily-driver check passes.

## Tasks

- [x] J0 Quick fixes in the current router: immediate ack, per-tool and heartbeat progress
      messages, Qwen `<function=...>` parser, never post raw tool markup (2026-12-04).
- [x] J1 Spike (2026-12-04; `~/.config/clara/scripts/assistant/j1_spike.ts`, throwaway). Findings below.
- [ ] J2 Relay worker with cursor and restart safety; progress mapping from events; attention
      replies reuse the existing flow.
- [x] J3 Chat permission profile (2026-12-04): `~/.config/clara/chat/opencode.json`, deny-by-default
      with a read-only allowlist; verified. Findings below. Blocks J4 (now unblocked).
- [ ] J4 Switch free-form chat to the session path; keep gateway loop as fallback.
- [ ] J5 Alert context seeding (trigger failure alerts, digest items).
- [ ] J6 Delete the gateway loop and the text tool protocol after the daily-driver check.

## J1 findings (2026-12-04)

Driven with existing `agent.*` tools only; no Go changes needed. Workspace
`~/.config/clara/chat/` with an `AGENTS.md` (trigger-diagnosis pointers), default model.

- **Latency:** "How many triggers are failing?" answered in 4.2s with two tool calls, first tool
  event at 2.1s. Follow-up turn 1.1s. The gateway path took minutes and a wrong answer. A fresh
  session is created in well under 1s.
- **Context:** the second question ("which was the one I just asked about?") was answered from
  session memory. No SQLite history replay needed.
- **Quality:** the same question the local model flailed on ("why is vault-link-pass failing?")
  was answered correctly from `clara run list`. It also surfaced a real second failure
  (`vault-inbox-triage`, same EDEADLK class; re-check after tonight's run).
- **Events** (host log, `agent.events.read(session, after)`): `message.user`, `turn.started`,
  `tool.call {name,status}`, `tool.update {output_summary}`, `message.assistant {text}`,
  `turn.ended {stop_reason}`, `session.status {state}`, `attention.requested`. Tool *arguments*
  are not in `tool.call`, only the name; `tool.update` has an output summary. Progress lines can
  say "🔧 shell" but not the command, unless we add it to the payload (Go change, small).
- **Bus:** the same events are on the event bus as `agent.<type>` with
  `data = {host, host_seq, session, payload}`, so an event-triggered relay works. `message.delta`
  events have `host_seq: 0` (live only, not logged) and must be ignored; use `host_seq` for the
  cursor. The log replays on `clara event logs`, so the relay must filter by session and cursor.
- **Questions:** `attention.requested` appears about 2s after the prompt; `agent.attention.list`
  gives id, title, options (`allow_text`); `agent.attention.reply {attention, answer, by}`
  resumes the turn (verified: answer "Tea", agent replied "Tea", turn ended).
- **Security (J3 evidence):** the session used opencode's own `shell` tool freely and
  permissively. That is the capability J3 must constrain; the Clara-tool allowlist alone is not
  enough, opencode's built-in tools need a chat-specific agent/permission profile.
- **Not yet verified:** model choice/cost for chat (default model used), behaviour when the
  opencode service restarts mid-turn, session aging (`max_session_age: 2h` closes sessions: the
  mapping must recreate transparently), Discord, and Sophia.

## J3 findings (2026-12-04)

- **Profile:** `chat/opencode.json` in the session directory is merged over the global config
  (confirmed via `GET /api/config`). Rules are ordered, last match wins: `* deny`; allow
  read/glob/grep/question; allow a shell allowlist (`clara run list|show`, `clara status`,
  `clara trigger list|show`, `clara event logs`, `clara agent list`, `ls`, `cat`, `head`, `tail`,
  `wc`, `grep`, `jq`, `sort`, `uniq`, `date`); then denies that must win: secrets paths and `.env`
  for read, and shell commands containing `secrets`, `.env`, `>`, `sudo`, `rm`, `mv`, `chmod`.
- **`ask` is not usable:** with no interactive client attached (every Clara-created session) an
  `ask` rule silently resolved to allow: `touch` ran, `echo > file` wrote. `deny` is enforced.
  Rule: chat profiles use only `allow` and `deny`. If a human-in-the-loop for risky actions is
  wanted later, route it through a dedicated `attention` flow, not opencode `ask`.
- **Verified denied:** writes (`touch`, `echo >`), secrets reads (read tool and `cat`), no write
  tool exposed. **Verified allowed:** `clara status`, `clara run list | head`, `ls | head`.
  Pipes work because every extracted subcommand is checked.
- **Gaps:** the allowlist is best-effort text matching (the docs say so). It is a guard rail
  against a confused small model, not a boundary against a hostile prompt: allowed commands such
  as `grep`/`cat` can read any non-secret file, and `external_directory` is allowed for `~/**`
  globally. Tool results (mail, Webex) are still untrusted text. Chat sessions have no write
  tools and no Clara MCP tools yet; adding a Clara MCP server to chat sessions must be a separate,
  allowlisted decision (read tools only) before J4 ships.
- **Model:** `qwen3.5:9b` via Ollama does native tool calls inside opencode, but diagnoses
  poorly and slowly (many glob/grep steps; wrong place first), so the deterministic fast paths in
  the router remain the primary path for status questions and J5 seeding matters.
- **Spike side effect:** before the profile existed, the 9B model ran a real
  `vault_inbox_triage` (not a dry run) while "diagnosing". That is the failure the profile prevents.
- **Detail in events (done):** `tool.call.detail` now carries the command, path or question
  (`ebbbdec2`), so progress lines can show what is being run.

## Open questions

- Per-message router process plus a relay worker, or one long-lived chat worker? (Leaning:
  router only enqueues; an event-triggered/worker relay posts. J1 shows both event sources work.)
- Where does the room-to-session map live: router SQLite, or the agent hub (visible to all clients)?
- Should the Sophia host serve its own chat sessions or only Eve's?
- Does `agy` with remote control add anything opencode does not? Revisit only after J4.

## Daily-driver check

For a week every free-form chat question is answered through an opencode session, and no
question goes more than ~10s without a visible update.
