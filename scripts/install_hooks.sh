#!/usr/bin/env bash
# scripts/install_hooks.sh
#
# Cleans up legacy Antigravity (agy) hooks from ~/.gemini/config/hooks.json.
# It deliberately does NOT install workflow scripts: they live in their own repo at
# ~/.config/clara (ADR 0012). It used to copy scripts/assistant/ over the live scripts,
# silently reverting uncommitted edits on every `make install-clara`.
# Safe to run on both Eve (hub) and Sophia (satellite).

set -euo pipefail

GEMINI_CONFIG_DIR="$HOME/.gemini/config"
HOOKS_FILE="$GEMINI_CONFIG_DIR/hooks.json"

# Remove legacy agy hooks registration so agy runs standalone
rm -f "$HOOKS_FILE"
echo "✅ Cleaned up legacy agy hooks ($HOOKS_FILE)"
