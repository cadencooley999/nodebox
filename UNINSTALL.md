# Uninstalling nodebox

This removes the program, its configuration, and the vault and everything in it.
There is no recovery afterwards — the vault is an encrypted disk image, and
deleting it deletes the files inside.

```sh
# stop the three background jobs
for l in vault ui share; do
  launchctl unload ~/Library/LaunchAgents/net.nodebox.$l.plist 2>/dev/null
done

# lock the vault
hdiutil detach "$HOME/Library/Application Support/NodeBox/mnt" 2>/dev/null

# delete everything nodebox installed
rm -rf ~/Library/LaunchAgents/net.nodebox.vault.plist \
       ~/Library/LaunchAgents/net.nodebox.ui.plist \
       ~/Library/LaunchAgents/net.nodebox.share.plist \
       "$HOME/Library/Application Support/NodeBox" \
       ~/.local/share/nodebox ~/.local/bin/nodebox ~/.config/nodebox

# if it stored your passphrase, remove that too
security delete-generic-password -s nodebox-vault 2>/dev/null

# if you had a share tunnel open
tailscale funnel reset
```

Check that nothing was missed:

```sh
for p in ~/Library/LaunchAgents/net.nodebox.vault.plist \
         ~/Library/LaunchAgents/net.nodebox.ui.plist \
         ~/Library/LaunchAgents/net.nodebox.share.plist \
         "$HOME/Library/Application Support/NodeBox" \
         ~/.local/share/nodebox ~/.local/bin/nodebox ~/.config/nodebox; do
  [ -e "$p" ] && echo "still there: $p"
done
```

## Want a grace period?

Move the vault to the Trash instead of deleting it, then empty the Trash when
you are sure:

```sh
mv "$HOME/Library/Application Support/NodeBox" ~/.Trash/NodeBox-$(date +%s)
```

## On Linux

There are no LaunchAgents and no disk image. Stop the two processes, then:

```sh
rm -rf ~/.local/share/nodebox ~/.local/bin/nodebox ~/.config/nodebox
rm -rf ~/nodebox      # or wherever NODEBOX_ROOT pointed
```
