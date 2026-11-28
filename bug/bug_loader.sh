#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
BUG_DIR="$REPO_ROOT/bug"
VERSION_FILE="$REPO_ROOT/VERSION"
CONNECTOR_BIN="$REPO_ROOT/legacy-connector"

mkdir -p "$BUG_DIR"

app_ver="unknown"
if [[ -r "$VERSION_FILE" ]]; then
  app_ver="$(tr -d '[:space:]' < "$VERSION_FILE")"
fi

probe_json=""
if [[ -x "$CONNECTOR_BIN" ]]; then
  probe_json="$("$CONNECTOR_BIN" --json 2>/dev/null || true)"
elif command -v go >/dev/null 2>&1 && [[ -d "$REPO_ROOT/legacy-agent" ]]; then
  probe_json="$(cd "$REPO_ROOT" && go run ./legacy-agent --json 2>/dev/null || true)"
fi

detected_id=""
detected_container=""
detected_pkexec=""
if [[ -n "$probe_json" ]]; then
  detected_id="$(printf '%s\n' "$probe_json" | sed -n 's/.*"os_id"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n1)"
  detected_container="$(printf '%s\n' "$probe_json" | sed -n 's/.*"in_container"[[:space:]]*:[[:space:]]*\(true\|false\).*/\1/p' | head -n1)"
  detected_pkexec="$(printf '%s\n' "$probe_json" | sed -n 's/.*"pkexec"[[:space:]]*:[[:space:]]*\(true\|false\).*/\1/p' | head -n1)"
fi

if [[ "${1:-}" == "--auto" ]]; then
  distro="${detected_id:-unknown}"
  [[ "$distro" == "opensuse-tumbleweed" ]] && distro="opensuse"
  distro="${distro//[^a-zA-Z0-9_-]/_}"
  pkg="legacy-agent"
  desc="Auto-recorded environment probe after clean distro test."
  log_file="$BUG_DIR/${distro}_log"
  today="$(date -u +%Y-%m-%d)"

  {
    printf "#package: %s\n" "$pkg"
    printf -- "- date: %s | app_version: %s\n" "$today" "$app_ver"
    printf -- "- probe: os_id=%s | in_container=%s | pkexec=%s\n" \
      "${detected_id:-unknown}" "${detected_container:-unknown}" "${detected_pkexec:-unknown}"
    printf -- "- %s\n" "$desc"
    printf -- "---\n\n"
  } >> "$log_file"

  echo "Auto-saved entry to: $log_file"
  exit 0
fi

echo "=== Bug Loader (version: $app_ver) ==="
if [[ -n "$detected_id" ]]; then
  echo "Detected from legacy-agent: os_id=$detected_id | in_container=${detected_container:-unknown} | pkexec=${detected_pkexec:-unknown}"
fi
echo "Select distribution:"
echo "  1) debian"
echo "  2) fedora"
echo "  3) opensuse"
echo "  4) arch"
echo "  5) custom"
echo "  6) auto-detected (${detected_id:-unavailable})"
read -r -p "Choice [1-6]: " choice

case "${choice:-1}" in
  1) distro="debian" ;;
  2) distro="fedora" ;;
  3) distro="opensuse" ;;
  4) distro="arch" ;;
  5)
    read -r -p "Enter distro name (lowercase, e.g. ubuntu): " distro
    distro="${distro//[^a-zA-Z0-9_-]/_}"
    ;;
  6)
    distro="${detected_id//[^a-zA-Z0-9_-]/_}"
    [[ "$distro" == "opensuse-tumbleweed" ]] && distro="opensuse"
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
  if [[ -n "$detected_id" ]]; then
    printf -- "- probe: os_id=%s | in_container=%s | pkexec=%s\n" \
      "$detected_id" "${detected_container:-unknown}" "${detected_pkexec:-unknown}"
  fi
  printf -- "- %s\n" "$desc"
  printf -- "---\n\n"
} >> "$log_file"

echo "Saved entry to: $log_file"
