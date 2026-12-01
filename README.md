# System L-Updater

[![Release](https://img.shields.io/github/v/release/Legithaff/system-linux-updater?label=release)](https://github.com/Legithaff/system-linux-updater//releases)
[![Platform](https://img.shields.io/badge/platform-linux%20amd64-blue)](https://github.com/Legithaff/system-linux-updater//releases)
[![License](https://img.shields.io/github/license/Legithaff/system-linux-updater)](LICENSE)
[![Arch Linux](https://img.shields.io/badge/Arch%20Linux-rolling%20100%25%20tested-2ea44f)](https://github.com/Legithaff/system-linux-updater/)

[![Debian](https://img.shields.io/badge/Debian-12%20bookworm%20~25%25-lightgrey)](https://github.com/Legithaff/system-linux-updater/)
[![Ubuntu](https://img.shields.io/badge/Ubuntu-24.04.5%20LTS%20Noble%20Numbat%20~40%25-lightgrey)](https://github.com/Legithaff/system-linux-updater/)

[![Fedora](https://img.shields.io/badge/Fedora-45%20Forty%20Five%20container%20~30%25-lightgrey)](https://github.com/Legithaff/system-linux-updater/)
[![openSUSE Tumbleweed](https://img.shields.io/badge/openSUSE%20Tumbleweed-20261126%20~30%25-lightgrey)](https://github.com/Legithaff/system-linux-updater/)



Desktop Linux update helper built with Go and Wails v3.

## Features

- Overview of detected system environment, snapshot status, and update sources (**Official**, **AUR**, **Flatpak**).
- Proposed updates list with package details and links.
- Multi-theme UI (**Dark**, **Dim**, **Light**) and multi-language interface (**PL**, **EN**, **DE**, **ES**, **FR**, **IT**).
- Live execution logs with copy, clear, and GitHub links.
- Debian plugin integration (`plugins/debian/`) — working in practice (GUI starts, GPU and mirrors are detected, search works without plugin port connection errors), though 100% full coverage is not yet confirmed.

## Distribution Support & Testing Status

Full support in the current release (`1.0.0`) is **not guaranteed** across all Linux distributions. Testing is split between the primary environment and partial checks tracked in `bug/` and via `legacy-agent`:

- **Arch Linux** (rolling) — ~100% tested (primary environment: build, runtime, and environment probe).
- **Ubuntu 24.04.5 LTS (Noble Numbat)** — ~40% tested (partial checks / environment probe; requires installing `libwebkitgtk-6.0-4` providing `libwebkitgtk-6.0.so.4`, full runtime/GUI support not guaranteed in current release).
- **Ubuntu 20.04.6 LTS (Focal Fossa)** — unsupported (binary fails to start due to missing `libwebkitgtk-6.0.so.4`, and `libwebkitgtk-6.0-4` is not available in Ubuntu 20.04 repositories).
- **Fedora release 45 (Forty Five, container / latest)** — ~30% tested (partial checks / environment probe; full support not guaranteed in current release).
- **openSUSE Tumbleweed (`20261126`)** — ~30% tested (partial checks / environment probe; full support not guaranteed in current release).
- **Debian 12 (`bookworm`)** — ~25% tested (partial checks / environment probe; older system libraries such as GTK 4.8.3 may block full runtime or build).

> **Note:** Partial testing percentages reflect current verification coverage in this release, not a promise of full compatibility on every distribution.
>
> If you test on another distribution or encounter an issue, run `./system-linux-updater-verify --report-env` (from the unpacked archive directory) to collect environment details and share a GitHub issue report.

## Requirements & Runtime Notes

- Requires **GTK 4.10+** and **WebKitGTK 6.0** runtime libraries on the target Linux system (for example `libwebkitgtk-6.0-4` and `libgtk-4-1` on Ubuntu 24.04; `webkitgtk6.0` and `gtk4` on Fedora).
- **Ubuntu 20.04.6 LTS** will not run the binary because `libwebkitgtk-6.0.so.4` is missing and the `libwebkitgtk-6.0-4` package is not available in Ubuntu 20.04 repositories.
- Older `glibc` versions or older GTK 4 releases (such as GTK 4.8.3 on Debian 12) can block running prebuilt binaries or building from source. Distribution notes are tracked in `bug/`.

## Downloads & Documentation

- Download release archives and binaries from [GitHub Releases](https://github.com/Legithaff/system-linux-updater//releases).
- Developer workflow: [docs/developer_guide.md](docs/developer_guide.md)
- Verification checks: [docs/verification_guide.md](docs/verification_guide.md)

## 🔎 Preview

![System L-Updater preview](docs/system-linux-update-GUI_v100-afterOpen.png)
![System L-Updater preview](docs/system-linux-update-GUI_v100-plugsDebian_afterOpen.png)

## Installation

### 1. Download release archive or build from source

Recommended for most users (no Go compiler required): download `system-linux-updater_1.0.0_linux_amd64.tar.gz` (or the latest `linux_amd64.tar.gz`) and `SHA256SUMS` from [GitHub Releases](https://github.com/Legithaff/system-linux-updater//releases/latest), verify the archive, extract it, and install the binary:

```bash
LATEST_URL=$(curl -s https://api.github.com/repos/Legithaff/system-linux-updater/releases/latest \
  | grep -oE 'https://[^"]+linux_amd64\.tar\.gz' | head -n 1)
curl -fL "$LATEST_URL" -o system-linux-updater_linux_amd64.tar.gz
tar -xzf system-linux-updater_linux_amd64.tar.gz
sudo cp system-linux-updater /usr/local/bin/system-linux-updater
```

If you prefer standalone binaries directly from GitHub Releases instead of the .tar.gz bundle:

```bash
curl -fL https://github.com/Legithaff/system-linux-updater//releases/latest/download/system-linux-updater-linux-amd64 -o system-linux-updater
curl -fL https://github.com/Legithaff/system-linux-updater//releases/latest/download/system-linux-updater-verify-linux-amd64 -o system-linux-updater-verify
chmod +x system-linux-updater system-linux-updater-verify
sudo cp system-linux-updater /usr/local/bin/system-linux-updater
```

If you have Go installed (along with the required GTK 4.10+ and WebKitGTK 6.0 development/runtime packages) and want to build from source:

```bash
git clone https://github.com/Legithaff/system-linux-updater/.git
cd system-linux-updater
go build -o system-linux-updater .
sudo cp system-linux-updater /usr/local/bin/system-linux-updater
```

### 2. Optional systemd service setup

If you want to manage a background helper or scheduled check via systemd, create a unit file (for example /etc/systemd/system/system-linux-updater.service for a system service or ~/.config/systemd/user/system-linux-updater.service for a user service) and reload systemd:

```bash
[Unit]
Description=System L-Updater helper
After=network-online.target

[Service]
Type=simple
ExecStart=/usr/local/bin/system-linux-updater
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

Enable and check the unit:

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now system-linux-updater.service
systemctl status system-linux-updater.service
```


### 3. Verification and updates

From the unpacked release archive directory (where system-linux-updater-verify), you can report your environment or check for newer GitHub releases:

```bash
./system-linux-updater-verify --report-env
./system-linux-updater-verify --update
```

If you downloaded files into the same directory as SHA256SUMS, verify their checksums with:

```bash
sha256sum -c SHA256SUMS --ignore-missing
```
