package config

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/omacom/reel/internal/platform"
)

const (
	shellPluginID       = "io.github.omacom.reel"
	legacyShellPluginID = "io.github.tahadx.reel"
	maxShellConfigBytes = 1 << 20
)

type shellSettings struct {
	OutputDir     string
	ExportQuality string
}

// MigrateShellSettings imports the old panel widget's outputDir and
// exportQuality from Omarchy's shell.json into reel.json exactly once. After
// the marker is written, clearing either value in reel.json stays cleared even
// while the shell entry still holds the old value. Call before OutputFolder so
// a later legacy-folder clear cannot be undone by a stale shell setting.
func MigrateShellSettings(paths platform.Paths) {
	unlock, err := lockSettings(paths)
	if err != nil {
		platform.Log(paths, "shell settings: cannot lock "+paths.Config+": "+err.Error())
		return
	}
	defer unlock()
	settings := LoadSettings(paths)
	if settings.ShellSettingsMigrated {
		return
	}
	patch := map[string]any{"shellSettingsMigrated": true}
	if saved, ok := readShellSettings(paths); ok {
		if settings.OutputDir == "" && saved.OutputDir != "" {
			patch["outputDir"] = saved.OutputDir
		}
		if settings.ExportQuality == "" && saved.ExportQuality != "" {
			patch["exportQuality"] = saved.ExportQuality
		}
	}
	updated, err := ApplySettings(paths, patch)
	if err != nil {
		platform.Log(paths, "shell settings: cannot import: "+err.Error())
		return
	}
	if err := SaveSettings(paths, updated); err != nil {
		platform.Log(paths, "shell settings: cannot write "+paths.Config+": "+err.Error())
	}
}

func readShellSettings(paths platform.Paths) (shellSettings, bool) {
	body, ok := platform.ReadBounded(filepath.Join(paths.ConfigDir, "shell.json"), maxShellConfigBytes)
	if !ok {
		return shellSettings{}, false
	}
	var root any
	if err := json.Unmarshal(body, &root); err != nil {
		return shellSettings{}, false
	}
	entry := findShellEntry(root, shellPluginID)
	if entry == nil {
		entry = findShellEntry(root, legacyShellPluginID)
	}
	if entry == nil {
		return shellSettings{}, false
	}
	return shellSettings{
		OutputDir:     shellString(entry, "outputDir"),
		ExportQuality: shellString(entry, "exportQuality"),
	}, true
}

func findShellEntry(value any, id string) map[string]any {
	switch typed := value.(type) {
	case map[string]any:
		if text, ok := typed["id"].(string); ok && text == id {
			return typed
		}
		for _, child := range typed {
			if found := findShellEntry(child, id); found != nil {
				return found
			}
		}
	case []any:
		for _, child := range typed {
			if found := findShellEntry(child, id); found != nil {
				return found
			}
		}
	}
	return nil
}

func shellString(entry map[string]any, key string) string {
	value, _ := entry[key].(string)
	if strings.TrimSpace(value) == "" {
		return ""
	}
	return value
}
