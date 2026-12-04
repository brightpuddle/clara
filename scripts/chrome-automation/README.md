# Dedicated Chrome automation instance

The Clara browser bridge is per profile, but a profile inside your daily Chrome
still shares that app's Dock icon, Cmd-Tab entry, Spaces, and focus. This setup
adds a second Chrome process with its own `--user-data-dir`, so automation gets
its own windows, extension, native-messaging manifest, sessions, and socket
connection. Your interactive Chrome is never launched, focused, or otherwise
touched.

```
interactive Chrome ── extension-nathan ── com.brightpuddle.clara.nathan ── chrome-nathan.sock
automation Chrome  ── extension-alexandra ─ com.brightpuddle.clara.alexandra ─ chrome-alexandra.sock
```

## 1. Create the instance profile

```bash
export AUTOMATION_DIR="$HOME/.local/share/clara/chrome-automation"
export AUTOMATION_PROFILE="alexandra"   # matches seller's chrome_alexandra.*

mkdir -p "$AUTOMATION_DIR"
clara chrome update-extension --profile "$AUTOMATION_PROFILE"
./scripts/chrome-automation/launch.sh
```

In the automation window:

1. Open `chrome://extensions`, enable Developer mode.
2. Load unpacked → `~/.local/share/clara/extension-alexandra`.
3. Copy the extension ID.
4. Quit that Chrome instance (Cmd-Q).

## 2. Install the native messaging host inside the instance

```bash
clara chrome setup-native <EXTENSION_ID> \
  --profile "$AUTOMATION_PROFILE" \
  --user-data-dir "$AUTOMATION_DIR"
```

This writes the manifest to
`$AUTOMATION_DIR/NativeMessagingHosts/com.brightpuddle.clara.alexandra.json`
instead of your interactive Chrome's user-level directory. Relaunch the
instance with `launch.sh`.

If the extension does not turn green, check
`~/.local/share/clara/chrome-native-host-alexandra.log`.

## 3. Point seller at it

Add to `/Users/nathan/src/seller/.env` (loaded by `scripts/run-server`):

```bash
CLARA_CHROME_USER_DATA_DIR=$HOME/.local/share/clara/chrome-automation
CLARA_CHROME_PROFILE_DIR=Default
# Optional: Chrome for Testing / Chromium instead of branded Chrome.
# CLARA_CHROME_APP=/Applications/Google Chrome for Testing.app
# CLARA_CHROME_BIN=/Applications/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing
# Optional: fully custom launcher.
# CLARA_CHROME_LAUNCH_CMD=...
```

`CLARA_CHROME_USER_DATA_DIR` is what turns seller's wake path from "activate
my profile" into "launch the automation instance". With neither
`CLARA_CHROME_USER_DATA_DIR` nor `CLARA_CHROME_LAUNCH_CMD` set, seller fails
fast and logs a warning instead of touching your browser.

## 4. Keep only one owner of the socket

Disable or remove the same extension (`Clara Browser Bridge (alexandra)`) from
your interactive Chrome. The daemon accepts one bridge connection per profile;
whichever Chrome connects last owns `chrome-alexandra.sock`. If both instances
load it, automation and your browsing can still race.

## 5. Log in once

Sign in to Vinted, OfferUp, Facebook Marketplace, and Google in the automation
instance. Those sessions now live in `$AUTOMATION_DIR`, independent of your
daily browsing. This also makes seller's flows more stable: nothing you do in
your own Chrome can change the automation profile's cookies or tabs.

## 6. Optional: start it at login

Copy the launch script somewhere stable and install the LaunchAgent:

```bash
mkdir -p ~/.config/clara/scripts/chrome-automation
cp scripts/chrome-automation/launch.sh ~/.config/clara/scripts/chrome-automation/
chmod +x ~/.config/clara/scripts/chrome-automation/launch.sh

cp scripts/chrome-automation/com.brightpuddle.clara.chrome-automation.plist \
  ~/Library/LaunchAgents/
launchctl bootstrap gui/$(id -u) \
  ~/Library/LaunchAgents/com.brightpuddle.clara.chrome-automation.plist
```

The instance starts minimized/background via `open -g` and stays out of the way.
Because it is a separate `--user-data-dir`, launching it cannot activate your
interactive Chrome.

## Notes

- Branded Chrome has been tightening `--load-extension`; loading unpacked once
  through `chrome://extensions` is the reliable path. Chrome for Testing or
  Chromium also gives the instance a distinct Dock icon and app identity.
- The three background flags (`--disable-backgrounding-occluded-windows`,
  `--disable-renderer-backgrounding`, `--disable-features=CalculateNativeWinOcclusion`)
  keep background tabs rendering so CDP screenshots work while minimized.
- Screenshots now use `Page.captureScreenshot` over the DevTools protocol, so
  Clara no longer un-minimizes a window to capture it.
