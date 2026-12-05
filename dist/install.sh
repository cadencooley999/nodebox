#!/bin/sh
# ark installer — user-level, no sudo on macOS.
#
#   curl -fsSL https://your-host/ark/install.sh | sh
#
# Environment:
#   ARK_DIST_BASE  where the binaries live (default: same host as this script)
#   ARK_SIZE       vault ceiling on macOS (default 40g)
set -eu

# When piped, stdin is the script itself. Put the terminal back so the
# password prompt works.
if [ ! -t 0 ]; then
  if (exec </dev/tty) 2>/dev/null; then exec </dev/tty; fi
fi

BASE="${ARK_DIST_BASE:-__BASE__}"
OS=$(uname -s)
ARCH=$(uname -m)

case "$OS-$ARCH" in
  Darwin-arm64)          BIN=ark-darwin-arm64 ;;
  Darwin-x86_64)         BIN=ark-darwin-amd64 ;;
  Linux-aarch64|Linux-arm64) BIN=ark-linux-arm64 ;;
  Linux-x86_64)          BIN=ark-linux-amd64 ;;
  *) echo "unsupported platform: $OS $ARCH" >&2; exit 1 ;;
esac

say() { printf '\n\033[1m%s\033[0m\n' "$*"; }
warn() { printf '  ! %s\n' "$*"; }

BIN_DIR="$HOME/.local/bin"
APP_DIR="$HOME/.local/share/ark"
CONF_DIR="$HOME/.config/ark"
mkdir -p "$BIN_DIR" "$APP_DIR" "$CONF_DIR"

say "downloading ark for $OS $ARCH"
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
if ! curl -fsSL "$BASE/$BIN" -o "$TMP/ark"; then
  echo "download failed: $BASE/$BIN" >&2
  echo "if this is a local file, set ARK_DIST_BASE to the folder's URL." >&2
  exit 1
fi
chmod +x "$TMP/ark"
mv "$TMP/ark" "$APP_DIR/ark"
ln -sf "$APP_DIR/ark" "$BIN_DIR/ark"
say "installed $APP_DIR/ark"

# ------------------------------------------------------------------ the vault
VAULT_DIR="$HOME/Library/Application Support/Ark"
MOUNT="$VAULT_DIR/mnt"
VAULT="$VAULT_DIR/ark.sparsebundle"

MOUNTED() { mount | grep -Fq "on $MOUNT "; }

if [ "$OS" = "Darwin" ]; then
  if [ ! -d "$VAULT" ]; then
    say "creating an encrypted vault"
    mkdir -p "$VAULT_DIR"
    SIZE="${ARK_SIZE:-40g}"
    echo "  Choose a passphrase for the vault. It is the only key to these files;"
    echo "  Apple cannot recover it, and neither can I. Two prompts follow."
    diskutil image create blank --fs APFS --type SPARSEBUNDLE --encrypt \
      --size "$SIZE" --volumeName Ark --nobrowse "$VAULT"
  fi
  mkdir -p "$MOUNT"
  if ! MOUNTED; then
    say "unlocking the vault"
    diskutil image attach --nobrowse --mountPoint "$MOUNT" "$VAULT" >/dev/null
  fi
  ROOT="$MOUNT"

  # unlock modes: ask (default) | keychain | manual
  # ask      — a password dialog appears when you log in. Nothing is stored.
  # keychain — stashed in the login Keychain, unlocks silently.
  # manual   — nothing automatic; you run the unlock script yourself.
  UNLOCK_MODE="${ARK_UNLOCK:-ask}"
  case "$UNLOCK_MODE" in ask|keychain|manual) ;; *) UNLOCK_MODE=ask ;; esac

  cat > "$APP_DIR/unlock.sh" <<'EOS'
#!/bin/sh
# Unlock the ark vault. Safe to run any time; does nothing if already open.
CFG="$HOME/.config/ark/env"
[ -f "$CFG" ] && . "$CFG"
VAULT="$HOME/Library/Application Support/Ark/ark.sparsebundle"
MOUNT="$HOME/Library/Application Support/Ark/mnt"
MODE=$(cat "$HOME/.config/ark/unlock-mode" 2>/dev/null || echo ask)
[ -f "$VAULT" ] || [ -d "$VAULT" ] || { echo "no vault at $VAULT" >&2; exit 1; }
mount | grep -Fq "on $MOUNT " && exit 0
mkdir -p "$MOUNT"

if [ "$MODE" = keychain ]; then
  security find-generic-password -s ark-vault -w 2>/dev/null |
    diskutil image attach --stdinpassphrase --nobrowse --mountPoint "$MOUNT" "$VAULT" >/dev/null
  exit $?
fi

if [ -t 0 ] && [ "$MODE" = manual ]; then
  printf 'vault passphrase: '
  stty -echo; read -r vp; stty echo; echo
else
  vp=$(osascript \
    -e 'display dialog "Passphrase for your ark" default answer "" with hidden answer buttons {"Later","Unlock"} default button "Unlock" with title "Ark"' \
    -e 'text returned of result' 2>/dev/null) || exit 1
fi
[ -n "$vp" ] || exit 1
printf '%s' "$vp" |
  diskutil image attach --stdinpassphrase --nobrowse --mountPoint "$MOUNT" "$VAULT" >/dev/null
EOS
  chmod 755 "$APP_DIR/unlock.sh"
  printf '%s' "$UNLOCK_MODE" > "$CONF_DIR/unlock-mode"

  if [ "$UNLOCK_MODE" = keychain ] && ! security find-generic-password -s ark-vault -w >/dev/null 2>&1; then
    printf '  vault passphrase to store: '
    stty -echo; read -r vp; stty echo; echo
    security add-generic-password -s ark-vault -a "$USER" -w "$vp" -U \
      -T "$APP_DIR/ark" >/dev/null
  fi
else
  ROOT="${ARK_ROOT:-$HOME/Ark}"
  mkdir -p "$ROOT"
  warn "on Linux this installer does not create an encrypted container."
  warn "point ARK_ROOT at a LUKS or gocryptfs mount if you want encryption."
fi

# ------------------------------------------------------------------ the login
if [ ! -f "$CONF_DIR/auth" ]; then
  say "setting up the login"
  "$APP_DIR/ark" setup -root "$ROOT" -auth "$CONF_DIR/auth" -user "${USER:-ark}"
else
  say "keeping the existing login at $CONF_DIR/auth"
fi

# ----------------------------------------------------------------- the tunnel
SHARE_BASE=""
if command -v tailscale >/dev/null 2>&1; then
  HOST=$(tailscale status --json 2>/dev/null |
    sed -n 's/.*"DNSName"[ ]*:[ ]*"\([^"]*\)".*/\1/p' | head -1 | sed 's/\.$//')
  if [ -n "$HOST" ]; then
    SHARE_BASE="https://$HOST:8443"
    say "tailscale found: $SHARE_BASE"
    echo "  turn the tunnel on with:  tailscale funnel --bg 8443"
  fi
else
  warn "Tailscale is not installed. Share links need it (or any tunnel)."
  warn "Install the standalone build from tailscale.com/download"
fi

cat > "$CONF_DIR/env" <<EOF
export ARK_ROOT="$ROOT"
export ARK_AUTH="$CONF_DIR/auth"
export ARK_BIND=127.0.0.1
export ARK_PORT=8099
export SHARE_ROOT="$ROOT/.shares"
export SHARE_BIND=127.0.0.1
export SHARE_PORT=8443
export ARK_SHARE_BASE="$SHARE_BASE"
EOF
chmod 600 "$CONF_DIR/env"

# ---------------------------------------------------------------- background
if [ "$OS" = "Darwin" ]; then
  LA="$HOME/Library/LaunchAgents"
  mkdir -p "$LA"

  # services wait for the vault to be mounted, then start. Nothing to babysit:
  # unlock whenever you like and they come up on their own.
  cat > "$APP_DIR/run.sh" <<'EOS'
#!/bin/sh
. "$HOME/.config/ark/env"
MOUNT="$HOME/Library/Application Support/Ark/mnt"
while ! mount | grep -Fq "on $MOUNT "; do sleep 2; done
exec "$HOME/.local/share/ark/ark" "$1"
EOS
  chmod 755 "$APP_DIR/run.sh"

  cat > "$LA/net.ark.vault.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>net.ark.vault</string>
  <key>ProgramArguments</key><array><string>$APP_DIR/unlock.sh</string></array>
  <key>RunAtLoad</key><true/>
  <key>StandardErrorPath</key><string>$APP_DIR/vault.log</string>
  <key>StandardOutPath</key><string>$APP_DIR/vault.log</string>
</dict></plist>
EOF
  for svc in ui share; do
    case "$svc" in ui) cmd=serve ;; *) cmd=share ;; esac
    cat > "$LA/net.ark.$svc.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>net.ark.$svc</string>
  <key>ProgramArguments</key><array><string>$APP_DIR/run.sh</string><string>$cmd</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ThrottleInterval</key><integer>10</integer>
  <key>StandardErrorPath</key><string>$APP_DIR/$svc.log</string>
  <key>StandardOutPath</key><string>$APP_DIR/$svc.log</string>
</dict></plist>
EOF
  done
  for l in ui share vault; do
    launchctl unload "$LA/net.ark.$l.plist" 2>/dev/null || true
  done
  for l in vault ui share; do launchctl load "$LA/net.ark.$l.plist"; done
  sleep 1
  say "done"
  echo "  open:  http://127.0.0.1:8099"
  [ -n "$SHARE_BASE" ] && echo "  share: tailscale funnel --bg 8443  →  $SHARE_BASE/s/…"
  echo "  vault: $VAULT"
  case "$UNLOCK_MODE" in
    ask)      echo "  unlock: a password dialog appears at login. Nothing is stored." ;;
    keychain) echo "  unlock: silently from the login Keychain." ;;
    manual)   echo "  unlock: run $APP_DIR/unlock.sh yourself." ;;
  esac
  echo "  relock: diskutil unmount \"$MOUNT\""
  echo "  awake:  keep the Mac awake while sharing (System Settings → Battery)"
else
  say "done"
  echo "  run:  $APP_DIR/ark serve"
  echo "  and:  $APP_DIR/ark share"
  echo "  with: . $CONF_DIR/env"
fi
