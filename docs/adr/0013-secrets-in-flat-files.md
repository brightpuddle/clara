# 0013: Secrets come from flat files, not the keychain

Date: 2026-12-04. Status: accepted. Supersedes the secrets part of ADR 0012.

## Context

ADR 0012 resolved `${keychain:op-<title>}` through `/usr/bin/security`. In practice the login
keychain is unavailable to anything without an unlocked GUI session: over SSH every `clara`
invocation that loads config fails with "User interaction is not allowed" unless the keychain
is unlocked by hand. That also broke `clara logs`, `clara run list` and the chat router's
subprocess calls whenever they were exercised from an SSH shell. A fresh login also prompts
for item approval (ADR 0012, Consequences). The keychain's behaviour is hard to reason about
for a headless background agent.

## Decision

- Config references are `${secret:<name>}`. They resolve to the file `<name>` in the secrets
  directory: `$CLARA_SECRETS_DIR`, default `~/.local/share/clara/secrets`.
- The directory is outside `~/.config/clara` (a git repo) and so cannot be committed by
  accident. Directory mode 0700, files 0400.
- A file readable by group or others is an error (same rule as SSH keys). A missing file is
  an error, as before. Names cannot contain path separators or start with a dot.
- 1Password vault `Clara` stays the source of truth. `~/bin/cp-passwords` writes the files on
  each host. `clara secrets check` verifies a host.
- Resolution is still after YAML parse and never re-expanded.
- `${keychain:...}` is removed (no compatibility shim; one user).

## Consequences

- No unlock, approval or GUI dependency: works over SSH, from LaunchAgents and after reboot.
- Security posture matches the SSH keys already stored the same way: protection is file
  permissions and disk encryption, not a keychain ACL.
- Secrets are at rest in plaintext on disk (user-only). Accepted.
- Each host needs `cp-passwords` run once after this change, before restarting its daemon.
