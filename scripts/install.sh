#!/usr/bin/env sh
set -eu

REPO="BawNer/gwan"
INSTALL_DIR="${GWAN_INSTALL_DIR:-$HOME/.local/bin}"

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"

case "$OS" in
  darwin|linux) ;;
  *) echo "Unsupported OS: $OS" >&2; exit 1 ;;
esac

case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  arm64|aarch64) ARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH" >&2; exit 1 ;;
esac

TAG="${GWAN_VERSION:-}"
if [ -z "$TAG" ]; then
  TAG="$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n1)"
fi
if [ -z "$TAG" ]; then
  echo "Failed to determine latest gwan release tag" >&2
  exit 1
fi

ARCHIVE="gwan_${TAG}_${OS}_${ARCH}.tar.gz"
URL="https://github.com/${REPO}/releases/download/${TAG}/${ARCHIVE}"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

echo "Downloading ${URL}..."
curl -fsSL "$URL" -o "${TMP_DIR}/${ARCHIVE}"
tar -C "$TMP_DIR" -xzf "${TMP_DIR}/${ARCHIVE}"

mkdir -p "$INSTALL_DIR"
mv "${TMP_DIR}/gwan" "${INSTALL_DIR}/gwan"
mv "${TMP_DIR}/gwan-ls" "${INSTALL_DIR}/gwan-ls"
chmod +x "${INSTALL_DIR}/gwan" "${INSTALL_DIR}/gwan-ls"

echo "Installed gwan and gwan-ls (${TAG}) to ${INSTALL_DIR}"
echo "Make sure ${INSTALL_DIR} is in your PATH."
