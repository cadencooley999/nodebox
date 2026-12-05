#!/bin/sh
# nodebox installer — everything user-level, no sudo, no Gatekeeper prompt.
#
#   curl -fsSL https://github.com/cadencooley999/nodebox/releases/latest/download/install.sh | sh
#
# Environment:
#   NODEBOX_DIST_BASE  where the binaries live (default: the release this came from)
#   NODEBOX_SIZE       vault ceiling on macOS (default 40g)
#   NODEBOX_UNLOCK     ask | keychain | manual  (default ask)
set -eu

# When piped, stdin is the script itself. Put the terminal back so prompts work.
if [ ! -t 0 ]; then
  if (exec </dev/tty) 2>/dev/null; then exec </dev/tty; fi
fi

BASE="${NODEBOX_DIST_BASE:-__BASE__}"
OS=$(uname -s)
ARCH=$(uname -m)

case "$OS-$ARCH" in
  Darwin-arm64)              BIN=nodebox-darwin-arm64 ;;
  Darwin-x86_64)             BIN=nodebox-darwin-amd64 ;;
  Linux-aarch64|Linux-arm64) BIN=nodebox-linux-arm64 ;;
  Linux-x86_64)              BIN=nodebox-linux-amd64 ;;
  *) echo "unsupported platform: $OS $ARCH" >&2; exit 1 ;;
esac

say()  { printf '\n\033[1m%s\033[0m\n' "$*"; }
warn() { printf '  ! %s\n' "$*"; }

BIN_DIR="$HOME/.local/bin"
APP_DIR="$HOME/.local/share/nodebox"
CONF_DIR="$HOME/.config/nodebox"
mkdir -p "$BIN_DIR" "$APP_DIR" "$CONF_DIR"

say "downloading nodebox for $OS $ARCH"
TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
if ! curl -fsSL "$BASE/$BIN" -o "$TMP/nodebox"; then
  echo "download failed: $BASE/$BIN" >&2
  echo "if the files are local, set NODEBOX_DIST_BASE to their URL." >&2
  exit 1
fi
chmod +x "$TMP/nodebox"
mv "$TMP/nodebox" "$APP_DIR/nodebox"
ln -sf "$APP_DIR/nodebox" "$BIN_DIR/nodebox"
say "installed $APP_DIR/nodebox"

# ------------------------------------------------------------------ the vault
VAULT_DIR="$HOME/Library/Application Support/NodeBox"
MOUNT="$VAULT_DIR/mnt"
VAULT="$VAULT_DIR/nodebox.sparsebundle"
MOUNTED() { mount | grep -Fq "on $MOUNT "; }

if [ "$OS" = "Darwin" ]; then
  if [ ! -d "$VAULT" ]; then
    say "creating an encrypted vault"
    mkdir -p "$VAULT_DIR"
    SIZE="${NODEBOX_SIZE:-40g}"
    echo "  Choose a passphrase for the vault. It is the only key to these files;"
    echo "  Apple cannot recover it, and neither can I. Two prompts follow."
    diskutil image create blank --fs APFS --type SPARSEBUNDLE --encrypt \
      --size "$SIZE" --volumeName NodeBox --nobrowse "$VAULT"
  fi
  mkdir -p "$MOUNT"
  if ! MOUNTED; then
    say "unlocking the vault"
    diskutil image attach --nobrowse --mountPoint "$MOUNT" "$VAULT" >/dev/null
  fi
  ROOT="$MOUNT"

  # ask      — a password dialog when you log in. Nothing is stored.
  # keychain — stashed in the login Keychain, readable only by this binary.
  # manual   — nothing automatic; run unlock.sh yourself.
  UNLOCK_MODE="${NODEBOX_UNLOCK:-ask}"
  case "$UNLOCK_MODE" in ask|keychain|manual) ;; *) UNLOCK_MODE=ask ;; esac
  printf '%s' "$UNLOCK_MODE" > "$CONF_DIR/unlock-mode"

  cat > "$APP_DIR/unlock.sh" <<'EOS'
#!/bin/sh
# Unlock the nodebox vault. Safe to run any time; does nothing if already open.
CFG="$HOME/.config/nodebox/env"
[ -f "$CFG" ] && . "$CFG"
VAULT="$HOME/Library/Application Support/NodeBox/nodebox.sparsebundle"
MOUNT="$HOME/Library/Application Support/NodeBox/mnt"
MODE=$(cat "$HOME/.config/nodebox/unlock-mode" 2>/dev/null || echo ask)
[ -d "$VAULT" ] || { echo "no vault at $VAULT" >&2; exit 1; }
mount | grep -Fq "on $MOUNT " && exit 0
mkdir -p "$MOUNT"

if [ "$MODE" = keychain ]; then
  security find-generic-password -s nodebox-vault -w 2>/dev/null |
    diskutil image attach --stdinpassphrase --nobrowse --mountPoint "$MOUNT" "$VAULT" >/dev/null
  exit $?
fi

if [ -t 0 ] && [ "$MODE" = manual ]; then
  printf 'vault passphrase: '
  stty -echo; read -r vp; stty echo; echo
else
  vp=$(osascript \
    -e 'display dialog "Passphrase for nodebox" default answer "" with hidden answer buttons {"Later","Unlock"} default button "Unlock" with title "nodebox"' \
    -e 'text returned of result' 2>/dev/null) || exit 1
fi
[ -n "$vp" ] || exit 1
printf '%s' "$vp" |
  diskutil image attach --stdinpassphrase --nobrowse --mountPoint "$MOUNT" "$VAULT" >/dev/null
EOS
  chmod 755 "$APP_DIR/unlock.sh"

  if [ "$UNLOCK_MODE" = keychain ] && ! security find-generic-password -s nodebox-vault -w >/dev/null 2>&1; then
    printf '  vault passphrase to store: '
    stty -echo; read -r vp; stty echo; echo
    security add-generic-password -s nodebox-vault -a "$USER" -w "$vp" -U \
      -T "$APP_DIR/nodebox" >/dev/null
  fi
else
  ROOT="${NODEBOX_ROOT:-$HOME/nodebox}"
  mkdir -p "$ROOT"
  warn "on Linux this installer does not create an encrypted container."
  warn "point NODEBOX_ROOT at a LUKS or gocryptfs mount if you want encryption."
fi

# ------------------------------------------------------------------ the login
if [ ! -f "$CONF_DIR/auth" ]; then
  say "setting up the login"
  "$APP_DIR/nodebox" setup -root "$ROOT" -auth "$CONF_DIR/auth" -user "${USER:-nodebox}"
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
export NODEBOX_ROOT="$ROOT"
export NODEBOX_AUTH="$CONF_DIR/auth"
export NODEBOX_BIND=127.0.0.1
export NODEBOX_PORT=8099
export NODEBOX_SHARE_ROOT="$ROOT/.shares"
export NODEBOX_SHARE_BIND=127.0.0.1
export NODEBOX_SHARE_PORT=8443
export NODEBOX_SHARE_BASE="$SHARE_BASE"
EOF
chmod 600 "$CONF_DIR/env"

# ---------------------------------------------------------------- background
if [ "$OS" = "Darwin" ]; then
  LA="$HOME/Library/LaunchAgents"
  mkdir -p "$LA"

  # services wait for the vault, then start. Unlock whenever you like.
  cat > "$APP_DIR/run.sh" <<'EOS'
#!/bin/sh
. "$HOME/.config/nodebox/env"
MOUNT="$HOME/Library/Application Support/NodeBox/mnt"
while ! mount | grep -Fq "on $MOUNT "; do sleep 2; done
exec "$HOME/.local/share/nodebox/nodebox" "$1"
EOS
  chmod 755 "$APP_DIR/run.sh"

  cat > "$LA/net.nodebox.vault.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>net.nodebox.vault</string>
  <key>ProgramArguments</key><array><string>$APP_DIR/unlock.sh</string></array>
  <key>RunAtLoad</key><true/>
  <key>StandardErrorPath</key><string>$APP_DIR/vault.log</string>
  <key>StandardOutPath</key><string>$APP_DIR/vault.log</string>
</dict></plist>
EOF
  for svc in ui share; do
    case "$svc" in ui) cmd=serve ;; *) cmd=share ;; esac
    cat > "$LA/net.nodebox.$svc.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>net.nodebox.$svc</string>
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
    launchctl unload "$LA/net.nodebox.$l.plist" 2>/dev/null || true
  done
  for l in vault ui share; do launchctl load "$LA/net.nodebox.$l.plist"; done
  sleep 1
  say "done"
  echo "  open: http://127.0.0.1:8099"
  [ -n "$SHARE_BASE" ] && echo "  share: tailscale funnel --bg 8443  →  $SHARE_BASE/s/…"
  echo "  vault: $VAULT"
  case "$UNLOCK_MODE" in
    ask)      echo "  unlock: a password dialog appears at login. Nothing is stored." ;;
    keychain) echo "  unlock: silently from the login Keychain." ;;
    manual)   echo "  unlock: run $APP_DIR/unlock.sh yourself." ;;
  esac
  echo "  relock: diskutil unmount \"$MOUNT\""
  echo "  awake: keep the Mac awake while sharing (System Settings → Battery)"
else
  say "done"
  echo "  run:  $APP_DIR/nodebox serve"
  echo "  and:  $APP_DIR/nodebox share"
  echo "  env:  . $CONF_DIR/env"
fi
