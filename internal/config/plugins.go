package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

type PluginManifest struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Badge      string   `json:"badge"`
	Families   []string `json:"families"`
	Distros    []string `json:"distros"`
	EntryHTML  string   `json:"entryHtml"`
	BackendCmd string   `json:"backendCmd"`
	Dir        string   `json:"-"`
}

func pluginSearchDirs() []string {
	var dirs []string
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		dirs = append(dirs, filepath.Join(exeDir, "plugins"))
		dirs = append(dirs, filepath.Join(exeDir, "..", "..", "plugins"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs, filepath.Join(home, ".local", "share", "system-linux-updater", "plugins"))
	}
	if wd, err := os.Getwd(); err == nil && wd != "" {
		dirs = append(dirs, filepath.Join(wd, "plugins"))
	}
	return dirs
}

func (m PluginManifest) Matches(distro DistroProfile) bool {
	fam := strings.ToLower(strings.TrimSpace(distro.Family))
	id := strings.ToLower(strings.TrimSpace(distro.DistroID))

	for _, f := range m.Families {
		if strings.EqualFold(strings.TrimSpace(f), fam) && fam != "" {
			return true
		}
	}
	for _, d := range m.Distros {
		if strings.EqualFold(strings.TrimSpace(d), id) && id != "" {
			return true
		}
	}
	return false
}

// DetectActivePlugin returns the first matching installed plugin for the detected distro, or nil.
func DetectActivePlugin(distro DistroProfile) *PluginManifest {
	seen := make(map[string]bool)
	for _, base := range pluginSearchDirs() {
		cleanBase := filepath.Clean(base)
		if seen[cleanBase] {
			continue
		}
		seen[cleanBase] = true

		entries, err := os.ReadDir(cleanBase)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			pluginDir := filepath.Join(cleanBase, entry.Name())
			manifestPath := filepath.Join(pluginDir, "plugin.json")
			raw, err := os.ReadFile(manifestPath)
			if err != nil {
				continue
			}
			var m PluginManifest
			if err := json.Unmarshal(raw, &m); err != nil {
				continue
			}
			if m.ID == "" {
				m.ID = entry.Name()
			}
			if m.Badge == "" {
				m.Badge = m.ID + "-plugin"
			}
			if m.EntryHTML == "" {
				m.EntryHTML = "index.html"
			}
			m.Dir = pluginDir
			if m.Matches(distro) {
				return &m
			}
		}
	}
	return nil
}
