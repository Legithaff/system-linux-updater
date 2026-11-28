package config

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type DistroProfile struct {
	DistroID       string `json:"distroId"`
	Family         string `json:"family"`         // "arch", "debian", "fedora", "suse", "unknown"
	PrettyName     string `json:"prettyName"`     // np. "Arch Linux", "Debian GNU/Linux", "Fedora Linux"
	PkgManager     string `json:"pkgManager"`     // "pacman", "apt", "dnf", "zypper", ""
	AURHelper      string `json:"aurHelper"`      // np. "yay", "paru", ""
	HasFlatpak     bool   `json:"hasFlatpak"`
	PackageWebBase string `json:"packageWebBase"` // np. "https://archlinux.org/packages"
	SupportsMultib bool   `json:"supportsMultilib"`
	SupportsMirror bool   `json:"supportsMirrors"`
}

func DistroPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "system-linux-updater", "distro.json"), nil
}

func parseOSRelease() map[string]string {
	res := make(map[string]string)
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return res
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.Index(line, "=")
		if idx == -1 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		val = strings.Trim(val, `"'`)
		res[key] = val
	}
	return res
}

func detectAURHelper() string {
	for _, helper := range []string{"yay", "paru"} {
		if _, err := exec.LookPath(helper); err == nil {
			return helper
		}
	}
	return ""
}

func detectPkgManager(family string) string {
	switch family {
		case "arch":
			if _, err := exec.LookPath("pacman"); err == nil {
				return "pacman"
			}
		case "debian":
			if _, err := exec.LookPath("apt"); err == nil {
				return "apt"
			}
			if _, err := exec.LookPath("apt-get"); err == nil {
				return "apt-get"
			}
		case "fedora":
			if _, err := exec.LookPath("dnf"); err == nil {
				return "dnf"
			}
		case "suse":
			if _, err := exec.LookPath("zypper"); err == nil {
				return "zypper"
			}
	}

	for _, mgr := range []string{"pacman", "apt", "apt-get", "dnf", "zypper"} {
		if _, err := exec.LookPath(mgr); err == nil {
			return mgr
		}
	}
	return ""
}

func DetectDistroProfile() DistroProfile {
	osRel := parseOSRelease()
	id := strings.ToLower(strings.TrimSpace(osRel["ID"]))
	idLike := strings.ToLower(strings.TrimSpace(osRel["ID_LIKE"]))
	pretty := strings.TrimSpace(osRel["PRETTY_NAME"])
	if pretty == "" {
		pretty = detectOSName()
	}

	tokens := append([]string{id}, strings.Fields(idLike)...)
	family := "unknown"
	for _, tok := range tokens {
		switch tok {
			case "arch", "endeavouros", "manjaro", "garuda", "artix":
				family = "arch"
			case "debian", "ubuntu", "linuxmint", "pop", "kali":
				if family == "unknown" {
					family = "debian"
				}
			case "fedora", "rhel", "centos", "rocky", "almalinux":
				if family == "unknown" {
					family = "fedora"
				}
			case "opensuse", "opensuse-tumbleweed", "opensuse-leap", "sles":
				if family == "unknown" {
					family = "suse"
				}
		}
		if family != "unknown" {
			break
		}
	}

	pkgMgr := detectPkgManager(family)
	if family == "unknown" {
		switch pkgMgr {
			case "pacman":
				family = "arch"
			case "apt", "apt-get":
				family = "debian"
			case "dnf":
				family = "fedora"
			case "zypper":
				family = "suse"
		}
	}

	_, hasFlatpak := exec.LookPath("flatpak")
	aurHelper := ""
	webBase := ""
	supportsMultilib := false
	supportsMirrors := false

	switch family {
		case "arch":
			aurHelper = detectAURHelper()
			webBase = "https://archlinux.org/packages"
			supportsMultilib = true
			supportsMirrors = true
		case "debian":
			webBase = "https://packages.debian.org/search"
			supportsMirrors = true
		case "fedora":
			webBase = "https://packages.fedoraproject.org/search"
			supportsMirrors = true
		case "suse":
			webBase = "https://software.opensuse.org/package"
			supportsMirrors = true
	}

	if id == "" {
		id = family
	}

	return DistroProfile{
		DistroID:       id,
		Family:         family,
		PrettyName:     pretty,
		PkgManager:     pkgMgr,
		AURHelper:      aurHelper,
		HasFlatpak:     hasFlatpak == nil,
		PackageWebBase: webBase,
		SupportsMultib: supportsMultilib,
		SupportsMirror: supportsMirrors,
	}
}

func SaveDistroProfile(p DistroProfile) error {
	path, err := DistroPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return os.WriteFile(path, raw, 0o644)
}

func LoadOrCreateDistroProfile() (DistroProfile, error) {
	path, err := DistroPath()
	if err != nil {
		return DetectDistroProfile(), err
	}

	data, err := os.ReadFile(path)
	if err != nil {
		detected := DetectDistroProfile()
		if os.IsNotExist(err) {
			_ = SaveDistroProfile(detected)
			return detected, nil
		}
		return detected, err
	}

	var p DistroProfile
	if err := json.Unmarshal(data, &p); err != nil {
		return DetectDistroProfile(), err
	}

	if strings.TrimSpace(p.PkgManager) == "" {
		p.PkgManager = detectPkgManager(p.Family)
	}
	if p.Family == "arch" && strings.TrimSpace(p.AURHelper) == "" {
		p.AURHelper = detectAURHelper()
	}
	if _, fpErr := exec.LookPath("flatpak"); fpErr == nil {
		p.HasFlatpak = true
	}
	return p, nil
}
