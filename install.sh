#!/bin/sh
# chagg installer — downloads the latest (or a pinned) release from GitHub and
# checks it against the release's checksums. Without a matching checksum
# nothing is installed.
#
# Works on Linux, macOS and Windows (in Git Bash).
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/codested/chagg/main/install.sh | sh
#   curl -fsSL https://raw.githubusercontent.com/codested/chagg/main/install.sh | sh -s -- --version 0.16.0
#   curl -fsSL https://raw.githubusercontent.com/codested/chagg/main/install.sh | sh -s -- --dir ~/.local/bin
#
set -e

REPO="codested/chagg"

fail() {
  echo "Error: $1" >&2
  exit 1
}

usage() {
  echo "Usage: install.sh [--version VERSION] [--dir INSTALL_DIR]"
  echo ""
  echo "  --version   Install this release (e.g. 0.16.0). Default: latest."
  echo "  --dir       Installation directory. Default: /usr/local/bin, on Windows ~/bin"
}

download() { curl -fsSL --proto '=https' -o "$2" "$1"; }

# Prints the SHA-256 of stdin. No file name: sha256sum puts a backslash in
# front of the hash when the name has one, as Windows paths do.
sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum | cut -d ' ' -f 1
  else
    shasum -a 256 | cut -d ' ' -f 1
  fi
}

# extract_exe ZIP DIR. Git Bash comes with unzip. Without it, Windows' own tar
# reads zip files; the tar of Git Bash does not.
extract_exe() {
  if command -v unzip >/dev/null 2>&1; then
    unzip -q -o "$1" chagg.exe -d "$2"
  else
    "$(cygpath -u "${SYSTEMROOT:-C:\\Windows}")/System32/tar.exe" \
      -xf "$(cygpath -w "$1")" -C "$(cygpath -w "$2")" chagg.exe
  fi
}

# put FILE DEST [SUDO] replaces DEST in one step, so a failed copy leaves the
# old binary in place.
put() {
  $3 mkdir -p "$(dirname "$2")" || return 1
  if ! { $3 cp "$1" "$2.new" && $3 chmod 755 "$2.new" && $3 mv -f "$2.new" "$2"; }; then
    $3 rm -f "$2.new"
    return 1
  fi
}

main() {
  VERSION=""
  INSTALL_DIR=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --version|--dir)
        [ -n "${2:-}" ] || fail "$1 needs a value."
        if [ "$1" = --dir ]; then INSTALL_DIR="$2"; else VERSION="$2"; fi
        shift 2
        ;;
      --help|-h) usage; exit 0 ;;
      *) fail "unknown flag: $1" ;;
    esac
  done

  # ── Detect OS and architecture ─────────────────────────────────────────────

  OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
  ARCH="$(uname -m)"

  case "$OS" in
    linux|darwin) ;;
    mingw*|msys*|cygwin*) OS="windows" ;;
    *) fail "unsupported operating system: $OS" ;;
  esac
  case "$ARCH" in
    x86_64|amd64)  ARCH="amd64" ;;
    aarch64|arm64) ARCH="arm64" ;;
    *) fail "unsupported architecture: $ARCH" ;;
  esac

  # Windows releases are a zip with chagg.exe inside, the others the bare binary.
  ASSET="chagg-${OS}-${ARCH}"
  BINARY="chagg"
  DEFAULT_DIR="/usr/local/bin"
  if [ "$OS" = "windows" ]; then
    ASSET="${ASSET}.zip"
    BINARY="chagg.exe"
    # On the PATH of Git Bash and writable without administrator rights.
    DEFAULT_DIR="${HOME}/bin"
  fi
  INSTALL_DIR="${INSTALL_DIR:-$DEFAULT_DIR}"

  command -v sha256sum >/dev/null 2>&1 || command -v shasum >/dev/null 2>&1 ||
    fail "neither sha256sum nor shasum found, so the download can't be verified. Install one of them and try again."

  # ── Resolve version ────────────────────────────────────────────────────────

  if [ -z "$VERSION" ]; then
    echo "Fetching latest release..."
    VERSION="$(curl -fsSL --proto '=https' "https://api.github.com/repos/${REPO}/releases/latest" \
      | grep '"tag_name"' | head -n 1 | sed 's/.*"tag_name": *"\([^"]*\)".*/\1/')"
    [ -n "$VERSION" ] || fail "could not determine the latest version."
  fi

  echo "Installing chagg ${VERSION} (${OS}/${ARCH})..."

  # ── Download and verify ────────────────────────────────────────────────────

  BASE_URL="https://github.com/${REPO}/releases/download/${VERSION}"
  TMP_DIR="$(mktemp -d)"
  trap 'rm -rf "$TMP_DIR"' EXIT

  echo "Downloading ${BASE_URL}/${ASSET}..."
  download "${BASE_URL}/${ASSET}" "${TMP_DIR}/${ASSET}" ||
    fail "download failed. Check that version ${VERSION} exists and has a file ${ASSET}: https://github.com/${REPO}/releases"
  download "${BASE_URL}/checksums.txt" "${TMP_DIR}/checksums.txt" ||
    fail "could not download the checksums of ${VERSION}, so the download can't be verified. Nothing was installed."

  EXPECTED="$(awk -v name="$ASSET" '$2 == name || $2 == "*" name { print $1; exit }' "${TMP_DIR}/checksums.txt")"
  [ -n "$EXPECTED" ] ||
    fail "the checksums of ${VERSION} don't list ${ASSET}, so the download can't be verified. Nothing was installed."
  ACTUAL="$(sha256 < "${TMP_DIR}/${ASSET}")"
  if [ "$ACTUAL" != "$EXPECTED" ]; then
    echo "  Expected: ${EXPECTED}" >&2
    echo "  Actual:   ${ACTUAL}" >&2
    fail "the checksum of ${ASSET} doesn't match. Nothing was installed."
  fi
  echo "Checksum verified."

  # ── Install ────────────────────────────────────────────────────────────────

  if [ "$OS" = "windows" ]; then
    extract_exe "${TMP_DIR}/${ASSET}" "$TMP_DIR" || fail "could not unpack ${ASSET}."
    ASSET="chagg.exe"
  fi

  DEST="${INSTALL_DIR}/${BINARY}"
  if ! put "${TMP_DIR}/${ASSET}" "$DEST" "" 2>/dev/null; then
    if [ "$OS" = "windows" ] || ! command -v sudo >/dev/null 2>&1; then
      fail "can't write to ${DEST}. Choose another directory with --dir, or close chagg if it is running."
    fi
    echo "Can't write to ${INSTALL_DIR}, retrying with sudo..."
    put "${TMP_DIR}/${ASSET}" "$DEST" sudo || fail "could not install to ${DEST}."
  fi

  echo ""
  echo "chagg ${VERSION} installed to ${DEST}"
  "$DEST" --version 2>/dev/null || true

  case ":${PATH}:" in
    *":${INSTALL_DIR}:"*) ;;
    *)
      echo ""
      echo "Note: ${INSTALL_DIR} is not in your PATH."
      echo "Add it with:  export PATH=\"${INSTALL_DIR}:\$PATH\""
      ;;
  esac
  if [ "$OS" = "windows" ]; then
    echo "For PowerShell and cmd, add $(cygpath -w "$INSTALL_DIR") to the Path variable in Windows."
  fi
}

# Last line, so that a script cut off while downloading does nothing.
main "$@"
