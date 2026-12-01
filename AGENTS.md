# Clara — Agent Instructions

## Project Overview

**Clara** (`github.com/brightpuddle/clara`) is a lightweight, BEAM-style supervisor daemon written in Go that:

1. Ingests **CloudEvents** from multiple sources (Webex, Discord, email, filesystem changes, CLI prompts, system sensors) via a central **Event Bus**.
2. Evaluates smart **Trigger Rules** (nested boolean AST with `and`, `or`, `not`, dot-notation path extraction, regex, and comparison operators) to route events to external automation scripts.
3. Coordinates **Schedule Triggers** (cron / intervals) and **Worker Triggers** (supervised long-running background processes with configurable restart policies).
4. Supervises **External Scripts** (primarily TypeScript via Bun, alongside Python and shell binaries) in a "let it fail" process model, capturing stdout, stderr, execution durations, and exit codes into a local SQLite audit store.
5. Hosts a full **Model Context Protocol (MCP)** tool server (via Streamable HTTP, SSE, and internal registry) exposing built-in tools (filesystem, database, shell, search, chrome automation, macOS bridge) and native Go plugins (`hashicorp/go-plugin`), with auto-generated TypeScript definitions (`clara types gen`).
6. Bridges into **Webex** as the bidirectional chat control plane (notifications, questions, requests) and **Discord** `#notify` (shelved, known good) and supports satellite node orchestration over SSH reverse tunnels. Agent session management lives in the OpenCode app, not in chat.

> **Exploratory Branch:** Zero backwards compatibility is required. Workflows and logic live in external scripts (e.g. TypeScript / Bun) calling MCP tools, while Clara itself focuses on robust supervision, routing, and tool hosting.

---

## Core Architecture

```
External Signals / Sensors
  (Webex, Discord, Email, Filesystem, CLI)
            │
            ▼
     ┌─────────────┐
     │  Event Bus  │ ◄─── CloudEvents (internal/supervisor/event_bus.go)
     └──────┬──────┘
            │
            ▼
┌─────────────────────────────────────────────────────────────┐
│                    Trigger Manager                          │  (internal/trigger/manager.go)
│                                                             │
│  • Event Rules (Boolean AST: and/or/not, dot paths, regex)  │  (internal/trigger/rule.go)
│  • Schedule Triggers (Cron / robfig cron v3)                │
│  • Supervised Workers (Restart policies & health tracking)  │
└───────────────────────────┬─────────────────────────────────┘
                            │ Spawns & Supervises (internal/trigger/runner.go)
                            ▼
               ┌────────────────────────┐
               │    External Scripts    │
               │  (TypeScript via Bun)  │
               └────────────┬───────────┘
                            │ Calls MCP Tools (HTTP/SSE or IPC)
                            ▼
               ┌────────────────────────┐
               │    MCP Tool Server     │  (internal/server, internal/registry)
               │ (Native & Satellite)   │
               └────────────────────────┘
```

### Key Components

| Concept | Role | Location |
|---|---|---|
| **Trigger Manager** | Evaluates event rules, cron schedules, and worker lifecycles | `internal/trigger/manager.go` |
| **Rule Engine** | Smart search AST (`and`, `or`, `not`, dot-notation field lookups, ops) | `internal/trigger/rule.go` |
| **Supervised Runner** | Subprocess execution, timeout management, stdout/stderr capture | `internal/trigger/runner.go` |
| **Event Bus** | Central transport for CloudEvents fan-out | `internal/supervisor/event_bus.go` |
| **Tool Registry & MCP** | Exposes native tools and satellite tools over MCP HTTP/SSE and CLI | `internal/registry/`, `internal/server/` |
| **Audit Store** | SQLite database recording all script runs and tool calls | `internal/store/audit.go` |
| **Chat Router** | Webex 1:1 Bot DM chat control plane (notifications, questions, requests; no agent management) | `~/.config/clara/scripts/assistant/chat_router.ts` |
| **Satellite Setup** | Auto-connects MacBook (`sophia`) to Mac mini (`eve`) via reverse SSH | `scripts/setup_sophia.sh` |

### Removed Components

- **Web UI & Frontend** — deleted (`internal/webui/`, `frontend/` removed in favor of Discord/Webex).
- **Starlark interpreter** — deleted (`internal/interpreter/` is gone).
- **YAML state machines & Actuators** — deleted. Workflows are external scripts.
- **Bubbletea TUI & Chat REPL** — deleted (`internal/tui/`, `clara chat`, `clara dashboard` removed).
- **HITL Approvals & Builder Mode** — deleted.

---

## CLI Surface

```bash
# Daemon Management
clara serve                         # Start the daemon in foreground
clara status                        # Report trigger counts, tool counts, and daemon status
clara {start,stop,status,logs}      # macOS LaunchAgent management (daemon)
clara agent {list,new,send,tail,cancel}  # Dev agent sessions (opencode)

# Triggers
clara trigger list                  # List all loaded triggers
clara trigger show <id>             # Show trigger definition and match rules
clara trigger run <id>              # Manually run a trigger script

# Execution Runs & Audit
clara run list [-n N]               # Inspect recent execution runs
clara run show <id>                 # View run details (stdout, stderr, exit code, event)

# Tools & MCP
clara tool list                     # List registered MCP tools
clara tool show <name>              # Show JSON schema for a tool
clara tool call <name> -a '<json>'  # Execute a tool directly
clara types gen [--out path]        # Auto-generate TypeScript definitions (.d.ts) for tools
clara mcp list                      # List external MCP servers

# Events
clara event emit --type=<t> -d '<json>'  # Emit a CloudEvent onto the event bus
clara event logs [-n N] [-f]             # Stream CloudEvents from the event bus
```

---

## Trigger Definition Schema

Triggers are defined in YAML files in `~/.config/clara/tasks/` (or paths in `task_dirs`):

```yaml
# Event Trigger Example
id: email-invoice-processor
name: Email Invoice Processor
description: Routes invoice emails to an automated TypeScript processing script
type: event
debounce: 500ms           # optional: wait for quiet period before running
throttle: 1s              # optional: rate limit consecutive executions
match:
  and:
    - field: type
      op: equals
      value: email.received
    - field: data.mailbox
      op: equals
      value: inbox
    - or:
        - field: data.subject
          op: contains
          value: Invoice
        - field: data.subject
          op: regex
          value: "(?i)receipt|bill"
action:
  exec: bun
  args: ["run", "scripts/process_invoice.ts"]
  pass_event: stdin       # stdin | env | arg | none
  timeout: 30s

---
# Worker Trigger Example
id: telegram-bridge-worker
name: Telegram Bridge Worker
description: Supervised long-running daemon process
type: worker
action:
  exec: python3 workers/telegram_bridge.py
  restart: always         # always | on_failure | never
  restart_delay: 5s
  max_restarts: 10
```

---

## Build / Lint / Test Commands

```bash
make build          # compile bin/clara and integration plugins
go build ./cmd/clara

make test           # go test ./... -timeout 60s
go test ./internal/trigger -run TestRule -v

make vet            # go vet ./...
make lint           # staticcheck ./...
make fmt            # golines -m 100 --base-formatter goimports -w ./...

go mod tidy         # after adding/removing dependencies
make install        # install as macOS LaunchAgent
make install-clara  # fast install of Go binary & plugins only
```

All committed code must pass `go vet ./...` and `staticcheck ./...` with no warnings or errors.

---

## Project Structure

```
cmd/
  clara/            # Unified CLI binary (root, serve, agent, triggers, runs, tools, events)
  integrations/     # Native Go integration SENSOR plugins (go-plugin RPC)
    chrome/         # Browser automation bridge
    discord/        # Discord relay (via Eve)
    llm/            # LLM multiplexer (Gemini, Ollama)
    task/           # Task tracking
    tmux/           # Terminal multiplexer
    web/            # Web search
    webex/          # Webex relay (via Eve)
    zk/             # Zettelkasten/Obsidian vault
internal/
  trigger/          # Trigger Engine: rules AST, runner, trigger manager
  store/            # SQLite store (runs, tool audits, vec search)
  registry/         # Central tool registry with audit logging
  server/           # HTTP, Streamable HTTP & MCP SSE server
  supervisor/       # EventBus and CloudEvent core types
  config/           # Config loader (~/.config/clara/config.yaml)
  ipc/              # Unix domain socket IPC protocol
  loghub/           # Central ring-buffer log hub
  ringbuf/          # Thread-safe circular buffer
pkg/
  contract/         # go-plugin RPC contracts shared by daemon and integrations
  sdk/              # Script/plugin SDK helpers
  acp/              # Agent Client Protocol client: JSON-RPC conn, process spawn, TextGen
```

---

## Code Style & Formatting

- **Line length:** 100 characters (`golines -m 100`).
- **Formatter:** `golines` + `goimports` (run `make fmt` before committing).
- Tabs for indentation, no semicolons, double quotes for strings.
- Struct field tags column-aligned within a struct.

**Import order** (three groups, blank line between):
```go
import (
    "context"
    "fmt"

    "github.com/cockroachdb/errors"
    "github.com/rs/zerolog"

    "github.com/brightpuddle/clara/internal/config"
)
```

**Naming:** `snake_case.go` files, `lowerCamelCase` unexported, `CamelCase` exported, `New<Type>(...)` constructors. Strongly-typed structs with JSON/YAML tags.

---

## Error Handling & Logging

```go
import "github.com/cockroachdb/errors"

return errors.Wrap(err, "failed to parse trigger rule")
return errors.Newf("invalid operator: %q", op)
```

- Always wrap errors with context using `errors.Wrap` or `errors.Newf`.
- Structured logging using `zerolog`:
```go
log.Info().Str("trigger_id", id).Str("event_type", ev.Type).Msg("trigger fired")
```
- Integration plugins must never write to stdout (reserved for go-plugin RPC framing); use stderr or `zerolog`.

---

## Concurrency & Safety

- Use `github.com/sourcegraph/conc` for goroutine pools with panic recovery.
- All long-running goroutines and processes must be bounded by a `context.Context`.

---

## Multi-Host Topology & Conversational Control Plane

### Two-Computer Model
- **`eve` (M4 Mac mini 64GB):** Always-on Coordinator Hub. Runs Webex/Discord bot connections, central triggers, and the audit log SQLite store.
- **`sophia` (M4 MacBook Pro 24GB):** VPN & Session Satellite. Connects to Cisco AnyConnect VPN. Reaches `eve` via an outbound reverse SSH tunnel (`ssh -NT -R 14444:127.0.0.1:4444 nathan@eve.brightpuddle.com`) managed by `com.brightpuddle.clara.vpn-tunnel.plist`.
- **`laptop.*` MCP Namespace:** `eve` mounts `sophia` via Streamable HTTP (`http://127.0.0.1:14444/mcp`). All laptop capabilities (`tmux`, `shell`, `chrome_nathan`, `macos`, `zk`) appear under `laptop.*` with local precedence protection.

### Chat Control Plane
- **Webex 1:1 bot DM:** The interactive channel for notifications, questions, and requests (`status`, `runs`, `triggers`, `run`, `code`, free-form assistant chat).
- **Discord `#notify`:** Notification/triage stream (e.g. Seller incident cards); the chat router also answers messages typed there. Other Discord channels are not routed. Discord is a known-good, shelved integration: development focuses on Webex.

---

## Agent Management Core (in development)

Clara is gaining a first-class agent management core (`internal/agents`, builtin
`agent` tools, `agent.*` CloudEvents) that drives agents such as `opencode` over ACP or its peer service. It is the foundation for a future
iPhone/Mac client. Read these before touching it:

- Roadmap (read first; ordering of all tracks): `docs/ROADMAP.md`
- Terminal cockpit plan: `docs/superpowers/plans/2026-11-04-terminal-cockpit.md`
- Design: `docs/superpowers/specs/2026-11-04-cockpit-design.md`
- Schema and adapter interface: `docs/superpowers/specs/2026-11-04-cockpit-event-schema-design.md`
- Evidence from spikes: `docs/superpowers/specs/2026-11-04-opencode-v2-spike.md`
- Plan and task status: `docs/superpowers/plans/2026-11-04-agent-core-and-cockpit.md`
- Decisions: `docs/adr/`; vocabulary: `docs/GLOSSARY.md`

---

## Architectural Guardrails (run before every commit)

```bash
make arch          # go-arch-lint: package layering (.go-arch-lint.yml)
make sqlc-check    # generated audit queries match internal/store/storedb/
make vet && make lint && make test
```

- **Layering:** `.go-arch-lint.yml` is the source of truth and **it is a living document**.
  The rules exist to keep dependencies understandable and the build stable, not to slow
  development. A `make arch` failure is a prompt to decide, not a wall:
  1. *Usually the code is in the wrong place.* If two components need the same logic, move it
     to a shared leaf package under `pkg/` (e.g. `pkg/acp`, `pkg/contract`, `pkg/sdk`) and list
     it in `commonComponents`. Leaf packages may be imported by anything and must not import
     `internal/` or `cmd/`. Do not duplicate code to dodge a rule.
  2. *Sometimes the architecture is what is wrong.* If a new component, a new layer or a new
     dependency edge is the right design, edit `.go-arch-lint.yml` in the same commit, keep
     the layer comment at the top of the file accurate, and say why in the commit message.
     Edges that change the layering story (a lower layer now depending on a higher one, a new
     tier) also get a short ADR in `docs/adr/`. Routine additions (a new package, a new
     integration, a new `pkg/` leaf) need no ADR and no permission.
  3. *Avoid debt.* Do not add `TODO(arch-debt)` markers or broad allow entries to silence a
     failure; fix it by (1) or (2). If you must defer, tell the user in your summary.
  Every new package must be attached to a component, and `make arch` must pass before commit.
  Test files are excluded from the check.
- **Audit SQL:** edit `internal/store/storedb/schema.sql` and `queries/audit.sql`, then
  `make sqlc`. Never hand-edit generated files. The runtime DDL in `audit.go` must match
  `schema.sql` (`TestAuditSchemaMatchesSQLC`).
- **Session lifecycle:** legal agent session state moves live in one table,
  `internal/agents/state.go` (`CanTransition`). Changing when or how a session changes state
  means updating that table and `state_test.go`. Runner tests run with strict transitions
  and panic on an illegal move; production logs it and applies the move.
- **Intentionally untyped:** MCP tool args, script payloads and CloudEvent `data` are
  `map[string]any` on purpose. Do not introduce generated types for them.

---

## Development Process (any agent or human)

1. Read this file, `docs/GLOSSARY.md`, and the relevant plan before starting.
2. The plan file is the source of truth for task status. Mark a task `[~]` when
   you start and `[x]` with the short commit SHA when done.
3. Write tests first (red, green, refactor). Prefer fixture-driven tests for
   protocol code; recordings live in `testdata/`. Tests that need a real agent
   or network are opt-in (build tag `integration`) and must use cheap models.
4. Run `make test` (and lint) before each commit; use `CI=true` for watch-mode
   tools.
5. Commit small, with conventional messages (`feat(agents): ...`).
6. Record significant decisions as a new ADR in `docs/adr/` before implementing
   a deviation. Update the design specs when reality differs from them.
7. Development happens directly on `main`. Never rewrite or delete the user's
   uncommitted work (the tree may hold unrelated files); stage only your own paths.
