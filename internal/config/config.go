package config

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	AppName      = "System L-Updater"
	AppVersion   = "1.0.0"
	AppAuthor    = "eThaffu"
	AppGitHubURL = "https://github.com/eThaffu/system-linux-updater"
)

type Config struct {
	AppTitle      string `json:"appTitle"`
	Subtitle      string `json:"subtitle"`
	KeepSnapshots int    `json:"keepSnapshots"`
	Theme         string `json:"theme"`
	Lang          string `json:"lang"`
}

type SnapshotInfo struct {
	Tool       string `json:"tool"` // "timeshift", "snapper" lub ""
	Installed  bool   `json:"installed"`
	Configured bool   `json:"configured"`
	Device     string `json:"device"`
}

type Capabilities struct {
	HasYay     bool `json:"hasYay"`
	HasFlatpak bool `json:"hasFlatpak"`
}

type AppContextInfo struct {
	OSName          string        `json:"osName"`
	DesktopEnv      string        `json:"desktopEnv"`
	Subtitle        string        `json:"subtitle"`
	Snapshots       SnapshotInfo  `json:"snapshots"`
	Capabilities    Capabilities  `json:"capabilities"`
	MultilibEnabled bool          `json:"multilibEnabled"`
	Distro          DistroProfile `json:"distro"`
	ActivePlugin    *PluginManifest `json:"activePlugin,omitempty"`
}

type PackageDetail struct {
	Name        string `json:"name"`
	VersionInfo string `json:"versionInfo"`
	Repo        string `json:"repo"`
	Arch        string `json:"arch"`
	Description string `json:"description"`
	URL         string `json:"url"`
}

func ConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "system-linux-updater", "config.json"), nil
}

func LogPath() (string, error) {
	dir, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, ".local", "share", "system-linux-updater", "app.log"), nil
}

func DetectSystemLang() string {
	for _, envKey := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		val := strings.ToLower(strings.TrimSpace(os.Getenv(envKey)))
		if val == "" || strings.HasPrefix(val, "c.") || val == "c" || val == "posix" {
			continue
		}
		for _, code := range []string{"pl", "en", "de", "es", "fr", "it"} {
			if val == code || strings.HasPrefix(val, code+"_") || strings.HasPrefix(val, code+"-") {
				return code
			}
		}
	}
	return "en"
}

func detectSystemTheme() string {
	if out, err := exec.Command("kreadconfig6", "--group", "UiSettings", "--key", "ColorScheme").Output(); err == nil {
		scheme := strings.ToLower(strings.TrimSpace(string(out)))
		if strings.Contains(scheme, "light") || (strings.Contains(scheme, "breeze") && !strings.Contains(scheme, "dark")) {
			return "light"
		}
		if strings.Contains(scheme, "dark") {
			return "dark"
		}
	}

	if out, err := exec.Command("gsettings", "get", "org.gnome.desktop.interface", "color-scheme").Output(); err == nil {
		val := strings.ToLower(strings.TrimSpace(string(out)))
		if strings.Contains(val, "prefer-light") {
			return "light"
		}
	}

	gtkTheme := strings.ToLower(os.Getenv("GTK_THEME"))
	if strings.Contains(gtkTheme, "light") {
		return "light"
	}

	return "dark"
}

func detectOSName() string {
	data, err := os.ReadFile("/etc/os-release")
	if err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "PRETTY_NAME=") {
				val := strings.TrimSpace(strings.TrimPrefix(line, "PRETTY_NAME="))
				val = strings.Trim(val, `"'`)
				if val != "" {
					return val
				}
			}
		}
	}
	return "Linux"
}

func detectDesktopEnv() string {
	for _, key := range []string{"XDG_CURRENT_DESKTOP", "DESKTOP_SESSION"} {
		val := strings.TrimSpace(os.Getenv(key))
		if val != "" {
			if idx := strings.Index(val, ":"); idx != -1 {
				val = val[idx+1:]
			}
			switch strings.ToLower(val) {
				case "kde", "plasma", "kde plasma":
					return "KDE Plasma"
				case "gnome":
					return "GNOME"
				case "xfce":
					return "XFCE"
				default:
					return val
			}
		}
	}
	return "Desktop"
}

func detectTargetDisk() string {
	if out, err := exec.Command("findmnt", "-n", "-o", "SOURCE", "/").Output(); err == nil {
		src := strings.TrimSpace(string(out))
		if src != "" && strings.HasPrefix(src, "/dev/") {
			return src
		}
	}

	type lsblkDev struct {
		Name string `json:"name"`
		Type string `json:"type"`
		Size any    `json:"size"`
	}
	type lsblkOut struct {
		Blockdevices []lsblkDev `json:"blockdevices"`
	}

	if out, err := exec.Command("lsblk", "-J", "-b", "-o", "NAME,TYPE,SIZE").Output(); err == nil {
		var parsed lsblkOut
		if json.Unmarshal(out, &parsed) == nil {
			var bestName string
			var bestSize int64
			for _, d := range parsed.Blockdevices {
				if d.Type != "disk" {
					continue
				}
				var sz int64
				switch v := d.Size.(type) {
					case float64:
						sz = int64(v)
					case string:
						sz, _ = strconv.ParseInt(strings.TrimSpace(v), 10, 64)
				}
				if sz > bestSize {
					bestSize = sz
					bestName = d.Name
				}
			}
			if bestName != "" {
				return "/dev/" + bestName
			}
		}
	}

	return "/dev/sda1"
}

func detectRootFSType() string {
	out, err := exec.Command("findmnt", "-n", "-o", "FSTYPE", "/").Output()
	if err == nil {
		fsType := strings.ToLower(strings.TrimSpace(string(out)))
		if strings.Contains(fsType, "btrfs") {
			return "BTRFS"
		}
	}
	return "RSYNC"
}

func DetectSnapshots(keepCount int) SnapshotInfo {
	if keepCount < 1 {
		keepCount = 3
	}

	if _, err := exec.LookPath("timeshift"); err == nil {
		configured := false
		for _, p := range []string{"/etc/timeshift/timeshift.json", "/etc/timeshift.json"} {
			if info, err := os.Stat(p); err == nil && info.Size() > 10 {
				configured = true
				break
			}
		}
		return SnapshotInfo{
			Tool:       "timeshift",
			Installed:  true,
			Configured: configured,
			Device:     detectTargetDisk(),
		}
	}

	if _, err := exec.LookPath("snapper"); err == nil {
		configured := false
		if info, err := os.Stat("/etc/snapper/configs/root"); err == nil && info.Size() > 0 {
			configured = true
		}
		return SnapshotInfo{
			Tool:       "snapper",
			Installed:  true,
			Configured: configured,
			Device:     detectTargetDisk(),
		}
	}

	return SnapshotInfo{
		Tool:       "",
		Installed:  false,
		Configured: false,
		Device:     detectTargetDisk(),
	}
}

func DetectCapabilities() Capabilities {
	distro, _ := LoadOrCreateDistroProfile()
	_, fpErr := exec.LookPath("flatpak")
	hasHelper := distro.AURHelper != ""
	if !hasHelper && distro.Family == "arch" {
		hasHelper = detectAURHelper() != ""
	}
	return Capabilities{
		HasYay:     hasHelper,
		HasFlatpak: fpErr == nil,
	}
}

func GetAppContextInfo(keepCount int) AppContextInfo {
	distro, _ := LoadOrCreateDistroProfile()
	osName := distro.PrettyName
	if strings.TrimSpace(osName) == "" {
		osName = detectOSName()
	}
	deName := detectDesktopEnv()
	snap := DetectSnapshots(keepCount)
	activePlugin := DetectActivePlugin(distro)
	return AppContextInfo{
		OSName:          osName,
		DesktopEnv:      deName,
		Subtitle:        fmt.Sprintf("%s • %s", osName, deName),
		Snapshots:       snap,
		Capabilities:    DetectCapabilities(),
		MultilibEnabled: IsMultilibEnabled(),
		Distro:          distro,
		ActivePlugin:    activePlugin,
	}
}

func DefaultConfig() Config {
	keep := 3
	ctx := GetAppContextInfo(keep)
	return Config{
		AppTitle:      AppName,
		Subtitle:      ctx.Subtitle,
		KeepSnapshots: keep,
		Theme:         detectSystemTheme(),
		Lang:          DetectSystemLang(),
	}
}

func LoadOrCreate() (Config, error) {
	_, _ = LoadOrCreateDistroProfile()

	path, err := ConfigPath()
	if err != nil {
		return DefaultConfig(), err
	}

	cfg := DefaultConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			_ = Save(cfg)
			return cfg, nil
		}
		return cfg, err
	}

	if err := json.Unmarshal(data, &cfg); err != nil {
		return DefaultConfig(), err
	}

	if strings.TrimSpace(cfg.AppTitle) == "" {
		cfg.AppTitle = AppName
	}
	if cfg.KeepSnapshots < 1 {
		cfg.KeepSnapshots = 3
	}
	if strings.TrimSpace(cfg.Subtitle) == "" {
		cfg.Subtitle = GetAppContextInfo(cfg.KeepSnapshots).Subtitle
	}

	switch cfg.Lang {
		case "pl", "en", "de", "es", "fr", "it":
		default:
			cfg.Lang = DetectSystemLang()
	}
	switch cfg.Theme {
		case "dark", "dim", "light":
		default:
			cfg.Theme = detectSystemTheme()
	}

	return cfg, nil
}

func Save(cfg Config) error {
	path, err := ConfigPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return os.WriteFile(path, raw, 0o644)
}

func SetupDefaultTimeshift() error {
	if _, err := exec.LookPath("timeshift"); err != nil {
		return fmt.Errorf("timeshift is not installed on the system")
	}

	userName := os.Getenv("USER")
	if strings.TrimSpace(userName) == "" {
		userName = "user"
	}

	mode := detectRootFSType()
	device := detectTargetDisk()

	cfgMap := map[string]any{
		"backup_device_uuid": "",
		"parent_device_uuid": "",
		"do_first_run":       "false",
		"btrfs_mode":         strconv.FormatBool(mode == "BTRFS"),
		"include_btrfs_home": "false",
		"stop_cron_emails":   "true",
		"schedule_monthly":   "true",
		"schedule_weekly":    "false",
		"schedule_daily":     "true",
		"schedule_hourly":    "false",
		"schedule_boot":      "false",
		"count_monthly":      "3",
		"count_weekly":       "0",
		"count_daily":        "5",
		"count_hourly":       "0",
		"count_boot":         "0",
		"snapshot_size":      "0",
		"snapshot_count":     "0",
		"date_format":        "%Y-%m-%d %H:%M:%S",
		"exclude":            []string{"/home/" + userName + "/**"},
		"include":            []string{"+/root/**"},
		"target_device":      device,
	}

	raw, err := json.MarshalIndent(cfgMap, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')

	tmpPath := "/tmp/timeshift-default.json"
	if err := os.WriteFile(tmpPath, raw, 0o644); err != nil {
		return err
	}

	script := fmt.Sprintf("mkdir -p /etc/timeshift && cp %s /etc/timeshift/timeshift.json && chmod 0644 /etc/timeshift/timeshift.json", tmpPath)
	cmd := exec.Command("pkexec", "sh", "-c", script)
	out, err := cmd.CombinedOutput()
	_ = os.Remove(tmpPath)
	if err != nil {
		return fmt.Errorf("failed to save Timeshift configuration: %s (%w)", strings.TrimSpace(string(out)), err)
	}
	return nil
}

func InstallOptionalTool(tool string) error {
	distro, _ := LoadOrCreateDistroProfile()

	switch tool {
		case "flatpak":
			var installScript string
			switch distro.PkgManager {
				case "pacman":
					installScript = "pacman -S --noconfirm flatpak"
				case "apt", "apt-get":
					installScript = "apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y flatpak"
				case "dnf":
					installScript = "dnf install -y flatpak"
				case "zypper":
					installScript = "zypper --non-interactive install flatpak"
				default:
					return fmt.Errorf("unsupported package manager for flatpak installation: %s", distro.PkgManager)
			}

			fullScript := fmt.Sprintf("set -e\n%s\nflatpak remote-add --if-not-exists flathub https://dl.flathub.org/repo/flathub.flatpakrepo", installScript)
			cmd := exec.Command("pkexec", "sh", "-c", fullScript)
			out, err := cmd.CombinedOutput()
			if err != nil {
				return fmt.Errorf("failed to install and configure flatpak: %s (%w)", strings.TrimSpace(string(out)), err)
			}
			distro.HasFlatpak = true
			_ = SaveDistroProfile(distro)
			return nil

				case "yay":
					if distro.Family != "arch" && distro.PkgManager != "pacman" {
						return fmt.Errorf("yay (AUR) is only available on Arch Linux family")
					}
					depsCmd := exec.Command("pkexec", "pacman", "-S", "--needed", "--noconfirm", "base-devel", "git")
					if out, err := depsCmd.CombinedOutput(); err != nil {
						return fmt.Errorf("failed to install dependencies for yay: %s (%w)", strings.TrimSpace(string(out)), err)
					}
					buildScript := `set -e
					TMP_DIR=$(mktemp -d /tmp/yay-build-XXXXXX)
					trap 'rm -rf "$TMP_DIR"' EXIT
					git clone https://aur.archlinux.org/yay.git "$TMP_DIR/yay"
					cd "$TMP_DIR/yay"
					makepkg -si --noconfirm`
					buildCmd := exec.Command("sh", "-c", buildScript)
					out, err := buildCmd.CombinedOutput()
					if err != nil {
						return fmt.Errorf("failed to build and install yay: %s (%w)", strings.TrimSpace(string(out)), err)
					}
					distro.AURHelper = "yay"
					_ = SaveDistroProfile(distro)
					return nil

				default:
					return fmt.Errorf("unsupported tool: %s", tool)
	}
}

func BuildPackageDetail(rawLine string) PackageDetail {
	distro, _ := LoadOrCreateDistroProfile()

	trimmed := strings.TrimSpace(rawLine)
	parts := strings.Fields(trimmed)
	name := trimmed
	versionInfo := trimmed
	if len(parts) > 0 {
		name = parts[0]
	}
	if len(parts) >= 4 && parts[2] == "->" {
		versionInfo = fmt.Sprintf("%s: %s -> %s", name, parts[1], parts[3])
	}

	repo := distro.PkgManager
	arch := "x86_64"
	desc := ""
	pkgURL := ""

	switch distro.PkgManager {
		case "pacman":
			repo = "extra"
			if out, err := exec.Command("pacman", "-Si", name).Output(); err == nil {
				for _, line := range strings.Split(string(out), "\n") {
					if strings.HasPrefix(line, "Repository") {
						if idx := strings.Index(line, ":"); idx != -1 {
							repo = strings.TrimSpace(line[idx+1:])
						}
					} else if strings.HasPrefix(line, "Architecture") {
						if idx := strings.Index(line, ":"); idx != -1 {
							arch = strings.TrimSpace(line[idx+1:])
						}
					} else if strings.HasPrefix(line, "Description") {
						if idx := strings.Index(line, ":"); idx != -1 {
							desc = strings.TrimSpace(line[idx+1:])
						}
					}
				}
			}
			pkgURL = fmt.Sprintf("https://archlinux.org/packages/%s/%s/%s/",
					     url.PathEscape(repo),
					     url.PathEscape(arch),
					     url.PathEscape(name),
			)

		case "apt", "apt-get":
			if out, err := exec.Command("apt-cache", "show", name).Output(); err == nil {
				for _, line := range strings.Split(string(out), "\n") {
					if strings.HasPrefix(line, "Description:") || strings.HasPrefix(line, "Description-en:") {
						if idx := strings.Index(line, ":"); idx != -1 {
							desc = strings.TrimSpace(line[idx+1:])
							break
						}
					}
				}
			}
			pkgURL = fmt.Sprintf("https://packages.debian.org/search?keywords=%s", url.QueryEscape(name))

		case "dnf":
			if out, err := exec.Command("rpm", "-qi", name).Output(); err == nil {
				for _, line := range strings.Split(string(out), "\n") {
					if strings.HasPrefix(line, "Summary") {
						if idx := strings.Index(line, ":"); idx != -1 {
							desc = strings.TrimSpace(line[idx+1:])
							break
						}
					}
				}
			}
			pkgURL = fmt.Sprintf("https://packages.fedoraproject.org/search?q=%s", url.QueryEscape(name))

		case "zypper":
			if out, err := exec.Command("rpm", "-qi", name).Output(); err == nil {
				for _, line := range strings.Split(string(out), "\n") {
					if strings.HasPrefix(line, "Summary") {
						if idx := strings.Index(line, ":"); idx != -1 {
							desc = strings.TrimSpace(line[idx+1:])
							break
						}
					}
				}
			}
			pkgURL = fmt.Sprintf("https://software.opensuse.org/package/%s", url.PathEscape(name))

		default:
			if distro.PackageWebBase != "" {
				pkgURL = fmt.Sprintf("%s/%s", strings.TrimRight(distro.PackageWebBase, "/"), url.PathEscape(name))
			}
	}

	return PackageDetail{
		Name:        name,
		VersionInfo: versionInfo,
		Repo:        repo,
		Arch:        arch,
		Description: desc,
		URL:         pkgURL,
	}
}

func OpenExternalURL(rawURL string) error {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return fmt.Errorf("invalid URL")
	}
	if _, err := exec.LookPath("xdg-open"); err != nil {
		return fmt.Errorf("xdg-open not found")
	}
	return exec.Command("xdg-open", parsed.String()).Start()
}

type SafeLogger struct {
	mu   sync.Mutex
	path string
}

func NewSafeLogger() *SafeLogger {
	p, _ := LogPath()
	if p != "" {
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
	}
	return &SafeLogger{path: p}
}

func sanitizeMessage(msg string) string {
	clean := strings.TrimSpace(msg)
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		clean = strings.ReplaceAll(clean, home, "<HOME>")
	}
	if user := os.Getenv("USER"); user != "" {
		clean = strings.ReplaceAll(clean, user, "<USER>")
	}
	return clean
}

func (l *SafeLogger) WriteEvent(level, message string) {
	if l == nil || l.path == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	line := fmt.Sprintf("%s [%s] %s\n", time.Now().Format("2006-01-02 15:04:05"), level, sanitizeMessage(message))
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(line)
}

func (l *SafeLogger) ReadRecentLines(maxLines int) string {
	if l == nil || l.path == "" {
		return ""
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	data, err := os.ReadFile(l.path)
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return strings.Join(lines, "\n")
}
