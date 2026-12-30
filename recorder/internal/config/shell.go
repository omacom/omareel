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
	document, ok := rawConfigDocument(paths)
	if !ok {
		return
	}
	if _, exists := document["shellSettingsMigrated"]; !exists {
		if saved, found, present := readShellSettings(paths); !present || found {
			if found {
				// Older engine saves materialized empty defaults for these keys.
				// Only a non-empty engine value is an explicit choice; the
				// migration marker above keeps a later clear cleared.
				if settings.OutputDir == "" && saved.OutputDir != "" {
					document["outputDir"] = saved.OutputDir
				}
				if settings.ExportQuality == "" && saved.ExportQuality != "" {
					document["exportQuality"] = saved.ExportQuality
				}
			}
			document["shellSettingsMigrated"] = true
		} else {
			return
		}
	}
	body, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		platform.Log(paths, "shell settings: cannot encode: "+err.Error())
		return
	}
	if err := platform.WriteAtomic(paths.Config, string(body)); err != nil {
		platform.Log(paths, "shell settings: cannot write "+paths.Config+": "+err.Error())
	}
}

// rawConfigDocument loads the existing reel.json object, or an empty object
// when the file does not exist, so migration can add only the imported keys
// without materializing every Go default (which would hide the editor's
// legacy settings.json fallback for an absent outputDir).
func rawConfigDocument(paths platform.Paths) (map[string]any, bool) {
	body, ok := platform.ReadBounded(paths.Config, maxConfigBytes)
	if !ok {
		return map[string]any{}, true
	}
	decoder := json.NewDecoder(strings.NewReader(string(body)))
	decoder.UseNumber()
	var document map[string]any
	if err := decoder.Decode(&document); err != nil || document == nil {
		return nil, false
	}
	return document, true
}

func readShellSettings(paths platform.Paths) (shellSettings, bool, bool) {
	body, ok := platform.ReadBounded(filepath.Join(paths.ConfigDir, "shell.json"), maxShellConfigBytes)
	if !ok {
		return shellSettings{}, false, false
	}
	var root any
	if err := json.Unmarshal(body, &root); err != nil {
		return shellSettings{}, false, true
	}
	entry := findShellEntry(root, shellPluginID)
	if entry == nil {
		entry = findShellEntry(root, legacyShellPluginID)
	}
	if entry == nil {
		return shellSettings{}, false, true
	}
	return shellSettings{
		OutputDir:     shellString(entry, "outputDir"),
		ExportQuality: shellString(entry, "exportQuality"),
	}, true, true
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
