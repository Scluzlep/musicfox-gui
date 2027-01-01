#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

VERSION="${1:-}"
GOARCH_ARG="${2:-$(go env GOARCH)}"

if [[ -z "$VERSION" ]]; then
  APP_VER="$(sed -n 's/.*var[[:space:]]\+AppVersion[[:space:]]*=[[:space:]]*"\([^"]\+\)".*/\1/p' internal/config/version.go | head -n1)"
  VERSION="v${APP_VER:-3.0.0}"
fi
if [[ "$VERSION" != v* ]]; then
  VERSION="v${VERSION}"
fi
DEB_VERSION="${VERSION#v}"
if [[ ! "$DEB_VERSION" =~ ^[0-9] ]]; then
  DEB_VERSION="0.0.0-${DEB_VERSION}"
fi

case "$GOARCH_ARG" in
  amd64|x86_64) GOARCH="amd64" ;;
  arm64|aarch64) GOARCH="arm64" ;;
  *)
    echo "Unsupported GOARCH: $GOARCH_ARG (expected amd64 or arm64)" >&2
    exit 1
    ;;
esac

DIST_DIR="$ROOT_DIR/dist"
STAGE_DIR="$DIST_DIR/.stage-linux-$GOARCH"
PKG_NAME="MusicFox-${VERSION}-linux-${GOARCH}"
TAR_ROOT="$STAGE_DIR/$PKG_NAME"
DEB_ROOT="$STAGE_DIR/deb-root"

rm -rf "$STAGE_DIR"
mkdir -p "$DIST_DIR" "$TAR_ROOT" "$TAR_ROOT/lib" \
  "$DEB_ROOT/DEBIAN" \
  "$DEB_ROOT/usr/bin" \
  "$DEB_ROOT/usr/lib/musicfox" \
  "$DEB_ROOT/usr/share/applications" \
  "$DEB_ROOT/usr/share/icons/hicolor/256x256/apps" \
  "$DEB_ROOT/usr/share/icons/hicolor/512x512/apps" \
  "$DEB_ROOT/usr/share/doc/musicfox"

echo "Building MusicFox ${VERSION} for linux/${GOARCH}..."
export CGO_ENABLED=1
export GOOS=linux
export GOARCH="$GOARCH"

for bin in musicfox musicfox-core musicfox-ui musicfox-ctl; do
  echo "  -> go build ./cmd/${bin}"
  go build -trimpath -ldflags="-s -w -X github.com/Scluzlep/musicfox-gui/internal/config.AppVersion=${VERSION#v} -X gioui.org/app.ID=musicfox" -o "$TAR_ROOT/$bin" "./cmd/${bin}"
  chmod 0755 "$TAR_ROOT/$bin"
done

echo "Writing Linux PNG icon and extracting 256x256 PNG entry from assets/musicfox.ico..."
cp "$ROOT_DIR/assets/musicfox.png" "$TAR_ROOT/musicfox.png"
chmod 0644 "$TAR_ROOT/musicfox.png"
python3 - "$ROOT_DIR/assets/musicfox.ico" "$DEB_ROOT/usr/share/icons/hicolor/256x256/apps/musicfox.png" <<'PY'
import struct, sys

ico_path, out_path = sys.argv[1], sys.argv[2]
with open(ico_path, "rb") as f:
    data = f.read()

reserved, typ, count = struct.unpack_from("<HHH", data, 0)
if reserved != 0 or typ != 1 or count < 1:
    raise SystemExit(f"Invalid ICO header: reserved={reserved} typ={typ} count={count}")

best = None
for i in range(count):
    off = 6 + i * 16
    w, h, _, _, _, _, size, offset = struct.unpack_from("<BBBBHHII", data, off)
    rw = 256 if w == 0 else w
    rh = 256 if h == 0 else h
    chunk = data[offset:offset + size]
    if chunk.startswith(b"\x89PNG\r\n\x1a\n") and rw == 256 and rh == 256:
        best = chunk
        break

if best is None:
    raise SystemExit("256x256 PNG entry not found in assets/musicfox.ico")

with open(out_path, "wb") as f:
    f.write(best)
PY
chmod 0644 "$DEB_ROOT/usr/share/icons/hicolor/256x256/apps/musicfox.png"

cat >"$TAR_ROOT/musicfox.desktop" <<'DESKTOP'
[Desktop Entry]
Type=Application
Version=1.0
Name=MusicFox
GenericName=NetEase Cloud Music Player
Comment=MusicFox 云音乐桌面客户端与桌面歌词
Exec=musicfox %U
Icon=musicfox
Terminal=false
Categories=AudioVideo;Audio;Music;Player;
StartupNotify=true
StartupWMClass=musicfox
DESKTOP
chmod 0644 "$TAR_ROOT/musicfox.desktop"

echo "Staging verified official BASS & BASSFLAC runtime libraries for linux/${GOARCH}..."
bash "$ROOT_DIR/scripts/fetch_bass.sh" linux "$GOARCH" "$TAR_ROOT/lib"

cp "$ROOT_DIR/README.md" "$TAR_ROOT/README.md"
chmod 0644 "$TAR_ROOT/README.md"
cp "$ROOT_DIR/THIRD_PARTY_NOTICES.txt" "$TAR_ROOT/THIRD_PARTY_NOTICES.txt"
chmod 0644 "$TAR_ROOT/THIRD_PARTY_NOTICES.txt"

TAR_FILE="$DIST_DIR/${PKG_NAME}.tar.gz"
rm -f "$TAR_FILE"
# Regular files only (no symlinks), matching updater.extractTarGzSafe
tar -C "$STAGE_DIR" -czf "$TAR_FILE" "$PKG_NAME"
echo "Created $TAR_FILE"

for bin in musicfox musicfox-core musicfox-ui musicfox-ctl; do
  install -m 0755 "$TAR_ROOT/$bin" "$DEB_ROOT/usr/bin/$bin"
done

cat >"$DEB_ROOT/usr/share/applications/musicfox.desktop" <<'DESKTOP'
[Desktop Entry]
Type=Application
Version=1.0
Name=MusicFox
GenericName=NetEase Cloud Music Player
Comment=MusicFox 云音乐桌面客户端与桌面歌词
Exec=/usr/bin/musicfox %U
Icon=musicfox
Terminal=false
Categories=AudioVideo;Audio;Music;Player;
StartupNotify=true
StartupWMClass=musicfox
DESKTOP
chmod 0644 "$DEB_ROOT/usr/share/applications/musicfox.desktop"

install -m 0644 "$TAR_ROOT/lib/libbass.so" "$DEB_ROOT/usr/lib/musicfox/libbass.so"
install -m 0644 "$TAR_ROOT/lib/libbassflac.so" "$DEB_ROOT/usr/lib/musicfox/libbassflac.so"
install -m 0644 "$ROOT_DIR/assets/musicfox.png" "$DEB_ROOT/usr/share/icons/hicolor/512x512/apps/musicfox.png"
install -m 0644 "$ROOT_DIR/README.md" "$DEB_ROOT/usr/share/doc/musicfox/README.md"
install -m 0644 "$ROOT_DIR/THIRD_PARTY_NOTICES.txt" "$DEB_ROOT/usr/share/doc/musicfox/THIRD_PARTY_NOTICES.txt"

INSTALLED_KB="$(du -sk "$DEB_ROOT/usr" | awk '{print $1}')"
cat >"$DEB_ROOT/DEBIAN/control" <<CONTROL
Package: musicfox
Version: ${DEB_VERSION}
Section: sound
Priority: optional
Architecture: ${GOARCH}
Maintainer: Scluzlep <https://github.com/Scluzlep/musicfox-gui>
Installed-Size: ${INSTALLED_KB}
Depends: libc6, libasound2t64 | libasound2, libx11-6, libx11-xcb1, libxext6, libxkbcommon0, libxkbcommon-x11-0, libxcursor1, libxfixes3, libwayland-client0, libwayland-cursor0, libwayland-egl1, libegl1, libgles2, fontconfig, xdg-utils
Recommends: fonts-noto-cjk, fonts-noto-core, libvulkan1, zenity | kdialog
Description: MusicFox NetEase Cloud Music client with desktop lyrics
 MusicFox GUI desktop music client and daemon built with Go and Gio,
 supporting X11, Wayland, MPRIS2, StatusNotifierItem tray, and desktop lyrics.
CONTROL
chmod 0755 "$DEB_ROOT/DEBIAN"
chmod 0644 "$DEB_ROOT/DEBIAN/control"

DEB_FILE="$DIST_DIR/MusicFox-${VERSION}-linux-${GOARCH}.deb"
rm -f "$DEB_FILE"
dpkg-deb --root-owner-group --build "$DEB_ROOT" "$DEB_FILE"
echo "Created $DEB_FILE"

rm -rf "$STAGE_DIR"
dpkg-deb -I "$DEB_FILE"
dpkg-deb -c "$DEB_FILE"
