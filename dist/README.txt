the ark — a small private vault with expiring share links
=========================================================

What it is
----------
One program. It makes a folder of your files reachable through a web page
that only you can open, and lets you hand out links to single files or whole
folders. Links take a passcode, expire, and stop working after a set number
of opens. Nothing is uploaded anywhere; it all runs on your machine.

Install (macOS or Linux)
------------------------
    curl -fsSL <this folder's URL>/install.sh | sh

You will be asked for two things:
  - a passphrase for the encrypted vault (macOS; Apple cannot recover it)
  - a password for the web page

After that the page is at http://127.0.0.1:8099 and it starts again on login.

Sharing with someone outside your network
-----------------------------------------
The link has to travel over a tunnel. Tailscale is the easy one:

   1. install Tailscale (tailscale.com/download) and sign in — free
   2. in the Tailscale admin console: enable MagicDNS and HTTPS certificates
   3. in the admin console policy file, add a funnel attribute:
          "nodeAttrs": [{ "target": ["*"], "attr": ["funnel"] }]
   4. turn the tunnel on:   tailscale funnel --bg 8443

Your links then look like https://<machine>.<tailnet>.ts.net:8443/s/<token>.

Without a tunnel the program still works, but links only open on the same
machine — that is enough to try it out.

What is not here
----------------
  - the sqlite console (the Python build has it; this one does not)
  - auto-unlock on Linux (point ARK_ROOT at your own LUKS mount)
  - any cloud, account, or telemetry

Keeping it running
------------------
On macOS the vault stays locked until you log in and the passphrase comes
from your Keychain. If the Mac sleeps, links stop answering until it wakes.

Uninstall
---------
    launchctl unload ~/Library/LaunchAgents/net.ark.{ui,share}.plist
    rm -rf ~/.local/share/ark ~/.local/bin/ark ~/.config/ark
    # the vault itself is yours to keep or delete:
    #   ~/Library/Application Support/Ark/ark.sparsebundle
