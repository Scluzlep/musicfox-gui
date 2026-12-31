#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

VERSION="${1:-}"
GOARCH_ARG="${2:-all}"

if [[ -z "$VERSION" ]]; then
  APP_VER="$(sed -n 's/.*var[[:space:]]\+AppVersion[[:space:]]*=[[:space:]]*"\([^"]\+\)".*/\1/p' internal/config/version.go | head -n1)"
  VERSION="v${APP_VER:-3.1.0}"
fi
if [[ "$VERSION" != v* ]]; then
  VERSION="v${VERSION}"
fi
SHORT_VER="${VERSION#v}"

case "$GOARCH_ARG" in
  all)   ARCHES=(arm64 amd64) ;;
  arm64) ARCHES=(arm64) ;;
  amd64|x86_64) ARCHES=(amd64) ;;
  *)
    echo "Unsupported GOARCH: $GOARCH_ARG (expected arm64, amd64, or all)" >&2
    exit 1
    ;;
esac

DIST_DIR="$ROOT_DIR/dist"
mkdir -p "$DIST_DIR"

# Generate MusicFox.icns once from assets/musicfox.png using sips + iconutil
ICON_WORK="$DIST_DIR/.musicfox-icon"
ICNS_PATH="$ICON_WORK/MusicFox.icns"
ICONSET_DIR="$ICON_WORK/MusicFox.iconset"
rm -rf "$ICON_WORK"
mkdir -p "$ICONSET_DIR"

for sz in 16 32 128 256 512; do
  sips -z "$sz" "$sz" "$ROOT_DIR/assets/musicfox.png" --out "$ICONSET_DIR/icon_${sz}x${sz}.png" >/dev/null
  sz2=$((sz * 2))
  sips -z "$sz2" "$sz2" "$ROOT_DIR/assets/musicfox.png" --out "$ICONSET_DIR/icon_${sz}x${sz}@2x.png" >/dev/null
done
iconutil -c icns "$ICONSET_DIR" -o "$ICNS_PATH"
echo "Generated $ICNS_PATH"

export MACOSX_DEPLOYMENT_TARGET=13.0
SDK_PATH="$(xcrun --sdk macosx --show-sdk-path)"

build_arch() {
  local goarch="$1"
  local clang_arch="$goarch"
  if [[ "$goarch" == "amd64" ]]; then
    clang_arch="x86_64"
  fi

  local stage_dir="$DIST_DIR/.stage-darwin-$goarch"
  local app_dir="$stage_dir/MusicFox.app"
  local macos_dir="$app_dir/Contents/MacOS"
  local res_dir="$app_dir/Contents/Resources"

  rm -rf "$stage_dir"
  mkdir -p "$macos_dir" "$res_dir"

  echo "Building MusicFox ${VERSION} for darwin/${goarch} (clang -arch ${clang_arch}, min macOS 13.0)..."
  export CGO_ENABLED=1
  export GOOS=darwin
  export GOARCH="$goarch"
  export CC="clang"
  export CXX="clang++"
  export CGO_CFLAGS="-arch ${clang_arch} -mmacosx-version-min=13.0 -isysroot ${SDK_PATH}"
  export CGO_CXXFLAGS="-arch ${clang_arch} -mmacosx-version-min=13.0 -isysroot ${SDK_PATH}"
  export CGO_LDFLAGS="-arch ${clang_arch} -mmacosx-version-min=13.0 -isysroot ${SDK_PATH}"

  local ldflags="-s -w -X github.com/Scluzlep/musicfox-gui/internal/config.AppVersion=${SHORT_VER} -X gioui.org/app.ID=com.scluzlep.musicfox"

  for spec in "musicfox:MusicFox" "musicfox-core:musicfox-core" "musicfox-ui:musicfox-ui" "musicfox-ctl:musicfox-ctl"; do
    local cmd_name="${spec%%:*}"
    local out_name="${spec##*:}"
    echo "  -> go build ./cmd/${cmd_name} -> ${out_name}"
    go build -trimpath -ldflags="$ldflags" -o "$macos_dir/$out_name" "./cmd/${cmd_name}"
    chmod 0755 "$macos_dir/$out_name"
  done

  cp "$ICNS_PATH" "$res_dir/MusicFox.icns"
  chmod 0644 "$res_dir/MusicFox.icns"

  cat >"$app_dir/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleDevelopmentRegion</key>
	<string>zh_CN</string>
	<key>CFBundleDisplayName</key>
	<string>MusicFox</string>
	<key>CFBundleExecutable</key>
	<string>MusicFox</string>
	<key>CFBundleIconFile</key>
	<string>MusicFox.icns</string>
	<key>CFBundleIdentifier</key>
	<string>com.scluzlep.musicfox</string>
	<key>CFBundleInfoDictionaryVersion</key>
	<string>6.0</string>
	<key>CFBundleName</key>
	<string>MusicFox</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>${SHORT_VER}</string>
	<key>CFBundleVersion</key>
	<string>${SHORT_VER}</string>
	<key>LSApplicationCategoryType</key>
	<string>public.app-category.music</string>
	<key>LSMinimumSystemVersion</key>
	<string>13.0</string>
	<key>NSHighResolutionCapable</key>
	<true/>
	<key>NSSupportsAutomaticGraphicsSwitching</key>
	<true/>
</dict>
</plist>
PLIST
  chmod 0644 "$app_dir/Contents/Info.plist"

  if [[ -n "${APPLE_SIGN_IDENTITY:-}" ]]; then
    echo "Signing MusicFox.app with Developer ID: ${APPLE_SIGN_IDENTITY}"
    for out_name in musicfox-core musicfox-ui musicfox-ctl MusicFox; do
      codesign --force --options runtime --timestamp --sign "$APPLE_SIGN_IDENTITY" "$macos_dir/$out_name"
    done
    codesign --force --options runtime --timestamp --sign "$APPLE_SIGN_IDENTITY" "$app_dir"
  else
    echo "Ad-hoc signing MusicFox.app..."
    codesign --force --deep --sign - "$app_dir"
  fi
  codesign --verify --deep --strict --verbose=2 "$app_dir"

  # Create .tar.gz with regular files only (no symlinks inside MusicFox.app)
  local tar_file="$DIST_DIR/MusicFox-${VERSION}-darwin-${goarch}.tar.gz"
  rm -f "$tar_file"
  COPYFILE_DISABLE=1 tar --no-xattrs -C "$stage_dir" -czf "$tar_file" MusicFox.app 2>/dev/null || \
    COPYFILE_DISABLE=1 tar -C "$stage_dir" -czf "$tar_file" MusicFox.app
  echo "Created $tar_file"

  # Create .dmg with Applications symlink
  local dmg_stage="$stage_dir/dmg-root"
  mkdir -p "$dmg_stage"
  cp -R "$app_dir" "$dmg_stage/MusicFox.app"
  ln -s /Applications "$dmg_stage/Applications"
  local dmg_file="$DIST_DIR/MusicFox-${VERSION}-darwin-${goarch}.dmg"
  rm -f "$dmg_file"
  hdiutil create -volname "MusicFox" -srcfolder "$dmg_stage" -ov -format UDZO "$dmg_file" >/dev/null
  echo "Created $dmg_file"

  rm -rf "$stage_dir"
}

for arch in "${ARCHES[@]}"; do
  build_arch "$arch"
done

rm -rf "$ICON_WORK"
ls -lh "$DIST_DIR"/MusicFox-"${VERSION}"-darwin-*
