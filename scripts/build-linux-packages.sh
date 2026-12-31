#!/usr/bin/env bash
# Build Linux x86_64 binaries (CLI + Fyne GUI) and package .deb, .rpm, and AppImage (Section 16).
# Run on a Linux host with Go, gcc, libgl1-mesa-dev, xorg-dev installed.
set -euo pipefail

VERSION="${1:-0.1.1}"
ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
DIST_DIR="$ROOT_DIR/dist"
ICON_SRC="$ROOT_DIR/assets/icon.png"
mkdir -p "$DIST_DIR"

cd "$ROOT_DIR"

echo "=== Building Linux amd64 CLI ==="
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" \
  -o "$DIST_DIR/synack-cli-${VERSION}-linux-amd64" ./cmd/synack

if [ -d "$ROOT_DIR/cmd/synack-gui" ]; then
  echo "=== Building Linux amd64 Fyne GUI ==="
  CGO_ENABLED=1 GOOS=linux GOARCH=amd64 go build -trimpath -tags no_emoji -ldflags "-s -w" \
    -o "$DIST_DIR/synack-${VERSION}-linux-amd64" ./cmd/synack-gui

  DESKTOP_CONTENT="[Desktop Entry]
Type=Application
Name=SynAck
Name[zh_CN]=握手 SynAck
Comment=Cross-platform encrypted direct file transfer (GPL-3.0)
Comment[zh_CN]=跨平台加密直连文件传输工具
Exec=synack
Icon=synack
Terminal=false
Categories=Network;FileTransfer;Utility;
"

  # 1. Build .deb package
  if command -v dpkg-deb >/dev/null 2>&1; then
    echo "=== Packaging Linux .deb ==="
    PKG_DIR="$DIST_DIR/deb-root"
    rm -rf "$PKG_DIR"
    mkdir -p "$PKG_DIR/DEBIAN" \
      "$PKG_DIR/usr/local/bin" \
      "$PKG_DIR/usr/share/applications" \
      "$PKG_DIR/usr/share/icons/hicolor/512x512/apps" \
      "$PKG_DIR/usr/share/doc/synack"
    cp "$DIST_DIR/synack-${VERSION}-linux-amd64" "$PKG_DIR/usr/local/bin/synack"
    chmod 755 "$PKG_DIR/usr/local/bin/synack"
    printf '%s' "$DESKTOP_CONTENT" > "$PKG_DIR/usr/share/applications/synack.desktop"
    [ -f "$ICON_SRC" ] && cp "$ICON_SRC" "$PKG_DIR/usr/share/icons/hicolor/512x512/apps/synack.png"
    cp LICENSE README.md THIRD-PARTY-NOTICES.md "$PKG_DIR/usr/share/doc/synack/"
    cat > "$PKG_DIR/DEBIAN/control" <<EOF
Package: synack
Version: ${VERSION}
Section: net
Priority: optional
Architecture: amd64
Maintainer: SynAck Contributors
Description: Cross-platform encrypted direct file transfer tool (GPL-3.0)
 Verified handshake (TLS 1.3 + Ed25519 + 12-digit code), IPv6-first direct
 transfer, BLAKE3 chunk and whole-file integrity, zero self-hosted servers.
EOF
    dpkg-deb --build "$PKG_DIR" "$DIST_DIR/synack_${VERSION}_amd64.deb"
    rm -rf "$PKG_DIR"
  fi

  # 2. Build .rpm package (using fpm if available, otherwise rpmbuild)
  if command -v fpm >/dev/null 2>&1; then
    echo "=== Packaging Linux .rpm (via fpm) ==="
    RPM_STAGE="$DIST_DIR/rpm-stage"
    rm -rf "$RPM_STAGE"
    mkdir -p "$RPM_STAGE/usr/local/bin" \
      "$RPM_STAGE/usr/share/applications" \
      "$RPM_STAGE/usr/share/icons/hicolor/512x512/apps" \
      "$RPM_STAGE/usr/share/doc/synack"
    cp "$DIST_DIR/synack-${VERSION}-linux-amd64" "$RPM_STAGE/usr/local/bin/synack"
    chmod 755 "$RPM_STAGE/usr/local/bin/synack"
    printf '%s' "$DESKTOP_CONTENT" > "$RPM_STAGE/usr/share/applications/synack.desktop"
    [ -f "$ICON_SRC" ] && cp "$ICON_SRC" "$RPM_STAGE/usr/share/icons/hicolor/512x512/apps/synack.png"
    cp LICENSE README.md THIRD-PARTY-NOTICES.md "$RPM_STAGE/usr/share/doc/synack/"
    fpm -s dir -t rpm -n synack -v "${VERSION}" -a x86_64 \
      --license "GPL-3.0" \
      --description "Cross-platform encrypted direct file transfer tool" \
      -C "$RPM_STAGE" -p "$DIST_DIR/synack-${VERSION}-1.x86_64.rpm" .
    rm -rf "$RPM_STAGE"
  elif command -v rpmbuild >/dev/null 2>&1; then
    echo "=== Packaging Linux .rpm (via rpmbuild) ==="
    RPM_TOP="$DIST_DIR/rpmbuild"
    rm -rf "$RPM_TOP"
    mkdir -p "$RPM_TOP"/{BUILD,RPMS,SOURCES,SPECS,SRPMS}
    printf '%s' "$DESKTOP_CONTENT" > "$RPM_TOP/SOURCES/synack.desktop"
    cat > "$RPM_TOP/SPECS/synack.spec" <<EOF
%global debug_package %{nil}
%global _build_id_links none

Name:           synack
Version:        ${VERSION}
Release:        1
Summary:        Cross-platform encrypted direct file transfer tool
License:        GPL-3.0
BuildArch:      x86_64

%description
Verified handshake (TLS 1.3 + Ed25519 + 12-digit code), IPv6-first direct
transfer, BLAKE3 chunk and whole-file integrity, zero self-hosted servers.

%install
mkdir -p %{buildroot}/usr/local/bin \
         %{buildroot}/usr/share/applications \
         %{buildroot}/usr/share/icons/hicolor/512x512/apps \
         %{buildroot}/usr/share/doc/synack
cp "$DIST_DIR/synack-${VERSION}-linux-amd64" %{buildroot}/usr/local/bin/synack
chmod 755 %{buildroot}/usr/local/bin/synack
cp "$RPM_TOP/SOURCES/synack.desktop" %{buildroot}/usr/share/applications/synack.desktop
if [ -f "$ICON_SRC" ]; then
  cp "$ICON_SRC" %{buildroot}/usr/share/icons/hicolor/512x512/apps/synack.png
fi
cp "$ROOT_DIR/LICENSE" "$ROOT_DIR/README.md" "$ROOT_DIR/THIRD-PARTY-NOTICES.md" %{buildroot}/usr/share/doc/synack/

%files
/usr/local/bin/synack
/usr/share/applications/synack.desktop
/usr/share/icons/hicolor/512x512/apps/synack.png
/usr/share/doc/synack/*
EOF
    rpmbuild --define "_topdir $RPM_TOP" -bb "$RPM_TOP/SPECS/synack.spec"
    find "$RPM_TOP/RPMS" -name '*.rpm' -exec cp {} "$DIST_DIR/synack-${VERSION}-1.x86_64.rpm" \;
    rm -rf "$RPM_TOP"
  else
    echo "[Info] Neither fpm nor rpmbuild found; skipping .rpm"
  fi

  # 3. Build AppImage (if appimagetool is available)
  if command -v appimagetool >/dev/null 2>&1; then
    echo "=== Packaging Linux AppImage ==="
    APPDIR="$DIST_DIR/SynAck.AppDir"
    rm -rf "$APPDIR"
    mkdir -p "$APPDIR/usr/bin" "$APPDIR/usr/share/doc/synack"
    cp "$DIST_DIR/synack-${VERSION}-linux-amd64" "$APPDIR/usr/bin/synack"
    chmod 755 "$APPDIR/usr/bin/synack"
    cp LICENSE README.md THIRD-PARTY-NOTICES.md "$APPDIR/usr/share/doc/synack/"
    printf '%s' "$DESKTOP_CONTENT" > "$APPDIR/synack.desktop"
    [ -f "$ICON_SRC" ] && cp "$ICON_SRC" "$APPDIR/synack.png"
    cat > "$APPDIR/AppRun" <<'EOF'
#!/usr/bin/env bash
HERE="$(dirname "$(readlink -f "${0}")")"
exec "$HERE/usr/bin/synack" "$@"
EOF
    chmod +x "$APPDIR/AppRun"
    ARCH=x86_64 appimagetool --appimage-extract-and-run "$APPDIR" "$DIST_DIR/SynAck-${VERSION}-x86_64.AppImage" \
      || ARCH=x86_64 appimagetool "$APPDIR" "$DIST_DIR/SynAck-${VERSION}-x86_64.AppImage"
    rm -rf "$APPDIR"
  else
    echo "[Info] appimagetool not found; skipping AppImage"
  fi
fi

echo "=== Android APK command (requires Android SDK + NDK + fyne CLI) ==="
echo "  fyne package -os android -appID org.synack.transfer -name SynAck -icon assets/icon.png -src ./cmd/synack-gui"

ls -lh "$DIST_DIR"
