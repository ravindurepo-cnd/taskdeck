// Package workspace runs taskdeck as one tmux workspace on a private server: the home
// screen is always the first window, every task chat is a window beside it, and a status bar
// leads back home. Running taskdeck from any terminal attaches to it, so the user never has
// to start or know tmux.
package workspace

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"taskdeck/internal/tmux"
)

// droppedVariables never reach agents: they would make a chat started by taskdeck believe
// it runs inside another Claude Code session, or inside a different tmux.
var droppedVariables = []string{"TMUX", "TMUX_PANE", "CLAUDECODE", "CLAUDE_PID", "CLAUDE_EFFORT"}

const droppedVariablePrefix = "CLAUDE_CODE_"

// Workspace launches and navigates the taskdeck tmux workspace.
type Workspace struct {
	Tmux       tmux.Client
	Home       string
	Executable string
	Mouse      bool
	Environ    func() []string
	LookPath   func(file string) (string, error)
	Exec       func(binary string, arguments, environment []string) error
}

// ConfigPath is the managed tmux.conf.
func (workspace Workspace) ConfigPath() string {
	return filepath.Join(workspace.Home, "tmux.conf")
}

// WriteConfig renders tmux.conf for the current executable and environment.
func (workspace Workspace) WriteConfig() error {
	content := renderConfig(configInput{
		executable:        workspace.Executable,
		mouse:             workspace.Mouse,
		updateEnvironment: updateEnvironmentNames(workspace.Environ()),
	})
	path := workspace.ConfigPath()
	if err := os.WriteFile(path+".tmp", []byte(content), 0o644); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// Open makes sure the workspace runs with the home screen in front, then attaches this
// terminal to it. Inside the workspace already, it only brings home to the front.
func (workspace Workspace) Open(ctx context.Context) error {
	if err := workspace.EnsureRunning(ctx); err != nil {
		return err
	}
	if err := workspace.GoHome(ctx); err != nil {
		return err
	}
	if workspace.Tmux.Inside() {
		return nil
	}
	return workspace.Attach()
}

// EnsureRunning starts the server and session with a home window, or reloads the config
// into a running server and restores a home window that was closed.
func (workspace Workspace) EnsureRunning(ctx context.Context) error {
	if err := workspace.WriteConfig(); err != nil {
		return err
	}
	if !workspace.Tmux.SessionExists(ctx) {
		_, err := workspace.Tmux.StartServer(ctx, workspace.ConfigPath(), userHome(),
			workspace.homeCommand(), workspace.serverEnvironment())
		return err
	}
	if err := workspace.Tmux.SourceConfig(ctx, workspace.ConfigPath()); err != nil {
		return err
	}
	_, err := workspace.homeWindow(ctx)
	return err
}

// GoHome brings the home window to the front, recreating it if it was closed.
func (workspace Workspace) GoHome(ctx context.Context) error {
	homeID, err := workspace.homeWindow(ctx)
	if err != nil {
		return err
	}
	return workspace.Tmux.Select(ctx, homeID)
}

func (workspace Workspace) homeWindow(ctx context.Context) (string, error) {
	homeID, found, err := workspace.Tmux.FindHome(ctx)
	if err != nil || found {
		return homeID, err
	}
	return workspace.Tmux.OpenHome(ctx, userHome(), workspace.homeCommand())
}

// Attach replaces this process with a tmux client attached to the workspace.
func (workspace Workspace) Attach() error {
	tmuxPath, err := workspace.LookPath("tmux")
	if err != nil {
		return err
	}
	return workspace.Exec(tmuxPath, append([]string{"tmux"}, workspace.Tmux.AttachArguments()...),
		workspace.cleanEnvironment())
}

func (workspace Workspace) homeCommand() []string {
	return []string{workspace.Executable, "home"}
}

// serverEnvironment is what every window inherits: this environment without the dropped
// variables, plus TASKDECK_HOME so the home screen and bar actions use the same folder.
func (workspace Workspace) serverEnvironment() []string {
	return append(workspace.cleanEnvironment(), "TASKDECK_HOME="+workspace.Home)
}

func (workspace Workspace) cleanEnvironment() []string {
	var kept []string
	for _, entry := range workspace.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if name == "TASKDECK_HOME" || isDroppedVariable(name) {
			continue
		}
		kept = append(kept, entry)
	}
	return kept
}

func isDroppedVariable(name string) bool {
	if strings.HasPrefix(name, droppedVariablePrefix) {
		return true
	}
	for _, dropped := range droppedVariables {
		if name == dropped {
			return true
		}
	}
	return false
}

func userHome() string {
	directory, err := os.UserHomeDir()
	if err != nil {
		return "/"
	}
	return directory
}
