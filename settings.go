// settings.go — persistence of user settings.
//
// Settings live in smartplanedetection_default.json NEXT TO THE EXECUTABLE
// (not in %APPDATA%). On startup the file is loaded silently if present;
// the "Save settings" button writes the current UI state back. Unknown JSON
// fields must be preserved on rewrite (CLAUDE.md §7.5).
// This file is a SKELETON until BUILD.md Phase 6.
package main

// settingsPath will return the absolute path of
// smartplanedetection_default.json in the executable's directory.
// TODO(BUILD.md Phase 6): implement via os.Executable().
func settingsPath() (string, error) {
	return "", nil
}

// loadSettingsFile will read and parse the settings JSON, returning defaults
// (planeCount 0 = auto, featherPx 4, morphKernelPx 7, kRange 2–6, PNG export)
// when the file does not exist.
// TODO(BUILD.md Phase 6): implement load with defaults.
func loadSettingsFile() (Settings, error) {
	return Settings{}, nil
}

// saveSettingsFile will write the settings JSON, merging over the existing
// file so unknown fields written by future versions are preserved.
// TODO(BUILD.md Phase 6): implement preserve-unknown-fields save.
func saveSettingsFile(s Settings) error {
	return nil
}
