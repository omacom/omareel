package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/omacom/reel/internal/platform"
)

func writeShellConfig(t *testing.T, paths platform.Paths, body string) {
	t.Helper()
	if err := os.MkdirAll(paths.ConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(paths.ConfigDir, "shell.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateShellSettingsImportsOldWidgetSettingsOnce(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	writeShellConfig(t, paths, `{"bar":{"layout":{"right":[
		{"id":"omarchy.clock"},
		{"id":"io.github.omacom.reel","outputDir":"/custom/takes","exportQuality":"studio"}
	]}}}`)

	MigrateShellSettings(paths)
	settings := LoadSettings(paths)
	if settings.OutputDir != "/custom/takes" || settings.ExportQuality != "studio" {
		t.Fatalf("imported settings = %q/%q, want /custom/takes/studio", settings.OutputDir, settings.ExportQuality)
	}
	if !settings.ShellSettingsMigrated {
		t.Fatal("shell settings migration marker was not saved")
	}

	// Clearing the shared values later, including through a legacy-folder
	// migration, must survive the stale shell entry and any later reload.
	cleared, err := ClearOutputDirIf(paths, "/custom/takes")
	if err != nil || !cleared {
		t.Fatalf("ClearOutputDirIf = %t, %v; want true", cleared, err)
	}
	if err := SetSettingsKey(paths, "exportQuality", ""); err != nil {
		t.Fatal(err)
	}
	MigrateShellSettings(paths)
	settings = LoadSettings(paths)
	if settings.OutputDir != "" || settings.ExportQuality != "" {
		t.Fatalf("cleared settings came back: %q/%q", settings.OutputDir, settings.ExportQuality)
	}
}

func TestMigrateShellSettingsImportsOverMaterializedEmptyDefaults(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	// An earlier engine version wrote every Go default, including empty
	// outputDir/exportQuality, before the shell widget settings were imported.
	if err := os.MkdirAll(paths.ConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.Config, []byte(`{"outputDir":"","exportQuality":"","fps":60}`), 0o600); err != nil {
		t.Fatal(err)
	}
	writeShellConfig(t, paths, `{"id":"io.github.omacom.reel","outputDir":"/custom/takes","exportQuality":"studio"}`)

	MigrateShellSettings(paths)
	settings := LoadSettings(paths)
	if settings.OutputDir != "/custom/takes" || settings.ExportQuality != "studio" {
		t.Fatalf("imported settings = %q/%q, want /custom/takes/studio", settings.OutputDir, settings.ExportQuality)
	}
	if !settings.ShellSettingsMigrated {
		t.Fatal("shell settings migration marker was not saved")
	}
}

func TestMigrateShellSettingsHonorsAnEditorClear(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	if err := os.MkdirAll(paths.ConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// The standalone editor clears a moved legacy folder and records the
	// migration marker without touching the shell's stale entry.
	if err := os.WriteFile(paths.Config, []byte(`{"outputDir":"","shellSettingsMigrated":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	writeShellConfig(t, paths, `{"id":"io.github.omacom.reel","outputDir":"/old/legacy","exportQuality":"studio"}`)

	MigrateShellSettings(paths)
	settings := LoadSettings(paths)
	if settings.OutputDir != "" || settings.ExportQuality != "" {
		t.Fatalf("stale shell settings came back: %q/%q", settings.OutputDir, settings.ExportQuality)
	}
}

func TestMigrateShellSettingsKeepsNonEmptyEngineValues(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	settings := DefaultSettings()
	settings.OutputDir = "/engine/takes"
	settings.ExportQuality = "web"
	if err := SaveSettings(paths, settings); err != nil {
		t.Fatal(err)
	}
	writeShellConfig(t, paths, `{"id":"io.github.tahadx.reel","outputDir":"/old/takes","exportQuality":"studio"}`)

	MigrateShellSettings(paths)
	settings = LoadSettings(paths)
	if settings.OutputDir != "/engine/takes" || settings.ExportQuality != "web" {
		t.Fatalf("engine values were overwritten: %q/%q", settings.OutputDir, settings.ExportQuality)
	}
}

func TestMigrateShellSettingsMarksAnEmptyInstall(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	MigrateShellSettings(paths)
	if !LoadSettings(paths).ShellSettingsMigrated {
		t.Fatal("migration marker was not written without a shell config")
	}
	document := readShellTestDocument(t, paths.Config)
	if _, ok := document["outputDir"]; ok {
		t.Fatal("migration materialized outputDir and hid the editor's legacy fallback")
	}
}

func TestMigrateShellSettingsWaitsForTheWidgetEntry(t *testing.T) {
	paths := platform.ForTest(t.TempDir())
	writeShellConfig(t, paths, `{"bar":{"layout":{"right":[{"id":"omarchy.clock"}]}}}`)
	MigrateShellSettings(paths)
	if platform.PathExists(paths.Config) {
		t.Fatal("migration completed while the Reel widget entry was missing")
	}
}

func readShellTestDocument(t *testing.T, path string) map[string]any {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(text, &document); err != nil {
		t.Fatal(err)
	}
	return document
}
