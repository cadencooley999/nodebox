# nodebox

A small private vault for your own files. A web page only you can open, plus
expiring share links you can hand to other people.

One binary. No runtime, no cloud, no account. It encrypts nothing itself — it
asks the operating system for an encrypted disk image, and serves the folder
that image contains once you unlock it.

```
curl -fsSL https://github.com/cadencooley999/nodebox/releases/latest/download/install.sh | sh
```

Install is entirely user-level: no `sudo`, no system services, and nothing that
trips the macOS Gatekeeper prompt.

## What gets installed

macOS:

```
~/.local/share/nodebox/nodebox     the binary
~/.config/nodebox/auth             the web login (PBKDF2 hash)
~/.config/nodebox/env              service configuration
~/Library/Application Support/NodeBox/
    nodebox.sparsebundle           encrypted vault
    mnt/                           where it mounts when unlocked
~/Library/LaunchAgents/net.nodebox.{vault,ui,share}.plist
```

Linux: the same layout, minus the encrypted image — the vault is a plain
directory. Point `NODEBOX_ROOT` at a LUKS or gocryptfs mount if you want
encryption at rest.

The page is at <http://127.0.0.1:8099>.

## Unlocking

The vault stays locked until you unlock it. Choose at install time with
`NODEBOX_UNLOCK`:

- **`ask`** (default) — a password dialog appears when you log in. The
  passphrase is piped straight into `diskutil` and never written anywhere.
- **`keychain`** — the passphrase is kept in the login Keychain, ACL'd to the
  binary so other processes cannot read it, and unlocks silently.
- **`manual`** — nothing automatic. Run `~/.local/share/nodebox/unlock.sh`.

The UI and share services wait for the vault and come up on their own when it
appears. Relock with:

```sh
diskutil unmount "$HOME/Library/Application Support/NodeBox/mnt"
```

Cancel the dialog and nothing serves — links stay dead until you unlock.

## Sharing

A share is a link with a passcode, an expiry and a view limit. It points at one
file or a whole folder; folders render as a browsable, read-only list with no
download button.

Reaching a link from outside your machine needs a tunnel. Tailscale is the cheap
one:

1. install Tailscale and sign in (free tier is fine)
2. in the admin console, enable MagicDNS and HTTPS certificates
3. add a funnel attribute to the policy file:
   `"nodeAttrs": [{ "target": ["*"], "attr": ["funnel"] }]`
4. `tailscale funnel --bg 8443`

Links then look like `https://<machine>.<tailnet>.ts.net:8443/s/<token>`. One
unlock of the passcode counts as one view; the recipient can browse freely
within that.

## What this protects

- **At rest.** The vault is a standard encrypted disk image — encrypted APFS on
  macOS, LUKS on Linux. Machine off, it is noise without the passphrase. There
  is no recovery: lose the passphrase, lose the files.
- **Logins.** The web password and every share passcode are hashed with
  PBKDF2-HMAC-SHA256 at 260,000 iterations with a random 16-byte salt,
  compared in constant time, with per-IP throttling on failed logins.
- **Share tokens.** 144 bits from the OS CSPRNG.
- **Reach.** Everything binds to loopback. Nothing is exposed until you add a
  tunnel yourself.

## What this does not protect

- **A running, unlocked machine.** Once mounted, the vault is an ordinary
  folder readable by anything running as your user. Encryption at rest is not
  protection from malware, or from someone at the keyboard.
- **Weak passphrases.** Nothing here makes a bad passphrase good.
- **The host.** On macOS the servers run as you rather than as a sealed system
  account, so a bug in the file server reaches whatever your account can read.
- **Sleep.** If the machine sleeps or closes its lid, links stop answering.

## Layout

```
main.go        CLI: serve, share, setup, status, version
server.go      the owner UI and its JSON API
share.go       the recipient-facing share service
util.go        auth file, PBKDF2, throttling, path resolution
web/app.html   the UI, embedded into the binary
dist/          the installer
```

The auth file format (`user$pbkdf2-sha256$iter$salt$hash`) is compatible with
the original Python build, so an existing login carries over.

Building from source needs Go 1.22+. `./make-dist.sh out <base-url>` produces
four binaries and an install script with that URL baked in.

## Uninstall

```sh
launchctl unload ~/Library/LaunchAgents/net.nodebox.{vault,ui,share}.plist
rm -f  ~/Library/LaunchAgents/net.nodebox.{vault,ui,share}.plist
rm -rf ~/.local/share/nodebox ~/.local/bin/nodebox ~/.config/nodebox
```

The vault is yours to keep or delete:
`~/Library/Application Support/NodeBox/nodebox.sparsebundle`.

## License

MIT. See [LICENSE](LICENSE).
