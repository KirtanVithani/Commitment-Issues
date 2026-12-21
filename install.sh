#!/usr/bin/env bash
set -e

REPO="https://github.com/devlup-labs/Commitment-Issues"
BINARY="commitment-issues"

OS=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$OS" in
  mingw*|msys*|cygwin*) OS="windows" ;;
esac
ARCH=$(uname -m)
case "$ARCH" in
  x86_64|amd64)  ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH"; exit 1 ;;
esac

ASSET="${BINARY}-${OS}-${ARCH}"
[ "$OS" = "windows" ] && ASSET="${ASSET}.exe"
URL="$REPO/releases/latest/download/$ASSET"

INSTALL_DIR="/usr/local/bin"
if [ ! -w "$INSTALL_DIR" ]; then
  INSTALL_DIR="$HOME/.local/bin"
  mkdir -p "$INSTALL_DIR"
fi

DEST_NAME="ci"
SOURCE_BIN="./commitment-issues"
if [ "$OS" = "windows" ]; then
  DEST_NAME="ci.exe"
  SOURCE_BIN="./commitment-issues.exe"
fi

echo "Installing $BINARY ($OS/$ARCH)..."
TMP_DIR=$(mktemp -d)
trap 'rm -rf "$TMP_DIR"' EXIT
TMP_BIN="$TMP_DIR/$ASSET"

# Verify the published SHA-256 checksum fail-closed before installing.
verify_checksum() {
  local file="$1" asset="$2" want got
  if ! curl -fsSL "$REPO/releases/latest/download/SHA256SUMS" -o "$TMP_DIR/SHA256SUMS" || [ ! -s "$TMP_DIR/SHA256SUMS" ]; then
    echo "✗ Failed to download release SHA256SUMS; aborting installation."
    exit 1
  fi

  want=$(awk -v asset="$asset" '{f=$NF; sub(/^\*/, "", f); if (f == asset) {print $1; exit}}' "$TMP_DIR/SHA256SUMS")
  if [ -z "$want" ]; then
    echo "✗ $asset is not listed in SHA256SUMS; aborting installation."
    exit 1
  fi

  if command -v sha256sum >/dev/null 2>&1; then
    got=$(sha256sum "$file" | awk '{print $1}')
  elif command -v shasum >/dev/null 2>&1; then
    got=$(shasum -a 256 "$file" | awk '{print $1}')
  else
    echo "✗ Neither sha256sum nor shasum found; cannot verify release checksum."
    exit 1
  fi

  if [ "$got" != "$want" ]; then
    echo "✗ Checksum mismatch for $asset"
    echo "  expected: $want"
    echo "  actual:   $got"
    exit 1
  fi
  echo "✓ Checksum verified"
}

if curl -fsSL "$URL" -o "$TMP_BIN" 2>/dev/null && [ -s "$TMP_BIN" ]; then
  verify_checksum "$TMP_BIN" "$ASSET"
  chmod +x "$TMP_BIN"
  mv "$TMP_BIN" "$INSTALL_DIR/$DEST_NAME"
  echo "✓ Installed to $INSTALL_DIR/$DEST_NAME"
  echo "Run 'ci mergetool --install' to configure git mergetool integration."
else
  echo "Release asset not found or download failed. Building from source via 'make build'..."
  if [ ! -f Makefile ]; then
    echo "✗ Release download failed and no source checkout (Makefile) is present."
    exit 1
  fi
  make build
  cp "$SOURCE_BIN" "$INSTALL_DIR/$DEST_NAME"
  echo "✓ Built and installed to $INSTALL_DIR/$DEST_NAME"
fi
