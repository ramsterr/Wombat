#!/bin/sh
# Update Wombat to the latest main, including the opentui frontend.
#
# WOMBAT_BIN_DIR, WOMBAT_HOME, WOMBAT_SRC, WOMBAT_REPO, WOMBAT_REF override the
# defaults; WOMBAT_SKIP_PATH_CHECK=1 skips the PATH shadow checks for
# package-managed installs such as Homebrew.
set -eu

REPO="${WOMBAT_REPO:-https://github.com/ramsterr/Wombat.git}"
REF="${WOMBAT_REF:-main}"
SRC="${WOMBAT_SRC:-$HOME/.wombat/src}"
BIN_DIR="${WOMBAT_BIN_DIR:-$HOME/.local/bin}"
WOMBAT_DIR="${WOMBAT_HOME:-$HOME/.wombat}"
UI_DIR="$WOMBAT_DIR/ui"
NATIVE_DIR="$WOMBAT_DIR/native"

die() {
  echo "error: $*" >&2
  exit 1
}

need() {
  command -v "$1" >/dev/null 2>&1 || die "$1 is required but was not found"
}

need git
need go
need node
need npm

NODE_RAW="$(node -v 2>/dev/null || true)"
NODE_VER="${NODE_RAW#v}"
NODE_MAJOR="${NODE_VER%%.*}"
NODE_REST="${NODE_VER#*.}"
NODE_MINOR="${NODE_REST%%.*}"
if [ "${NODE_MAJOR:-0}" -lt 26 ] || { [ "${NODE_MAJOR:-0}" -eq 26 ] && [ "${NODE_MINOR:-0}" -lt 4 ]; }; then
  echo "error: Node 26.4 or newer is required (found ${NODE_RAW:-none})" >&2
  exit 1
fi

echo "updating wombat from $REF..."
if [ -d "$SRC/.git" ]; then
  git -C "$SRC" remote set-url origin "$REPO"
  git -C "$SRC" fetch --depth 1 "$REPO" "$REF"
  git -C "$SRC" reset --hard FETCH_HEAD
else
  rm -rf "$SRC"
  mkdir -p "$(dirname "$SRC")"
  git clone --depth 1 --branch "$REF" "$REPO" "$SRC"
fi
COMMIT="$(git -C "$SRC" rev-parse --short HEAD)"
echo "source: $REF @ $COMMIT"

# A shallow clone carries no tags, so `go build` stamps the binary v0.0.0-....
# Fetch the tags and stamp the next patch as `<tag+1>-dev`, the same shape a
# build from a full clone reports. When HEAD is exactly the tagged commit,
# report the tag itself.
git -C "$SRC" fetch --depth 1 --tags "$REPO" >/dev/null 2>&1 || true
TAG="$(git -C "$SRC" tag --list 'v*' --sort=-v:refname 2>/dev/null | head -n1 || true)"
VERSION="dev"
case "$TAG" in
  v*.*.*)
    DOTTED="${TAG#v}"
    PATCH="${DOTTED##*.}"
    VERSION="${DOTTED%.*}.$((PATCH + 1))-dev"
    HEAD_SHA="$(git -C "$SRC" rev-parse HEAD 2>/dev/null || true)"
    TAG_SHA="$(git -C "$SRC" rev-list -n1 "$TAG" 2>/dev/null || true)"
    if [ -n "$HEAD_SHA" ] && [ "$HEAD_SHA" = "$TAG_SHA" ]; then
      VERSION="$DOTTED"
    fi
    ;;
esac
BUILD_COMMIT="$(git -C "$SRC" rev-parse HEAD)"
BUILD_DATE="$(git -C "$SRC" log -1 --format=%cI HEAD)"
LDFLAGS="-X github.com/ramsterr/Wombat/internal/cli.Version=$VERSION"
LDFLAGS="$LDFLAGS -X github.com/ramsterr/Wombat/internal/cli.Commit=$BUILD_COMMIT"
LDFLAGS="$LDFLAGS -X github.com/ramsterr/Wombat/internal/cli.Date=$BUILD_DATE"

echo "building the opentui frontend..."
(
  cd "$SRC/tui"
  npm install --no-audit --no-fund --cache "${TMPDIR:-/tmp}/wombat-npm-cache"
  npm run build
)
[ -f "$SRC/tui/dist/app.mjs" ] || die "the UI build did not produce tui/dist/app.mjs"

case "$(uname -s)" in
  Darwin) OTUI_LIB="libopentui.dylib" ;;
  Linux) OTUI_LIB="libopentui.so" ;;
  MINGW*|MSYS*|CYGWIN*) OTUI_LIB="opentui.dll" ;;
  *) die "unsupported operating system: $(uname -s)" ;;
esac
[ -f "$SRC/tui/native/$OTUI_LIB" ] || die "the UI build did not produce tui/native/$OTUI_LIB"

echo "building wombat..."
mkdir -p "$BIN_DIR" "$UI_DIR" "$NATIVE_DIR"
(
  cd "$SRC"
  go build -ldflags "$LDFLAGS" -o "$BIN_DIR/wombat" ./cmd/wombat
)

cp "$SRC/tui/dist/app.mjs" "$UI_DIR/app.mjs"
cp "$SRC/tui/native/$OTUI_LIB" "$NATIVE_DIR/$OTUI_LIB"
[ -f "$UI_DIR/app.mjs" ] || die "could not install $UI_DIR/app.mjs"
[ -f "$NATIVE_DIR/$OTUI_LIB" ] || die "could not install $NATIVE_DIR/$OTUI_LIB"

echo "updated: $BIN_DIR/wombat ($REF @ $COMMIT)"
"$BIN_DIR/wombat" version
# A package-managed install (Homebrew formula) drops the binary into its own
# prefix; PATH shadow checks do not apply there.
if [ "${WOMBAT_SKIP_PATH_CHECK:-}" = "1" ]; then
  exit 0
fi
case ":$PATH:" in
  *":$BIN_DIR:"*) ;;
  *) echo "warning: $BIN_DIR is not on PATH; add it to use \`wombat\` from anywhere." ;;
esac
for SHADOW in /opt/homebrew/bin/wombat /usr/local/bin/wombat /home/linuxbrew/.linuxbrew/bin/wombat; do
  [ -x "$SHADOW" ] || continue
  [ "$SHADOW" = "$BIN_DIR/wombat" ] && continue
  echo "warning: another wombat is installed at $SHADOW" >&2
  echo "         if it is the old 0.2.x copy it opens the removed classic interface; fix it with: brew upgrade wombat" >&2
done
CURRENT="$(command -v wombat 2>/dev/null || true)"
if [ -n "$CURRENT" ] && [ "$CURRENT" != "$BIN_DIR/wombat" ]; then
  echo "error: 'wombat' resolves to $CURRENT, not $BIN_DIR/wombat." >&2
  echo "       that copy is an older build and opens the old interface." >&2
  echo "       update it (Homebrew: brew upgrade wombat), or remove it (brew uninstall wombat)," >&2
  echo "       or put $BIN_DIR before it on PATH," >&2
  echo "       then run: hash -r" >&2
  exit 1
fi
echo "run: wombat"
echo "if your shell still resolves an old binary, run: hash -r"
