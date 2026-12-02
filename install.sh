#!/usr/bin/env bash
set -e

REPO="https://github.com/devlup-labs/Commitment-Issues"
BINARY="commitment-issues"

OS=$(uname -s | tr '[:upper:]' '[:lower:]')
ARCH=$(uname -m)
case "$ARCH" in
  x86_64)        ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH"; exit 1 ;;
esac

VERSION=$(curl -fsSL "$REPO/releases/latest" 2>/dev/null | grep '"tag_name"' | sed 's/.*"tag_name": "\(.*\)".*/\1/' || echo "latest")
URL="$REPO/releases/download/$VERSION/${BINARY}-${OS}-${ARCH}"
[ "$OS" = "windows" ] && URL="${URL}.exe"

INSTALL_DIR="/usr/local/bin"
if [ ! -w "$INSTALL_DIR" ]; then
  INSTALL_DIR="$HOME/.local/bin"
  mkdir -p "$INSTALL_DIR"
fi

echo "Installing $BINARY ($OS/$ARCH)..."
TMP_DIR=$(mktemp -d)
trap 'rm -rf "$TMP_DIR"' EXIT
TMP_BIN="$TMP_DIR/$BINARY"

if curl -fsSL "$URL" -o "$TMP_BIN" 2>/dev/null && [ -s "$TMP_BIN" ]; then
  chmod +x "$TMP_BIN"
  mv "$TMP_BIN" "$INSTALL_DIR/ci"
  echo "✓ Installed to $INSTALL_DIR/ci"
  echo "Run 'ci mergetool --install' to configure git mergetool integration."
else
  echo "Release asset not found or download failed. Building from source via 'make build'..."
  make build
  cp ./commitment-issues "$INSTALL_DIR/ci"
  echo "✓ Built and installed to $INSTALL_DIR/ci"
fi
