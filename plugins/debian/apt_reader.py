#!/usr/bin/env python3
import shutil
import subprocess


def is_apt_available() -> bool:
    """Check if the 'apt' command is available in PATH."""
    return shutil.which("apt") is not None


def parse_upgradable_line(raw_line: str) -> dict[str, str] | None:
    """Parse a single line from 'apt list --upgradable'."""
    line = raw_line.strip()
    if not line or line.startswith("Listing...") or "/" not in line:
        return None

    name_part, rest = line.split("/", 1)
    parts = rest.split()
    new_version = parts[1] if len(parts) > 1 else "?"
    arch = parts[2] if len(parts) > 2 else "?"

    old_version = "?"
    if "upgradable from:" in line:
        old_version = line.split("upgradable from:", 1)[1].rstrip("]").strip()

    return {
        "name": name_part.strip(),
        "current_version": old_version,
        "new_version": new_version,
        "arch": arch,
    }


def get_upgradable_packages() -> tuple[list[dict[str, str]], str | None]:
    """Return (packages_list, error_or_none)."""
    if not is_apt_available():
        return [], "Missing 'apt' command in PATH."

    proc = subprocess.run(
        ["apt", "list", "--upgradable"],
        capture_output=True,
        text=True,
        check=False,
    )
    if proc.returncode != 0:
        err = proc.stderr.strip() or f"'apt' command exited with code {proc.returncode}."
        return [], err

    packages: list[dict[str, str]] = []
    for raw_line in proc.stdout.splitlines():
        parsed = parse_upgradable_line(raw_line)
        if parsed is not None:
            packages.append(parsed)

    return packages, None
