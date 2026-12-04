// Package app holds taskdeck's flows (add, park, resume, done, sync, doctor), shared by the
// CLI and the TUI so both behave the same.
package app

import (
	"fmt"
	"os/exec"
	"time"

	"taskdeck/internal/claude"
	"taskdeck/internal/config"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
	"taskdeck/internal/tmux"
)

// App wires the store, settings and the outside world (clock, commands) together; tests
// replace the outside world with fakes.
type App struct {
	Home               string
	Config             config.Config
	ConfigProblem      string
	Store              *store.Store
	ClaudeProjectsRoot string
	Runner             runner.Runner
	Tmux               tmux.Client
	LookPath           func(file string) (string, error)
	SpawnBrief         func(id string) error
	Now                func() time.Time
}

// Open prepares the taskdeck root and loads config.json. A config.json that cannot be read
// falls back to defaults and is reported on the BROKEN line instead of stopping the tool.
func Open() (*App, error) {
	home, err := config.HomeDir()
	if err != nil {
		return nil, err
	}
	if err := config.Init(home); err != nil {
		return nil, fmt.Errorf("preparing %s: %w", home, err)
	}
	claudeProjectsRoot, err := claude.ProjectsRoot()
	if err != nil {
		return nil, err
	}
	settings, err := config.Load(home)
	application := &App{
		Home:               home,
		Config:             settings,
		Store:              store.New(home),
		ClaudeProjectsRoot: claudeProjectsRoot,
		Runner:             runner.Exec{},
		LookPath:           exec.LookPath,
		SpawnBrief:         SpawnDetachedBrief,
		Now:                time.Now,
	}
	application.Tmux = tmux.Client{
		Runner:  application.Runner,
		Session: settings.TmuxSession,
		Inside:  tmux.IsInsideTmux,
	}
	if err != nil {
		application.ConfigProblem = err.Error()
	}
	return application, nil
}

// Board is everything the home screen shows.
type Board struct {
	Sections []store.Section
	Broken   []store.Broken
	Problems []string
	Notes    map[string]string
}

// LoadBoard reads and ranks every open task.
func (app *App) LoadBoard() (Board, error) {
	tasks, broken, err := app.Store.List()
	if err != nil {
		return Board{}, err
	}
	board := Board{
		Sections: store.Rank(tasks, app.Now(), app.Config.StaleAfter()),
		Broken:   broken,
		Notes:    map[string]string{},
	}
	if app.ConfigProblem != "" {
		board.Problems = append(board.Problems, app.ConfigProblem)
	}
	return board, nil
}
