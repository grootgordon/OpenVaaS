#!/usr/bin/env bash
# Build OpenResty (nginx + LuaJIT) from source into ./bin/openresty.
# The edge data plane runs inside this build; nothing outside the
# repository's ignored bin/ directory is installed.
#
#   make openresty                    # or: ./scripts/build-openresty.sh
#
# Layout after a successful run:
#   bin/openresty/<version>/          full install (bin/openresty, bin/resty)
#   bin/openresty/bin                 symlink to <version>/bin (stable path)
#   bin/openresty/dist/               cached source tarball
#
# Prerequisites: a C compiler, GNU make, Perl, and PCRE2 plus OpenSSL
# development headers (on macOS the Homebrew openssl@3 and pcre2 packages
# work; on Linux libssl-dev, libpcre2-dev and zlib1g-dev).
#
# Environment:
#   OPENRESTY_VERSION  source version to build (default 1.31.9.1)
#   OPENSSL_DIR        optional OpenSSL prefix holding include/ and lib/
#   PCRE_DIR           optional PCRE prefix holding include/ and lib/
#   OPENRESTY_SHA256   expected tarball checksum for versions not pinned below
#   JOBS               parallel build jobs (default: number of CPUs)
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
VER="${OPENRESTY_VERSION:-1.31.9.1}"
BASE="$ROOT/bin/openresty"
PREFIX="$BASE/$VER"
DIST="$BASE/dist"
BUILD="$BASE/build-$VER"
TARBALL="$DIST/openresty-$VER.tar.gz"
URL="https://openresty.org/download/openresty-$VER.tar.gz"

# SHA-256 of the published source tarballs. The pin for 1.31.9.1 was verified
# on 2026-12-26 against two fresh downloads from openresty.org; the site
# publishes no checksum file for it.
EXPECTED_SHA256=""
case "$VER" in
  1.31.9.1) EXPECTED_SHA256="71d49935bdc186dafc1f4b0a8ba44dba1bf4abc8ca52d4621f2039ec8fdcc95f" ;;
esac
if [ -z "$EXPECTED_SHA256" ]; then
  EXPECTED_SHA256="${OPENRESTY_SHA256:-}"
fi

sha256() {
  # Print the SHA-256 of the file named by the first argument.
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

link_bin() {
  # Point the stable bin symlink at this version. The rename replaces the
  # link itself atomically, so concurrent readers never see a missing path.
  # A destination that is a symlink to a directory must not be followed, or
  # the new link would be moved into the old version instead of replacing
  # it (BSD mv descends into it; GNU mv treats it as a target directory).
  local tmp_link="$BASE/.bin.$$"
  ln -sfn "$VER/bin" "$tmp_link"
  if ! mv -fT "$tmp_link" "$BASE/bin" 2>/dev/null; then
    mv -fh "$tmp_link" "$BASE/bin"
  fi
}

if [ -z "${JOBS:-}" ]; then
  if command -v nproc >/dev/null 2>&1; then
    JOBS="$(nproc)"
  else
    JOBS="$(getconf _NPROCESSORS_ONLN 2>/dev/null || echo 4)"
  fi
fi

OPENRESTY_BIN="$PREFIX/bin/openresty"

# Nothing to do when this version is already installed and healthy.
if [ -x "$OPENRESTY_BIN" ] && [ -x "$PREFIX/bin/resty" ] \
    && "$OPENRESTY_BIN" -V 2>&1 | grep -q "openresty/$VER"; then
  link_bin
  echo "==> OpenResty $VER already installed: $ROOT/bin/openresty/bin/openresty"
  echo "    Run make openresty again only after changing OPENRESTY_VERSION."
  exit 0
fi

# Versions without a pin: try the published checksum, refuse unverified
# downloads rather than building untrusted source.
if [ -z "$EXPECTED_SHA256" ]; then
  EXPECTED_SHA256="$(curl -fsSL --max-time 20 "$URL.sha256" 2>/dev/null \
    | awk 'NR == 1 {print $1}')" || EXPECTED_SHA256=""
fi
if [ -z "$EXPECTED_SHA256" ]; then
  echo "ERROR: no checksum available for OpenResty $VER." >&2
  echo "Set OPENRESTY_SHA256=<sha256 of $URL> to build it," >&2
  echo "or pin the hash in scripts/build-openresty.sh next to 1.31.9.1." >&2
  exit 1
fi

mkdir -p "$DIST" "$BUILD"

if [ ! -f "$TARBALL" ]; then
  echo "==> Downloading OpenResty $VER"
  curl -fsSL --retry 3 -o "$TARBALL" "$URL"
fi
ACTUAL="$(sha256 "$TARBALL")"
if [ "$ACTUAL" != "$EXPECTED_SHA256" ]; then
  # A stale or corrupted cache is re-downloaded once before giving up.
  echo "==> Cached tarball does not match the expected checksum; re-downloading"
  rm -f "$TARBALL"
  curl -fsSL --retry 3 -o "$TARBALL" "$URL"
  ACTUAL="$(sha256 "$TARBALL")"
fi
if [ "$ACTUAL" != "$EXPECTED_SHA256" ]; then
  echo "ERROR: checksum mismatch for $TARBALL" >&2
  echo "  expected: $EXPECTED_SHA256" >&2
  echo "  actual:   $ACTUAL" >&2
  exit 1
fi
echo "==> Source tarball verified ($ACTUAL)"

LOG="$BUILD/build.log"
: > "$LOG"

echo "==> Extracting source into $BUILD"
rm -rf "$BUILD/openresty-$VER"
tar -xzf "$TARBALL" -C "$BUILD"
SRC="$BUILD/openresty-$VER"

# Compiler and linker flags for OpenSSL and PCRE. Explicit prefixes win,
# then the usual Homebrew locations on macOS, otherwise the system libs.
OS="$(uname -s)"
CC_OPT=""
LD_OPT=""
add_prefix() {
  CC_OPT="$CC_OPT -I$1/include"
  LD_OPT="$LD_OPT -L$1/lib"
}
if [ -n "${OPENSSL_DIR:-}" ]; then
  add_prefix "$OPENSSL_DIR"
elif [ "$OS" = "Darwin" ]; then
  for d in /usr/local/opt/openssl@3 /opt/homebrew/opt/openssl@3; do
    if [ -d "$d" ]; then add_prefix "$d"; break; fi
  done
fi
if [ -n "${PCRE_DIR:-}" ]; then
  add_prefix "$PCRE_DIR"
elif [ "$OS" = "Darwin" ]; then
  for d in /usr/local/opt/pcre2 /opt/homebrew/opt/pcre2; do
    if [ -d "$d" ]; then add_prefix "$d"; break; fi
  done
fi

set -- \
  --prefix="$PREFIX" \
  --with-luajit \
  --with-pcre-jit \
  --with-http_ssl_module \
  --with-http_v2_module \
  --with-http_v3_module \
  --with-http_realip_module \
  --with-http_slice_module \
  --with-http_gzip_static_module \
  --with-http_stub_status_module \
  --with-stream \
  --with-stream_ssl_preread_module \
  --with-threads
if [ "$OS" = "Linux" ]; then
  # file AIO is unsupported on macOS.
  set -- "$@" --with-file-aio
fi
if [ -n "$CC_OPT" ]; then
  set -- "$@" --with-cc-opt="$CC_OPT" --with-ld-opt="$LD_OPT"
fi

echo "==> Configuring OpenResty $VER (log: $LOG)"
if ! (cd "$SRC" && ./configure "$@" >>"$LOG" 2>&1); then
  echo "ERROR: ./configure failed; last 30 lines of $LOG:" >&2
  tail -n 30 "$LOG" >&2
  cat >&2 <<'PREREQ'

Likely missing prerequisites:
  macOS (Homebrew):  brew install openssl@3 pcre2
  Debian/Ubuntu:     apt install build-essential libssl-dev libpcre2-dev zlib1g-dev
  RHEL/Fedora:       dnf install gcc make openssl-devel pcre2-devel zlib-devel
  All platforms also need Perl 5.6.1+ and GNU make.
PREREQ
  echo "The build tree is kept for inspection: $BUILD" >&2
  exit 1
fi

echo "==> Building with $JOBS parallel jobs (takes a few minutes)"
if ! (cd "$SRC" && make -j"$JOBS" >>"$LOG" 2>&1); then
  echo "ERROR: make failed; last 30 lines of $LOG:" >&2
  tail -n 30 "$LOG" >&2
  echo "The build tree is kept for inspection: $BUILD" >&2
  exit 1
fi

echo "==> Installing into $PREFIX"
rm -rf "$PREFIX"
if ! (cd "$SRC" && make install >>"$LOG" 2>&1); then
  echo "ERROR: make install failed; last 30 lines of $LOG:" >&2
  tail -n 30 "$LOG" >&2
  echo "The build tree is kept for inspection: $BUILD" >&2
  exit 1
fi

# Verify before the stable symlink selects this install.
echo "==> Verifying the installed build"
if ! "$OPENRESTY_BIN" -V 2>&1 | grep -q "openresty/$VER"; then
  echo "ERROR: $OPENRESTY_BIN does not report openresty/$VER" >&2
  exit 1
fi
if ! "$PREFIX/bin/resty" -e 'print("resty ok: ", _VERSION, ", nginx ", ngx.config.nginx_version)'; then
  echo "ERROR: resty smoke test failed" >&2
  exit 1
fi

rm -rf "$BUILD"
link_bin
echo "==> OpenResty $VER built: $ROOT/bin/openresty/bin/openresty"
echo "    Run make openresty again only after changing OPENRESTY_VERSION."
