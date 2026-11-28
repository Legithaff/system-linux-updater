# Verification Guide (`system-linux-updater-verify`)

`system-linux-updater-verify` is the helper binary included in the release bundle (alongside `system-linux-updater` and `legacy-connector`) for environment reporting and update checks.

## Common Commands

Run these commands from the unpacked release archive directory:

```bash
# Collect environment details via legacy-connector and print issue report info
./system-linux-updater-verify --report-env

# Check GitHub releases for a newer version
./system-linux-updater-verify --update
