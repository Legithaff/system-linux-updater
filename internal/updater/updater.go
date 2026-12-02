package updater

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/ethaffu/system-linux-updater/internal/config"
)

type Counts struct {
	Official int `json:"official"`
	AUR      int `json:"aur"`
	Flatpak  int `json:"flatpak"`
}

type CheckResult struct {
	Counts              Counts   `json:"counts"`
	OfficialPackages    []string `json:"officialPackages"`
	AURPackages         []string `json:"aurPackages"`
	FlatpakPackages     []string `json:"flatpakPackages"`
	CriticalPackages    []string `json:"criticalPackages"`
	RecommendedSnapshot bool     `json:"recommendedSnapshot"`
	HasUpdates          bool     `json:"hasUpdates"`
}

var criticalPrefixes = []string{
	"linux",
	"linux-lts",
	"linux-image",
	"kernel",
	"systemd",
	"nvidia",
	"glibc",
}

// Check refreshes package databases and checks available updates according to distro.json.
func Check(onLog func(string)) (*CheckResult, error) {
	distro, _ := config.LoadOrCreateDistroProfile()
	logMsg := func(msg string) {
		if onLog != nil {
			onLog(msg)
		}
	}

	var official []string
	var aur []string

	switch distro.PkgManager {
		case "pacman":
			logMsg("[STEP:REFRESH_DB:pacman -Sy]")
			if err := runStreaming(exec.Command("pkexec", "pacman", "-Sy"), onLog); err != nil {
				return nil, fmt.Errorf("pacman -Sy failed: %w", err)
			}
			official = getLines("pacman", "-Qun")

			helper := distro.AURHelper
			if helper == "" {
				if _, err := exec.LookPath("yay"); err == nil {
					helper = "yay"
				} else if _, err := exec.LookPath("paru"); err == nil {
					helper = "paru"
				}
			}
			if helper != "" {
				aur = getLines(helper, "-Qua")
			}

		case "apt", "apt-get":
			logMsg("[STEP:REFRESH_DB:apt-get update]")
			if err := runStreaming(exec.Command("pkexec", "apt-get", "update"), onLog); err != nil {
				return nil, fmt.Errorf("apt-get update failed: %w", err)
			}
			official = parseAptUpgradable()

		case "dnf":
			logMsg("[STEP:CHECK_UPDATES:dnf check-update]")
			list, err := parseDnfCheckUpdate()
			if err != nil {
				return nil, err
			}
			official = list

		case "zypper":
			logMsg("[STEP:REFRESH_REPOS:zypper refresh]")
			if err := runStreaming(exec.Command("pkexec", "zypper", "--non-interactive", "refresh"), onLog); err != nil {
				return nil, fmt.Errorf("zypper refresh failed: %w", err)
			}
			official = parseZypperUpdates()

		default:
			return nil, fmt.Errorf("unsupported package manager: %s", distro.PkgManager)
	}

	flatpak := getLines("flatpak", "remote-ls", "--updates", "--columns=application")

	critical := detectCritical(official)
	hasUpdates := len(official) > 0 || len(aur) > 0 || len(flatpak) > 0

	return &CheckResult{
		Counts: Counts{
			Official: len(official),
			AUR:      len(aur),
			Flatpak:  len(flatpak),
		},
		OfficialPackages:    official,
		AURPackages:         aur,
		FlatpakPackages:     flatpak,
		CriticalPackages:    critical,
		RecommendedSnapshot: len(critical) > 0,
		HasUpdates:          hasUpdates,
	}, nil
}

// RunPackagesUpdate installs system updates, AUR (if applicable), and Flatpak
func RunPackagesUpdate(res *CheckResult, onLog func(string)) error {
	distro, _ := config.LoadOrCreateDistroProfile()
	logMsg := func(msg string) {
		if onLog != nil {
			onLog(msg)
		}
	}

	if res == nil || len(res.OfficialPackages) > 0 {
		switch distro.PkgManager {
			case "pacman":
				logMsg("[STEP:UPDATE_OFFICIAL:pacman]")
				if err := runStreaming(exec.Command("pkexec", "pacman", "-Su", "--noconfirm"), onLog); err != nil {
					return fmt.Errorf("pacman update failed: %w", err)
				}
			case "apt", "apt-get":
				logMsg("[STEP:UPDATE_SYSTEM:apt]")
				if err := runStreaming(exec.Command("pkexec", "env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "upgrade", "-y"), onLog); err != nil {
					return fmt.Errorf("apt upgrade failed: %w", err)
				}
			case "dnf":
				logMsg("[STEP:UPDATE_SYSTEM:dnf]")
				if err := runStreaming(exec.Command("pkexec", "dnf", "upgrade", "-y"), onLog); err != nil {
					return fmt.Errorf("dnf upgrade failed: %w", err)
				}
			case "zypper":
				logMsg("[STEP:UPDATE_SYSTEM:zypper]")
				if err := runStreaming(exec.Command("pkexec", "zypper", "--non-interactive", "update"), onLog); err != nil {
					return fmt.Errorf("zypper update failed: %w", err)
				}
			default:
				return fmt.Errorf("unsupported package manager: %s", distro.PkgManager)
		}
	}

	if distro.Family == "arch" && (res == nil || len(res.AURPackages) > 0) {
		helper := distro.AURHelper
		if helper == "" {
			if _, err := exec.LookPath("yay"); err == nil {
				helper = "yay"
			} else if _, err := exec.LookPath("paru"); err == nil {
				helper = "paru"
			}
		}
		if helper != "" {
			logMsg(fmt.Sprintf("[STEP:UPDATE_AUR:%s]", helper))
			cmd := exec.Command(helper, "-Sua", "--noconfirm", "--diffmenu=false", "--cleanmenu=false")
			if err := runStreaming(cmd, onLog); err != nil {
				return fmt.Errorf("AUR update (%s) failed: %w", helper, err)
			}
		}
	}

	if res == nil || len(res.FlatpakPackages) > 0 {
		if _, err := exec.LookPath("flatpak"); err == nil {
			logMsg("[STEP:UPDATE_FLATPAK]")
			if err := runStreaming(exec.Command("flatpak", "update", "-y"), onLog); err != nil {
				return fmt.Errorf("flatpak update failed: %w", err)
			}
		}
	}

	return nil
}

// CleanSystem cleans package cache and removes orphaned dependencies according to the distribution.
func CleanSystem(onLog func(string)) error {
	distro, _ := config.LoadOrCreateDistroProfile()
	logMsg := func(msg string) {
		if onLog != nil {
			onLog(msg)
		}
	}

	switch distro.PkgManager {
		case "pacman":
			if _, err := exec.LookPath("paccache"); err == nil {
				logMsg("[STEP:CLEANUP:paccache]")
				if err := runStreaming(exec.Command("pkexec", "paccache", "-r", "-k", "2"), onLog); err != nil {
					return fmt.Errorf("paccache -r -k 2 failed: %w", err)
				}
				if err := runStreaming(exec.Command("pkexec", "paccache", "-ruk", "0"), onLog); err != nil {
					return fmt.Errorf("paccache -ruk 0 failed: %w", err)
				}
			}

			logMsg("[STEP:CLEANUP:orphans]")
			orphans := getLines("pacman", "-Qtdq")
			if len(orphans) == 0 {
				logMsg("No orphan packages to remove.")
				return nil
			}

			logMsg("Removing orphan packages: " + strings.Join(orphans, ", "))
			args := append([]string{"pacman", "-Rns", "--noconfirm"}, orphans...)
			if err := runStreaming(exec.Command("pkexec", args...), onLog); err != nil {
				return fmt.Errorf("removing orphan packages failed: %w", err)
			}

		case "apt", "apt-get":
			logMsg("[STEP:CLEANUP:apt]")
			if err := runStreaming(exec.Command("pkexec", "env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "autoremove", "-y"), onLog); err != nil {
				return fmt.Errorf("apt-get autoremove failed: %w", err)
			}
			if err := runStreaming(exec.Command("pkexec", "apt-get", "autoclean"), onLog); err != nil {
				return fmt.Errorf("apt-get autoclean failed: %w", err)
			}

		case "dnf":
			logMsg("[STEP:CLEANUP:dnf]")
			if err := runStreaming(exec.Command("pkexec", "dnf", "autoremove", "-y"), onLog); err != nil {
				return fmt.Errorf("dnf autoremove failed: %w", err)
			}
			if err := runStreaming(exec.Command("pkexec", "dnf", "clean", "packages"), onLog); err != nil {
				return fmt.Errorf("dnf clean packages failed: %w", err)
			}

		case "zypper":
			logMsg("[STEP:CLEANUP:zypper]")
			if err := runStreaming(exec.Command("pkexec", "zypper", "--non-interactive", "clean"), onLog); err != nil {
				return fmt.Errorf("zypper clean failed: %w", err)
			}
	}

	return nil
}

func parseAptUpgradable() []string {
	out, err := exec.Command("apt", "list", "--upgradable").Output()
	if err != nil {
		return nil
	}
	var res []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Listing") || strings.HasPrefix(line, "WARNING") {
			continue
		}
		slashIdx := strings.Index(line, "/")
		if slashIdx == -1 {
			continue
		}
		name := line[:slashIdx]
		fields := strings.Fields(line[slashIdx+1:])
		if len(fields) >= 2 {
			res = append(res, fmt.Sprintf("%s -> %s", name, fields[1]))
		} else {
			res = append(res, name)
		}
	}
	return res
}

func parseDnfCheckUpdate() ([]string, error) {
	cmd := exec.Command("dnf", "-q", "check-update")
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 100 {
			// Exit code 100 in dnf check-update means updates are available (normal behavior).
		} else {
			return nil, fmt.Errorf("dnf check-update failed: %w", err)
		}
	}

	var res []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Obsoleting") || strings.HasPrefix(line, "Security:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			name := fields[0]
			if dot := strings.LastIndex(name, "."); dot != -1 {
				name = name[:dot]
			}
			res = append(res, fmt.Sprintf("%s -> %s", name, fields[1]))
		}
	}
	return res, nil
}

func parseZypperUpdates() []string {
	out, err := exec.Command("zypper", "-q", "list-updates").Output()
	if err != nil {
		return nil
	}
	var res []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if !strings.Contains(line, "|") {
			continue
		}
		cols := strings.Split(line, "|")
		if len(cols) < 5 {
			continue
		}
		status := strings.TrimSpace(cols[0])
		if status != "v" {
			continue
		}
		name := strings.TrimSpace(cols[2])
		curVer := strings.TrimSpace(cols[3])
		newVer := strings.TrimSpace(cols[4])
		if name != "" {
			res = append(res, fmt.Sprintf("%s %s -> %s", name, curVer, newVer))
		}
	}
	return res
}

func detectCritical(officialLines []string) []string {
	seen := make(map[string]bool)
	var found []string

	for _, line := range officialLines {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		pkgName := fields[0]

		for _, crit := range criticalPrefixes {
			if pkgName == crit || strings.HasPrefix(pkgName, crit+"-") {
				if !seen[pkgName] {
					seen[pkgName] = true
					found = append(found, pkgName)
				}
			}
		}
	}

	return found
}

func resolveAskpass() string {
	if existing := strings.TrimSpace(os.Getenv("SUDO_ASKPASS")); existing != "" {
		return existing
	}
	if p, err := exec.LookPath("ksshaskpass"); err == nil {
		return p
	}
	if p, err := exec.LookPath("lxqt-openssh-askpass"); err == nil {
		return p
	}
	if kdialog, err := exec.LookPath("kdialog"); err == nil {
		tmp := "/tmp/system-linux-updater-askpass.sh"
		script := fmt.Sprintf("#!/bin/sh\n%s --password \"Authentication required\"\n", kdialog)
		if os.WriteFile(tmp, []byte(script), 0o700) == nil {
			return tmp
		}
	}
	if zenity, err := exec.LookPath("zenity"); err == nil {
		tmp := "/tmp/system-linux-updater-askpass.sh"
		script := fmt.Sprintf("#!/bin/sh\n%s --password --title=\"Authentication required\"\n", zenity)
		if os.WriteFile(tmp, []byte(script), 0o700) == nil {
			return tmp
		}
	}
	return ""
}

func getLines(name string, args ...string) []string {
	if _, err := exec.LookPath(name); err != nil {
		return nil
	}
	out, err := exec.Command(name, args...).Output()
	if err != nil {
		return nil
	}

	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return lines
}

func runStreaming(cmd *exec.Cmd, onLog func(string)) error {
	env := append(os.Environ(), "LC_ALL=C", "LANGUAGE=C")
	if askpass := resolveAskpass(); askpass != "" {
		env = append(env, "SUDO_ASKPASS="+askpass)
	}
	cmd.Env = env

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout

	if err := cmd.Start(); err != nil {
		return err
	}

	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		if onLog != nil {
			clean := strings.TrimSpace(stripANSI(scanner.Text()))
			if clean != "" {
				onLog(clean)
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return err
	}

	return cmd.Wait()
}

func stripANSI(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	var b strings.Builder
	b.Grow(len(s))

	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b {
			if i+1 < len(s) && s[i+1] == '[' {
				j := i + 2
				for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
					j++
				}
				if j < len(s) {
					i = j
					continue
				}
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
