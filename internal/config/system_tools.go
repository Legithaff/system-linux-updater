package config

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

func IsMultilibEnabled() bool {
	distro, _ := LoadOrCreateDistroProfile()
	if distro.PkgManager != "pacman" {
		// Outside Arch Linux the multilib repository does not exist,
		// return true to hide the multilib configuration banner in the UI.
		return true
	}

	data, err := os.ReadFile("/etc/pacman.conf")
	if err != nil {
		return false
	}
	content := string(data)
	hasSection := regexp.MustCompile(`(?m)^\[multilib\]\s*$`).MatchString(content)
	hasInclude := regexp.MustCompile(`(?m)^Include\s*=\s*/etc/pacman\.d/mirrorlist\s*$`).MatchString(content)
	return hasSection && hasInclude
}

func EnableMultilibRepo() error {
	distro, _ := LoadOrCreateDistroProfile()
	if distro.PkgManager != "pacman" {
		return fmt.Errorf("multilib repository applies only to Arch Linux (pacman)")
	}

	if IsMultilibEnabled() {
		return nil
	}
	script := `set -e
	cp -n /etc/pacman.conf /etc/pacman.conf.bak || true
	awk '
	/^\[multilib\]/ { in_ml=1; print; next }
	/^#\s*\[multilib\]/ { in_ml=1; print "[multilib]"; next }
	in_ml && /^#\s*Include\s*=\s*\/etc\/pacman\.d\/mirrorlist/ {
	sub(/^#\s*/, "")
	print
	in_ml=0
	next
}
/^\[/ { in_ml=0 }
{ print }
' /etc/pacman.conf > /tmp/pacman.conf.new
mv /tmp/pacman.conf.new /etc/pacman.conf
pacman -Sy --noconfirm`

cmd := exec.Command("pkexec", "sh", "-c", script)
out, err := cmd.CombinedOutput()
if err != nil {
	return fmt.Errorf("failed to enable multilib: %w (%s)", err, strings.TrimSpace(string(out)))
}
return nil
}

func RefreshMirrorlist() error {
	distro, _ := LoadOrCreateDistroProfile()

	var cmd *exec.Cmd
	switch distro.PkgManager {
		case "pacman":
			if _, err := exec.LookPath("reflector"); err == nil {
				cmd = exec.Command("pkexec", "sh", "-c", "reflector --latest 15 --protocol https --sort rate --save /etc/pacman.d/mirrorlist && pacman -Syy --noconfirm")
			} else {
				cmd = exec.Command("pkexec", "pacman", "-Syy", "--noconfirm")
			}
		case "apt", "apt-get":
			cmd = exec.Command("pkexec", "apt-get", "update")
		case "dnf":
			cmd = exec.Command("pkexec", "dnf", "makecache", "--refresh")
		case "zypper":
			cmd = exec.Command("pkexec", "zypper", "--non-interactive", "refresh")
		default:
			return fmt.Errorf("unsupported package manager: %s", distro.PkgManager)
	}

	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed to refresh repositories/mirrors: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}
