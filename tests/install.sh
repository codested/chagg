#!/usr/bin/env bash
# install.sh — test the installer with a fake release, for every operating
# system: "uname", "curl", "sudo" and "cygpath" are stand-ins. Needs python3.
# Another shell than sh: SH=dash tests/install.sh
set -euo pipefail

INSTALLER="$(cd "$(dirname "$0")/.." && pwd)/install.sh"
SH="${SH:-sh}"
WORK=$(mktemp -d)
trap 'chmod -R u+w "$WORK"; rm -rf "$WORK"' EXIT
export RELEASE="$WORK/release"
mkdir -p "$RELEASE" "$WORK"/{fakes,bare,windows/System32}

# ── A release: binaries that print their platform, and zips for Windows ──────
for platform in linux-amd64 linux-arm64 darwin-amd64 darwin-arm64; do
  printf '#!/bin/sh\necho "chagg %s"\n' "$platform" > "$RELEASE/chagg-$platform"
done
python3 -I - "$RELEASE" <<'PY'
import sys, zipfile
for arch in ("amd64", "arm64"):
    with zipfile.ZipFile(f"{sys.argv[1]}/chagg-windows-{arch}.zip", "w") as z:
        z.writestr("README.md", "readme")
        z.writestr("chagg.exe", f'#!/bin/sh\necho "chagg windows-{arch}"\n')
PY
sha() { if command -v sha256sum > /dev/null; then sha256sum "$@"; else shasum -a 256 "$@"; fi; }
checksums() { (cd "$RELEASE" && sha chagg-* > checksums.txt); }

# ── Stand-ins ────────────────────────────────────────────────────────────────
cat > "$WORK/fakes/uname" <<'SH'
#!/bin/sh
if [ "$1" = -m ]; then echo "$FAKE_ARCH"; else echo "$FAKE_OS"; fi
SH
cat > "$WORK/fakes/curl" <<'SH'
#!/bin/sh
# curl [options] [-o <file>] <url>
out=/dev/stdout
while [ $# -gt 0 ]; do
  case "$1" in -o) out="$2"; shift ;; https://*) url="$1" ;; esac
  shift
done
case "$url" in
  https://api.github.com/repos/codested/chagg/releases/latest) printf '{\n  "tag_name": "9.9.9",\n}\n' ;;
  https://github.com/codested/chagg/releases/download/9.9.9/*) cat "$RELEASE/${url##*/}" > "$out" ;;
  *) exit 22 ;;
esac
SH
cat > "$WORK/fakes/cygpath" <<'SH'
#!/bin/sh
if [ "$1" = -w ]; then echo "win:$2"; else echo "$2"; fi
SH
cat > "$WORK/windows/System32/tar.exe" <<'SH'
#!/bin/sh
# tar.exe -xf <zip> -C <dir> <file>
python3 -I -c 'import sys, zipfile; zipfile.ZipFile(sys.argv[1]).extract(sys.argv[3], sys.argv[2])' "${2#win:}" "${4#win:}" "$5"
SH
chmod +x "$WORK"/fakes/* "$WORK/windows/System32/tar.exe"
# A PATH without unzip, sudo and tools for checksums.
for tool in awk cat chmod cp cut dirname grep head mkdir mktemp mv python3 rm sed "$SH" tr; do
  ln -s "$(command -v "$tool")" "$WORK/bare/$tool"
done
cp "$WORK"/fakes/* "$WORK/bare/"

FAILED=0
# expect <what> <wanted> <got>
expect() {
  if [ "$2" = "$3" ]; then echo "ok    $1"; else
    FAILED=1; printf 'FAIL  %s\n--- wanted\n%s\n--- got\n%s\n--- output\n%s\n' "$1" "$2" "$3" "$(cat "$WORK/out")"
  fi
}
# install <uname -s> <uname -m> [flags] prints "failed" if it did, and what the
# installed binary says. TOOLS replaces the PATH.
install() {
  local os="$1" arch="$2"; shift 2
  chmod -R u+w "$WORK/home" 2>/dev/null || true
  rm -rf "${WORK:?}/home" "$WORK/tmp"; mkdir "$WORK/home" "$WORK/tmp"
  ${SETUP:-true}
  env PATH="${TOOLS:-$WORK/fakes:$PATH}" HOME="$WORK/home" TMPDIR="$WORK/tmp" SYSTEMROOT="$WORK/windows" \
    FAKE_OS="$os" FAKE_ARCH="$arch" "$SH" "$INSTALLER" "$@" < /dev/null > "$WORK/out" 2>&1 || echo failed
  find "$WORK/home" -type f | sed "s|$WORK/home/||"
  find "$WORK/home" -type f -perm -u+x -name 'chagg*' -exec {} \;
}
said() { grep -c -- "$1" "$WORK/out" || true; }
GIT_BASH=MINGW64_NT-10.0-26100
BIN="$WORK/home/new/bin"
checksums

expect "Linux, latest release, into a new directory" $'new/bin/chagg\nchagg linux-amd64' "$(install Linux x86_64 --dir "$BIN")"
expect "macOS, a given version" $'new/bin/chagg\nchagg darwin-arm64' "$(install Darwin arm64 --dir "$BIN" --version 9.9.9)"
expect "Windows, from the zip, into ~/bin" $'bin/chagg.exe\nchagg windows-amd64' "$(install $GIT_BASH x86_64)"
expect "Windows on ARM64" $'bin/chagg.exe\nchagg windows-arm64' "$(install MSYS_NT-10.0-26100 aarch64)"
expect "nothing is left behind" "" "$(ls "$WORK/tmp")"
ln -s "$(command -v sha256sum || command -v shasum)" "$WORK/bare/"
expect "Windows without unzip" $'bin/chagg.exe\nchagg windows-amd64' "$(TOOLS="$WORK/bare" install $GIT_BASH x86_64)"

# ── A directory that needs sudo ──────────────────────────────────────────────
# shellcheck disable=SC2329 # called through SETUP
locked() { mkdir -p "$WORK/home/locked"; chmod a-w "$WORK/home/locked"; }
if [ "$(id -u)" != 0 ]; then
  # shellcheck disable=SC2016 # expands in the stand-in
  printf '#!/bin/sh\nchmod u+w "$HOME/locked"\nexec "$@"\n' > "$WORK/fakes/sudo"; chmod +x "$WORK/fakes/sudo"
  expect "sudo for a protected directory" $'locked/chagg\nchagg linux-amd64' "$(SETUP=locked install Linux x86_64 --dir "$WORK/home/locked")"
  expect "no sudo: a clear error" "failed 1" "$(TOOLS="$WORK/bare" SETUP=locked install Linux x86_64 --dir "$WORK/home/locked") $(said 'Choose another directory with --dir')"
  expect "Windows never asks for sudo" "failed 1" "$(SETUP=locked install $GIT_BASH x86_64 --dir "$WORK/home/locked") $(said 'Choose another directory with --dir')"
fi

# ── Nothing is installed without a matching checksum ─────────────────────────
rm -f "$WORK"/bare/sha*
expect "no tool for checksums" "failed 1" "$(TOOLS="$WORK/bare" install Linux x86_64 --dir "$BIN") $(said "can't be verified")"
echo tampered >> "$RELEASE/chagg-linux-amd64"
expect "a changed file" "failed 1" "$(install Linux x86_64 --dir "$BIN") $(said "doesn't match")"
checksums
sed 's/chagg-linux-amd64$/chagg-linux-amd64.sbom/' "$RELEASE/checksums.txt" > "$WORK/sums"; mv "$WORK/sums" "$RELEASE/checksums.txt"
expect "only a similar file name in the checksums" "failed 1" "$(install Linux x86_64 --dir "$BIN") $(said "don't list chagg-linux-amd64")"
rm "$RELEASE/checksums.txt"
expect "a release without checksums" "failed 1" "$(install Linux x86_64 --dir "$BIN") $(said 'could not download the checksums')"
checksums

# ── Wrong use ────────────────────────────────────────────────────────────────
expect "an unknown version" "failed 1" "$(install Linux x86_64 --version 0.0.1) $(said 'Check that version 0.0.1 exists')"
expect "an unsupported system" "failed 1" "$(install FreeBSD amd64) $(said 'unsupported operating system')"
expect "a flag without its value" "failed 1" "$(install Linux x86_64 --dir) $(said 'needs a value')"
sed '$d' "$INSTALLER" > "$WORK/cut.sh"
expect "a script cut off does nothing" "" "$("$SH" "$WORK/cut.sh")"

exit $FAILED
