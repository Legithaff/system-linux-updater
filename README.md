# System L-Updater

[![Release](https://img.shields.io/github/v/release/eThaffu/system-linux-updater?label=release)](https://github.com/eThaffu/system-linux-updater/releases)
[![Platform](https://img.shields.io/badge/platform-linux%20amd64-blue)](https://github.com/eThaffu/system-linux-updater/releases)
[![License](https://img.shields.io/github/license/eThaffu/system-linux-updater)](LICENSE)

Desktop Linux update helper built with Go and Wails v3.

## Features

- Overview of detected system environment, snapshot status, and update sources (**Official**, **AUR**, **Flatpak**).
- Proposed updates list with package details and links.
- Multi-theme UI (**Dark**, **Dim**, **Light**) and multi-language interface (**PL**, **EN**, **DE**, **ES**, **FR**, **IT**).
- Live execution logs with copy, clear, and GitHub links.

## Requirements & Runtime Notes

- Requires **GTK 4.10+** and **WebKitGTK 6.0** runtime libraries on the target Linux system (for example `libwebkitgtk-6.0-4` and `libgtk-4-1` on Ubuntu 24.04; `webkitgtk6.0` and `gtk4` on Fedora).
- Older `glibc` versions or older GTK 4 releases (such as GTK 4.8.3 on Debian 12) can block running prebuilt binaries or building from source. Distribution notes are tracked in `bug/`.

## Downloads & Documentation

- Download release archives and binaries from [GitHub Releases](https://github.com/eThaffu/system-linux-updater/releases).
- Developer workflow: [docs/developer_guide.md](docs/developer_guide.md)
- Verification checks: [docs/verification_guide.md](docs/verification_guide.md)
