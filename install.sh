#!/usr/bin/env bash
# Installs the `ci` command. Settings: CI_VERSION=v1.2.0, CI_INSTALL_DIR=/some/folder
set -euo pipefail

REPO="https://github.com/KirtanVithani/Commitment-Issues"
VERSION="${CI_VERSION:-latest}"
if [ "$VERSION" = "latest" ]; then
  BASE="$REPO/releases/latest/download"
else
  BASE="$REPO/releases/download/$VERSION"
fi
BASE="${CI_DOWNLOAD_URL:-$BASE}"

fail() { echo "✗ $*" >&2; exit 1; }

OS=$(uname -s | tr '[:upper:]' '[:lower:]')
EXT=""
case "$OS" in
  darwin|linux) ;;
  mingw*|msys*|cygwin*) OS="windows"; EXT=".exe" ;;
  *) fail "Unsupported system: $OS" ;;
esac
case "$(uname -m)" in
  x86_64|amd64)  ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) fail "Unsupported processor: $(uname -m)" ;;
esac
ASSET="commitment-issues-${OS}-${ARCH}${EXT}"

command -v git >/dev/null 2>&1 || echo "! Git is not installed. You need it to use ci."

on_path() { case ":$PATH:" in *":$1:"*) return 0 ;; *) return 1 ;; esac; }

# Prefer a folder the terminal already searches, so that `ci` works straight away.
INSTALL_DIR="${CI_INSTALL_DIR:-}"
if [ -z "$INSTALL_DIR" ]; then
  INSTALL_DIR="$HOME/.local/bin"
  if ! on_path "$INSTALL_DIR"; then
    for dir in /usr/local/bin /opt/homebrew/bin; do
      if [ -w "$dir" ] && on_path "$dir"; then INSTALL_DIR="$dir"; break; fi
    done
  fi
fi
mkdir -p "$INSTALL_DIR"

TMP_DIR=$(mktemp -d)
trap 'rm -rf "$TMP_DIR"' EXIT

echo "Downloading $ASSET ($VERSION)..."
curl -fsSL "$BASE/$ASSET" -o "$TMP_DIR/$ASSET" || fail "Could not download $BASE/$ASSET. Check your connection, and that $REPO/releases has a build for your system."
curl -fsSL "$BASE/SHA256SUMS" -o "$TMP_DIR/SHA256SUMS" || fail "Could not download the checksums, so nothing was installed."

want=$(awk -v asset="$ASSET" '{f=$NF; sub(/^\*/, "", f); if (f == asset) {print $1; exit}}' "$TMP_DIR/SHA256SUMS")
if command -v sha256sum >/dev/null 2>&1; then
  got=$(sha256sum "$TMP_DIR/$ASSET" | awk '{print $1}')
else
  got=$(shasum -a 256 "$TMP_DIR/$ASSET" | awk '{print $1}')
fi
if [ -z "$want" ] || [ "$got" != "$want" ]; then
  fail "The download does not match its published checksum, so nothing was installed."
fi

chmod 755 "$TMP_DIR/$ASSET"
mv -f "$TMP_DIR/$ASSET" "$INSTALL_DIR/ci$EXT"
echo "✓ Installed $("$INSTALL_DIR/ci$EXT" --version) to $INSTALL_DIR/ci$EXT"

if ! on_path "$INSTALL_DIR"; then
  case "${SHELL:-}" in
    */zsh) RC="~/.zshrc" ;;
    *) RC="~/.bashrc" ;;
  esac
  echo
  echo "One more step. Run this so your terminal can find ci:"
  echo "  echo 'export PATH=\"$INSTALL_DIR:\$PATH\"' >> $RC && source $RC"
fi
echo
echo "Go to a project with a merge conflict and run: ci"
echo "Or try the sample: ci demo ~/ci-demo && ci serve ~/ci-demo"
