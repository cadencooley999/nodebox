# ark

A small private vault for your own files, with web pages only you can open and
expiring share links you can hand out.

One binary, no runtime, no cloud, no account. It encrypts nothing itself — it
asks the operating system for an encrypted disk image and then serves the
folder that image contains once you unlock it.

## Install

```sh
curl -fsSL https://github.com/USER/ark/releases/latest/download/install.sh | sh
```

macOS: creates an encrypted APFS sparse bundle at
`~/Library/Application Support/Ark`, mounted hidden at `.../Ark/mnt`.
Linux: serves a plain directory; point `ARK_ROOT` at a LUKS or gocryptfs mount
if you want encryption.

Everything is user-level. No `sudo`.

When it finishes, the page is at <http://127.0.0.1:8099> and it starts again at
login.

## Unlocking

The vault is locked until you unlock it. Pick with `ARK_UNLOCK` at install time:

| mode | behaviour |
| --- | --- |
| `ask` (default) | a password dialog at login; nothing is stored anywhere |
| `keychain` | passphrase kept in the login Keychain, ACL'd to the binary; unlocks silently |
| `manual` | nothing automatic; run `~/.local/share/ark/unlock.sh` |

The UI and share services wait for the vault and start on their own once it is
mounted. Lock it again with:

```sh
diskutil unmount "$HOME/Library/Application Support/Ark/mnt"
```

## Sharing

A share is a link with a passcode, an expiry, and a view limit. It can point at
one file or a whole folder; folders render as a browsable, read-only list. There
is no download button for folder shares by design.

Reaching the link from outside your own machine needs a tunnel. Tailscale is the
cheap one:

1. install Tailscale and sign in (free tier is fine)
2. in the admin console, enable MagicDNS and HTTPS certificates
3. add a funnel attribute to the policy file:
   `"nodeAttrs": [{ "target": ["*"], "attr": ["funnel"] }]`
4. `tailscale funnel --bg 8443`

Links then look like `https://<machine>.<tailnet>.ts.net:8443/s/<token>`.

## What this protects

- **At rest.** The vault is a standard encrypted disk image (LUKS on Linux,
  encrypted APFS on macOS). With the machine off, it is noise without the
  passphrase. There is no recovery: lose the passphrase, lose the files.
- **Logins.** The web password and every share passcode are hashed with
  PBKDF2-HMAC-SHA256, 260,000 iterations, random 16-byte salt, constant-time
  comparison, plus per-IP throttling on the login.
- **Share tokens.** 144 bits from the OS CSPRNG. Not guessable.
- **Reach.** The UI and share service bind loopback; nothing is exposed until you
  add a tunnel yourself.

## What this does not protect

- **A running, unlocked machine.** Once the vault is mounted it is an ordinary
  folder, readable by anything running as your user. Encryption at rest is not
  protection from malware or from someone at the keyboard.
- **Bad passphrases.** Nothing here makes a weak passphrase strong.
- **The host.** On macOS the servers run as you, not as a sealed system account,
  so a bug in the file server reaches whatever your account can read.
- **Sleep.** If the machine sleeps or shuts its lid, links stop answering.

## Layout

```
main.go       CLI: serve, share, setup, status, version
server.go     the owner UI and its JSON API
share.go      the recipient-facing share service
util.go       auth file, PBKDF2, throttling, path resolution
web/app.html  the UI, embedded into the binary
dist/         installer and release notes
```

The auth file format (`user$pbkdf2-sha256$iter$salt$hash`) is compatible with
the original Python build.

## Uninstall

```sh
launchctl unload ~/Library/LaunchAgents/net.ark.{vault,ui,share}.plist
rm -f  ~/Library/LaunchAgents/net.ark.{vault,ui,share}.plist
rm -rf ~/.local/share/ark ~/.local/bin/ark ~/.config/ark
```

The vault is yours to keep or delete:
`~/Library/Application Support/Ark/ark.sparsebundle`.

## License

MIT. See [LICENSE](LICENSE).
