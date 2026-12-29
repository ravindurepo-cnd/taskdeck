package main

import "testing"

func TestHereIsOrcaInOrcaButNeverInsideTmux(t *testing.T) {
	cases := []struct {
		name     string
		variable map[string]string
		want     string
	}{
		{"home tab in Orca", map[string]string{"TASKDECK_HERE": "orca", "ORCA_PANE_KEY": "tab:leaf"}, "orca"},
		{"an agent in an Orca terminal", map[string]string{"ORCA_PANE_KEY": "tab:leaf"}, "orca"},
		{"tmux started from Orca", map[string]string{"ORCA_PANE_KEY": "tab:leaf", "TMUX": "/tmp/tmux-501/taskdeck"}, ""},
		{"tmux started from the home tab", map[string]string{"TASKDECK_HERE": "orca", "TMUX": "/tmp/tmux-501/taskdeck"}, ""},
		{"plain terminal", map[string]string{}, ""},
	}
	for _, current := range cases {
		if got := hereFromEnvironment(func(name string) string { return current.variable[name] }); got != current.want {
			t.Errorf("%s: here = %q, want %q", current.name, got, current.want)
		}
	}
}
