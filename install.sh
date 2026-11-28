#!/usr/bin/env bash
set -euo pipefail

REPO_URL="https://github.com/eThaffu/system-linux-updater.git"
API_LATEST_URL="https://api.github.com/repos/eThaffu/system-linux-updater/releases/latest"
APP_BIN_NAME="system-linux-updater"
VERIFY_BIN_NAME="verify"
INSTALL_DIR="/usr/local/bin"

MODE="auto" # auto | full | quick
TMP_DIR="$(mktemp -d /tmp/slu-install-XXXXXX)"

cleanup() {
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

log()  { printf "\033[1;32m[INSTALL]\033[0m %s\n" "$*"; }
warn() { printf "\033[1;33m[WARN]\033[0m %s\n" "$*"; }
err()  { printf "\033[1;31m[ERROR]\033[0m %s\n" "$*" >&2; }

ask_yn() {
  local prompt="$1"
  local default="${2:-n}"
  local reply=""
  local suffix="[y/N]"
  [[ "$default" == "y" ]] && suffix="[Y/n]"

  while true; do
    read -r -p "$prompt $suffix: " reply || reply=""
    reply="${reply,,}"
    if [[ -z "$reply" ]]; then
      reply="$default"
    fi
    case "$reply" in
      y|yes|t|tak) return 0 ;;
      n|no|nie)    return 1 ;;
      *) echo "Wpisz 'y' (tak) lub 'n' (nie)." ;;
    esac
  done
}

run_root() {
  if [[ "${EUID:-$(id -u)}" -eq 0 ]]; then
    "$@"
  else
    sudo "$@"
  fi
}

usage() {
  cat <<'EOF'
Instalator System L-Updater + verify

Użycie:
  ./install.sh [--full | --quick]

Tryby:
  --full     Pełna instalacja: pobiera repozytorium z Git i buduje binarki
  --quick    Szybka instalacja: pobiera gotową paczkę/binarkę z wydania online
  --help     Wyświetla tę pomoc
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --full)  MODE="full"; shift ;;
    --quick) MODE="quick"; shift ;;
    --help|-h) usage; exit 0 ;;
    *) err "Nieznana flaga: $1"; usage; exit 1 ;;
  esac
done

detect_root_fs() {
  findmnt -n -o FSTYPE / 2>/dev/null || echo "unknown"
}

detect_largest_disk() {
  lsblk -dn -o NAME,SIZE,TYPE -b 2>/dev/null \
    | awk '$3=="disk" {print $2, "/dev/"$1}' \
    | sort -nr \
    | head -n1 \
    | awk '{print $2}'
}

install_arch_extras() {
  if [[ ! -f /etc/arch-release ]] && ! command -v pacman >/dev/null 2>&1; then
    return 0
  fi

  log "Wykryto środowisko Arch Linux."

  if ask_yn "Czy zainstalować pomocnika AUR (yay)?" "y"; then
    if command -v yay >/dev/null 2>&1; then
      log "yay jest już zainstalowany."
    else
      log "Instalowanie base-devel i git oraz budowanie yay..."
      run_root pacman -S --needed --noconfirm base-devel git
      git clone https://aur.archlinux.org/yay.git "$TMP_DIR/yay"
      (cd "$TMP_DIR/yay" && makepkg -si --noconfirm)
    fi
  fi

  if ask_yn "Czy zainstalować obsługę Flatpak?" "y"; then
    run_root pacman -S --needed --noconfirm flatpak
    log "Zainstalowano pakiet flatpak."
  fi
}

configure_timeshift_interactive() {
  if ! ask_yn "Czy zainstalować narzędzie Timeshift do migawek systemu?" "y"; then
    warn "Pominięto instalację Timeshift."
    if ask_yn "Czy chcesz zainstalować alternatywne narzędzie do migawek (np. snapper)?" "n"; then
      if command -v pacman >/dev/null 2>&1; then
        run_root pacman -S --needed --noconfirm snapper
      elif command -v apt-get >/dev/null 2>&1; then
        run_root apt-get update && run_root apt-get install -y snapper
      fi
      log "Zainstalowano alternatywne narzędzie. Jego własną konfigurację zostawiam do ustawienia według potrzeb."
    fi
    return 0
  fi

  if command -v pacman >/dev/null 2>&1; then
    run_root pacman -S --needed --noconfirm timeshift
  elif command -v apt-get >/dev/null 2>&1; then
    run_root apt-get update && run_root apt-get install -y timeshift
  else
    warn "Nie wykryto znanego menedżera pakietów — zainstaluj timeshift ręcznie."
    return 0
  fi

  local fs_type
  fs_type="$(detect_root_fs)"
  local ts_type="RSYNC"
  local backup_device=""

  log "Wykryto system plików katalogu głównego (/): ${fs_type}"

  if [[ "$fs_type" == "btrfs" ]]; then
    local suggested_disk
    suggested_disk="$(detect_largest_disk)"
    echo "Wykryto BTRFS. Dostępne dyski:"
    lsblk -d -o NAME,SIZE,MODEL,MOUNTPOINT 2>/dev/null || true

    if [[ -n "$suggested_disk" ]]; then
      if ask_yn "Użyć największego wykrytego dysku (${suggested_disk}) dla Timeshift?" "y"; then
        backup_device="$suggested_disk"
      fi
    fi

    if [[ -z "$backup_device" ]]; then
      read -r -p "Podaj ścieżkę dysku/partycji dla Timeshift (np. /dev/nvme0n1p2): " backup_device
    fi
    ts_type="BTRFS"
  else
    echo "Dla systemu plików ${fs_type} rekomendowany jest tryb RSYNC w Timeshift."
    if ! ask_yn "Użyć Timeshift (RSYNC)?" "y"; then
      warn "Rezygnacja z konfiguracji Timeshift."
      return 0
    fi
    local suggested_disk
    suggested_disk="$(detect_largest_disk)"
    if [[ -n "$suggested_disk" ]] && ask_yn "Użyć największego wykrytego dysku (${suggested_disk})?" "y"; then
      backup_device="$suggested_disk"
    else
      read -r -p "Podaj ścieżkę dysku docelowego dla Timeshift (lub zostaw puste): " backup_device
    fi
  fi

  local include_home="false"
  if ask_yn "Czy dołączyć katalog /home do migawek? (domyślnie tylko /)" "n"; then
    include_home="true"
  fi

  local date_format="%Y-%m-%d %H:%M:%S"
  read -r -p "Format daty w Timeshift [domyślnie: ${date_format}]: " custom_df
  if [[ -n "${custom_df:-}" ]]; then
    date_format="$custom_df"
  fi

  local filter_json='["+ /"]'
  if [[ "$include_home" == "true" ]]; then
    filter_json='["+ /", "+ /home"]'
  else
    filter_json='["+ /", "- /home/**"]'
  fi

  run_root mkdir -p /etc/timeshift
  cat <<EOF | run_root tee /etc/timeshift/timeshift.json >/dev/null
{
  "backup_device_uuid": "",
  "parent_device_uuid": "",
  "do_first_run": "false",
  "btrfs_mode": "$( [[ "$ts_type" == "BTRFS" ]] && echo "true" || echo "false" )",
  "include_btrfs_home": "${include_home}",
  "stop_cron_emails": "true",
  "enable_cron_emails": "false",
  "schedule_monthly": "true",
  "schedule_weekly": "false",
  "schedule_daily": "true",
  "schedule_hourly": "false",
  "schedule_boot": "false",
  "count_monthly": "3",
  "count_weekly": "0",
  "count_daily": "5",
  "count_hourly": "0",
  "count_boot": "0",
  "snapshot_size": "0",
  "snapshot_count": "0",
  "date_format": "${date_format}",
  "exclude": [],
  "exclude_apps": [],
  "filter": ${filter_json},
  "backup_device_hint": "${backup_device}"
}
EOF

  log "Zapisano konfigurację Timeshift w /etc/timeshift/timeshift.json (3 miesięczne, 5 dziennych, bez e-mail, format daty: ${date_format})."
}

install_binaries_from_git() {
  log "Tryb pełny: pobieranie repozytorium z ${REPO_URL}..."
  if ! command -v git >/dev/null 2>&1 || ! command -v go >/dev/null 2>&1; then
    err "Wymagane są narzędzia 'git' oraz 'go' do pełnej instalacji ze źródeł."
    exit 1
  fi

  git clone --depth 1 "$REPO_URL" "$TMP_DIR/repo"
  (
    cd "$TMP_DIR/repo"
    go build -o "$TMP_DIR/$APP_BIN_NAME" .
    go build -o "$TMP_DIR/$VERIFY_BIN_NAME" ./cmd/verify
  )
}

install_binaries_from_online() {
  log "Tryb szybki: sprawdzanie najnowszego wydania online..."
  if ! command -v curl >/dev/null 2>&1 || ! command -v jq >/dev/null 2>&1 && ! command -v python3 >/dev/null 2>&1; then
    err "Wymagane jest 'curl' oraz 'python3' (lub 'jq') do pobrania wydania online."
    exit 1
  fi

  local arch
  arch="$(uname -m)"
  case "$arch" in
    x86_64)  arch="amd64" ;;
    aarch64) arch="arm64" ;;
  esac

  local json_file="$TMP_DIR/release.json"
  curl -fsSL "$API_LATEST_URL" -o "$json_file"

  local asset_info
  asset_info="$(python3 - "$json_file" "$APP_BIN_NAME" "$arch" <<'PY'
import json, sys
data = json.load(open(sys.argv[1], encoding="utf-8"))
app = sys.argv[2]
arch = sys.argv[3]
assets = {a.get("name"): a.get("browser_download_url") for a in data.get("assets", [])}
tar_name = f"{app}_{data.get('tag_name','').lstrip('v')}_linux_{arch}.tar.gz"
bin_name = f"{app}-linux-{arch}"
if tar_name in assets:
    print("TAR", tar_name, assets[tar_name])
elif bin_name in assets:
    print("BIN", bin_name, assets[bin_name])
elif app in assets:
    print("BIN", app, assets[app])
else:
    sys.exit(1)
PY
)" || {
    err "Nie znaleziono pasującej paczki/binarki w najnowszym wydaniu GitHub."
    exit 1
  }

  local kind name url
  read -r kind name url <<< "$asset_info"
  curl -fsSL "$url" -o "$TMP_DIR/$name"

  if [[ "$kind" == "TAR" ]]; then
    mkdir -p "$TMP_DIR/unpacked"
    tar -xzf "$TMP_DIR/$name" -C "$TMP_DIR/unpacked"
    cp "$TMP_DIR/unpacked/$APP_BIN_NAME" "$TMP_DIR/$APP_BIN_NAME"
    if [[ -f "$TMP_DIR/unpacked/$VERIFY_BIN_NAME" ]]; then
      cp "$TMP_DIR/unpacked/$VERIFY_BIN_NAME" "$TMP_DIR/$VERIFY_BIN_NAME"
    fi
  else
    cp "$TMP_DIR/$name" "$TMP_DIR/$APP_BIN_NAME"
  fi

  # Jeśli verify nie było w paczce, dociągamy źródło verify z repo i budujemy lekkie narzędzie użytkownika
  if [[ ! -f "$TMP_DIR/$VERIFY_BIN_NAME" ]] && command -v git >/dev/null 2>&1 && command -v go >/dev/null 2>&1; then
    git clone --depth 1 --filter=blob:none --sparse "$REPO_URL" "$TMP_DIR/verify-src" >/dev/null 2>&1 || true
    if [[ -f "$TMP_DIR/verify-src/cmd/verify/main.go" ]]; then
      (cd "$TMP_DIR/verify-src" && go build -o "$TMP_DIR/$VERIFY_BIN_NAME" ./cmd/verify)
    fi
  fi
}

main() {
  if [[ "$MODE" == "auto" ]]; then
    echo "Wybierz tryb instalacji:"
    echo "  1) Pełna instalacja (pobiera z Git i buduje lokalnie)"
    echo "  2) Szybka instalacja (pobiera gotowe wydanie online)"
    read -r -p "Wybór [1/2, domyślnie 2]: " choice
    case "${choice:-2}" in
      1) MODE="full" ;;
      *) MODE="quick" ;;
    esac
  fi

  if [[ "$MODE" == "full" ]]; then
    install_binaries_from_git
  else
    install_binaries_from_online
  fi

  chmod +x "$TMP_DIR/$APP_BIN_NAME"
  run_root cp "$TMP_DIR/$APP_BIN_NAME" "$INSTALL_DIR/$APP_BIN_NAME"
  run_root chmod 0755 "$INSTALL_DIR/$APP_BIN_NAME"
  log "Zainstalowano ${APP_BIN_NAME} -> ${INSTALL_DIR}/${APP_BIN_NAME}"

  if [[ -f "$TMP_DIR/$VERIFY_BIN_NAME" ]]; then
    chmod +x "$TMP_DIR/$VERIFY_BIN_NAME"
    run_root cp "$TMP_DIR/$VERIFY_BIN_NAME" "$INSTALL_DIR/$VERIFY_BIN_NAME"
    run_root chmod 0755 "$INSTALL_DIR/$VERIFY_BIN_NAME"
    log "Zainstalowano ${VERIFY_BIN_NAME} -> ${INSTALL_DIR}/${VERIFY_BIN_NAME} (obsługuje też: verify --update)"
  else
    warn "Nie udało się przygotować osobnego pliku verify — sprawdź dostępność go/git lub paczki w wydaniu."
  fi

  install_arch_extras
  configure_timeshift_interactive

  log "Instalacja zakończona! Możesz uruchomić '${APP_BIN_NAME}' lub 'verify --help' / 'verify --update'."
}

main
