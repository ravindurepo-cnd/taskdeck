package workspace

import (
	"fmt"
	"sort"
	"strings"
)

// Status bar palette: one accent for Home, a colour per action, and dim chrome.
const (
	barBackground = "#1f2335"
	barText       = "#a9b1d6"
	barDim        = "#565f89"
	barTitle      = "#c0caf5"
	barAccent     = "#7aa2f7"
	barPark       = "#e0af68"
	barDone       = "#9ece6a"
	barNeedsYou   = "#f7768e"
)

// NeedsYouOption holds the status bar's "2 need you" text; the home screen keeps it current.
const NeedsYouOption = "@taskdeck_needs"

// staticUpdateEnvironment are variables copied from the terminal into new windows on every
// attach; ORCA_* names present at launch are added, because Orca's Claude Code hooks need
// them to deliver notifications.
var staticUpdateEnvironment = []string{
	"DISPLAY", "SSH_AUTH_SOCK", "SSH_CONNECTION", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "COLORTERM",
}

// configInput is what the managed tmux.conf depends on.
type configInput struct {
	executable        string
	mouse             bool
	updateEnvironment []string
}

// renderConfig writes the managed tmux.conf: terminal behaviour Claude Code needs
// (extended keys for Shift+Enter, passthrough and bells for notifications, clipboard), and
// a one-line status bar with Home, Park and Done that are clickable and bound to keys.
func renderConfig(input configInput) string {
	quotedExecutable := shellQuote(input.executable)
	barCommand := func(action string) string {
		return fmt.Sprintf(`run-shell -b "%s bar %s '#{@taskdeck_id}'"`, quotedExecutable, action)
	}
	walkCommand := fmt.Sprintf(`run-shell -b "%s bar walk '#{@taskdeck_id}' '#{@taskdeck_chat}'"`, quotedExecutable)
	doneCommand := fmt.Sprintf(`confirm-before -p "Done: archive this task and close its chat? (y/n)" { %s }`,
		barCommand("done"))
	mouse := "off"
	if input.mouse {
		mouse = "on"
	}
	lines := []string{
		"# Managed by taskdeck and rewritten on every launch; settings live in config.json.",
		"set -g mouse " + mouse,
		"set -sg escape-time 10",
		"set -g focus-events on",
		"set -g history-limit 50000",
		"set -g set-clipboard on",
		"set -g allow-passthrough on",
		"set -g bell-action any",
		"set -g visual-bell off",
		"setw -g monitor-bell on",
		`set -g default-terminal "tmux-256color"`,
		"set -s extended-keys on",
		`set -as terminal-features "xterm*:extkeys"`,
		`set -as terminal-features "xterm*:RGB"`,
		"set -g renumber-windows on",
		"setw -g aggressive-resize on",
		"set -g set-titles on",
		`set -g set-titles-string "taskdeck · #W"`,
		`set -g update-environment "` + strings.Join(input.updateEnvironment, " ") + `"`,
		"",
		"set -g status on",
		"set -g status-position bottom",
		"set -g status-interval 5",
		fmt.Sprintf(`set -g status-style "bg=%s,fg=%s"`, barBackground, barText),
		`set -g message-style "bg=` + barAccent + `,fg=` + barBackground + `"`,
		"set -g status-left-length 80",
		"set -g status-right-length 80",
		`set -g window-status-format ""`,
		`set -g window-status-current-format ""`,
		`set -g window-status-separator ""`,
		`set -g status-left "` + statusLeft() + `"`,
		`set -g status-right "` + statusRight() + `"`,
		"",
		`bind-key h run-shell -b "` + quotedExecutable + ` bar home"`,
		`bind-key a run-shell -b "` + quotedExecutable + ` bar ask"`,
		"bind-key P " + barCommand("park"),
		"bind-key W " + walkCommand,
		"bind-key D " + doneCommand,
	}
	if input.mouse {
		lines = append(lines,
			"bind-key -n MouseDown1Status {",
			`  if-shell -F "#{==:#{mouse_status_range},home}" { run-shell -b "`+quotedExecutable+` bar home" }`,
			`  if-shell -F "#{==:#{mouse_status_range},park}" { `+barCommand("park")+` }`,
			`  if-shell -F "#{==:#{mouse_status_range},walk}" { `+walkCommand+` }`,
			`  if-shell -F "#{==:#{mouse_status_range},done}" { `+doneCommand+` }`,
			"}",
		)
	}
	return strings.Join(lines, "\n") + "\n"
}

// statusLeft is "⌂ Home │ <task title> · <kind>", or "⌂ Home │ taskdeck" on the home window.
func statusLeft() string {
	return "#[range=user|home]#[fg=" + barBackground + "]#[bg=" + barAccent + "]#[bold] ⌂ Home #[norange]#[default]" +
		"#[fg=" + barDim + "] │ " +
		"#{?@taskdeck_id,#[fg=" + barTitle + "]#W#[fg=" + barDim + "] · #{@taskdeck_kind},#[fg=" + barTitle + "]taskdeck}"
}

// statusRight is "⌕ Walk  ⏸ Park  ✓ Done │ 2 need you"; Walk, Park and Done only show in task
// windows.
func statusRight() string {
	return "#{?@taskdeck_id," +
		"#[range=user|walk]#[fg=" + barTitle + "] ⌕ Walk #[norange] " +
		"#[range=user|park]#[fg=" + barPark + "] ⏸ Park #[norange] " +
		"#[range=user|done]#[fg=" + barDone + "] ✓ Done #[norange]" +
		"#[fg=" + barDim + "] │ ,}" +
		"#[fg=" + barNeedsYou + "]#{" + NeedsYouOption + "} "
}

// updateEnvironmentNames adds the ORCA_* variables present in environment to the static list.
func updateEnvironmentNames(environment []string) []string {
	names := append([]string(nil), staticUpdateEnvironment...)
	var orcaNames []string
	for _, entry := range environment {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "ORCA_") {
			orcaNames = append(orcaNames, name)
		}
	}
	sort.Strings(orcaNames)
	return append(names, orcaNames...)
}

func shellQuote(text string) string {
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}
