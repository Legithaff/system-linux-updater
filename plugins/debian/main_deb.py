#!/usr/bin/env python3
import argparse
import json
import os
import platform
import re
import shutil
import subprocess
import threading
import time
import urllib.request
import webbrowser
from datetime import datetime, timezone
from functools import partial
from http.server import SimpleHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlparse

from apt_reader import get_upgradable_packages

BASE_DIR = Path(__file__).resolve().parent
REPO_ROOT = BASE_DIR.parent.parent
OUTPUT_JSON = BASE_DIR / "updates.json"
PLUGIN_STATE_FILE = BASE_DIR / "debian_plugin_state.json"

DEFAULT_MIRRORS = [
    "https://deb.debian.org/debian",
    "https://security.debian.org/debian-security",
]

_STATE_LOCK = threading.Lock()
_LAST_PAYLOAD: dict = {
    "profile": "debian",
    "osName": "Debian GNU/Linux",
    "desktopEnv": os.environ.get("XDG_CURRENT_DESKTOP") or "Desktop",
    "generated_at": "",
    "count": 0,
    "error": None,
    "packages": [],
    "flatpakPackages": [],
    "logs": [],
    "capabilities": {"hasFlatpak": shutil.which("flatpak") is not None},
    "snapshots": {"tool": "", "installed": False, "configured": False, "device": "", "count": 0},
    "keepSnapshots": 3,
    "sources": {
        "main": True,
        "contrib": False,
        "nonFree": False,
        "nonFreeFirmware": False,
    },
    "distro": {
        "distroId": "debian",
        "family": "debian",
        "prettyName": "Debian GNU/Linux",
        "pkgManager": "apt",
        "packageWebBase": "https://packages.debian.org",
    },
}


def _detect_os_name() -> str:
    os_release = Path("/etc/os-release")
    if os_release.is_file():
        for line in os_release.read_text(encoding="utf-8", errors="ignore").splitlines():
            if line.startswith("PRETTY_NAME="):
                val = line.split("=", 1)[1].strip().strip('"').strip("'")
                if val:
                    return val
    return f"Debian GNU/Linux ({platform.release()})"


def _detect_snapshots() -> tuple[dict, int]:

    keep_snapshots = 3
    has_timeshift = shutil.which("timeshift") is not None
    ts_cfg_candidates = [Path("/etc/timeshift/timeshift.json"), Path("/etc/timeshift.json")]
    ts_cfg = next((p for p in ts_cfg_candidates if p.is_file()), None)

    has_snapper = shutil.which("snapper") is not None
    snapper_configs_dir = Path("/etc/snapper/configs")
    has_snapper_cfg = snapper_configs_dir.is_dir() and any(snapper_configs_dir.iterdir())

    if has_timeshift or (ts_cfg is not None and not has_snapper_cfg):
        snap_count = 0
        device = str(ts_cfg) if ts_cfg else ""
        if ts_cfg:
            try:
                cfg_data = json.loads(ts_cfg.read_text(encoding="utf-8", errors="ignore"))
                if isinstance(cfg_data, dict):
                    device = str(cfg_data.get("backup_device_uuid") or cfg_data.get("backup_device") or ts_cfg)
                    for k in ("count_weekly", "count_daily", "count_monthly", "count_boot"):
                        v = cfg_data.get(k)
                        if isinstance(v, int) and v > 0:
                            keep_snapshots = max(keep_snapshots, v)
            except Exception:
                pass

        ts_dirs = [
            Path("/run/timeshift/backup/timeshift/snapshots"),
            Path("/run/timeshift/backup/timeshift-btrfs/snapshots"),
            Path("/timeshift/snapshots"),
        ]
        for d in ts_dirs:
            if d.is_dir():
                snap_count = sum(1 for entry in d.iterdir() if entry.is_dir())
                if snap_count > 0:
                    break

        return (
            {
                "tool": "timeshift",
                "installed": True,
                "configured": bool(ts_cfg is not None),
                "device": device,
                "count": snap_count,
            },
            keep_snapshots,
        )

    if has_snapper or has_snapper_cfg:
        snap_count = 0
        root_snaps = Path("/.snapshots")
        if root_snaps.is_dir():
            snap_count = sum(1 for entry in root_snaps.iterdir() if entry.is_dir() and entry.name.isdigit())

        return (
            {
                "tool": "snapper",
                "installed": True,
                "configured": bool(has_snapper_cfg),
                "device": str(snapper_configs_dir) if has_snapper_cfg else "/.snapshots",
                "count": snap_count,
            },
            keep_snapshots,
        )

    return (
        {
            "tool": "",
            "installed": False,
            "configured": False,
            "device": "",
            "count": 0,
        },
        keep_snapshots,
    )


def get_flatpak_updates() -> tuple[list[str], list[str]]:

    if shutil.which("flatpak") is None:
        return [], []

    logs: list[str] = ["[STEP:CHECK_UPDATES:flatpak]"]
    proc = subprocess.run(
        ["flatpak", "remote-ls", "--updates", "--columns=application,version,branch"],
        capture_output=True,
        text=True,
        check=False,
    )
    if proc.returncode != 0:
        err_msg = (proc.stderr or "").strip()
        if err_msg:
            logs.append(f":: flatpak remote-ls: {err_msg}")
        else:
            logs.append("✓ Flatpak updates available: 0")
        return [], logs

    pkgs: list[str] = []
    for raw in (proc.stdout or "").splitlines():
        line = raw.strip()
        if not line:
            continue
        cols = [c.strip() for c in re.split(r"\t+|\s{2,}", line) if c.strip()]
        if not cols:
            continue
        app_id = cols[0]
        ver = cols[1] if len(cols) > 1 else ""
        branch = cols[2] if len(cols) > 2 else ""
        label = app_id
        if ver:
            label += f"  ({ver})"
        if branch and branch != "stable":
            label += f" [{branch}]"
        pkgs.append(label)

    logs.append(f"✓ Flatpak updates available: {len(pkgs)}")
    return pkgs, logs


def _detect_apt_components() -> dict[str, bool]:
    comps = {
        "main": True,
        "contrib": False,
        "nonFree": False,
        "nonFreeFirmware": False,
    }
    sources_paths: list[Path] = []
    main_list = Path("/etc/apt/sources.list")
    if main_list.is_file():
        sources_paths.append(main_list)
    sources_d = Path("/etc/apt/sources.list.d")
    if sources_d.is_dir():
        sources_paths.extend(sorted(sources_d.glob("*.list")))
        sources_paths.extend(sorted(sources_d.glob("*.sources")))

    combined_lines: list[str] = []
    for p in sources_paths:
        try:
            combined_lines.extend(p.read_text(encoding="utf-8", errors="ignore").splitlines())
        except Exception:
            pass

    for line in combined_lines:
        stripped = line.strip()
        if not stripped or stripped.startswith("#"):
            continue
        if stripped.startswith(("deb ", "deb-src ")):
            tokens = stripped.split()
            for tok in tokens[1:]:
                if tok.startswith(("http://", "https://", "ftp://", "file:", "[", "deb")):
                    continue
                if tok == "main":
                    comps["main"] = True
                elif tok == "contrib":
                    comps["contrib"] = True
                elif tok == "non-free":
                    comps["nonFree"] = True
                elif tok == "non-free-firmware":
                    comps["nonFreeFirmware"] = True
        elif stripped.lower().startswith("components:"):
            parts = stripped.split(":", 1)[1].split()
            for tok in parts:
                if tok == "main":
                    comps["main"] = True
                elif tok == "contrib":
                    comps["contrib"] = True
                elif tok == "non-free":
                    comps["nonFree"] = True
                elif tok == "non-free-firmware":
                    comps["nonFreeFirmware"] = True

    return comps


def _build_payload(
    packages: list[dict[str, str]],
    error: str | None,
    logs: list[str] | None = None,
    flatpak_packages: list[str] | None = None,
    sources_override: dict[str, bool] | None = None,
) -> dict:
    os_name = _detect_os_name()
    has_flatpak = shutil.which("flatpak") is not None
    snapshots_info, keep_snaps = _detect_snapshots()
    sources_state = sources_override if sources_override is not None else _detect_apt_components()
    fp_list = flatpak_packages if flatpak_packages is not None else []

    return {
        "profile": "debian",
        "osName": os_name,
        "desktopEnv": os.environ.get("XDG_CURRENT_DESKTOP") or "Desktop",
        "generated_at": datetime.now(timezone.utc).isoformat(),
        "count": len(packages),
        "error": error,
        "packages": packages,
        "flatpakPackages": fp_list,
        "logs": logs or [],
        "capabilities": {"hasFlatpak": has_flatpak},
        "snapshots": snapshots_info,
        "keepSnapshots": keep_snaps,
        "sources": sources_state,
        "distro": {
            "distroId": "debian",
            "family": "debian",
            "prettyName": os_name,
            "pkgManager": "apt",
            "packageWebBase": "https://packages.debian.org",
        },
    }


def _save_updates_json(payload: dict) -> None:
    OUTPUT_JSON.write_text(
        json.dumps(payload, indent=2, ensure_ascii=False) + "\n",
        encoding="utf-8",
    )


def _save_plugin_state(data: dict) -> None:
    try:
        current = {}
        if PLUGIN_STATE_FILE.is_file():
            current = json.loads(PLUGIN_STATE_FILE.read_text(encoding="utf-8"))
        current.update(data)
        PLUGIN_STATE_FILE.write_text(
            json.dumps(current, indent=2, ensure_ascii=False) + "\n",
            encoding="utf-8",
        )
    except Exception:
        pass


def _elevated_prefix() -> list[str]:
    if os.geteuid() == 0:
        return []
    if shutil.which("pkexec"):
        return ["pkexec"]
    if shutil.which("sudo"):
        return ["sudo", "-n"]
    return []


def _run_root_cmd(args: list[str], env: dict[str, str] | None = None) -> tuple[int, str, str]:
    prefix = _elevated_prefix()
    if os.geteuid() != 0 and not prefix:
        return (
            1,
            "",
            "Root privileges required (no 'pkexec' or passwordless 'sudo' available). Run as root or configure sudo.",
        )
    proc = subprocess.run(
        prefix + args,
        capture_output=True,
        text=True,
        env=env,
        check=False,
    )
    return proc.returncode, proc.stdout or "", proc.stderr or ""


def get_gpu_candidates() -> dict:

    candidates = [
        {"id": "auto", "label": "auto (recommended)"},
        {"id": "nvidia-driver", "label": "nvidia-driver (stable)"},
        {"id": "nvidia-open-kernel-dkms", "label": "nvidia-open-kernel-dkms"},
        {"id": "mesa-vulkan-drivers", "label": "mesa-vulkan-drivers (AMD/Intel)"},
    ]
    logs: list[str] = []

    lspci = shutil.which("lspci")
    if lspci:
        proc = subprocess.run([lspci], capture_output=True, text=True, check=False)
        vga_lines = [
            ln.strip()
            for ln in (proc.stdout or "").splitlines()
            if any(k in ln.lower() for k in ("vga", "3d", "display"))
        ]
        if vga_lines:
            logs.append(":: Detected GPU hardware:")
            for ln in vga_lines:
                logs.append(f"   {ln}")

    if shutil.which("apt-cache"):
        for pkg_id in ("nvidia-driver", "nvidia-open-kernel-dkms", "mesa-vulkan-drivers"):
            chk = subprocess.run(
                ["apt-cache", "policy", pkg_id],
                capture_output=True,
                text=True,
                check=False,
            )
            cand_ver = ""
            for line in (chk.stdout or "").splitlines():
                line = line.strip()
                if line.startswith("Candidate:"):
                    cand_ver = line.split(":", 1)[1].strip()
                    break
            if cand_ver and cand_ver != "(none)":
                for item in candidates:
                    if item["id"] == pkg_id:
                        item["label"] = f"{pkg_id} ({cand_ver})"

    return {"candidates": candidates, "logs": logs}


def get_package_details(raw_line: str) -> dict:

    pkg_name = str(raw_line or "").strip().split()[0] if str(raw_line or "").strip() else ""
    url = f"https://packages.debian.org/search?keywords={pkg_name}" if pkg_name else ""
    if not pkg_name:
        return {"versionInfo": "", "description": "", "url": ""}

    desc = "Debian APT package"
    version_info = raw_line
    if shutil.which("apt-cache"):
        proc = subprocess.run(
            ["apt-cache", "show", pkg_name],
            capture_output=True,
            text=True,
            check=False,
        )
        if proc.returncode == 0 and proc.stdout:
            ver = ""
            arch = ""
            short_desc = ""
            for line in proc.stdout.splitlines():
                if line.startswith("Version:") and not ver:
                    ver = line.split(":", 1)[1].strip()
                elif line.startswith("Architecture:") and not arch:
                    arch = line.split(":", 1)[1].strip()
                elif line.startswith("Description:") and not short_desc:
                    short_desc = line.split(":", 1)[1].strip()
            if short_desc:
                desc = short_desc
            if ver:
                version_info = f"{pkg_name} ({arch or 'amd64'}): {ver}"

    return {
        "versionInfo": version_info,
        "description": desc,
        "url": url,
    }


def run_mirrors() -> dict:

    logs: list[str] = ["[STEP:REFRESH_REPOS:mirrors]", ":: Testing Debian mirror latency..."]
    results: list[tuple[float, str]] = []

    for mirror in DEFAULT_MIRRORS:
        test_url = f"{mirror}/dists/README"
        t0 = time.monotonic()
        try:
            req = urllib.request.Request(test_url, headers={"User-Agent": "System-L-Updater/debian"})
            with urllib.request.urlopen(req, timeout=4) as resp:
                resp.read(128)
            elapsed_ms = (time.monotonic() - t0) * 1000.0
            results.append((elapsed_ms, mirror))
            logs.append(f"   {mirror} -> {elapsed_ms:.0f} ms")
        except Exception as exc:
            logs.append(f"   {mirror} -> unreachable ({exc})")

    results.sort(key=lambda item: item[0])
    best_mirror = results[0][1] if results else DEFAULT_MIRRORS[0]
    _save_plugin_state({"selectedMirror": best_mirror, "checkedAt": datetime.now(timezone.utc).isoformat()})
    logs.append(f"✓ Fastest mirror selected: {best_mirror}")

    packages, error = get_upgradable_packages()
    fp_pkgs, fp_logs = get_flatpak_updates()
    logs.extend(fp_logs)
    if error:
        logs.append(f"[ERROR] {error}")
    else:
        logs.append(f"✓ Found upgradable packages: {len(packages)}")

    payload = _build_payload(packages, error, logs=logs, flatpak_packages=fp_pkgs)
    with _STATE_LOCK:
        _save_updates_json(payload)
        _LAST_PAYLOAD.clear()
        _LAST_PAYLOAD.update(payload)
    return payload


def _update_component_in_text(text: str, comp_name: str, enabled: bool) -> tuple[str, bool]:
    changed = False
    out_lines: list[str] = []

    for line in text.splitlines():
        stripped = line.strip()
        if stripped.startswith(("deb ", "deb-src ")):
            tokens = line.split()
            has_comp = comp_name in tokens
            if enabled and not has_comp:
                if "#" in line:
                    code_part, comment_part = line.split("#", 1)
                    line = f"{code_part.rstrip()} {comp_name} #{comment_part}"
                else:
                    line = f"{line.rstrip()} {comp_name}"
                changed = True
            elif not enabled and has_comp:
                new_tokens = [t for t in tokens if t != comp_name]
                line = " ".join(new_tokens)
                changed = True
        elif re.match(r"^\s*Components:\s*", line, flags=re.IGNORECASE):
            prefix, rest = re.split(r":\s*", line, maxsplit=1)
            comps = rest.split()
            if enabled and comp_name not in comps:
                comps.append(comp_name)
                line = f"{prefix}: {' '.join(comps)}"
                changed = True
            elif not enabled and comp_name in comps:
                comps = [c for c in comps if c != comp_name]
                if comps:
                    line = f"{prefix}: {' '.join(comps)}"
                    changed = True
        out_lines.append(line)

    trailing = "\n" if text.endswith("\n") else ""
    return "\n".join(out_lines) + trailing, changed


def apply_sources(components: dict) -> dict:

    logs: list[str] = ["[STEP:REFRESH_DB:sources]"]
    desired = {
        "main": True,
        "contrib": bool(components.get("contrib", False)),
        "non-free": bool(components.get("nonFree", False)),
        "non-free-firmware": bool(components.get("nonFreeFirmware", False)),
    }

    target_files: list[Path] = []
    main_list = Path("/etc/apt/sources.list")
    if main_list.is_file():
        target_files.append(main_list)
    sources_d = Path("/etc/apt/sources.list.d")
    if sources_d.is_dir():
        target_files.extend(sorted(sources_d.glob("*.list")))
        target_files.extend(sorted(sources_d.glob("*.sources")))

    any_modified = False
    for path in target_files:
        try:
            original = path.read_text(encoding="utf-8", errors="ignore")
        except Exception:
            continue

        updated = original
        file_changed = False
        for comp_name in ("contrib", "non-free", "non-free-firmware"):
            updated, c = _update_component_in_text(updated, comp_name, desired[comp_name])
            if c:
                file_changed = True

        if file_changed:
            any_modified = True
            backup_path = path.with_suffix(path.suffix + ".slu.bak")
            try:
                backup_path.write_text(original, encoding="utf-8")
            except Exception:
                pass

            if os.access(path, os.W_OK):
                path.write_text(updated, encoding="utf-8")
                logs.append(f"✓ Updated {path}")
            else:
                tmp_file = Path(f"/tmp/slu_source_{path.name}")
                tmp_file.write_text(updated, encoding="utf-8")
                rc, _, err = _run_root_cmd(["cp", str(tmp_file), str(path)])
                try:
                    tmp_file.unlink(missing_ok=True)
                except Exception:
                    pass
                if rc == 0:
                    logs.append(f"✓ Updated {path}")
                else:
                    logs.append(f"[ERROR] Failed updating {path}: {err.strip()}")
                    fp_pkgs, _ = get_flatpak_updates()
                    payload = _build_payload(
                        get_upgradable_packages()[0],
                        err.strip() or f"Failed updating {path}",
                        logs=logs,
                        flatpak_packages=fp_pkgs,
                        sources_override={
                            "main": True,
                            "contrib": desired["contrib"],
                            "nonFree": desired["non-free"],
                            "nonFreeFirmware": desired["non-free-firmware"],
                        },
                    )
                    with _STATE_LOCK:
                        _LAST_PAYLOAD.clear()
                        _LAST_PAYLOAD.update(payload)
                    return payload

    if not any_modified:
        logs.append(":: APT source files already match selected components.")

    env = os.environ.copy()
    env["DEBIAN_FRONTEND"] = "noninteractive"
    rc, out, err = _run_root_cmd(["apt-get", "update"], env=env)
    for line in out.splitlines():
        if line.strip():
            logs.append(line.strip())

    error: str | None = None
    if rc != 0:
        error = err.strip() or f"apt-get update exited with code {rc}"
        logs.append(f"[ERROR] {error}")
    else:
        logs.append("✓ APT package lists refreshed.")

    packages, chk_err = get_upgradable_packages()
    fp_pkgs, fp_logs = get_flatpak_updates()
    logs.extend(fp_logs)
    final_error = error or chk_err
    payload = _build_payload(
        packages,
        final_error,
        logs=logs,
        flatpak_packages=fp_pkgs,
        sources_override={
            "main": True,
            "contrib": desired["contrib"],
            "nonFree": desired["non-free"],
            "nonFreeFirmware": desired["non-free-firmware"],
        },
    )
    with _STATE_LOCK:
        _save_updates_json(payload)
        _LAST_PAYLOAD.clear()
        _LAST_PAYLOAD.update(payload)
    return payload


def run_check() -> dict:
    packages, error = get_upgradable_packages()
    fp_pkgs, fp_logs = get_flatpak_updates()
    logs = ["[STEP:CHECK_UPDATES:apt]"]
    if error:
        logs.append(f"[ERROR] {error}")
    else:
        logs.append(f"✓ Found upgradable packages: {len(packages)}")
    logs.extend(fp_logs)

    payload = _build_payload(packages, error, logs=logs, flatpak_packages=fp_pkgs)
    with _STATE_LOCK:
        _save_updates_json(payload)
        _LAST_PAYLOAD.clear()
        _LAST_PAYLOAD.update(payload)
    return payload


def run_update(gpu_driver_enabled: bool = False, gpu_driver_version: str = "auto") -> dict:

    logs: list[str] = ["[STEP:REFRESH_DB:apt]", "[STEP:UPDATE_OFFICIAL:apt]"]

    if shutil.which("apt-get") is None:
        err = "Missing 'apt-get' command in PATH."
        logs.append(f"[ERROR] {err}")
        payload = _build_payload([], err, logs=logs)
        with _STATE_LOCK:
            _LAST_PAYLOAD.clear()
            _LAST_PAYLOAD.update(payload)
        return payload

    prefix = _elevated_prefix()
    if os.geteuid() != 0 and not prefix:
        err = "Root privileges required (no 'pkexec' or passwordless 'sudo' available). Run the server as root or from a terminal with sudo."
        logs.append(f"[ERROR] {err}")
        payload = _build_payload([], err, logs=logs)
        with _STATE_LOCK:
            _LAST_PAYLOAD.clear()
            _LAST_PAYLOAD.update(payload)
        return payload

    env = os.environ.copy()
    env["DEBIAN_FRONTEND"] = "noninteractive"

    steps_to_run: list[tuple[str | None, list[str]]] = [
        (None, ["apt-get", "update"]),
        (None, ["apt-get", "-y", "dist-upgrade"]),
    ]

    if gpu_driver_enabled and gpu_driver_version and gpu_driver_version != "auto":
        steps_to_run.append((None, ["apt-get", "-y", "install", gpu_driver_version]))

    steps_to_run.append(("[STEP:CLEANUP:apt]", ["apt-get", "-y", "autoremove", "--purge"]))
    steps_to_run.append((None, ["apt-get", "autoclean"]))

    error: str | None = None
    for step_marker, cmd in steps_to_run:
        if step_marker:
            logs.append(step_marker)
        rc, out, err = _run_root_cmd(cmd, env=env)
        for line in out.splitlines():
            if line.strip():
                logs.append(line.strip())
        if rc != 0:
            err_msg = err.strip() or f"Command failed with exit code {rc}: {' '.join(cmd)}"
            logs.append(f"[ERROR] {err_msg}")
            error = err_msg
            break

    if not error and shutil.which("flatpak") is not None:
        logs.append("[STEP:UPDATE_FLATPAK:flatpak]")
        fp_proc = subprocess.run(
            ["flatpak", "update", "-y", "--noninteractive"],
            capture_output=True,
            text=True,
            check=False,
        )
        for line in (fp_proc.stdout or "").splitlines():
            if line.strip():
                logs.append(line.strip())
        if fp_proc.returncode != 0:
            fp_err = (fp_proc.stderr or "").strip() or f"flatpak update exited with code {fp_proc.returncode}"
            logs.append(f"[ERROR] {fp_err}")
            error = error or fp_err
        else:
            logs.append("✓ Flatpak packages updated.")

    if not error:
        logs.append("✓ System update and cleanup completed.")

    remaining_pkgs, check_err = get_upgradable_packages()
    remaining_fp, _ = get_flatpak_updates()
    final_error = error or check_err
    payload = _build_payload(remaining_pkgs, final_error, logs=logs, flatpak_packages=remaining_fp)
    with _STATE_LOCK:
        _save_updates_json(payload)
        _LAST_PAYLOAD.clear()
        _LAST_PAYLOAD.update(payload)
    return payload


class DebianPluginHandler(SimpleHTTPRequestHandler):
    def log_message(self, format: str, *args) -> None:
        return

    def _send_json(self, data: dict, status: int = 200) -> None:
        body = json.dumps(data, ensure_ascii=False).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(body)

    def _read_json_body(self) -> dict:
        try:
            length = int(self.headers.get("Content-Length", "0"))
        except ValueError:
            length = 0
        if length <= 0:
            return {}
        raw = self.rfile.read(length).decode("utf-8", errors="ignore")
        try:
            parsed = json.loads(raw)
            return parsed if isinstance(parsed, dict) else {}
        except Exception:
            return {}

    def do_GET(self) -> None:
        parsed = urlparse(self.path)
        if parsed.path == "/":
            self.send_response(302)
            self.send_header("Location", "/plugins/debian/index.html")
            self.end_headers()
            return

        if parsed.path == "/api/init":
            with _STATE_LOCK:
                current = dict(_LAST_PAYLOAD)
            if not current.get("generated_at") and OUTPUT_JSON.is_file():
                try:
                    loaded = json.loads(OUTPUT_JSON.read_text(encoding="utf-8"))
                    current = _build_payload(
                        loaded.get("packages", []),
                        loaded.get("error"),
                        logs=[],
                        flatpak_packages=loaded.get("flatpakPackages", []),
                    )
                except Exception:
                    pass
            if not current.get("generated_at"):
                current = run_check()
            self._send_json(current)
            return

        if parsed.path == "/api/gpu-candidates":
            self._send_json(get_gpu_candidates())
            return

        if parsed.path == "/api/package":
            qs = parse_qs(parsed.query)
            pkg_raw = (qs.get("name") or [""])[0]
            self._send_json(get_package_details(pkg_raw))
            return

        super().do_GET()

    def do_POST(self) -> None:
        parsed = urlparse(self.path)
        body = self._read_json_body()

        if parsed.path == "/api/check":
            self._send_json(run_check())
            return
        if parsed.path == "/api/update":
            gpu_enabled = bool(body.get("gpuDriverEnabled", False))
            gpu_version = str(body.get("gpuDriverVersion", "auto") or "auto")
            self._send_json(run_update(gpu_driver_enabled=gpu_enabled, gpu_driver_version=gpu_version))
            return
        if parsed.path == "/api/mirrors":
            self._send_json(run_mirrors())
            return
        if parsed.path == "/api/sources":
            comps = body.get("components") if isinstance(body.get("components"), dict) else {}
            self._send_json(apply_sources(comps))
            return

        self._send_json({"error": f"Unknown endpoint: {parsed.path}"}, status=404)


def serve(host: str = "127.0.0.1", port: int = 8765, open_browser: bool = True) -> int:
    run_check()
    handler = partial(DebianPluginHandler, directory=str(REPO_ROOT))
    server = ThreadingHTTPServer((host, port), handler)
    url = f"http://{host}:{port}/plugins/debian/index.html"
    print(f"[debian] Serving at {url}")
    if open_browser:
        threading.Timer(0.4, lambda: webbrowser.open(url)).start()
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        print("\n[debian] Server stopped.")
    finally:
        server.server_close()
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(description="Debian plugin for System L-Updater")
    parser.add_argument("--serve", action="store_true", help="Start local HTTP server and open UI")
    parser.add_argument("--no-browser", action="store_true", help="Do not open browser automatically")
    parser.add_argument("--host", default="127.0.0.1", help="Bind host (default: 127.0.0.1)")
    parser.add_argument("--port", type=int, default=8765, help="Bind port (default: 8765)")
    parser.add_argument("--check", action="store_true", help="Run update check and print JSON payload")
    parser.add_argument("--update", action="store_true", help="Run system update & cleanup and print JSON payload")
    parser.add_argument("--mirrors", action="store_true", help="Test mirrors and print JSON payload")
    args = parser.parse_args()

    if args.serve:
        return serve(host=args.host, port=args.port, open_browser=not args.no_browser)

    if args.mirrors:
        payload = run_mirrors()
        print(json.dumps(payload, ensure_ascii=False))
        return 1 if payload.get("error") else 0

    if args.update:
        payload = run_update()
        print(json.dumps(payload, ensure_ascii=False))
        return 1 if payload.get("error") else 0

    if args.check:
        payload = run_check()
        print(json.dumps(payload, ensure_ascii=False))
        return 1 if payload.get("error") else 0

    payload = run_check()
    print(f"[debian] Upgradable packages found: {payload['count']}")
    if payload["error"]:
        print(f"[debian] Warning: {payload['error']}")
    print(f"[debian] Saved: {OUTPUT_JSON.name}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
