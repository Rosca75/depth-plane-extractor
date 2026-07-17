// settings_test.go — round-trip, unknown-field preservation and corrupt-file
// behaviour for the settings persistence.
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestSettingsRoundTrip: save then load must return exactly what went in.
func TestSettingsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), settingsFileName)
	want := Settings{
		PlaneCount:       4,
		FeatherPx:        7.5,
		MorphKernelPx:    11,
		KRangeMin:        2,
		KRangeMax:        6,
		ExportFormat:     "jpg",
		JpgBackgroundHex: "#123456",
		LastDirectory:    `C:\photos`,
	}
	if err := saveSettingsTo(path, want); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := loadSettingsFrom(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got != want {
		t.Errorf("round trip mismatch:\ngot  %+v\nwant %+v", got, want)
	}
}

// TestSettingsMissingFileReturnsDefaults: first run — no file, no error,
// factory defaults.
func TestSettingsMissingFileReturnsDefaults(t *testing.T) {
	got, err := loadSettingsFrom(filepath.Join(t.TempDir(), settingsFileName))
	if err != nil {
		t.Fatalf("missing file must not be an error, got: %v", err)
	}
	if got != defaultSettings() {
		t.Errorf("got %+v, want factory defaults %+v", got, defaultSettings())
	}
}

// TestSettingsCorruptFileFallsBack: garbage in the file → defaults + an error
// the caller can turn into a warning toast. Never a panic.
func TestSettingsCorruptFileFallsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), settingsFileName)
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := loadSettingsFrom(path)
	if err == nil {
		t.Error("corrupt file should report an error (for the warning toast)")
	}
	if got != defaultSettings() {
		t.Errorf("corrupt file must fall back to defaults, got %+v", got)
	}
}

// TestSettingsPreservesUnknownFields: a field written by a future app version
// must survive a save from this version (CLAUDE.md §7.5).
func TestSettingsPreservesUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), settingsFileName)
	future := `{
		"planeCount": 3,
		"exportFormat": "png",
		"futureFeature": {"enabled": true, "level": 9}
	}`
	if err := os.WriteFile(path, []byte(future), 0o644); err != nil {
		t.Fatal(err)
	}

	// Load (picks up planeCount 3 over the defaults), tweak, save.
	s, err := loadSettingsFrom(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if s.PlaneCount != 3 {
		t.Errorf("planeCount = %d, want 3 from the file", s.PlaneCount)
	}
	s.FeatherPx = 9
	if err := saveSettingsTo(path, s); err != nil {
		t.Fatalf("save: %v", err)
	}

	// The unknown field must still be in the file, unchanged.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("saved file is not valid JSON: %v", err)
	}
	futureRaw, ok := raw["futureFeature"]
	if !ok {
		t.Fatal("unknown field futureFeature was dropped on save")
	}
	var futureVal struct {
		Enabled bool `json:"enabled"`
		Level   int  `json:"level"`
	}
	if err := json.Unmarshal(futureRaw, &futureVal); err != nil || !futureVal.Enabled || futureVal.Level != 9 {
		t.Errorf("unknown field content changed: %s", futureRaw)
	}
	// And the tweak must have landed too.
	reloaded, _ := loadSettingsFrom(path)
	if reloaded.FeatherPx != 9 {
		t.Errorf("featherPx = %v, want 9", reloaded.FeatherPx)
	}
}
