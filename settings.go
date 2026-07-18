// settings.go — persistence of user settings.
//
// Settings live in smartplanedetection_default.json NEXT TO THE EXECUTABLE
// (not in %APPDATA%): the app is distributed as a portable folder, and keeping
// the config beside the exe means copying the folder copies the settings too.
// On startup the file is loaded silently if present; the "Save settings"
// button writes the current UI state back. Unknown JSON fields must be
// preserved on rewrite (CLAUDE.md §7.5) so a future app version's settings
// survive a round-trip through this version.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// settingsFileName is fixed by CLAUDE.md §7.5.
const settingsFileName = "smartplanedetection_default.json"

// defaultSettings returns the factory configuration, used when no settings
// file exists (or the existing one is corrupt). Values match CLAUDE.md §6.
func defaultSettings() Settings {
	return Settings{
		PlaneCount:       0, // 0 = auto (use SuggestPlaneCount)
		FeatherPx:        4,
		MorphKernelPx:    7,
		KRangeMin:        2,
		KRangeMax:        6,
		ExportFormat:     "png",
		JpgBackgroundHex: "#ffffff",
		ExportScalePct:   100, // full resolution unless the user dials it down
		JpgQuality:       92,  // the validated default JPG encoder quality
	}
}

// settingsPath returns the absolute path of the settings file in the
// executable's directory. os.Executable() — NOT the current working
// directory: the CWD depends on how the app was launched (shortcut, Explorer
// double-click, terminal) while the exe location is always the same.
func settingsPath() (string, error) {
	dir, err := executableDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, settingsFileName), nil
}

// loadSettingsFile reads and parses the settings JSON. A missing file is not
// an error — it simply means "first run", so the defaults are returned. A
// CORRUPT file is reported as an error alongside the defaults, so the caller
// can warn the user without ever crashing (BUILD.md Phase 6.1).
func loadSettingsFile() (Settings, error) {
	path, err := settingsPath()
	if err != nil {
		return defaultSettings(), err
	}
	return loadSettingsFrom(path)
}

// loadSettingsFrom is the path-parameterised core of loadSettingsFile,
// separated so tests can exercise it against a temp directory.
func loadSettingsFrom(path string) (Settings, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return defaultSettings(), nil // first run — silent defaults
	}
	if err != nil {
		return defaultSettings(), fmt.Errorf("cannot read %s: %w", settingsFileName, err)
	}

	// Unmarshal ON TOP of the defaults: fields absent from the file keep
	// their default values instead of collapsing to Go zero values.
	s := defaultSettings()
	if err := json.Unmarshal(data, &s); err != nil {
		return defaultSettings(), fmt.Errorf("%s is corrupt (%v) — using defaults", settingsFileName, err)
	}
	return s, nil
}

// saveSettingsFile writes the settings JSON, PRESERVING unknown fields: the
// existing file is read into a raw key→value map, the known fields are
// overlaid, and the merged result is written back. A field written by a
// future app version therefore survives being saved by this version.
func saveSettingsFile(s Settings) error {
	path, err := settingsPath()
	if err != nil {
		return err
	}
	return saveSettingsTo(path, s)
}

// saveSettingsTo is the path-parameterised core of saveSettingsFile,
// separated so tests can exercise it against a temp directory.
func saveSettingsTo(path string, s Settings) error {
	// Start from whatever is already in the file (empty map if none/corrupt —
	// a corrupt file has nothing worth preserving).
	merged := map[string]json.RawMessage{}
	if data, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(data, &merged) // best effort; ignore parse errors
	}

	// Marshal OUR settings and overlay them key by key onto the raw map.
	known, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("cannot marshal settings: %w", err)
	}
	var knownMap map[string]json.RawMessage
	if err := json.Unmarshal(known, &knownMap); err != nil {
		return err
	}
	for k, v := range knownMap {
		merged[k] = v
	}

	// Pretty-print so the file stays hand-editable.
	out, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, out, 0o644); err != nil {
		return fmt.Errorf("cannot write %s: %w", settingsFileName, err)
	}
	return nil
}
