# Uninstalling nodebox

```sh
nodebox uninstall
```

That shows exactly what would be removed, including how much is in the vault, and
changes nothing. Add `--yes` to actually do it:

```sh
nodebox uninstall --yes
```

To remove the program and its settings but keep your files:

```sh
nodebox uninstall --yes --keep-vault
```

On macOS it also unloads the three background jobs, locks the vault first, and
removes the passphrase from the Keychain if it was stored there.

**The vault is an encrypted disk image. Deleting it deletes what is inside, and
the passphrase cannot recover a deleted image.**

Two things it leaves for you, because they are not only ours:

```sh
tailscale funnel reset      # turns off the share tunnel, if you opened one
# and empty the Trash, if you moved the vault there earlier
```

## Want a grace period?

Move the vault aside instead of deleting it, then run the uninstall and empty the
Trash when you are sure:

```sh
mv "$HOME/Library/Application Support/NodeBox" ~/.Trash/NodeBox-$(date +%s)
nodebox uninstall --yes
```

## By hand

If the binary is already gone and you need to finish the job:

```sh
for l in vault ui share; do
  launchctl unload ~/Library/LaunchAgents/net.nodebox.$l.plist 2>/dev/null
done
hdiutil detach "$HOME/Library/Application Support/NodeBox/mnt" 2>/dev/null
rm -rf ~/Library/LaunchAgents/net.nodebox.vault.plist \
       ~/Library/LaunchAgents/net.nodebox.ui.plist \
       ~/Library/LaunchAgents/net.nodebox.share.plist \
       "$HOME/Library/Application Support/NodeBox" \
       ~/.local/share/nodebox ~/.local/bin/nodebox ~/.config/nodebox
security delete-generic-password -s nodebox-vault 2>/dev/null
tailscale funnel reset
```

## On Linux

There are no LaunchAgents and no disk image, so it reduces to:

```sh
nodebox uninstall --yes
```

which removes `~/.local/share/nodebox`, `~/.local/bin/nodebox`,
`~/.config/nodebox` and the vault directory (`$NODEBOX_ROOT`, default `~/nodebox`).
