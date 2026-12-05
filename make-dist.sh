#!/bin/sh
# builds the four binaries and a ready-to-publish install.sh
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
OUT=${1:-$HERE/out}
BASE=${2:-https://github.com/cadencooley999/nodebox/releases/latest/download}
mkdir -p "$OUT"
cd "$HERE"
for pair in "darwin arm64 nodebox-darwin-arm64" "darwin amd64 nodebox-darwin-amd64" \
            "linux arm64 nodebox-linux-arm64" "linux amd64 nodebox-linux-amd64"; do
  set -- $pair
  GOOS=$1 GOARCH=$2 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$OUT/$3" .
  echo "built $3"
done
sed "s|__BASE__|$BASE|" dist/install.sh > "$OUT/install.sh"
chmod +x "$OUT/install.sh"
ls -la "$OUT"
( cd "$OUT" && { command -v sha256sum >/dev/null && sha256sum nodebox-* install.sh || shasum -a 256 nodebox-* install.sh; } > SHASUMS.txt )
cat "$OUT/SHASUMS.txt"
