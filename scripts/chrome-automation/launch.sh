#!/bin/sh
# Launch a dedicated Chrome instance for Clara/seller automation.
#
# A separate --user-data-dir gives this instance its own extension install,
# native-messaging manifests, tabs, sessions, and window server identity. It
# never shares windows or focus with the interactive browser.
set -eu

APP="${CLARA_CHROME_APP:-/Applications/Google Chrome.app}"
DATA_DIR="${CLARA_CHROME_USER_DATA_DIR:-$HOME/.local/share/clara/chrome-automation}"
PROFILE_DIR="${CLARA_CHROME_PROFILE_DIR:-Default}"

if [ ! -d "$APP" ]; then
  echo "chrome-automation: app not found: $APP" >&2
  echo "set CLARA_CHROME_APP (Chrome for Testing or Chromium works too)" >&2
  exit 1
fi

mkdir -p "$DATA_DIR"

# -n: new instance; -g: do not bring it to the foreground when launched.
exec /usr/bin/open -gna "$APP" --args \
  --user-data-dir="$DATA_DIR" \
  --profile-directory="$PROFILE_DIR" \
  --no-first-run \
  --no-default-browser-check \
  --disable-backgrounding-occluded-windows \
  --disable-renderer-backgrounding \
  --disable-features=CalculateNativeWinOcclusion
