# 0012: Workflows live in their own repo; secrets come from the keychain

Date: 2026-11-24. Status: accepted. Secrets storage superseded by ADR 0013 (flat files).

## Context

Live workflows (`~/.config/clara/scripts`, triggers, rules) had no version control, and
`config.yaml` held plaintext tokens. `config.Save` also rewrote the whole file with resolved
values, so any `clara mcp add/remove` would have re-written secrets to disk.

## Decision

- Personal workflows are not part of the clara codebase. `~/.config/clara` is its own git
  repo with an allowlist-style `.gitignore`: scripts, `triggers-available/`, rule/theme/sync
  YAML, and `config.yaml`. Runtime state (`audit.db`, `learned_rules.yaml`), `certs/`,
  built `integrations/`, installed `schemas/` and `sdk/`, and per-host `conf.d/` are not tracked.
- Enabled triggers are per-host symlinks in `triggers/` and are not tracked.
- Secrets: 1Password vault `Clara` is the source of truth; a sync script copies items into
  the login keychain as `op-<title>` on each host. Config references them as
  `${keychain:op-<title>}`, resolved at load via `/usr/bin/security` (after YAML parsing,
  never re-expanded). A missing item is a startup error. `config.Save` preserves references.
  `clara secrets check` verifies a host. Scripts never read secrets directly; tools do.
- A native encrypted vault was rejected: it would still need a master key, and the keychain
  is that place.

## Consequences

- Eve must keep its login keychain unlocked (auto-login, no lock timeout).
- Per-host config: shared `config.yaml` plus `hosts/<host>.yaml`, linked as `conf.d/host.yaml`
  by `hosts/apply.sh`; triggers are enabled per host from `hosts/<host>.triggers`.
- The daemon never writes the merged config back. `clara mcp add/remove` edit only the file
  that owns the entry (new entries go to the host file).
- Roadmap A5 is satisfied.
- After a fresh login the keychain prompts for approval of the secrets, so an unattended
  reload is not fully resilient. Accepted: one user, the host rarely reloads, and keychain
  plus 1Password are established frameworks. If it becomes a problem, try
  `security set-generic-password-partition-list -S apple-tool:,apple:` in the sync script
  (needs the login password at sync time; untested).

