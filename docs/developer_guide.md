# Developer Guide (`devbug` / `cmd/devctl`)

This guide covers building, packaging, verifying, and pushing changes for **System L-Updater** using the Go helper tool (`cmd/devctl/main.go`), compiled locally as `./devbug` (or `./devctl`).

## 1. Version Source (`VERSION`)

The project version is read dynamically from the `VERSION` file in the project root (for example `1.0.0`), with `defaultVersion` as a fallback if `VERSION` is missing or empty.

- Update `VERSION` when preparing a new release.
- `--help` prints the active `VERSION` file value when invoked from the project directory.

## 2. Building the Helper Binary

Build the developer helper binary from the project root:

```bash
go build -o devbug ./cmd/devctl
```

*(Note: `devbug` and `devctl` are excluded from checksum generation and target file scans, and should be listed in `.gitignore`.)*

## 3. Core Workflows

### Check Help & Usage
```bash
./devbug --help
```

### Build, Refresh Checksums, and Install (`--upgrade`)
Builds the main `system-linux-updater` binary, updates `SHA256SUMS`, and asks whether to install to `/usr/local/bin/system-linux-updater` (or installs immediately with `--confirmed`):

```bash
./devbug --upgrade --confirmed
```

### Package Release Artifacts (`--package`)
Creates release files inside `dist/`:
- `system-linux-updater-linux-<arch>`
- `system-linux-updater_<version>_linux_<arch>.tar.gz`
- `dist/SHA256SUMS`

```bash
./devbug --package
```

Upload the generated `dist/` files when creating a GitHub Release on `https://github.com/eThaffu/system-linux-updater`, then add your release notes and screenshots there.

### Verify Project Integrity (`--verify`)
Checks syntax (Go, JSON, HTML), validates `SHA256SUMS`, and runs the security scan:

```bash
./devbug --verify
```

### Commit & Push Changes (`--pull`)
Runs verification first, lists changed files from `git status --porcelain`, prompts for a commit summary, creates a commit, and asks whether to push to GitHub (or syncs if there are no local changes):

```bash
./devbug --pull
```

### End-User Update Check (`--update`)
Checks the latest published GitHub Release for `eThaffu/system-linux-updater`, downloads the release asset to a temporary `/tmp` directory, verifies its SHA-256 hash, installs it to `/usr/local/bin/system-linux-updater`, and cleans up `/tmp`:

```bash
./devbug --update
```
