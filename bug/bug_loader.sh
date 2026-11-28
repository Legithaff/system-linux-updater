#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
BUG_DIR="$REPO_ROOT/bug"
VERSION_FILE="$REPO_ROOT/VERSION"

mkdir -p "$BUG_DIR"

app_ver="unknown"
if [[ -r "$VERSION_FILE" ]]; then
  app_ver="$(tr -d '[:space:]' < "$VERSION_FILE")"
fi

echo "=== Bug Loader (version: $app_ver) ==="
echo "Select distribution:"
echo "  1) debian"
echo "  2) fedora"
echo "  3) opensuse"
echo "  4) arch"
echo "  5) custom"
read -r -p "Choice [1-5]: " choice

case "${choice:-1}" in
  1) distro="debian" ;;
  2) distro="fedora" ;;
  3) distro="opensuse" ;;
  4) distro="arch" ;;
  5)
    read -r -p "Enter distro name (lowercase, e.g. ubuntu): " distro
    distro="${distro//[^a-zA-Z0-9_-]/_}"
    ;;
  *)
    echo "Invalid choice." >&2
    exit 1
    ;;
esac

if [[ -z "${distro:-}" ]]; then
  echo "Distribution name cannot be empty." >&2
  exit 1
fi

read -r -p "Package / component (#package): " pkg
if [[ -z "${pkg:-}" ]]; then
  echo "Package name cannot be empty." >&2
  exit 1
fi

echo "Describe the issue in English (single line or multiple lines; finish with an empty line):"
desc=""
while IFS= read -r line; do
  [[ -z "$line" ]] && break
  if [[ -z "$desc" ]]; then
    desc="$line"
  else
    desc="$desc"$'\n'"  $line"
  fi
done

if [[ -z "${desc:-}" ]]; then
  echo "Description cannot be empty." >&2
  exit 1
fi

log_file="$BUG_DIR/${distro}_log"
today="$(date -u +%Y-%m-%d)"

{
  printf "#package: %s\n" "$pkg"
  printf -- "- date: %s | app_version: %s\n" "$today" "$app_ver"
  printf -- "- %s\n" "$desc"
  printf -- "---\n\n"
} >> "$log_file"

echo "Saved entry to: $log_file"
