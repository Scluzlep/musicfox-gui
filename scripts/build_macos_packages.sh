#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

VERSION="${1:-}"
GOARCH_ARG="${2:-all}"

if [[ -z "$VERSION" ]]; then
  APP_VER="$(sed -En 's/.*var[[:space:]]+AppVersion[[:space:]]*=[[:space:]]*"([^"]+)".*/\1/p' internal/config/version.go | head -n1)"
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

# Generate legacy fallback AppIcon.icns once from assets/musicfox.png using sips + iconutil
ICON_WORK="$DIST_DIR/.musicfox-icon"
ICNS_PATH="$ICON_WORK/AppIcon.icns"
CAR_OUT_DIR="$ICON_WORK/car"
ASSETS_CAR_PATH="$CAR_OUT_DIR/Assets.car"
ICONSET_DIR="$ICON_WORK/AppIcon.iconset"
ICON_BUNDLE_DIR="$ROOT_DIR/assets/macos/AppIcon.icon"
rm -rf "$ICON_WORK"
mkdir -p "$ICONSET_DIR" "$CAR_OUT_DIR"

for sz in 16 32 128 256 512; do
  sips -z "$sz" "$sz" "$ROOT_DIR/assets/musicfox.png" --out "$ICONSET_DIR/icon_${sz}x${sz}.png" >/dev/null
  sz2=$((sz * 2))
  sips -z "$sz2" "$sz2" "$ROOT_DIR/assets/musicfox.png" --out "$ICONSET_DIR/icon_${sz}x${sz}@2x.png" >/dev/null
done
iconutil -c icns "$ICONSET_DIR" -o "$ICNS_PATH"
echo "Generated $ICNS_PATH"

# Compile macOS 26/27 Liquid Glass AppIcon.icon into Assets.car via actool,
# probing installed Xcode 26 bundles oldest-to-newest via DEVELOPER_DIR without switching global xcode-select.
# If all .icon actool attempts fail on the host runner, fall back to Light/Dark/Tinted AppIcon.xcassets.
HAS_ASSETS_CAR=0
XCASSETS_DIR="$ROOT_DIR/assets/macos/AppIcon.xcassets"

if [[ -d "$ICON_BUNDLE_DIR" ]]; then
  CANDIDATE_DEVS=()
  for xc in "/Applications/Xcode_26.0.1.app" "/Applications/Xcode_26.1.1.app" "/Applications/Xcode_26.2.0.app"; do
    if [[ -d "$xc/Contents/Developer" ]]; then
      CANDIDATE_DEVS+=("$xc/Contents/Developer")
    fi
  done
  for xc in /Applications/Xcode_26*.app; do
    [[ -d "$xc/Contents/Developer" ]] || continue
    dev="$xc/Contents/Developer"
    seen=0
    for existing in "${CANDIDATE_DEVS[@]+"${CANDIDATE_DEVS[@]}"}"; do
      if [[ "$existing" == "$dev" ]]; then
        seen=1
        break
      fi
    done
    if [[ "$seen" -eq 0 ]]; then
      CANDIDATE_DEVS+=("$dev")
    fi
  done
  CANDIDATE_DEVS+=("")

  for dev_dir in "${CANDIDATE_DEVS[@]}"; do
    label="${dev_dir:-default}"
    if [[ -n "$dev_dir" ]]; then
      if ! DEVELOPER_DIR="$dev_dir" xcrun --find actool >/dev/null 2>&1; then
        continue
      fi
      echo "Trying Liquid Glass AppIcon.icon compilation with DEVELOPER_DIR=${label}..."
      rm -rf "$CAR_OUT_DIR" && mkdir -p "$CAR_OUT_DIR"
      if DEVELOPER_DIR="$dev_dir" xcrun actool "$ICON_BUNDLE_DIR" \
        --compile "$CAR_OUT_DIR" \
        --app-icon AppIcon \
        --platform macosx \
        --target-device mac \
        --minimum-deployment-target 26.0 \
        --enable-icon-stack-fallback-generation=disabled \
        --enable-on-demand-resources NO \
        --output-partial-info-plist "$ICON_WORK/assetcatalog_info.plist" < /dev/null; then
        if [[ -s "$ASSETS_CAR_PATH" ]]; then
          HAS_ASSETS_CAR=1
          echo "Compiled Liquid Glass $ASSETS_CAR_PATH via DEVELOPER_DIR=${label}"
          DEVELOPER_DIR="$dev_dir" xcrun --sdk macosx assetutil --info "$ASSETS_CAR_PATH" | head -n 60 || true
          break
        fi
      fi
    else
      if ! xcrun --find actool >/dev/null 2>&1; then
        continue
      fi
      echo "Trying Liquid Glass AppIcon.icon compilation with default Xcode..."
      rm -rf "$CAR_OUT_DIR" && mkdir -p "$CAR_OUT_DIR"
      if xcrun actool "$ICON_BUNDLE_DIR" \
        --compile "$CAR_OUT_DIR" \
        --app-icon AppIcon \
        --platform macosx \
        --target-device mac \
        --minimum-deployment-target 26.0 \
        --enable-icon-stack-fallback-generation=disabled \
        --enable-on-demand-resources NO \
        --output-partial-info-plist "$ICON_WORK/assetcatalog_info.plist" < /dev/null; then
        if [[ -s "$ASSETS_CAR_PATH" ]]; then
          HAS_ASSETS_CAR=1
          echo "Compiled Liquid Glass $ASSETS_CAR_PATH via default Xcode"
          xcrun --sdk macosx assetutil --info "$ASSETS_CAR_PATH" | head -n 60 || true
          break
        fi
      fi
    fi
    echo "warning: actool (.icon) failed with DEVELOPER_DIR=${label}" >&2
  done
fi

if [[ "$HAS_ASSETS_CAR" -eq 0 && -d "$XCASSETS_DIR" ]]; then
  if xcrun --find actool >/dev/null 2>&1; then
    echo "Falling back to Light/Dark/Tinted AppIcon.xcassets compilation with default Xcode..."
    rm -rf "$CAR_OUT_DIR" && mkdir -p "$CAR_OUT_DIR"
    if xcrun actool "$XCASSETS_DIR" \
      --compile "$CAR_OUT_DIR" \
      --app-icon AppIcon \
      --platform macosx \
      --target-device mac \
      --minimum-deployment-target 13.0 \
      --enable-on-demand-resources NO \
      --output-partial-info-plist "$ICON_WORK/assetcatalog_info.plist" < /dev/null; then
      if [[ -s "$ASSETS_CAR_PATH" ]]; then
        HAS_ASSETS_CAR=1
        echo "Compiled fallback Light/Dark/Tinted $ASSETS_CAR_PATH from AppIcon.xcassets"
        xcrun --sdk macosx assetutil --info "$ASSETS_CAR_PATH" | head -n 60 || true
      fi
    else
      echo "warning: actool failed to compile $XCASSETS_DIR" >&2
    fi
  fi
fi

if [[ "$HAS_ASSETS_CAR" -eq 0 && "${REQUIRE_LIQUID_GLASS_ICON:-0}" == "1" ]]; then
  echo "error: REQUIRE_LIQUID_GLASS_ICON=1 is set and Assets.car could not be compiled from either .icon or .xcassets" >&2
  exit 1
fi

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
  local frameworks_dir="$app_dir/Contents/Frameworks"
  local res_dir="$app_dir/Contents/Resources"

  rm -rf "$stage_dir"
  mkdir -p "$macos_dir" "$frameworks_dir" "$res_dir"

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

  echo "Staging verified official BASS & BASSFLAC runtime libraries for darwin/${goarch}..."
  bash "$ROOT_DIR/scripts/fetch_bass.sh" darwin "$goarch" "$frameworks_dir"

  cp "$ICNS_PATH" "$res_dir/AppIcon.icns"
  chmod 0644 "$res_dir/AppIcon.icns"
  cp "$ROOT_DIR/THIRD_PARTY_NOTICES.txt" "$res_dir/THIRD_PARTY_NOTICES.txt"
  chmod 0644 "$res_dir/THIRD_PARTY_NOTICES.txt"
  if [[ "$HAS_ASSETS_CAR" -eq 1 ]]; then
    cp "$ASSETS_CAR_PATH" "$res_dir/Assets.car"
    chmod 0644 "$res_dir/Assets.car"
  fi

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
	<string>AppIcon.icns</string>
	<key>CFBundleIconName</key>
	<string>AppIcon</string>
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
    for dylib in "$frameworks_dir/libbass.dylib" "$frameworks_dir/libbassflac.dylib"; do
      codesign --force --options runtime --timestamp --sign "$APPLE_SIGN_IDENTITY" "$dylib"
    done
    for out_name in musicfox-core musicfox-ui musicfox-ctl MusicFox; do
      codesign --force --options runtime --timestamp --sign "$APPLE_SIGN_IDENTITY" "$macos_dir/$out_name"
    done
    codesign --force --options runtime --timestamp --sign "$APPLE_SIGN_IDENTITY" "$app_dir"
  else
    echo "Ad-hoc signing MusicFox.app..."
    for dylib in "$frameworks_dir/libbass.dylib" "$frameworks_dir/libbassflac.dylib"; do
      codesign --force --sign - "$dylib"
    done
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
