package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallSkillWritesBothPlaces(t *testing.T) {
	userHome := t.TempDir()
	paths, err := InstallSkill(userHome)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(userHome, ".claude", "skills", "taskdeck", "SKILL.md"),
		filepath.Join(userHome, ".agents", "skills", "taskdeck", "SKILL.md")}
	if len(paths) != 2 || paths[0] != want[0] || paths[1] != want[1] {
		t.Errorf("paths = %q", paths)
	}
	for _, path := range want {
		data, err := os.ReadFile(path)
		if err != nil || !strings.HasPrefix(string(data), "---\nname: taskdeck") || !strings.Contains(string(data), "taskdeck chat new") {
			t.Errorf("%s = %q, err = %v", path, data, err)
		}
	}
}
