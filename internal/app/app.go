// Package app holds taskdeck's flows (add, park, resume, done, sync, doctor), shared by the
// CLI and the TUI so both behave the same.
package app

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"taskdeck/internal/claude"
	"taskdeck/internal/config"
	"taskdeck/internal/orca"
	"taskdeck/internal/runner"
	"taskdeck/internal/store"
	"taskdeck/internal/tmux"
	"taskdeck/internal/workspace"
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
	Orca               orca.Client
	LookPath           func(file string) (string, error)
	SpawnBrief         func(id string) error
	Workspace          workspace.Workspace
	PrepareWorkspace   func(ctx context.Context) error
	Notify             func(ctx context.Context, notification Notification) error
	Now                func() time.Time
	summaries          *summaryCache
	chatIndex          *claude.ChatIndex
	chatIndexOnce      sync.Once
	summaryJobs        summaryWork
	orcaCheck          orcaAvailability
	backgroundLock     backgroundLock
	refreshing         atomic.Bool
	// Here is where this process runs, so chats open where the person is: tmux for the terminal
	// home and commands (also when empty), orca for taskdeck rpc --surface orca.
	Here string
	// askTerminal is the Orca terminal this process last opened the assistant in.
	askTerminal string
	// snapshotJobs counts turn snapshots still being taken in the background.
	snapshotJobs sync.WaitGroup
	// snapshotLocks holds one lock per task/chat, so one chat's snapshots run one at a time.
	snapshotLocks sync.Map
}

// backgroundLock is the open background.lock while this process holds it.
type backgroundLock struct {
	mutex sync.Mutex
	file  *os.File
}

// orcaAvailability remembers the last answer about whether Orca is running.
type orcaAvailability struct {
	mutex sync.Mutex
	at    time.Time
	up    bool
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
	settings, loadErr := config.Load(home)
	taskStore := store.New(home)
	application := &App{
		Home:               home,
		Config:             settings,
		Store:              taskStore,
		ClaudeProjectsRoot: claudeProjectsRoot,
		Runner:             runner.Exec{},
		LookPath:           exec.LookPath,
		SpawnBrief:         SpawnDetachedBrief,
		Now:                time.Now,
		summaries:          newSummaryCache(),
	}
	application.Notify = NotifyWithOsascript(application.Runner)
	application.Orca = orca.Client{Runner: application.Runner, Path: settings.OrcaBin}
	application.Tmux = tmux.Client{
		Runner:  application.Runner,
		Socket:  settings.TmuxSession,
		Session: settings.TmuxSession,
		Inside:  func() bool { return tmux.IsInsideServer(settings.TmuxSession) },
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if resolved, resolveErr := filepath.EvalSymlinks(executable); resolveErr == nil {
		executable = resolved
	}
	application.Workspace = workspace.Workspace{
		Tmux:       application.Tmux,
		Home:       home,
		Executable: executable,
		Mouse:      settings.MouseEnabled(),
		Environ:    os.Environ,
		LookPath:   exec.LookPath,
		Exec:       syscall.Exec,
	}
	application.PrepareWorkspace = application.Workspace.EnsureRunning
	if loadErr != nil {
		application.ConfigProblem = loadErr.Error()
	}
	for _, migrateErr := range taskStore.MigrateAllWith(application.sessionLastWritten) {
		fmt.Fprintln(os.Stderr, "taskdeck: could not move sessions to chats:", migrateErr)
	}
	return application, nil
}

// Board is everything the home screen shows.
type Board struct {
	Sections      []store.Section
	Broken        []store.Broken
	Problems      []string
	Notes         map[string]string
	AssistantOpen bool
	// NotInTaskdeck counts Orca worktrees no task holds, when the home runs in Orca.
	NotInTaskdeck int
}

// LoadBoard reads and ranks every open task by its own state and its chats, and runs the
// startup checks: missing tools and a bad config.json go on the BROKEN line; an unreadable
// chats.json and chats without a transcript become a note on their task's row.
func (app *App) LoadBoard() (Board, error) {
	tasks, broken, err := app.Store.List()
	if err != nil {
		return Board{}, err
	}
	board := Board{Broken: broken, Notes: map[string]string{}}
	chats := map[string][]store.Chat{}
	for _, task := range tasks {
		taskChats, err := app.loadChats(task.ID)
		if err != nil {
			board.Notes[task.ID] = err.Error()
			continue
		}
		chats[task.ID] = taskChats
	}
	board.Sections = store.RankWithChats(tasks, chats, app.Now(), app.Config.StaleAfter())
	if missing := app.missingTools(); len(missing) > 0 {
		board.Problems = append(board.Problems, "missing on PATH: "+strings.Join(missing, ", "))
	}
	if app.ConfigProblem != "" {
		board.Problems = append(board.Problems, app.ConfigProblem+" (using defaults)")
	}
	if problem := app.surfaceProblem(context.Background()); problem != "" {
		board.Problems = append(board.Problems, problem)
	}
	for _, task := range tasks {
		if _, unreadable := board.Notes[task.ID]; unreadable {
			continue
		}
		if missing := app.sessionsWithoutTranscript(task); len(missing) > 0 {
			board.Notes[task.ID] = TranscriptNote(missing)
		}
	}
	if app.Here == store.SurfaceOrca {
		if unlinked, err := app.UnlinkedWorktrees(context.Background()); err == nil {
			board.NotInTaskdeck = len(unlinked)
		}
	}
	return board, nil
}

// SyncAndLoadBoard refreshes status lines from sessions, then loads the board; a sync
// failure still shows the board.
func (app *App) SyncAndLoadBoard() (Board, error) {
	_, syncErr := app.Sync()
	board, err := app.LoadBoard()
	if err == nil && syncErr != nil {
		board.Problems = append(board.Problems, "sync: "+syncErr.Error())
	}
	return board, err
}
