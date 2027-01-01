#!/usr/bin/env bash
set -euo pipefail

VERSION="${1:-}"
REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$REPO_ROOT"

if [[ -z "$VERSION" ]]; then
  APP_VER="$(sed -n 's/.*var[[:space:]]\+AppVersion[[:space:]]*=[[:space:]]*"\([^"]\+\)".*/\1/p' internal/config/version.go | head -n1)"
  if [[ -z "$APP_VER" ]]; then
    echo "error: could not parse AppVersion from internal/config/version.go" >&2
    exit 1
  fi
  VERSION="v${APP_VER}"
fi

if [[ "$VERSION" != v* ]]; then
  VERSION="v${VERSION}"
fi
VER_NO_V="${VERSION#v}"

if [[ "$VER_NO_V" =~ ^([0-9]+)\.([0-9]+)\.([0-9]+) ]]; then
  MAJ=$((10#${BASH_REMATCH[1]}))
  MIN=$((10#${BASH_REMATCH[2]}))
  PAT=$((10#${BASH_REMATCH[3]}))
  VERSION_CODE=$((MAJ * 10000000 + MIN * 100000 + PAT * 1000))
else
  echo "error: expected semantic version X.Y.Z, got '$VERSION'" >&2
  exit 1
fi

SDK_ROOT=""
for cand in "${ANDROID_HOME:-}" "${ANDROID_SDK_ROOT:-}" "$HOME/Android/Sdk" "/usr/local/lib/android/sdk"; do
  if [[ -n "$cand" && -d "$cand" ]]; then
    SDK_ROOT="$cand"
    break
  fi
done
if [[ -z "$SDK_ROOT" ]]; then
  echo "error: Android SDK not found" >&2
  exit 1
fi
export ANDROID_HOME="$SDK_ROOT"
export ANDROID_SDK_ROOT="$SDK_ROOT"

NDK_DIR="${SDK_ROOT}/ndk/28.2.13676358"
if [[ ! -d "$NDK_DIR" ]]; then
  NDK_DIR="$(ls -1d "${SDK_ROOT}"/ndk/* 2>/dev/null | sort -V | tail -n1 || true)"
fi
if [[ -z "$NDK_DIR" || ! -d "$NDK_DIR" ]]; then
  echo "error: Android NDK not found under ${SDK_ROOT}/ndk" >&2
  exit 1
fi

NDK_BIN="$(ls -1d "${NDK_DIR}"/toolchains/llvm/prebuilt/*/bin 2>/dev/null | head -n1 || true)"
LLVM_READOBJ="${NDK_BIN}/llvm-readobj"
if [[ ! -x "$LLVM_READOBJ" ]]; then
  echo "error: llvm-readobj not found in ${NDK_BIN}" >&2
  exit 1
fi

BT_DIR="$(ls -1d "${SDK_ROOT}"/build-tools/* 2>/dev/null | sort -V | tail -n1 || true)"
if [[ -z "$BT_DIR" || ! -d "$BT_DIR" ]]; then
  echo "error: Android build-tools not found under ${SDK_ROOT}/build-tools" >&2
  exit 1
fi
ZIPALIGN="${BT_DIR}/zipalign"
APKSIGNER="${BT_DIR}/apksigner"
AAPT2="${BT_DIR}/aapt2"
for tool in "$ZIPALIGN" "$APKSIGNER" "$AAPT2"; do
  if [[ ! -x "$tool" ]]; then
    echo "error: missing Android tool: $tool" >&2
    exit 1
  fi
done

echo "==> Building MusicFox Android ${VERSION} (versionName=${VER_NO_V} versionCode=${VERSION_CODE})"

LDFLAGS="-s -w -X github.com/Scluzlep/musicfox-gui/internal/config.AppVersion=${VER_NO_V}"
JNILIBS_DIR="${REPO_ROOT}/android/app/src/main/jniLibs"
ASSETS_DIR="${REPO_ROOT}/android/app/src/main/assets"
rm -rf "$JNILIBS_DIR" "$ASSETS_DIR"
mkdir -p "$ASSETS_DIR"
cp "${REPO_ROOT}/THIRD_PARTY_NOTICES.txt" "${ASSETS_DIR}/THIRD_PARTY_NOTICES.txt"

verify_elf_16k() {
  local so_path="$1"
  "$LLVM_READOBJ" --program-headers "$so_path" | awk -v f="$so_path" '
    /ProgramHeader \{/ { in_ph = 1; is_load = 0; align_ok = 0; next }
    in_ph && /Type: PT_LOAD/ { is_load = 1 }
    in_ph && $1 == "Alignment:" && $2 == "16384" { align_ok = 1 }
    in_ph && /\}/ {
      if (is_load) {
        load_cnt++
        if (!align_ok) {
          print "PT_LOAD without 16384 alignment in " f "!" > "/dev/stderr"
          exit 1
        }
      }
      in_ph = 0
    }
    END { if (load_cnt == 0) { print "No PT_LOAD segments in " f "!" > "/dev/stderr"; exit 1 } }
  '
}

build_abi() {
  local abi="$1" goarch="$2" goarm="$3" triple="$4"
  echo "==> Compiling libgio.so for ${abi}"
  local out_dir="${JNILIBS_DIR}/${abi}"
  mkdir -p "$out_dir"
  local out_so="${out_dir}/libgio.so"

  CGO_ENABLED=1 \
  GOOS=android \
  GOARCH="$goarch" \
  GOARM="$goarm" \
  CC="${NDK_BIN}/${triple}-clang" \
  CXX="${NDK_BIN}/${triple}-clang++" \
  CGO_LDFLAGS="-static-libstdc++ -Wl,-z,max-page-size=16384" \
  go build -buildmode=c-shared -trimpath -ldflags "$LDFLAGS" -o "$out_so" ./cmd/musicfox-android

  rm -f "${out_dir}/libgio.h"

  "$LLVM_READOBJ" --program-headers "$out_so" | awk '
    /ProgramHeader \{/ { in_ph = 1; is_load = 0; align_ok = 0; next }
    in_ph && /Type: PT_LOAD/ { is_load = 1 }
    in_ph && $1 == "Alignment:" && $2 == "16384" { align_ok = 1 }
    in_ph && /\}/ {
      if (is_load) {
        load_cnt++
        if (!align_ok) {
          print "PT_LOAD without 16384 alignment!" > "/dev/stderr"
          exit 1
        }
      }
      in_ph = 0
    }
    END { if (load_cnt == 0) { print "No PT_LOAD segments!" > "/dev/stderr"; exit 1 } }
  '

  if "$LLVM_READOBJ" --needed-libs "$out_so" | grep -q 'libc++_shared\.so'; then
    echo "error: unexpected libc++_shared.so dependency in ${abi}" >&2
    exit 1
  fi

  echo "==> Staging verified official BASS & BASSFLAC libraries for ${abi}"
  bash "${REPO_ROOT}/scripts/fetch_bass.sh" android "$abi" "$out_dir"
  verify_elf_16k "${out_dir}/libbass.so"
  verify_elf_16k "${out_dir}/libbassflac.so"
}

build_abi "arm64-v8a"   "arm64" ""  "aarch64-linux-android28"
build_abi "armeabi-v7a" "arm"   "7" "armv7a-linux-androideabi28"
build_abi "x86"         "386"   ""  "i686-linux-android28"
build_abi "x86_64"      "amd64" ""  "x86_64-linux-android28"

export MUSICFOX_VERSION_NAME="$VER_NO_V"
export MUSICFOX_VERSION_CODE="$VERSION_CODE"

chmod +x "${REPO_ROOT}/android/gradlew"
(
  cd "${REPO_ROOT}/android"
  ./gradlew --no-daemon assembleRelease --console=plain
)

TMP_DIR="$(mktemp -d)"
cleanup() {
  unset MF_KS_PASS MF_KEY_PASS
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

KS_PATH="${TMP_DIR}/signing.p12"
KS_PASS="${SIGNING_PASSWORD:-}"
KEY_PASS="${SIGNING_KEY_PASSWORD:-}"
KEY_ALIAS="${SIGNING_KEY_ALIAS:-}"

if [[ -n "${SIGNING_KEYSTORE_BASE64:-}" ]]; then
  if [[ -z "$KS_PASS" ]]; then
    echo "error: SIGNING_PASSWORD is required when SIGNING_KEYSTORE_BASE64 is set" >&2
    exit 1
  fi
  if [[ -z "$KEY_PASS" ]]; then
    KEY_PASS="$KS_PASS"
  fi
  if [[ -z "$KEY_ALIAS" ]]; then
    KEY_ALIAS="release"
  fi
  printf '%s' "$SIGNING_KEYSTORE_BASE64" | base64 -d > "$KS_PATH"
  chmod 600 "$KS_PATH"
elif [[ "${ALLOW_EPHEMERAL_KEY:-0}" == "1" ]]; then
  echo "WARNING: Using ephemeral signing key because SIGNING_KEYSTORE_BASE64 is unset" >&2
  KS_PASS="ephemeral_pass_30000"
  KEY_PASS="$KS_PASS"
  KEY_ALIAS="release"
  keytool -genkeypair -noprompt \
    -keystore "$KS_PATH" \
    -storetype PKCS12 \
    -storepass "$KS_PASS" \
    -keypass "$KEY_PASS" \
    -alias "$KEY_ALIAS" \
    -keyalg RSA \
    -keysize 3072 \
    -validity 365 \
    -dname "CN=MusicFox Dev,OU=Dev,O=MusicFox,L=Unknown,ST=Unknown,C=CN"
else
  echo "error: SIGNING_KEYSTORE_BASE64 is unset and ALLOW_EPHEMERAL_KEY!=1" >&2
  exit 1
fi

export MF_KS_PASS="$KS_PASS"
export MF_KEY_PASS="$KEY_PASS"

DIST_DIR="${REPO_ROOT}/dist"
APK_OUT_DIR="${REPO_ROOT}/android/app/build/outputs/apk/release"
mkdir -p "$DIST_DIR"

VARIANTS=(arm64-v8a armeabi-v7a x86 x86_64 universal)
for variant in "${VARIANTS[@]}"; do
  unsigned_apk="${APK_OUT_DIR}/app-${variant}-release-unsigned.apk"
  if [[ ! -f "$unsigned_apk" ]]; then
    echo "error: missing unsigned APK: $unsigned_apk" >&2
    exit 1
  fi
  aligned_apk="${TMP_DIR}/app-${variant}-aligned.apk"
  final_apk="${DIST_DIR}/MusicFox-${VERSION}-android-${variant}.apk"
  rm -f "$final_apk" "${final_apk}.idsig"

  "$ZIPALIGN" -f -P 16 4 "$unsigned_apk" "$aligned_apk"
  "$ZIPALIGN" -c -P 16 4 "$aligned_apk"

  "$APKSIGNER" sign \
    --ks "$KS_PATH" \
    --ks-pass env:MF_KS_PASS \
    --ks-key-alias "$KEY_ALIAS" \
    --key-pass env:MF_KEY_PASS \
    --v2-signing-enabled true \
    --v3-signing-enabled true \
    --out "$final_apk" \
    "$aligned_apk"

  "$APKSIGNER" verify --verbose "$final_apk"
  rm -f "${final_apk}.idsig"
done

for variant in "${VARIANTS[@]}"; do
  "$AAPT2" dump badging "${DIST_DIR}/MusicFox-${VERSION}-android-${variant}.apk" >/dev/null
  BADGING_DUMP="$("$AAPT2" dump badging "${DIST_DIR}/MusicFox-${VERSION}-android-${variant}.apk")"
  echo "$BADGING_DUMP" | grep -q "package: name='com\.scluzlep\.musicfox'"
  echo "$BADGING_DUMP" | grep -q "versionName='${VER_NO_V}'"
done

for abi in arm64-v8a armeabi-v7a x86 x86_64; do
  APK_LIST="$(unzip -Z1 "${DIST_DIR}/MusicFox-${VERSION}-android-${abi}.apk")"
  echo "$APK_LIST" | grep -qx "lib/${abi}/libbass.so"
  echo "$APK_LIST" | grep -qx "lib/${abi}/libbassflac.so"
  echo "$APK_LIST" | grep -qx "assets/THIRD_PARTY_NOTICES.txt"
done

ARM64_APK="${DIST_DIR}/MusicFox-${VERSION}-android-arm64-v8a.apk"

MANIFEST_DUMP="$("$AAPT2" dump xmltree "$ARM64_APK" --file AndroidManifest.xml)"
echo "$MANIFEST_DUMP" | grep -q 'androidx\.core\.content\.FileProvider'
echo "$MANIFEST_DUMP" | grep -A4 'androidx\.core\.content\.FileProvider' | grep -Eq 'exported\(0x01010010\)=(false|\(type 0x12\)0x0)'
echo "$MANIFEST_DUMP" | grep -A4 'androidx\.core\.content\.FileProvider' | grep -q 'com\.scluzlep\.musicfox\.fileprovider'

echo "==> Verified FileProvider (exported=false) and 16KB aligned signed APKs:"
ls -lh "${DIST_DIR}"/MusicFox-"${VERSION}"-android-*.apk
