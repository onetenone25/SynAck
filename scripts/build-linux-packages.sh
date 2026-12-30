#!/usr/bin/env bash
# Build Linux x86_64 binaries (CLI + Fyne GUI) and package AppImage / deb / rpm (Section 16).
# Run on a Linux host with Go, gcc, libgl1-mesa-dev, xorg-dev installed.
set -euo pipefail

VERSION="${1:-0.1.0}"
ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
DIST_DIR="$ROOT_DIR/dist"
mkdir -p "$DIST_DIR"

cd "$ROOT_DIR"

echo "=== Building Linux amd64 CLI ==="
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" \
  -o "$DIST_DIR/synack-cli-${VERSION}-linux-amd64" ./cmd/synack

if [ -d "$ROOT_DIR/cmd/synack-gui" ]; then
  echo "=== Building Linux amd64 Fyne GUI ==="
  CGO_ENABLED=1 GOOS=linux GOARCH=amd64 go build -trimpath -tags no_emoji -ldflags "-s -w" \
    -o "$DIST_DIR/synack-${VERSION}-linux-amd64" ./cmd/synack-gui

  # Create .deb layout if dpkg-deb is available
  if command -v dpkg-deb >/dev/null 2>&1; then
    PKG_DIR="$DIST_DIR/deb-root"
    rm -rf "$PKG_DIR"
    mkdir -p "$PKG_DIR/DEBIAN" "$PKG_DIR/usr/local/bin" "$PKG_DIR/usr/share/doc/synack"
    cp "$DIST_DIR/synack-${VERSION}-linux-amd64" "$PKG_DIR/usr/local/bin/synack"
    chmod 755 "$PKG_DIR/usr/local/bin/synack"
    cp LICENSE README.md THIRD-PARTY-NOTICES.md "$PKG_DIR/usr/share/doc/synack/"
    cat > "$PKG_DIR/DEBIAN/control" <<EOF
Package: synack
Version: ${VERSION}
Section: net
Priority: optional
Architecture: amd64
Maintainer: SynAck Developers
Description: Cross-platform encrypted direct file transfer tool (GPL-3.0)
EOF
    dpkg-deb --build "$PKG_DIR" "$DIST_DIR/synack_${VERSION}_amd64.deb"
    rm -rf "$PKG_DIR"
  fi
fi

echo "=== Android APK command (requires Android SDK + NDK + fyne CLI) ==="
echo "  fyne package -os android -appID org.synack.transfer -name SynAck -src ./cmd/synack-gui"

ls -lh "$DIST_DIR"
