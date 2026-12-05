# nodebox

Private vault with a UI panel and temporary sharing links.

## Install

macOS and Linux, no `sudo`:

```sh
curl -fsSL https://github.com/cadencooley999/nodebox/releases/latest/download/install.sh | sh
```

You'll be asked for a vault passphrase (macOS, creates an encrypted disk image)
and a password for the web page. Then open <http://127.0.0.1:8099>.

## Sharing

Create a share in the UI to get a passcode-protected link to a file or folder
that expires on its own. Links need a tunnel to reach anyone else — with
Tailscale: `tailscale funnel --bg 8443`.

## License

MIT
