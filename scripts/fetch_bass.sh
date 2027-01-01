#!/usr/bin/env bash
set -euo pipefail

# Usage: scripts/fetch_bass.sh <darwin|linux|android|windows> <arch_or_abi> <out_dir>
# Downloads official un4seen BASS + BASSFLAC archives into ignored dist/bass-sdk/,
# strictly verifies pinned SHA-256 hashes from scripts/bass_manifest.json, and
# extracts only the target runtime library binaries into <out_dir>.

if [[ $# -ne 3 ]]; then
  echo "usage: $0 <darwin|linux|android|windows> <arch_or_abi> <out_dir>" >&2
  exit 1
fi

PLATFORM="$1"
ARCH="$2"
OUT_DIR="$3"

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
MANIFEST="${ROOT_DIR}/scripts/bass_manifest.json"
CACHE_DIR="${ROOT_DIR}/dist/bass-sdk"
mkdir -p "$CACHE_DIR" "$OUT_DIR"

sha256_file() {
  local f="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$f" | awk '{print tolower($1)}'
  else
    shasum -a 256 "$f" | awk '{print tolower($1)}'
  fi
}

ensure_archive() {
  local name="$1"
  local dest="${CACHE_DIR}/${name}"
  local expected
  expected="$(python3 -c 'import json,sys; m=json.load(open(sys.argv[1])); print(m["archives"][sys.argv[2]]["sha256"].lower())' "$MANIFEST" "$name")"
  if [[ -f "$dest" ]]; then
    local actual
    actual="$(sha256_file "$dest")"
    if [[ "$actual" == "$expected" ]]; then
      echo "Using verified cached ${name}"
      return 0
    fi
    echo "warning: cached ${name} hash mismatch (got ${actual}, want ${expected}); re-downloading" >&2
    rm -f "$dest"
  fi

  local urls
  urls="$(python3 -c 'import json,sys; m=json.load(open(sys.argv[1])); print("\n".join(m["archives"][sys.argv[2]]["urls"]))' "$MANIFEST" "$name")"
  local tmp="${dest}.tmp"
  rm -f "$tmp"
  local ok=0
  while IFS= read -r url; do
    [[ -z "$url" ]] && continue
    echo "Downloading ${url}..."
    if curl -fSL --retry 3 --retry-delay 2 --connect-timeout 15 --max-time 120 -o "$tmp" "$url"; then
      local actual
      actual="$(sha256_file "$tmp")"
      if [[ "$actual" == "$expected" ]]; then
        mv "$tmp" "$dest"
        ok=1
        echo "Verified ${name} (${actual})"
        break
      fi
      echo "error: SHA-256 mismatch for ${url}: got ${actual}, expected ${expected}" >&2
      rm -f "$tmp"
    fi
  done <<< "$urls"

  if [[ "$ok" -ne 1 ]]; then
    echo "error: failed to fetch and verify ${name}" >&2
    exit 1
  fi
}

extract_member() {
  local zip_path="$1"
  local member="$2"
  local out_path="$3"
  python3 - "$zip_path" "$member" "$out_path" <<'PY'
import sys, zipfile, shutil
zip_path, member, out_path = sys.argv[1], sys.argv[2], sys.argv[3]
with zipfile.ZipFile(zip_path, 'r') as z:
    with z.open(member) as src, open(out_path, 'wb') as dst:
        shutil.copyfileobj(src, dst)
PY
}

case "$PLATFORM" in
  darwin)
    ensure_archive "bass24-osx.zip"
    ensure_archive "bassflac24-osx.zip"
    extract_member "${CACHE_DIR}/bass24-osx.zip" "libbass.dylib" "${OUT_DIR}/libbass.dylib"
    extract_member "${CACHE_DIR}/bassflac24-osx.zip" "libbassflac.dylib" "${OUT_DIR}/libbassflac.dylib"
    case "$ARCH" in
      arm64) THIN="arm64" ;;
      amd64|x86_64) THIN="x86_64" ;;
      universal|all) THIN="" ;;
      *) echo "unsupported darwin arch: $ARCH" >&2; exit 1 ;;
    esac
    if [[ -n "$THIN" ]] && command -v lipo >/dev/null 2>&1; then
      lipo -thin "$THIN" "${OUT_DIR}/libbass.dylib" -output "${OUT_DIR}/libbass.dylib.thin"
      mv "${OUT_DIR}/libbass.dylib.thin" "${OUT_DIR}/libbass.dylib"
      lipo -thin "$THIN" "${OUT_DIR}/libbassflac.dylib" -output "${OUT_DIR}/libbassflac.dylib.thin"
      mv "${OUT_DIR}/libbassflac.dylib.thin" "${OUT_DIR}/libbassflac.dylib"
    fi
    if command -v install_name_tool >/dev/null 2>&1; then
      install_name_tool -id "@loader_path/libbass.dylib" "${OUT_DIR}/libbass.dylib"
      install_name_tool -id "@loader_path/libbassflac.dylib" -change "@rpath/libbass.dylib" "@loader_path/libbass.dylib" "${OUT_DIR}/libbassflac.dylib"
    fi
    chmod 0755 "${OUT_DIR}/libbass.dylib" "${OUT_DIR}/libbassflac.dylib"
    ;;
  linux)
    ensure_archive "bass24-linux.zip"
    ensure_archive "bassflac24-linux.zip"
    case "$ARCH" in
      amd64|x86_64) LDIR="x86_64" ;;
      arm64|aarch64) LDIR="aarch64" ;;
      *) echo "unsupported linux arch: $ARCH" >&2; exit 1 ;;
    esac
    extract_member "${CACHE_DIR}/bass24-linux.zip" "libs/${LDIR}/libbass.so" "${OUT_DIR}/libbass.so"
    extract_member "${CACHE_DIR}/bassflac24-linux.zip" "libs/${LDIR}/libbassflac.so" "${OUT_DIR}/libbassflac.so"
    chmod 0644 "${OUT_DIR}/libbass.so" "${OUT_DIR}/libbassflac.so"
    ;;
  android)
    ensure_archive "bass24-android.zip"
    ensure_archive "bassflac24-android.zip"
    case "$ARCH" in
      arm64-v8a|armeabi-v7a|x86|x86_64) ABI="$ARCH" ;;
      *) echo "unsupported android abi: $ARCH" >&2; exit 1 ;;
    esac
    extract_member "${CACHE_DIR}/bass24-android.zip" "libs/${ABI}/libbass.so" "${OUT_DIR}/libbass.so"
    extract_member "${CACHE_DIR}/bassflac24-android.zip" "libs/${ABI}/libbassflac.so" "${OUT_DIR}/libbassflac.so"
    chmod 0644 "${OUT_DIR}/libbass.so" "${OUT_DIR}/libbassflac.so"
    ;;
  windows)
    ensure_archive "bass24.zip"
    ensure_archive "bassflac24.zip"
    case "$ARCH" in
      amd64|x86_64|x64) ;;
      *) echo "unsupported windows arch: $ARCH" >&2; exit 1 ;;
    esac
    extract_member "${CACHE_DIR}/bass24.zip" "x64/bass.dll" "${OUT_DIR}/bass.dll"
    extract_member "${CACHE_DIR}/bassflac24.zip" "x64/bassflac.dll" "${OUT_DIR}/bassflac.dll"
    ;;
  *)
    echo "unsupported platform: $PLATFORM" >&2
    exit 1
    ;;
esac
