package config

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestLoadMissingFileGivesDefaults(t *testing.T) {
	loaded, err := Load(t.TempDir())
	if err != nil || !reflect.DeepEqual(loaded, Defaults()) {
		t.Errorf("Load = %+v, %v", loaded, err)
	}
}

func TestLoadKeepsDefaultsForMissingAndZeroKeys(t *testing.T) {
	home := t.TempDir()
	content := `{"resume_max_messages": 0, "stale_after_default": "2d", "default_repo": "/code/project"}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.ResumeMaxMessages != 200 || loaded.StaleAfter() != 48*time.Hour ||
		loaded.DefaultRepo != "/code/project" || loaded.TmuxSession != "taskdeck" ||
		loaded.ResumeMaxAgeDuration() != 72*time.Hour {
		t.Errorf("loaded = %+v", loaded)
	}
}

func TestLoadRejectsBadJSONAndDurations(t *testing.T) {
	for _, content := range []string{`{`, `{"resume_max_age": "soon"}`} {
		home := t.TempDir()
		_ = os.WriteFile(filepath.Join(home, "config.json"), []byte(content), 0o644)
		loaded, err := Load(home)
		if err == nil || !reflect.DeepEqual(loaded, Defaults()) {
			t.Errorf("%s: Load = %+v, %v", content, loaded, err)
		}
	}
}

func TestInitNeverOverwritesEditedFiles(t *testing.T) {
	home := t.TempDir()
	if err := Init(home); err != nil {
		t.Fatal(err)
	}
	edited := filepath.Join(home, "prompts", "brief.md")
	_ = os.WriteFile(edited, []byte("my own prompt\n"), 0o644)
	if err := Init(home); err != nil {
		t.Fatal(err)
	}
	if ReadPrompt(home, "brief.md", "fallback") != "my own prompt\n" {
		t.Error("Init overwrote an edited prompt")
	}
	if ReadPrompt(home, "missing.md", "fallback") != "fallback" {
		t.Error("missing prompt did not fall back")
	}
	for _, folder := range []string{"tasks", "archive", "prompts"} {
		if info, err := os.Stat(filepath.Join(home, folder)); err != nil || !info.IsDir() {
			t.Errorf("%s not created", folder)
		}
	}
}

func TestStateRoundTrip(t *testing.T) {
	home := t.TempDir()
	if LoadState(home).LastRepo != "" {
		t.Error("empty state expected")
	}
	if err := SaveState(home, State{LastRepo: "/code/project"}); err != nil {
		t.Fatal(err)
	}
	if LoadState(home).LastRepo != "/code/project" {
		t.Error("state not saved")
	}
}

func TestMouseAndNotificationsCanBeTurnedOff(t *testing.T) {
	home := t.TempDir()
	_ = os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"mouse": false}`), 0o644)
	loaded, err := Load(home)
	if err != nil || loaded.MouseEnabled() || !loaded.NotificationsEnabled() {
		t.Errorf("loaded = %+v, %v", loaded, err)
	}
}

func TestAutoLoadsAsHere(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"surface": "auto"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(home)
	if err != nil || loaded.Surface != SurfaceHere || Defaults().Surface != SurfaceHere {
		t.Errorf("loaded = %q, default = %q, err = %v", loaded.Surface, Defaults().Surface, err)
	}
}
