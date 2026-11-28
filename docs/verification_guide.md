# Verification Guide (`--verify`)

`./devbug --verify` performs three checks before allowing a clean release or push:

1. **Syntax Check (`checkSyntax`)**
   - Parses all `.go` files with `go/parser`.
   - Validates `.json` files (including example configs such as `examples/distro.example.json`) using `encoding/json`.
   - Checks `.html` files for opening and closing `<html>` tags.

2. **Checksum Verification (`verifyChecksums`)**
   - Compares SHA-256 hashes in `SHA256SUMS` against the actual files on disk.
   - If you edit source files (such as `cmd/devctl/main.go` or `main.go`), run `./devbug --upgrade` (or regenerate `SHA256SUMS`) so checksums match your latest changes.

3. **Security Scan (`scanProject`)**
   - Scans project files for risky patterns such as piping remote scripts (`curl ... | sh`), dynamic shell execution (`eval` / `sh -c`), hardcoded tokens, and `chmod 0777`.
   - Skips helper/scanner source files (`cmd/devctl/main.go`, `cmd/verify/main.go`) and ignored directories (`.git`, `dist`, `build`, `bin`, etc.).

## Common Commands

```bash
# Run verification standalone
./devbug --verify

# Rebuild binary, refresh SHA256SUMS, package dist/, and verify in one flow
./devbug --upgrade --package --verify --confirmed
```