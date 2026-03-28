#!/usr/bin/env bash
set -euo pipefail

DIST_DIR="dist"
BINARY="tunproxy"

# TUN-based proxy only works on darwin and linux (no Windows support)
TARGETS=(
  "darwin/amd64"
  "darwin/arm64"
  "linux/amd64"
  "linux/arm64"
)

rm -rf "$DIST_DIR"
mkdir -p "$DIST_DIR"

echo "Building $BINARY ..."
echo ""

for target in "${TARGETS[@]}"; do
  GOOS="${target%/*}"
  GOARCH="${target#*/}"
  output="${DIST_DIR}/${BINARY}-${GOOS}-${GOARCH}"

  echo -n "  $GOOS/$GOARCH -> $(basename "$output") ... "
  CGO_ENABLED=0 GOOS=$GOOS GOARCH=$GOARCH go build -ldflags="-s -w" -o "$output" .
  size=$(du -h "$output" | cut -f1 | xargs)
  echo "ok ($size)"
done

echo ""
echo "All binaries in $DIST_DIR/:"
ls -lh "$DIST_DIR/"
