#!/usr/bin/env python3
from html import escape


def render_updates_html(payload: dict) -> str:
    """Generates a standalone index.html report with escaped package data."""
    profile = escape(str(payload.get("profile", "debian")))
    generated_at = escape(str(payload.get("generated_at", "")))
    count = escape(str(payload.get("count", 0)))
    error = payload.get("error")
    packages = payload.get("packages", [])

    snapshots = payload.get("snapshots") if isinstance(payload.get("snapshots"), dict) else {}
    snap_installed = bool(snapshots.get("installed"))
    snap_configured = bool(snapshots.get("configured"))
    snap_tool = escape(str(snapshots.get("tool") or "snapshots"))
    snap_count = escape(str(snapshots.get("count", 0)))

    if not snap_installed:
        snapshot_summary = "No snapshots"
    elif not snap_configured:
        snapshot_summary = f"{snap_tool} (not configured)"
    else:
        snapshot_summary = f"{snap_tool} ({snap_count} snapshots)"

    rows: list[str] = []
    for pkg in packages:
        name = escape(str(pkg.get("name", "?")))
        current_ver = escape(str(pkg.get("current_version", "?")))
        new_ver = escape(str(pkg.get("new_version", "?")))
        arch = escape(str(pkg.get("arch", "?")))
        rows.append(
            f"      <tr>"
            f"<td>{name}</td>"
            f"<td>{current_ver}</td>"
            f"<td>{new_ver}</td>"
            f"<td>{arch}</td>"
            f"</tr>"
        )

    if rows:
        tbody = "\n".join(rows)
    elif error:
        tbody = f'      <tr><td colspan="4">Error: {escape(str(error))}</td></tr>'
    else:
        tbody = '      <tr><td colspan="4">No upgradable packages available.</td></tr>'

    return f"""<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>Debian — Updates</title>
  <style>
    body {{ font-family: system-ui, sans-serif; margin: 2rem; background: #14161a; color: #eef1f4; }}
    h1 {{ margin-bottom: 0.25rem; }}
    .meta {{ color: #9aa4b2; margin-bottom: 1.5rem; font-size: 0.9rem; }}
    table {{ width: 100%; border-collapse: collapse; background: #1c2026; }}
    th, td {{ padding: 0.65rem 0.8rem; border-bottom: 1px solid #2b313b; text-align: left; }}
    th {{ background: #232830; }}
  </style>
</head>
<body>
  <h1>Available Updates</h1>
  <div class="meta">
    Profile: {profile} | Generated: {generated_at} | Count: {count} | Snapshots: {snapshot_summary}
  </div>
  <table>
    <thead>
      <tr>
        <th>Package</th>
        <th>Current version</th>
        <th>New version</th>
        <th>Architecture</th>
      </tr>
    </thead>
    <tbody>
{tbody}
    </tbody>
  </table>
</body>
</html>
"""
