package main

import (
	"embed"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os/exec"
	"strings"
	"sync"

	"github.com/ethaffu/system-linux-updater/internal/config"
	"github.com/ethaffu/system-linux-updater/internal/timeshift"
	"github.com/ethaffu/system-linux-updater/internal/updater"
	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend
var assets embed.FS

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

func (a *App) emitLog(line string) {
	if a.wailsApp != nil {
		a.wailsApp.Event.Emit("update:log", line)
	}
	if a.logger != nil {
		trimmed := strings.TrimSpace(line)
		lower := strings.ToLower(trimmed)
		if strings.Contains(lower, "error") || strings.Contains(lower, "fail") || strings.Contains(lower, "błąd") {
			a.logger.WriteEvent("ERROR", trimmed)
		} else if strings.HasPrefix(trimmed, "===") || strings.HasPrefix(trimmed, "✓") || strings.HasPrefix(trimmed, "🔐") {
			a.logger.WriteEvent("INFO", trimmed)
		}
	}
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

	res, err := updater.Check(a.emitLog)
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
		a.emitProgress(100, 4, "System is fully up to date.", false, true)
		a.notifyKDE(config.AppName, "System is fully up to date.")
		return nil
	}

	ctxInfo := config.GetAppContextInfo(keepSnaps)
	if ctxInfo.Snapshots.Installed && ctxInfo.Snapshots.Configured {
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
	a.emitProgress(100, 4, "System is fully up to date.", false, true)
	a.notifyKDE(config.AppName, "Update completed successfully. System is fully up to date.")
	return nil
}

func frontendHandler() http.Handler {
	subFS, err := fs.Sub(assets, "frontend")
	if err != nil {
		log.Fatal(err)
	}
	fileServer := http.FileServer(http.FS(subFS))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if path == "/" || path == "" || (!strings.Contains(path, ".") && !strings.HasSuffix(path, "/")) {
			htmlBytes, err := fs.ReadFile(subFS, "index.html")
			if err != nil {
				http.Error(w, "index.html not found", http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(htmlBytes)
			return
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
