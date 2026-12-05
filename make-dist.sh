#!/bin/sh
# builds the four binaries and a ready-to-publish install.sh
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
OUT=${1:-$HERE/out}
BASE=${2:-https://example.invalid/ark}
mkdir -p "$OUT"
cd "$HERE"
for pair in "darwin arm64 ark-darwin-arm64" "darwin amd64 ark-darwin-amd64" \
            "linux arm64 ark-linux-arm64" "linux amd64 ark-linux-amd64"; do
  set -- $pair
  GOOS=$1 GOARCH=$2 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$OUT/$3" .
  echo "built $3"
done
sed "s|__BASE__|$BASE|" dist/install.sh > "$OUT/install.sh"
chmod +x "$OUT/install.sh"
cp dist/README.txt "$OUT/" 2>/dev/null || true
( cd "$OUT" && shasum -a 256 ark-* install.sh > SHASUMS.txt 2>/dev/null || sha256sum ark-* install.sh > SHASUMS.txt )
ls -la "$OUT"
