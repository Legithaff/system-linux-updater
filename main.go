package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"
	"os"
	"path/filepath"
	"github.com/ethaffu/system-linux-updater/internal/config"
	"github.com/ethaffu/system-linux-updater/internal/timeshift"
	"github.com/ethaffu/system-linux-updater/internal/updater"
	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend
var assets embed.FS

const pluginProxyPort = 18765

type ProgressPayload struct {
	Progress int    `json:"progress"`
	Step     int    `json:"step"`
	Status   string `json:"status"`
	Running  bool   `json:"running"`
	Done     bool   `json:"done"`
}

type AppInitPayload struct {
	Config  config.Config        `json:"config"`
	Context config.AppContextInfo `json:"context"`
}

type App struct {
	wailsApp   *application.App
	mainWindow *application.WebviewWindow
	mu         sync.Mutex
	running    bool
	lastCheck  *updater.CheckResult
	cfg        config.Config
	logger     *config.SafeLogger
}

type PluginActionResult struct {
	Payload map[string]any `json:"payload,omitempty"`
	RawJSON string         `json:"rawJson,omitempty"`
}

func waitForPluginPort(port int, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func startPluginServer(plugin *config.PluginManifest) *exec.Cmd {
	if plugin == nil || strings.TrimSpace(plugin.BackendCmd) == "" {
		return nil
	}

	scriptPath := plugin.BackendCmd
	if !filepath.IsAbs(scriptPath) && plugin.Dir != "" {
		candidate := filepath.Join(plugin.Dir, scriptPath)
		if _, err := os.Stat(candidate); err == nil {
			scriptPath = candidate
		}
	}

	args := []string{
		"--serve",
		"--no-browser",
		"--host", "127.0.0.1",
		"--port", fmt.Sprintf("%d", pluginProxyPort),
	}

	var cmd *exec.Cmd
	if strings.HasSuffix(strings.ToLower(scriptPath), ".py") {
		fullArgs := append([]string{scriptPath}, args...)
		cmd = exec.Command("python3", fullArgs...)
	} else {
		cmd = exec.Command(scriptPath, args...)
	}
	if plugin.Dir != "" {
		cmd.Dir = plugin.Dir
	}

	if err := cmd.Start(); err != nil {
		return nil
	}

	waitForPluginPort(pluginProxyPort, 3*time.Second)
	return cmd
}

func (a *App) currentActivePlugin() *config.PluginManifest {
	a.mu.Lock()
	keep := a.cfg.KeepSnapshots
	a.mu.Unlock()
	ctx := config.GetAppContextInfo(keep)
	return ctx.ActivePlugin
}

func (a *App) emitPluginLogs(payload map[string]any) {
	if payload == nil {
		return
	}
	if rawLogs, ok := payload["logs"].([]any); ok {
		for _, item := range rawLogs {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				a.emitLog(s)
			}
		}
	}
}

func parsePluginCheckResult(payload map[string]any) *updater.CheckResult {
	res := &updater.CheckResult{}
	if payload == nil {
		return res
	}

	if rawPkgs, ok := payload["packages"].([]any); ok {
		for _, item := range rawPkgs {
			switch v := item.(type) {
				case string:
					if strings.TrimSpace(v) != "" {
						res.OfficialPackages = append(res.OfficialPackages, strings.TrimSpace(v))
					}
				case map[string]any:
					name, _ := v["name"].(string)
					curVer, _ := v["current_version"].(string)
					newVer, _ := v["new_version"].(string)
					if name != "" {
						if curVer != "" && newVer != "" {
							res.OfficialPackages = append(res.OfficialPackages, fmt.Sprintf("%s %s -> %s", name, curVer, newVer))
						} else if newVer != "" {
							res.OfficialPackages = append(res.OfficialPackages, fmt.Sprintf("%s -> %s", name, newVer))
						} else {
							res.OfficialPackages = append(res.OfficialPackages, name)
						}
					}
			}
		}
	}

	if rawFp, ok := payload["flatpakPackages"].([]any); ok {
		for _, item := range rawFp {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				res.FlatpakPackages = append(res.FlatpakPackages, strings.TrimSpace(s))
			}
		}
	}

	res.Counts = updater.Counts{
		Official: len(res.OfficialPackages),
		Flatpak:  len(res.FlatpakPackages),
	}
	if rawCounts, ok := payload["counts"].(map[string]any); ok {
		if off, ok := rawCounts["official"].(float64); ok && len(res.OfficialPackages) == 0 {
			res.Counts.Official = int(off)
		}
		if aur, ok := rawCounts["aur"].(float64); ok {
			res.Counts.AUR = int(aur)
		}
		if fp, ok := rawCounts["flatpak"].(float64); ok && len(res.FlatpakPackages) == 0 {
			res.Counts.Flatpak = int(fp)
		}
	}

	res.HasUpdates = res.Counts.Official > 0 || res.Counts.AUR > 0 || res.Counts.Flatpak > 0
	return res
}

func (a *App) emitLog(line string) {
	if a.wailsApp != nil {
		a.wailsApp.Event.Emit("update:log", line)
	}
	if a.logger != nil {
		trimmed := strings.TrimSpace(line)
		lower := strings.ToLower(trimmed)
		if strings.Contains(lower, "error") || strings.Contains(lower, "fail") || strings.Contains(lower, "błąd") {
			a.logger.WriteEvent("ERROR", trimmed)
		} else if strings.HasPrefix(trimmed, "[STEP:") || strings.HasPrefix(trimmed, "===") || strings.HasPrefix(trimmed, "✓") || strings.HasPrefix(trimmed, "🔐") {
			a.logger.WriteEvent("INFO", trimmed)
		}
	}
}

func (a *App) runPluginCommand(plugin *config.PluginManifest, args ...string) (map[string]any, error) {
	if plugin == nil || strings.TrimSpace(plugin.BackendCmd) == "" {
		return nil, fmt.Errorf("no backend command configured for plugin")
	}

	scriptPath := plugin.BackendCmd
	if !filepath.IsAbs(scriptPath) && plugin.Dir != "" {
		candidate := filepath.Join(plugin.Dir, scriptPath)
		if _, err := os.Stat(candidate); err == nil {
			scriptPath = candidate
		}
	}

	var cmd *exec.Cmd
	if strings.HasSuffix(strings.ToLower(scriptPath), ".py") {
		allArgs := append([]string{scriptPath}, args...)
		cmd = exec.Command("python3", allArgs...)
	} else {
		cmd = exec.Command(scriptPath, args...)
	}
	if plugin.Dir != "" {
		cmd.Dir = plugin.Dir
	}

	out, err := cmd.CombinedOutput()
	trimmed := strings.TrimSpace(string(out))
	if err != nil {
		if trimmed != "" {
			return nil, fmt.Errorf("%w: %s", err, trimmed)
		}
		return nil, err
	}


	lastBrace := strings.LastIndex(trimmed, "{")
	if lastBrace == -1 {
		return map[string]any{"output": trimmed}, nil
	}

	var parsed map[string]any
	if jsonErr := json.Unmarshal([]byte(trimmed[lastBrace:]), &parsed); jsonErr != nil {
		return map[string]any{"output": trimmed}, nil
	}
	return parsed, nil
}

func (a *App) emitProgress(progress, step int, status string, running bool, done bool) {
	if a.wailsApp != nil {
		a.wailsApp.Event.Emit("update:progress", ProgressPayload{
			Progress: progress,
			Step:     step,
			Status:   status,
			Running:  running,
			Done:     done,
		})
	}
}

func (a *App) notifyKDE(title, body string) {
	if _, err := exec.LookPath("notify-send"); err == nil {
		_ = exec.Command("notify-send", "-a", config.AppName, "-i", "system-software-update", title, body).Run()
	}
}

func (a *App) ShowWindow() {
	if a.mainWindow != nil {
		a.mainWindow.UnMinimise()
		a.mainWindow.Show()
		a.mainWindow.Focus()
	}
}

func (a *App) GetAppInit() AppInitPayload {
	a.mu.Lock()
	cfg := a.cfg
	a.mu.Unlock()

	ctxInfo := config.GetAppContextInfo(cfg.KeepSnapshots)
	cfg.Subtitle = ctxInfo.Subtitle

	return AppInitPayload{
		Config:  cfg,
		Context: ctxInfo,
	}
}

func (a *App) SetTheme(theme string) error {
	switch theme {
		case "dark", "dim", "light":
		default:
			return fmt.Errorf("unsupported theme: %s", theme)
	}

	a.mu.Lock()
	a.cfg.Theme = theme
	updated := a.cfg
	a.mu.Unlock()

	if a.logger != nil {
		a.logger.WriteEvent("INFO", "Switched UI theme to: "+theme)
	}
	return config.Save(updated)
}

func (a *App) SetLang(lang string) error {
	switch lang {
		case "pl", "en", "de", "es", "fr", "it":
		default:
			return fmt.Errorf("unsupported language: %s", lang)
	}

	a.mu.Lock()
	a.cfg.Lang = lang
	updated := a.cfg
	a.mu.Unlock()

	if a.logger != nil {
		a.logger.WriteEvent("INFO", "Switched UI language to: "+lang)
	}
	return config.Save(updated)
}

func (a *App) ConfigureTimeshift() (config.AppContextInfo, error) {
	a.emitLog("🔐 Authorizing and saving Timeshift configuration...")
	if err := config.SetupDefaultTimeshift(); err != nil {
		a.emitLog("[ERROR] " + err.Error())
		return config.GetAppContextInfo(a.cfg.KeepSnapshots), err
	}
	a.emitLog("🔐 Authorization complete — Timeshift configuration saved.")
	return config.GetAppContextInfo(a.cfg.KeepSnapshots), nil
}

func (a *App) InstallTool(tool string) (config.AppContextInfo, error) {
	a.emitLog(fmt.Sprintf("🔐 Authorizing and installing %s...", tool))
	if err := config.InstallOptionalTool(tool); err != nil {
		a.emitLog("[ERROR] " + err.Error())
		return config.GetAppContextInfo(a.cfg.KeepSnapshots), err
	}
	a.emitLog(fmt.Sprintf("🔐 Authorization complete — installed %s.", tool))
	return config.GetAppContextInfo(a.cfg.KeepSnapshots), nil
}

func (a *App) EnableMultilib() (config.AppContextInfo, error) {
	a.emitLog("🔐 Authorizing and enabling multilib repository...")
	if err := config.EnableMultilibRepo(); err != nil {
		a.emitLog("[ERROR] " + err.Error())
		return config.GetAppContextInfo(a.cfg.KeepSnapshots), err
	}
	a.emitLog("✓ Enabled multilib repository and refreshed package databases.")
	return config.GetAppContextInfo(a.cfg.KeepSnapshots), nil
}

func (a *App) RefreshMirrors() (config.AppContextInfo, error) {
	a.emitLog("🔐 Authorizing and refreshing mirror list...")
	if plugin := a.currentActivePlugin(); plugin != nil && strings.TrimSpace(plugin.BackendCmd) != "" {
		payload, err := a.runPluginCommand(plugin, "--mirrors")
		a.emitPluginLogs(payload)
		if err != nil {
			a.emitLog("[ERROR] " + err.Error())
			return config.GetAppContextInfo(a.cfg.KeepSnapshots), err
		}
		if errText, _ := payload["error"].(string); strings.TrimSpace(errText) != "" {
			errObj := fmt.Errorf("%s", errText)
			a.emitLog("[ERROR] " + errText)
			return config.GetAppContextInfo(a.cfg.KeepSnapshots), errObj
		}
		a.emitLog("✓ Mirror list updated.")
		return config.GetAppContextInfo(a.cfg.KeepSnapshots), nil
	}

	if err := config.RefreshMirrorlist(); err != nil {
		a.emitLog("[ERROR] " + err.Error())
		return config.GetAppContextInfo(a.cfg.KeepSnapshots), err
	}
	a.emitLog("✓ Mirror list updated.")
	return config.GetAppContextInfo(a.cfg.KeepSnapshots), nil
}

func (a *App) GetPackageDetails(rawLine string) config.PackageDetail {
	return config.BuildPackageDetail(rawLine)
}

func (a *App) OpenPackageURL(rawURL string) error {
	return config.OpenExternalURL(rawURL)
}

func (a *App) GetSafeLogs() string {
	if a.logger == nil {
		return ""
	}
	return a.logger.ReadRecentLines(200)
}

func (a *App) CheckUpdates() (*updater.CheckResult, error) {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return nil, fmt.Errorf("update is already in progress")
	}
	a.running = true
	a.mu.Unlock()

	defer func() {
		a.mu.Lock()
		a.running = false
		a.mu.Unlock()
	}()

	if a.logger != nil {
		a.logger.WriteEvent("INFO", "Started checking for updates")
	}

	a.emitLog("🔐 Waiting for authentication / checking package databases...")
	a.emitProgress(25, 1, "Checking available updates...", true, false)

	var (
		res *updater.CheckResult
		err error
	)

	if plugin := a.currentActivePlugin(); plugin != nil && strings.TrimSpace(plugin.BackendCmd) != "" {
		var payload map[string]any
		payload, err = a.runPluginCommand(plugin, "--check")
		a.emitPluginLogs(payload)
		if err == nil {
			if errText, _ := payload["error"].(string); strings.TrimSpace(errText) != "" {
				err = fmt.Errorf("%s", errText)
			} else {
				res = parsePluginCheckResult(payload)
			}
		}
	} else {
		res, err = updater.Check(a.emitLog)
	}

	if err != nil {
		a.emitLog("[ERROR] Update check failed: " + err.Error())
		a.emitProgress(0, 0, "Error while checking for updates", false, false)
		return nil, err
	}

	a.emitLog("🔐 Authorization confirmed — package lists read.")

	a.mu.Lock()
	a.lastCheck = res
	a.mu.Unlock()

	summary := fmt.Sprintf("✓ Checked successfully: %d official, %d AUR, %d Flatpak.",
			       res.Counts.Official, res.Counts.AUR, res.Counts.Flatpak)
	a.emitLog(summary)
	a.emitProgress(100, 1, "Packages checked (connection OK).", false, false)

	if a.wailsApp != nil {
		a.wailsApp.Event.Emit("update:checked", res)
	}
	return res, nil
}

func (a *App) RunUpdate() error {
	a.mu.Lock()
	if a.running {
		a.mu.Unlock()
		return fmt.Errorf("update is already in progress")
	}
	a.running = true
	lastCheck := a.lastCheck
	keepSnaps := a.cfg.KeepSnapshots
	if keepSnaps < 1 {
		keepSnaps = 3
	}
	a.mu.Unlock()

	defer func() {
		a.mu.Lock()
		a.running = false
		a.mu.Unlock()
	}()

	if a.logger != nil {
		a.logger.WriteEvent("INFO", "Started update procedure")
	}

	a.emitLog("🔐 Starting update procedure and verifying permissions...")
	a.emitProgress(10, 1, "Verifying update list...", true, false)

	if plugin := a.currentActivePlugin(); plugin != nil && strings.TrimSpace(plugin.BackendCmd) != "" {
		a.emitProgress(50, 3, "Installing updates...", true, false)
		payload, err := a.runPluginCommand(plugin, "--update")
		a.emitPluginLogs(payload)
		if err != nil {
			a.emitLog("[ERROR] " + err.Error())
			a.emitProgress(50, 3, "Error while updating packages", false, false)
			return err
		}
		if errText, _ := payload["error"].(string); strings.TrimSpace(errText) != "" {
			errObj := fmt.Errorf("%s", errText)
			a.emitLog("[ERROR] " + errText)
			a.emitProgress(50, 3, "Error while updating packages", false, false)
			return errObj
		}

		a.mu.Lock()
		a.lastCheck = nil
		a.mu.Unlock()

		a.emitLog("✓ Update completed successfully.")
		a.emitProgress(100, 4, "System is fully up to date.", false, true)
		a.notifyKDE(config.AppName, "Update completed successfully. System is fully up to date.")
		return nil
	}

	if lastCheck == nil {
		res, err := updater.Check(a.emitLog)
		if err != nil {
			a.emitLog("[ERROR] " + err.Error())
			a.emitProgress(0, 0, "Error while checking for updates", false, false)
			return err
		}
		lastCheck = res
	}

	if !lastCheck.HasUpdates {
		a.emitLog("✓ System and applications are fully up to date.")
		if a.wailsApp != nil {
			a.wailsApp.Event.Emit("update:checked", &updater.CheckResult{})
		}
		a.emitProgress(100, 4, "System is fully up to date.", false, true)
		a.notifyKDE(config.AppName, "System is fully up to date.")
		return nil
	}

	ctxInfo := config.GetAppContextInfo(keepSnaps)
	if ctxInfo.Snapshots.Installed && ctxInfo.Snapshots.Configured && lastCheck.RecommendedSnapshot {
		a.emitProgress(25, 2, "Creating snapshot...", true, false)
		if err := timeshift.CreateSnapshot("Automatic snapshot before update", a.emitLog); err != nil {
			a.emitLog("[ERROR] " + err.Error())
			a.emitProgress(25, 2, "Error creating snapshot", false, false)
			return err
		}

		a.emitProgress(40, 2, fmt.Sprintf("Pruning snapshots (keeping %d latest)...", keepSnaps), true, false)
		if err := timeshift.KeepLatest(keepSnaps, a.emitLog); err != nil {
			a.emitLog("[ERROR] " + err.Error())
			a.emitProgress(40, 2, "Error pruning snapshots", false, false)
			return err
		}
	} else if !lastCheck.RecommendedSnapshot {
		a.emitLog("Skipped snapshot (no critical packages detected).")
	} else {
		a.emitLog("Skipped snapshot (no active snapshot configuration or tool).")
	}

	a.emitProgress(65, 3, "Installing updates...", true, false)
	if err := updater.RunPackagesUpdate(lastCheck, a.emitLog); err != nil {
		a.emitLog("[ERROR] " + err.Error())
		a.emitProgress(65, 3, "Error while updating packages", false, false)
		return err
	}

	a.emitProgress(88, 4, "Cleaning cache and orphan packages...", true, false)
	if err := updater.CleanSystem(a.emitLog); err != nil {
		a.emitLog("[ERROR] " + err.Error())
		a.emitProgress(88, 4, "Error while cleaning system", false, false)
		return err
	}

	a.mu.Lock()
	a.lastCheck = nil
	a.mu.Unlock()

	a.emitLog("✓ Update completed successfully.")
	if a.wailsApp != nil {
		a.wailsApp.Event.Emit("update:checked", &updater.CheckResult{})
	}
	a.emitProgress(100, 4, "System is fully up to date.", false, true)
	a.notifyKDE(config.AppName, "Update completed successfully. System is fully up to date.")
	return nil
}

func frontendHandler() http.Handler {
	targetURL, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", pluginProxyPort))
	apiProxy := httputil.NewSingleHostReverseProxy(targetURL)

	subFS, err := fs.Sub(assets, "frontend")
	if err != nil {
		log.Fatal(err)
	}
	fileServer := http.FileServer(http.FS(subFS))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		distro, _ := config.LoadOrCreateDistroProfile()
		activePlugin := config.DetectActivePlugin(distro)

		if strings.HasPrefix(path, "/api/") {
			if activePlugin != nil && strings.TrimSpace(activePlugin.BackendCmd) != "" {
				apiProxy.ServeHTTP(w, r)
				return
			}
			http.Error(w, `{"error":"plugin backend not active"}`, http.StatusNotFound)
			return
		}

		if path == "/wails/custom.js" {
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			if data, err := os.ReadFile(filepath.Join("frontend", "assets", "custom.js")); err == nil {
				_, _ = w.Write(data)
				return
			}
			_, _ = w.Write([]byte("// custom.js placeholder\n"))
			return
		}

		if path == "/" || path == "" || (!strings.Contains(path, ".") && !strings.HasSuffix(path, "/")) {
			if activePlugin != nil && activePlugin.Dir != "" {
				entryName := activePlugin.EntryHTML
				if entryName == "" {
					entryName = "index.html"
				}
				entryPath := filepath.Join(activePlugin.Dir, entryName)
				if htmlBytes, err := os.ReadFile(entryPath); err == nil {
					w.Header().Set("Content-Type", "text/html; charset=utf-8")
					_, _ = w.Write(htmlBytes)
					return
				}
			}

			htmlBytes, err := fs.ReadFile(subFS, "index.html")
			if err != nil {
				http.Error(w, "index.html not found", http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(htmlBytes)
			return
		}


		cleanRel := strings.TrimPrefix(path, "/")
		if _, err := fs.Stat(subFS, cleanRel); err == nil {
			fileServer.ServeHTTP(w, r)
			return
		}


		if activePlugin != nil && activePlugin.Dir != "" {
			pluginFile := filepath.Join(activePlugin.Dir, filepath.FromSlash(cleanRel))
			if absPluginDir, err1 := filepath.Abs(activePlugin.Dir); err1 == nil {
				if absTarget, err2 := filepath.Abs(pluginFile); err2 == nil && strings.HasPrefix(absTarget, absPluginDir+string(filepath.Separator)) {
					if data, err := os.ReadFile(absTarget); err == nil {
						if strings.HasSuffix(absTarget, ".json") {
							w.Header().Set("Content-Type", "application/json; charset=utf-8")
						} else if strings.HasSuffix(absTarget, ".css") {
							w.Header().Set("Content-Type", "text/css; charset=utf-8")
						} else if strings.HasSuffix(absTarget, ".js") {
							w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
						}
						_, _ = w.Write(data)
						return
					}
				}
			}
		}

		fileServer.ServeHTTP(w, r)
	})
}

func main() {
	logger := config.NewSafeLogger()
	logger.WriteEvent("INFO", fmt.Sprintf("Starting %s v%s (author: %s)", config.AppName, config.AppVersion, config.AppAuthor))

	cfg, err := config.LoadOrCreate()
	if err != nil {
		logger.WriteEvent("ERROR", "Config load error: "+err.Error())
	}

	app := &App{
		cfg:    cfg,
		logger: logger,
	}

	if activePlugin := config.DetectActivePlugin(config.GetAppContextInfo(cfg.KeepSnapshots).Distro); activePlugin != nil {
		logger.WriteEvent("INFO", fmt.Sprintf("Loaded plugin overlay: %s (%s)", activePlugin.ID, activePlugin.Badge))
	}

	var pluginCmd *exec.Cmd
	if activePlugin := config.DetectActivePlugin(config.GetAppContextInfo(cfg.KeepSnapshots).Distro); activePlugin != nil {
		logger.WriteEvent("INFO", fmt.Sprintf("Loaded plugin overlay: %s (%s)", activePlugin.ID, activePlugin.Badge))
		pluginCmd = startPluginServer(activePlugin)
		if pluginCmd != nil && pluginCmd.Process != nil {
			defer func() {
				_ = pluginCmd.Process.Kill()
				_ = pluginCmd.Wait()
			}()
		}
	}

	wailsApp := application.New(application.Options{
		Name:        cfg.AppTitle,
		Description: fmt.Sprintf("%s v%s — author: %s", cfg.AppTitle, config.AppVersion, config.AppAuthor),
				    Assets: application.AssetOptions{
					    Handler: frontendHandler(),
				    },
				    Services: []application.Service{
					    application.NewService(app),
				    },
	})
	app.wailsApp = wailsApp

	app.mainWindow = wailsApp.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:           cfg.AppTitle,
		Width:           1040,
		Height:          880,
		URL:             "/",
		DevToolsEnabled: true,
	})

	tray := wailsApp.SystemTray.New()
	if iconBytes, err := assets.ReadFile("frontend/assets/tray-icon.png"); err == nil {
		tray.SetIcon(iconBytes)
	}
	tray.SetTooltip(cfg.AppTitle)

	trayMenu := wailsApp.NewMenu()
	trayMenu.Add("Show window").OnClick(func(_ *application.Context) {
		app.ShowWindow()
	})
	trayMenu.Add("Check for updates").OnClick(func(_ *application.Context) {
		app.ShowWindow()
		go func() {
			_, _ = app.CheckUpdates()
		}()
	})
	trayMenu.AddSeparator()
	trayMenu.Add("Quit").OnClick(func(_ *application.Context) {
		if app.logger != nil {
			app.logger.WriteEvent("INFO", "Exited application from system tray")
		}
		wailsApp.Quit()
	})
	tray.SetMenu(trayMenu)

	if err := wailsApp.Run(); err != nil {
		logger.WriteEvent("ERROR", "Critical application error: "+err.Error())
		log.Fatal(err)
	}
}
